package main

import (
	"os"

	"github.com/enr/runp/lib/core"
	"github.com/urfave/cli/v2"
)

func doList(c *cli.Context) error {
	format, err := outputFormat(c)
	if err != nil {
		return err
	}
	runpfile, err := loadRunpfile(resolveRunpfileArg(c), resolveChecksumArg(c))
	if err != nil {
		return err
	}
	if err := resolveVars(runpfile, c.StringSlice(`var`)); err != nil {
		return err
	}

	entries := core.ListEntries(runpfile)
	if format == outputJSON {
		return printJSON(entries)
	}
	printListTable(entries)
	return nil
}

func printListTable(entries []core.UnitListEntry) {
	if len(entries) == 0 {
		ui.WriteLinef("No units defined in Runpfile")
		return
	}
	rows := make([][]string, 0, len(entries))
	for _, e := range entries {
		rows = append(rows, []string{e.Name, e.Kind, e.Command, e.Description, e.Preconditions})
	}
	printTable(os.Stdout, []string{"NAME", "KIND", "COMMAND", "DESCRIPTION", "PRECONDITIONS"}, rows)
}
