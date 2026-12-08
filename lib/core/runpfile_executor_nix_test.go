//go:build darwin || freebsd || linux || netbsd || openbsd
// +build darwin freebsd linux netbsd openbsd

package core

import (
	"os"
	"strings"
	"testing"
)

func TestEnvSubstitution(t *testing.T) {
	useTestLogger(t, LoggerConfig{
		Debug: true,
		Color: false,
	})
	//
	runpfilePath := "../../testdata/runpfiles/env.yml"
	rp, err := LoadRunpfileFromPath(runpfilePath)
	if err != nil {
		t.Errorf("Runpfile %s, load error %v", runpfilePath, err)
	}
	sut := &RunpfileExecutor{
		rf:            rp,
		LoggerFactory: createStubLogger,
		newPipe:       os.Pipe,
	}
	sut.Start()
	expectedStrings := []string{
		"__FOO=A-random-Value__",
	}

	var present bool
	for _, e := range expectedStrings {
		present = false
		for _, a := range testLogger.outputLines() {
			if strings.Contains(a, e) {
				present = true
			}
		}
		if !present {
			t.Errorf("Expected output '%s' not found in actual output %v\n", e, testLogger.outputLines())
		}
	}
}

func TestVarsSubstitution(t *testing.T) {
	useTestLogger(t, LoggerConfig{
		Debug: true,
		Color: false,
	})
	//
	runpfilePath := "../../examples/Runpfile-vars.yml"
	rp, err := LoadRunpfileFromPath(runpfilePath)
	if err != nil {
		t.Errorf("Runpfile %s, load error %v", runpfilePath, err)
	}
	sut := &RunpfileExecutor{
		rf:            rp,
		LoggerFactory: createStubLogger,
		newPipe:       os.Pipe,
	}
	sut.Start()
	expectedStrings := []string{
		"__FOO_DEFAULT_VALUE__",
	}

	var present bool
	for _, e := range expectedStrings {
		present = false
		for _, a := range testLogger.outputLines() {
			if strings.Contains(a, e) {
				present = true
			}
		}
		if !present {
			t.Errorf("Expected output '%s' not found in actual output %v\n", e, testLogger.outputLines())
		}
	}
}
