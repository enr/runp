package core

import (
	"os"
	"testing"
	"time"
)

// TestMain installs a default logger: tests that do not call useTestLogger
// must not depend on the logger left behind by the tests run before them.
// It also makes ready.cmd poll every 10ms instead of every second, so that
// tests waiting on it do not spend seconds between attempts.
func TestMain(m *testing.M) {
	ConfigureUI(&stubLogger{}, LoggerConfig{})
	readyCmdPollInterval = 10 * time.Millisecond
	os.Exit(m.Run())
}

// assertSliceEquals fails the test unless actual and expected hold the same
// elements with the same multiplicity, in any order.
func assertSliceEquals(actual []string, expected []string, desc string, t *testing.T) {
	t.Helper()
	if len(actual) != len(expected) {
		t.Errorf(`%s, expected size %d, got %d`, desc, len(expected), len(actual))
	}
	xMap := make(map[string]int)
	yMap := make(map[string]int)

	for _, xElem := range actual {
		xMap[xElem]++
	}
	for _, yElem := range expected {
		yMap[yElem]++
	}

	for xMapKey, xMapVal := range xMap {
		if yMap[xMapKey] != xMapVal {
			t.Errorf(`%s, unexpected element %q`, desc, xMapKey)
		}
	}
	for yMapKey, yMapVal := range yMap {
		if xMap[yMapKey] != yMapVal {
			t.Errorf(`%s, element %q not found`, desc, yMapKey)
		}
	}
}
