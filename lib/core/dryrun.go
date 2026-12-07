package core

import (
	"fmt"
	"sort"
	"strings"
)

// UnitPreview describes what a unit would do when started.
type UnitPreview struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Command string `json:"command"`
	WorkDir string `json:"workdir"`
	// Step is the position of the unit in the start order: units of the
	// same step start together, after the units of the previous steps they
	// depend on. It is 0 for skipped units and when the order is invalid.
	Step       int      `json:"step"`
	DependsOn  []string `json:"depends_on"`
	Skipped    bool     `json:"skipped"`
	SkipReason string   `json:"skip_reason,omitempty"`
}

// DryRunPreviews initializes all units and returns a resolved summary for each
// one without starting any process. Skipped units (unsatisfied preconditions)
// are included with Skipped=true so the caller can still show them.
func (e *RunpfileExecutor) DryRunPreviews() []UnitPreview {
	e.dryRun = true
	e.initializeUnits()
	skipped := e.skippedUnits()

	steps := map[string]int{}
	if layers, err := TopologicalLayers(e.rf.Units, skipped); err == nil {
		for i, layer := range layers {
			for _, name := range layer {
				steps[name] = i + 1
			}
		}
	}

	previews := make([]UnitPreview, 0, len(e.rf.Units))
	for _, unit := range e.rf.Units {
		process := unit.Process()
		preview := UnitPreview{
			Name:    unit.Name,
			Kind:    unitKind(unit),
			Command: unitCommandSummary(unit, e.rf.Vars),
			Skipped: skipped[unit.Name],
			Step:    steps[unit.Name],
		}
		preview.DependsOn = append([]string{}, unit.DependsOn...)
		sort.Strings(preview.DependsOn)
		if skipped[unit.Name] {
			preview.SkipReason = "preconditions not satisfied"
		}
		if process != nil {
			preview.WorkDir = process.Dir()
		}
		previews = append(previews, preview)
	}

	// Start order, skipped units last.
	sort.Slice(previews, func(i, j int) bool {
		si, sj := previews[i].Step, previews[j].Step
		if si == 0 {
			si = len(previews) + 1
		}
		if sj == 0 {
			sj = len(previews) + 1
		}
		if si != sj {
			return si < sj
		}
		return previews[i].Name < previews[j].Name
	})
	return previews
}

// unitKind returns the short process-type label for a unit.
func unitKind(unit *RunpUnit) string {
	switch {
	case unit.Host != nil:
		return "host"
	case unit.Container != nil:
		return "container"
	case unit.SSHTunnel != nil:
		return "ssh_tunnel"
	}
	return "unknown"
}

// unitCommandSummary returns a human-readable, variable-resolved description
// of the command the unit would execute. The vars are passed explicitly: the
// process-level ones are bound only when the executor starts the units.
func unitCommandSummary(unit *RunpUnit, vars map[string]string) string {
	pre := newCliPreprocessor(vars)
	if unit.Host != nil {
		h := unit.Host
		if h.CommandLine != "" {
			return pre.process(h.CommandLine)
		}
		if h.Executable != "" {
			parts := append([]string{pre.process(h.Executable)}, pre.processArgs(h.Args)...)
			return strings.Join(parts, " ")
		}
		return ""
	}
	if unit.Container != nil {
		c := unit.Container
		img := pre.process(c.Image)
		if len(c.Ports) > 0 {
			return fmt.Sprintf("%s  ports: %s", img, strings.Join(c.Ports, ", "))
		}
		return img
	}
	if unit.SSHTunnel != nil {
		t := unit.SSHTunnel
		return fmt.Sprintf("%s -> %s -> %s",
			t.Local.String(), t.Jump.String(), t.Target.String())
	}
	return ""
}
