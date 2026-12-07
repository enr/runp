package main

import (
	"errors"
	"time"

	"github.com/enr/runp/lib/core"
	"github.com/urfave/cli/v2"
)

// reloadTimeout bounds the wait for the running runp up to stop and restart
// the unit (stop timeout, await and ready conditions included).
const reloadTimeout = 5 * time.Minute

func doReload(c *cli.Context) error {
	unitName := c.Args().First()
	if unitName == "" {
		return exitErrorf(exitCodeArg, "Missing unit name\n  → Usage: runp reload <unit-name>")
	}

	file := resolveRunpfileArg(c)
	runpfile, err := loadRunpfile(file, resolveChecksumArg(c))
	if err != nil {
		return err
	}
	unit, ok := runpfile.Units[unitName]
	if !ok {
		return exitErrorf(exitCodeArg, "Unit %q not found in Runpfile%s", unitName, didYouMean(unitName, unitNames(runpfile)))
	}
	if unit.SSHTunnel != nil {
		return exitErrorf(exitCodeArg, "Unit %q is an SSH tunnel: SSH tunnels cannot be reloaded", unitName)
	}
	if len(c.StringSlice("var")) > 0 || c.String("key") != "" || c.String("key-env") != "" {
		ui.WriteLinef("Warning: --var, --key and --key-env are ignored: the unit is restarted by the running runp up with its own values")
	}

	pidDir, err := core.PIDDirForRunpfile(runpfile)
	if err != nil {
		return exitErrorf(exitCodeExec, "Cannot locate the runtime directory: %v", err)
	}

	ui.WriteLinef("Reloading unit %s", unitName)
	err = core.RequestReload(pidDir, unitName, reloadTimeout)
	switch {
	case err == nil:
		ui.WriteLinef("Unit %s reloaded", unitName)
		return nil
	case errors.Is(err, core.ErrUpNotRunning):
		return exitErrorf(exitCodeExec, "No runp up is running for %s\n  → Start the stack first: runp up -f %s", file, file)
	case errors.Is(err, core.ErrReloadNotSupported):
		return exitErrorf(exitCodeArg, "Cannot reload unit %q: %v", unitName, err)
	}
	return exitErrorf(exitCodeExec, "Reload of unit %q failed: %v", unitName, err)
}
