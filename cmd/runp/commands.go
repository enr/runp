package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/enr/runp/lib/core"
	"github.com/urfave/cli/v2"
)

func isURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

// fetchRunpfilePath resolves f to a local file path, downloading it when f is
// an HTTP/HTTPS URL. For URLs the returned cleanup removes the temp file; for
// local paths cleanup is a no-op. displayPath is always f (the original value).
func fetchRunpfilePath(f, checksum string) (localPath, displayPath string, cleanup func(), err error) {
	cleanup = func() {}
	displayPath = f
	if isURL(f) {
		var tmp string
		tmp, err = core.FetchRunpfile(f, checksum)
		if err != nil {
			return
		}
		localPath = tmp
		cleanup = func() { os.Remove(tmp) }
		return
	}
	localPath, err = core.ResolveRunpfilePath(f)
	return
}

const (
	configFileBaseName = "Runpfile"
)

var commands = []*cli.Command{
	&commandUp,
	&commandInit,
	&commandList,
	&commandStatus,
	&commandValidate,
	&commandReload,
	&commandEncrypt,
	&commandConfig,
	&commandCompletion,
}

// Flags shared by several commands. Each command declares them so that they
// can be given after the command name (runp status -f x); the global --file
// covers runp -f x <command>.

func newFileFlag() *cli.StringFlag {
	return &cli.StringFlag{Name: "file", Aliases: []string{"f"}, Value: configFileBaseName, Usage: `Path to Runpfile or HTTP/HTTPS URL (overrides RUNP_FILE env var)`}
}

func newChecksumFlag() *cli.StringFlag {
	return &cli.StringFlag{Name: "checksum", Usage: `Expected SHA-256 checksum of a remote Runpfile, "sha256:<hex>" (required for http:// URLs)`}
}

func newVarFlag() *cli.StringSliceFlag {
	return &cli.StringSliceFlag{Name: "var", Aliases: []string{"V"}, Usage: `Set a variable declared under vars:, "key=value" (repeatable)`}
}

func newKeyFlag(usage string) *cli.StringFlag {
	return &cli.StringFlag{Name: "key", Aliases: []string{"k"}, Usage: usage + ` (WARNING: visible in 'ps aux' and shell history — prefer --key-env)`}
}

func newKeyEnvFlag(usage string) *cli.StringFlag {
	return &cli.StringFlag{Name: "key-env", Usage: `Name of the environment variable holding the ` + usage + ` (recommended)`}
}

var commandUp = cli.Command{
	Name:        "up",
	Usage:       "Start the units of the Runpfile (default command)",
	Description: `Start all units defined in the Runpfile and stream their output, until every unit has exited or runp is interrupted. This is the default command: runp with no command, in a directory holding a Runpfile, runs runp up.`,
	UsageText: `runp up
   runp up --file ./infra/Runpfile
   runp up --var DB_HOST=localhost --var DB_PORT=5432
   runp up --key-env RUNP_SECRET_KEY
   runp up --dry-run --output json`,
	Action: doUp,
	Flags: []cli.Flag{
		newFileFlag(),
		newChecksumFlag(),
		&cli.BoolFlag{Name: "dry-run", Aliases: []string{"n"}, Usage: "Print the units that would start, in start order, without starting them"},
		newOutputFlag(),
		newVarFlag(),
		newKeyFlag("Decryption key"),
		newKeyEnvFlag("decryption key"),
	},
}

var commandEncrypt = cli.Command{
	Name:  "encrypt",
	Usage: "Encrypt a secret for use in a Runpfile",
	Description: `Encrypt a secret value for use in Runpfile. The secret can be passed as a
positional argument or piped via stdin.

SECURITY NOTE: avoid --key with a literal value — the key will be visible in
'ps aux' output and recorded in your shell history. Use --key-env to pass the
key through an environment variable instead:

  export RUNP_SECRET_KEY=my-encryption-key
  runp encrypt --key-env RUNP_SECRET_KEY mysecretvalue`,
	UsageText: `runp encrypt --key-env RUNP_SECRET_KEY mysecretvalue
   echo mysecretvalue | runp encrypt --key-env RUNP_SECRET_KEY
   runp encrypt mysecretvalue   # generates and prints a random key`,
	Action: doEncrypt,
	Flags: []cli.Flag{
		newKeyFlag("Encryption key"),
		newKeyEnvFlag("encryption key"),
	},
}

var commandStatus = cli.Command{
	Name:        "status",
	Aliases:     []string{"ps"},
	Usage:       "Show which units are running",
	Description: `Show the runtime status of all units defined in the Runpfile. Exits 0 when every unit is running, 1 when at least one is not, so it can be used as a health check.`,
	UsageText: `runp status
   runp ps
   runp status --output json
   runp status --file ./infra/Runpfile`,
	Action: doStatus,
	Flags: []cli.Flag{
		newFileFlag(),
		newChecksumFlag(),
		newOutputFlag(),
	},
}

var commandValidate = cli.Command{
	Name:        "validate",
	Usage:       "Check the Runpfile without starting anything",
	Description: `Validate the Runpfile without starting any process. Exits 0 if valid, 1 if validation errors are found, 2 if the file cannot be loaded.`,
	UsageText: `runp validate
   runp validate --output json
   runp validate --file ./infra/Runpfile`,
	Action: doValidate,
	Flags: []cli.Flag{
		newFileFlag(),
		newChecksumFlag(),
		newOutputFlag(),
	},
}

var commandConfig = cli.Command{
	Name:  "config",
	Usage: "Read and write user settings",
	Description: `Manage runp user settings stored in ~/.runp/settings.yaml.

Supported keys:
` + "  container_runner    Container runtime executable used for container units (default: \"docker\", or \"podman\" when only podman is installed)" + `

Subcommands:
  get <key>          Print the current value of a setting key
  set <key> <value>  Write a setting key to the settings file
  show               Print the full settings file and its path`,
	UsageText: `runp config show
   runp config get container_runner
   runp config set container_runner podman`,
	Subcommands: []*cli.Command{
		{
			Name:         "get",
			Usage:        "Print the value of a setting",
			Description:  `Print the current value of a settings key (returns the default if not explicitly set).`,
			UsageText:    `runp config get container_runner`,
			Action:       doConfigGet,
			BashComplete: completionSettingKeys,
		},
		{
			Name:         "set",
			Usage:        "Write a setting",
			Description:  `Write a settings key to ~/.runp/settings.yaml. Creates the file if it does not exist.`,
			UsageText:    `runp config set container_runner podman`,
			Action:       doConfigSet,
			BashComplete: completionSettingKeys,
		},
		{
			Name:        "show",
			Usage:       "Print the settings file",
			Description: `Print the full contents of ~/.runp/settings.yaml together with its path.`,
			UsageText:   `runp config show`,
			Action:      doConfigShow,
		},
	},
}

var commandReload = cli.Command{
	Name:        "reload",
	Usage:       "Restart one unit of the running stack",
	Description: `Restart a single unit of the running runp up, without stopping the rest of the stack. Run it in a separate shell: the unit is restarted by runp up, with its own variables and secret key. SSH tunnel units are not supported.`,
	UsageText: `runp reload web
   runp reload --file ./infra/Runpfile api

   Flags must precede the unit name.`,
	Action: doReload,
	Flags: []cli.Flag{
		newFileFlag(),
		newChecksumFlag(),
		// Ignored: the running runp up restarts the unit with its own values.
		&cli.StringSliceFlag{Name: "var", Aliases: []string{"V"}, Hidden: true},
		&cli.StringFlag{Name: "key", Aliases: []string{"k"}, Hidden: true},
		&cli.StringFlag{Name: "key-env", Hidden: true},
	},
	BashComplete: completionUnitNames,
}

var commandList = cli.Command{
	Name:        "list",
	Aliases:     []string{"ls"},
	Usage:       "List the units of the Runpfile",
	Description: `List all units defined in the Runpfile`,
	UsageText: `runp list
   runp ls
   runp list --output json | jq -r '.[].name'
   runp list --file ./infra/Runpfile
   runp list --var foo=bar`,
	Action: doList,
	Flags: []cli.Flag{
		newFileFlag(),
		newChecksumFlag(),
		newOutputFlag(),
		newVarFlag(),
	},
}

var commandInit = cli.Command{
	Name:        "init",
	Usage:       "Create a starter Runpfile in the current directory",
	Description: `Write a commented Runpfile with a host unit and a container unit, ready to edit. Fails if the file already exists, unless --force is given.`,
	UsageText: `runp init
   runp init --file ./dev/Runpfile`,
	Action: doInit,
	Flags: []cli.Flag{
		&cli.StringFlag{Name: "file", Aliases: []string{"f"}, Value: configFileBaseName, Usage: `Path of the Runpfile to create`},
		&cli.BoolFlag{Name: "force", Usage: "Overwrite an existing file"},
	},
}

func exitError(exitCode int, message string) error {
	return cli.NewExitError(message, exitCode)
}

// when error it returns an `exitError`
func loadRunpfile(f, checksum string) (*core.Runpfile, error) {
	localPath, displayPath, cleanup, err := fetchRunpfilePath(f, checksum)
	defer cleanup()
	if err != nil {
		if isURL(f) {
			return &core.Runpfile{}, exitErrorf(exitCodeLoad, "Failed to fetch Runpfile: %s", err)
		}
		return &core.Runpfile{}, runpfileNotFoundError(localPath)
	}
	var runpfile *core.Runpfile
	if isURL(f) {
		runpfile, err = core.LoadRemoteRunpfile(localPath, f)
	} else {
		runpfile, err = core.LoadRunpfileFromPath(localPath)
	}
	if err != nil {
		return &core.Runpfile{}, exitErrorf(exitCodeLoad,
			"Cannot parse Runpfile %s:\n  %s", displayPath, core.FriendlyLoadError(err))
	}
	valid, errs := core.IsRunpfileValid(runpfile)
	if !valid {
		var b strings.Builder
		fmt.Fprintf(&b, "Invalid Runpfile %s:\n", displayPath)
		for _, e := range errs {
			fmt.Fprintf(&b, "  - %s\n", e.Error())
		}
		b.WriteString("  → Run `runp validate` for the full report")
		return &core.Runpfile{}, exitErrorf(exitCodeLoad, "%s", b.String())
	}
	ui.Debugf("Loaded: %s", displayPath)
	return runpfile, nil
}

func exitErrorf(exitCode int, template string, args ...interface{}) error {
	return cli.NewExitError(fmt.Sprintf(template, args...), exitCode)
}

// runpfileNotFoundError returns the exit-code-2 error reported when the
// Runpfile does not exist.
func runpfileNotFoundError(resolvedPath string) error {
	return exitErrorf(exitCodeLoad,
		"Runpfile not found at %s\n  → Create one with `runp init`, or use --file to specify a path", resolvedPath)
}

// resolveRunpfileArg returns the Runpfile path to use for a command,
// implementing the precedence: --file flag > RUNP_FILE env var > default.
//
// It walks the full context lineage (subcommand → global) so that
// "runp -f path" (flag at global level) and "runp up -f path" (flag at
// subcommand level) both work when 'up' is the default command.
//
// A non-default value that differs from the compiled-in default is treated
// as explicitly set — this handles test helpers that inject a path as the
// flag's default value without going through flag.Parse.
func resolveRunpfileArg(c *cli.Context) string {
	// Walk innermost → outermost context to find the first explicitly-set value.
	for _, ctx := range c.Lineage() {
		if ctx.IsSet("file") {
			return ctx.String("file")
		}
		if ctx.IsSet("f") {
			return ctx.String("f")
		}
	}
	// Fallback: non-default value in the current context covers test helpers
	// that set a specific path as the flag default without flag.Parse.
	if v := c.String("file"); v != "" && v != configFileBaseName {
		return v
	}
	if v := c.String("f"); v != "" && v != configFileBaseName {
		return v
	}
	if env := os.Getenv("RUNP_FILE"); env != "" {
		return env
	}
	return configFileBaseName
}

// resolveChecksumArg returns the --checksum value from the first context in the
// lineage that has it set, or empty string if not provided.
func resolveChecksumArg(c *cli.Context) string {
	for _, ctx := range c.Lineage() {
		if ctx.IsSet("checksum") {
			return ctx.String("checksum")
		}
	}
	return ""
}

// boolFromLineage returns true if any of the named flags was explicitly set
// in any context in the lineage (subcommand → global). This is needed when
// the same bool flag is defined at both global and subcommand level so that
// "runp --flag" and "runp up --flag" both work correctly.
func boolFromLineage(c *cli.Context, names ...string) bool {
	for _, ctx := range c.Lineage() {
		for _, name := range names {
			if ctx.IsSet(name) {
				return true
			}
		}
	}
	return false
}

// resolveLogLevel derives a LogLevel from the --log-level flag and the
// deprecated --debug / --quiet aliases. --log-level takes precedence when
// set to a non-default value; aliases are checked afterwards.
func resolveLogLevel(c *cli.Context) (core.LogLevel, error) {
	ls := c.String("log-level")
	if ls != "" && ls != "info" {
		return core.ParseLogLevel(ls)
	}
	if c.Bool("debug") {
		return core.LogLevelDebug, nil
	}
	if c.Bool("quiet") {
		return core.LogLevelWarn, nil
	}
	return core.LogLevelInfo, nil
}
