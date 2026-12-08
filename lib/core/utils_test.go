package core

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
)

type testCase struct {
	path             string
	success          bool
	loadErrors       []string
	validationErrors []string
}

var executions = []testCase{
	{
		path:    "../../examples/Runpfile-await-db.yml",
		success: true,
		// loadErrors:       []string{},
		// validationErrors: []string{},
	},
	{
		path:    "../../testdata/runpfiles/validation-error-01.yml",
		success: false,
		validationErrors: []string{
			"No units defined in Runpfile",
		},
	},
	{
		path:    "../../testdata/runpfiles/load-error-01.yml",
		success: false,
		loadErrors: []string{
			fmt.Sprintf(ErrFmtCreateProcess, `err`),
		},
	},
}

func TestResolveRunpfile(t *testing.T) {
	useTestLogger(t, LoggerConfig{Debug: true})
	p := `../../examples/Runpfile-await-db.yml`
	rpp, err := ResolveRunpfilePath(p)
	if err != nil {
		t.Errorf("ResolveRunpfilePath %s, unexpected error %v", p, err)
	}
	if !filepath.IsAbs(rpp) {
		t.Errorf("ResolveRunpfilePath %s, expected absolute path but got %s", p, rpp)
	}
}

func TestRunpfileLoad(t *testing.T) {
	for _, d := range executions {
		t.Run(filepath.Base(d.path), func(t *testing.T) {
			useTestLogger(t, LoggerConfig{Debug: true})
			if d.success && (len(d.loadErrors) > 0 || len(d.validationErrors) > 0) {
				t.Fatalf("test case misconfigured: success expected but errors listed")
			}

			rp, err := LoadRunpfileFromPath(d.path)
			if err != nil {
				compareErrors(d.path, []error{err}, d.loadErrors, t)
				return
			}
			if len(d.loadErrors) > 0 {
				t.Fatalf("Runpfile %s: expected load errors %q, got none", d.path, d.loadErrors)
			}

			isActuallyValid, errs := IsRunpfileValid(rp)
			if isActuallyValid != d.success {
				t.Errorf("Runpfile %s: expected valid %t, got %t (errors: %v)", d.path, d.success, isActuallyValid, errs)
			}
			if !isActuallyValid {
				compareErrors(d.path, errs, d.validationErrors, t)
			}
		})
	}
}

func TestMultiError(t *testing.T) {
	expected := `e1
error 2
`
	var errors multiError
	errors = append(errors, fmt.Errorf(`e1`))
	errors = append(errors, fmt.Errorf(`error 2`))
	if errors.Error() != expected {
		t.Errorf(`multiError expected output "%s", got "%s"`, expected, errors.Error())
	}
}

// compareErrors fails the test unless actualErrors holds exactly the
// expected messages, in any order.
func compareErrors(rp string, actualErrors []error, expectedErrorMessages []string, t *testing.T) {
	t.Helper()
	actual := make([]string, 0, len(actualErrors))
	for _, a := range actualErrors {
		actual = append(actual, a.Error())
	}
	if len(actual) != len(expectedErrorMessages) {
		t.Errorf("Runpfile %s: expected errors %q, got %q", rp, expectedErrorMessages, actual)
		return
	}
	for _, e := range expectedErrorMessages {
		if !slices.Contains(actual, e) {
			t.Errorf("Runpfile %s: expected error %q not found in %q", rp, e, actual)
		}
	}
}

func TestCmd(t *testing.T) {
	useTestLogger(t, LoggerConfig{
		Debug: true,
		Color: false,
	})

	t.Run("simple command", func(t *testing.T) {
		command, err := cmd("echo test")
		if err != nil {
			t.Fatalf("Expected no error, got %v", err)
		}
		if command == nil {
			t.Fatal("Expected non-nil command")
		}
		if command.Path == "" {
			t.Error("Expected command.Path to be set")
		}
		if len(command.Args) == 0 {
			t.Error("Expected command.Args to be non-empty")
		}
	})

	t.Run("command with arguments", func(t *testing.T) {
		command, err := cmd("ls -la /tmp")
		if err != nil {
			t.Fatalf("Expected no error, got %v", err)
		}
		// The command line is run by the default shell as a single argument.
		shell := defaultShell()
		want := append(append([]string{shell.Path}, shell.Args...), "ls -la /tmp")
		if !slices.Equal(command.Args, want) {
			t.Errorf("Args = %q, want %q", command.Args, want)
		}
	})
}
