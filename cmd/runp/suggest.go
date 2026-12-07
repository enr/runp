package main

import (
	"fmt"
	"sort"

	"github.com/enr/runp/lib/core"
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
