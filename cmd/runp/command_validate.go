package main

import (
	"github.com/enr/runp/lib/core"
	"github.com/urfave/cli/v2"
)

// validationReport is the JSON output of runp validate.
type validationReport struct {
	File     string   `json:"file"`
	Valid    bool     `json:"valid"`
	Errors   []string `json:"errors"`
	Warnings []string `json:"warnings"`
}

func doValidate(c *cli.Context) error {
	format, err := outputFormat(c)
	if err != nil {
		return err
	}
	f := resolveRunpfileArg(c)
	localPath, displayPath, cleanup, err := fetchRunpfilePath(f, resolveChecksumArg(c))
	defer cleanup()
	if err != nil {
		if isURL(f) {
			return exitErrorf(exitCodeLoad, "Failed to fetch Runpfile: %s", err)
		}
		return runpfileNotFoundError(localPath)
	}

	var runpfile *core.Runpfile
	if isURL(f) {
		runpfile, err = core.LoadRemoteRunpfileForValidation(localPath, f)
	} else {
		runpfile, err = core.LoadRunpfileForValidation(localPath)
	}
	if err != nil {
		return exitErrorf(exitCodeLoad, "Cannot parse Runpfile %s:\n  %s", displayPath, core.FriendlyLoadError(err))
	}

	result := core.ValidateRunpfile(runpfile)
	report := validationReport{File: displayPath, Valid: result.Valid(), Errors: []string{}, Warnings: result.Warnings}
	if report.Warnings == nil {
		report.Warnings = []string{}
	}
	for _, e := range result.Errors {
		report.Errors = append(report.Errors, e.Error())
	}

	if format == outputJSON {
		if err := printJSON(report); err != nil {
			return err
		}
	} else {
		printValidationReport(report)
	}
	if !report.Valid {
		return cli.Exit("", exitCodeCheck)
	}
	return nil
}

func printValidationReport(r validationReport) {
	if r.Valid {
		ui.WriteLinef("✓ %s is valid", r.File)
	} else {
		ui.WriteLinef("✗ %s is invalid:", r.File)
		for _, e := range r.Errors {
			ui.WriteLinef("  - %s", e)
		}
	}
	for _, w := range r.Warnings {
		ui.WriteLinef("  warning: %s", w)
	}
}
