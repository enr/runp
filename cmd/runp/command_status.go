package main

import (
	"os"
	"sort"

	"github.com/enr/runp/lib/core"
	"github.com/urfave/cli/v2"
)

// doStatus prints the runtime status of the units. It exits with
// exitCodeCheck when at least one unit is not running, so that scripts can
// use it as a health check.
func doStatus(c *cli.Context) error {
	format, err := outputFormat(c)
	if err != nil {
		return err
	}
	runpfile, err := loadRunpfile(resolveRunpfileArg(c), resolveChecksumArg(c))
	if err != nil {
		return err
	}

	// The vars (their defaults, and the implicit ones) resolve {{vars}} in
	// the container names.
	if err := resolveVars(runpfile, nil); err != nil {
		return err
	}

	envSettings := core.LoadEnvironmentSettings()
	pidDir, _ := core.PIDDirForRunpfile(runpfile)

	statuses := make([]core.UnitStatus, 0, len(runpfile.Units))
	notRunning := 0
	for _, unit := range runpfile.Units {
		s := core.ProbeStatus(unit, pidDir, envSettings)
		if s.State != core.UnitStateRunning {
			notRunning++
		}
		statuses = append(statuses, s)
	}
	sort.Slice(statuses, func(i, j int) bool {
		return statuses[i].Name < statuses[j].Name
	})

	if format == outputJSON {
		if err := printJSON(statuses); err != nil {
			return err
		}
	} else {
		printStatusTable(statuses)
	}
	if notRunning > 0 {
		return exitErrorf(exitCodeCheck, "%d of %d units not running", notRunning, len(statuses))
	}
	return nil
}

func printStatusTable(statuses []core.UnitStatus) {
	if len(statuses) == 0 {
		ui.WriteLinef("No units defined in Runpfile")
		return
	}
	rows := make([][]string, 0, len(statuses))
	for _, s := range statuses {
		rows = append(rows, []string{s.Name, s.Kind, string(s.State), s.Detail})
	}
	printTable(os.Stdout, []string{"NAME", "KIND", "STATE", "DETAIL"}, rows)
}
