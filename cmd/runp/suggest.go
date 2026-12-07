package main

import (
	"fmt"
	"sort"
	"strings"

	"github.com/enr/runp/lib/core"
	"github.com/urfave/cli/v2"
)

// unitNames returns the sorted unit names of rf.
func unitNames(rf *core.Runpfile) []string {
	names := make([]string, 0, len(rf.Units))
	for name := range rf.Units {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// didYouMean returns ` (did you mean "x"?)` when one of candidates is close
// to s, or an empty string.
func didYouMean(s string, candidates []string) string {
	if best := core.ClosestMatch(s, candidates); best != "" {
		return fmt.Sprintf(" (did you mean %q?)", best)
	}
	return ""
}

// commandNames returns the names and aliases of cmds.
func commandNames(cmds []*cli.Command) []string {
	var names []string
	for _, c := range cmds {
		names = append(names, c.Name)
		names = append(names, c.Aliases...)
	}
	return names
}

// unknownCommandError reports a command that does not exist, with the
// closest one when it looks like a typo.
func unknownCommandError(name string, cmds []*cli.Command) error {
	return exitErrorf(exitCodeArg, "Unknown command %q%s\n  → Run `runp --help` for the list of commands", name, didYouMean(name, commandNames(cmds)))
}

// onUsageError reports a bad flag on one line, with the closest valid flag,
// instead of printing the whole help.
func onUsageError(c *cli.Context, err error, _ bool) error {
	msg := err.Error()
	hint := "runp --help"
	var flags []cli.Flag
	if c.Command != nil && c.Command.Name != "" && c.Command.Name != c.App.Name {
		hint = "runp " + c.Command.Name + " --help"
		flags = c.Command.Flags
	} else {
		flags = c.App.Flags
	}
	if name, ok := strings.CutPrefix(msg, "flag provided but not defined: "); ok {
		name = strings.TrimLeft(name, "-")
		var names []string
		for _, f := range flags {
			for _, n := range f.Names() {
				if len(n) > 1 {
					names = append(names, n)
				}
			}
		}
		suggestion := ""
		if best := core.ClosestMatch(name, names); best != "" {
			suggestion = fmt.Sprintf(" (did you mean --%s?)", best)
		}
		return exitErrorf(exitCodeArg, "Unknown flag --%s%s\n  → Run `%s` for the available flags", name, suggestion, hint)
	}
	return exitErrorf(exitCodeArg, "%s\n  → Run `%s` for usage", msg, hint)
}
