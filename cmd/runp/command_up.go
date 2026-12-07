package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/urfave/cli/v2"

	"github.com/enr/runp/lib/core"
)

func doUp(c *cli.Context) error {
	file := resolveRunpfileArg(c)
	if c.NArg() > 0 {
		return exitErrorf(exitCodeArg, "runp up takes no arguments, got %q\n  → Flags must precede arguments; run `runp up --help` for usage", c.Args().First())
	}
	if len(os.Args) == 1 && !isURL(file) {
		if _, err := os.Stat(file); err != nil {
			// Bare "runp" outside a project: say what to do, briefly.
			return exitErrorf(exitCodeLoad, "No Runpfile in this directory\n  → Create one with `runp init`, use --file to point to one, or see `runp --help`")
		}
	}
	format, err := outputFormat(c)
	if err != nil {
		return err
	}
	runpfile, err := prepareRunpfile(c)
	if err != nil {
		return err
	}

	executor := core.NewExecutor(runpfile)

	if boolFromLineage(c, "dry-run", "n") {
		return doDryRun(executor, format)
	}

	ui.Debugf("Starting execution with Runpfile root: %s", runpfile.Root)
	if err := executor.Start(); err != nil {
		return exitErrorf(exitCodeExec, "✗ %v", err)
	}
	return nil
}

// prepareRunpfile loads the Runpfile and applies everything needed before
// starting units: user and implicit vars, variable expansion, the secret key
// and root preconditions. "up" and "reload" share it so that a reloaded unit
// runs exactly as it would under "up".
func prepareRunpfile(c *cli.Context) (*core.Runpfile, error) {
	runpfile, err := loadRunpfile(resolveRunpfileArg(c), resolveChecksumArg(c))
	if err != nil {
		return nil, err
	}
	if err := resolveVars(runpfile, c.StringSlice(`var`)); err != nil {
		return nil, err
	}

	secretKey, err := resolveSecretKey(c.String(`key-env`), c.String(`key`))
	if err != nil {
		return nil, err
	}
	runpfile.SecretKey = secretKey

	preconditions := runpfile.Preconditions
	preconditionVerifyResult := preconditions.Verify()
	if preconditionVerifyResult.Vote != core.Proceed {
		return nil, exitErrorf(exitCodeExec, "Preconditions not met: %s\n  → Check that the required OS, environment variables, and runp version are satisfied", preconditionVerifyResult.Reasons)
	}
	return runpfile, nil
}

// resolveVars applies the user vars to the Runpfile vars, adds the implicit
// ones and expands the references between them.
func resolveVars(runpfile *core.Runpfile, userVars []string) error {
	vars, err := applyUserVars(runpfile.Vars, userVars)
	if err != nil {
		return err
	}
	wd, err := os.Getwd()
	if err != nil {
		ui.WriteLinef("Failed to resolve current working directory: %v", err)
	}
	vars[`runp_root`] = runpfile.Root
	vars[`runp_workdir`] = wd
	vars[`runp_file_separator`] = string(os.PathSeparator)
	vars, err = core.ExpandVars(vars)
	if err != nil {
		return exitErrorf(exitCodeVar, "Variable expansion failed: %v", err)
	}
	runpfile.SetVars(vars)
	return nil
}

func doDryRun(executor *core.RunpfileExecutor, format string) error {
	previews := executor.DryRunPreviews()
	if format == outputJSON {
		return printJSON(previews)
	}
	if len(previews) == 0 {
		ui.WriteLinef("No units defined in Runpfile")
		return nil
	}
	ui.WriteLinef("Dry run: units that would start, in start order")
	rows := make([][]string, 0, len(previews))
	for _, p := range previews {
		step, cmd := strconv.Itoa(p.Step), p.Command
		if p.Skipped {
			step, cmd = "-", fmt.Sprintf("(skipped: %s)", p.SkipReason)
		}
		after := strings.Join(p.DependsOn, ",")
		if after == "" {
			after = "-"
		}
		rows = append(rows, []string{step, p.Name, p.Kind, after, cmd})
	}
	printTable(os.Stdout, []string{"STEP", "NAME", "KIND", "AFTER", "COMMAND"}, rows)
	return nil
}

func applyUserVars(vars map[string]string, userVars []string) (map[string]string, error) {
	if len(vars) == 0 && len(userVars) > 0 {
		return nil, exitErrorf(4, "Variables provided via --var but Runpfile has no 'vars:' section: declare variable names under 'vars:' in the Runpfile before using --var")
	}
	for _, v := range userVars {
		kv := strings.SplitN(v, `=`, 2)
		if len(kv) != 2 {
			return nil, exitErrorf(4, "Invalid --var value %q: expected key=value", v)
		}
		if _, declared := vars[kv[0]]; !declared {
			return nil, exitErrorf(4, "Unknown variable %q: not declared in Runpfile", kv[0])
		}
		vars[kv[0]] = kv[1]
	}
	if len(vars) == 0 {
		vars = make(map[string]string)
	}
	return vars, nil
}

func resolveSecretKey(kev, key string) (string, error) {
	if kev != "" && key != "" {
		return "", exitErrorf(3, "Options --key and --key-env are mutually exclusive")
	}
	if kev != "" {
		ev := os.Getenv(kev)
		if ev == "" {
			return "", exitErrorf(3, "Environment variable %s is empty", kev)
		}
		return ev, nil
	}
	return key, nil
}
