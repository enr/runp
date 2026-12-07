package main

import (
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"github.com/enr/runp/lib/core"
	"github.com/urfave/cli/v2"
)

var (
	ui              core.Logger
	versionTemplate = `%s
Revision: %s
Build date: %s
`
	appVersion, appVersionDetails = versionString()
	appContext                    = core.GetApplicationContext()
)

// versionString describes the build. Release builds set the values with
// -ldflags; builds made with "go build" or "go install" get them from the
// build information embedded by the Go toolchain.
func versionString() (string, string) {
	version, commit, buildTime := core.Version, core.GitCommit, core.BuildTime
	if info, ok := debug.ReadBuildInfo(); ok {
		if version == "" {
			version = info.Main.Version
		}
		modified := false
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				if commit == "" {
					commit = s.Value
				}
			case "vcs.time":
				if buildTime == "" {
					buildTime = s.Value
				}
			case "vcs.modified":
				modified = s.Value == "true"
			}
		}
		if modified && commit != "" && core.GitCommit == "" {
			commit += "+CHANGES"
		}
	}
	return orUnknown(version), fmt.Sprintf(versionTemplate, orUnknown(version), orUnknown(commit), orUnknown(buildTime))
}

func orUnknown(s string) string {
	if s == "" || s == "(devel)" {
		return "unknown"
	}
	return s
}

func listenForShutdown(ch <-chan os.Signal) {
	// Exit with the conventional 128+signal code on Ctrl-C/SIGTERM, and with
	// a failure when the shutdown was triggered by an internal error.
	exitCode := 1
	select {
	case sig := <-ch:
		exitCode = signalExitCode(sig)
	case <-appContext.ShutdownChan():
	}
	// A further Ctrl-C/SIGTERM while processes are being stopped forces the
	// exit: a stop that hangs must never leave runp impossible to interrupt.
	go func() {
		sig := <-ch
		fmt.Fprintln(os.Stderr, "Forced exit: some processes may still be running")
		os.Exit(signalExitCode(sig))
	}()
	ui.Debug("Initiating graceful shutdown sequence")
	appContext.StopRunningProcesses()

	restoreTerminal()
	os.Exit(exitCode)
}

// restoreTerminal undoes what a child process may have left on the terminal
// (colors, hidden cursor, alternate screen buffer). Nothing is written when
// stdout is not a terminal: pipes and CI logs must not get escape sequences.
func restoreTerminal() {
	if !core.IsTerminal(os.Stdout) {
		return
	}
	const (
		resetColors   = "\033[0m"
		showCursor    = "\033[?25h"
		exitAltBuffer = "\033[?1049l"
		moveFarDown   = "\033[1000B"
		moveFarLeft   = "\033[1000D"
	)
	fmt.Print(resetColors + showCursor + exitAltBuffer + moveFarDown + moveFarLeft + resetColors + "\n")
}

func signalExitCode(sig os.Signal) int {
	if s, ok := sig.(syscall.Signal); ok {
		return 128 + int(s)
	}
	return 1
}

// newApp builds the runp CLI application.
func newApp() *cli.App {
	app := cli.NewApp()
	app.Name = "runp"
	app.Version = appVersion
	cli.VersionPrinter = func(c *cli.Context) {
		fmt.Fprintf(c.App.Writer, "%s version %s", c.App.Name, appVersionDetails)
	}
	app.Usage = "Run the processes, containers and SSH tunnels of a Runpfile (default command: up)"
	app.Flags = []cli.Flag{
		&cli.StringFlag{Name: "log-level", Aliases: []string{"l"}, Value: "info", Usage: "Log verbosity: trace, debug, info, warn, error"},
		&cli.BoolFlag{Name: "debug", Aliases: []string{"d"}, Usage: "Deprecated: use --log-level debug", Hidden: true},
		&cli.BoolFlag{Name: "quiet", Aliases: []string{"q"}, Usage: "Deprecated: use --log-level warn", Hidden: true},
		&cli.BoolFlag{Name: "no-color", Aliases: []string{"C"}, Usage: "Disable colored output (also NO_COLOR; colors are used only on a terminal unless FORCE_COLOR is set)"},
		&cli.StringFlag{Name: "file", Aliases: []string{"f"}, Value: configFileBaseName, Usage: `Path to Runpfile or HTTP/HTTPS URL (overrides RUNP_FILE env var)`},
		&cli.BoolFlag{Name: "dry-run", Aliases: []string{"n"}, Usage: "Print the units that would start, in start order, without starting them"},
		&cli.StringFlag{Name: "output", Aliases: []string{"o"}, Value: outputTable, Hidden: true},
	}
	app.EnableBashCompletion = true

	app.Before = func(c *cli.Context) error {
		level, err := resolveLogLevel(c)
		if err != nil {
			return cli.NewExitError(err.Error(), 3)
		}
		_, noColorEnv := os.LookupEnv("NO_COLOR")
		colorRequested := !noColorEnv && !c.Bool("no-color")
		// Messages of runp itself go to stderr, so that stdout carries only
		// data (list, status, JSON) and the output of the units.
		ui = core.CreateLogger(os.Stderr, " ", 6, "%s> ", level, core.ColorEnabled(os.Stderr, colorRequested))
		core.ConfigureUI(ui, core.LoggerConfig{Level: level, Color: colorRequested})
		return nil
	}

	// Slice flags (--var) must not split values on commas: "k=a,b" is one
	// variable whose value is "a,b". Repeat the flag to pass several values.
	app.DisableSliceFlagSeparator = true

	app.Commands = commands
	app.DefaultCommand = "up"
	// Reached only for a first argument that is not a command: bare "runp"
	// runs the default command.
	app.Action = func(c *cli.Context) error {
		return unknownCommandError(c.Args().First(), c.App.Commands)
	}
	app.OnUsageError = onUsageError
	for _, cmd := range app.Commands {
		cmd.OnUsageError = onUsageError
		for _, sub := range cmd.Subcommands {
			sub.OnUsageError = onUsageError
		}
	}
	return app
}

func main() {
	// manage stop signals
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	go listenForShutdown(ch)

	app := newApp()

	err := app.Run(os.Args)
	if appContext.IsShuttingDown() {
		// Units exited because a shutdown is in progress: let the shutdown
		// listener finish and exit with its code (e.g. 130 after Ctrl-C).
		select {}
	}
	if err != nil {
		// Errors implementing cli.ExitCoder have already been handled (and
		// the process exited) by app.Run; anything else is a failure.
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
