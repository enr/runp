package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enr/runp/lib/core"
	"github.com/urfave/cli/v2"
)

// runApp runs the real app with args and returns stdout, the exit code
// handled by urfave/cli and the error.
func runApp(t *testing.T, args ...string) (string, int, error) {
	t.Helper()
	s := &stubLogger{}
	ui = s
	core.ConfigureUI(s, core.LoggerConfig{})
	exitCode := 0
	oldExiter := cli.OsExiter
	cli.OsExiter = func(code int) { exitCode = code }
	oldErr := cli.ErrWriter
	cli.ErrWriter = &bytes.Buffer{}
	defer func() {
		cli.OsExiter = oldExiter
		cli.ErrWriter = oldErr
	}()
	app := newApp()
	app.Before = nil
	var err error
	stdout := captureStdout(t, func() {
		err = app.Run(append([]string{"runp"}, args...))
	})
	if ec, ok := err.(cli.ExitCoder); ok && exitCode == 0 {
		exitCode = ec.ExitCode()
	}
	return stdout, exitCode, err
}

func writeRunpfile(t *testing.T, spec string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "Runpfile")
	if err := os.WriteFile(path, []byte(spec), 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestUnknownCommandSuggestsClosest(t *testing.T) {
	stdout, code, err := runApp(t, "lst")
	if code != exitCodeArg {
		t.Errorf("exit code = %d, want %d", code, exitCodeArg)
	}
	if err == nil || !strings.Contains(err.Error(), `did you mean "list"`) {
		t.Errorf("expected a suggestion, got %v", err)
	}
	if stdout != "" {
		t.Errorf("expected nothing on stdout, got %q", stdout)
	}
}

func TestUnknownFlagSuggestsClosest(t *testing.T) {
	stdout, code, err := runApp(t, "status", "--outptu", "json")
	if code != exitCodeArg {
		t.Errorf("exit code = %d, want %d", code, exitCodeArg)
	}
	if err == nil || !strings.Contains(err.Error(), "did you mean --output") {
		t.Errorf("expected a suggestion, got %v", err)
	}
	if strings.Contains(stdout, "USAGE") {
		t.Errorf("the help must not be dumped on a usage error, got %q", stdout)
	}
}

func TestUnsupportedOutputFormat(t *testing.T) {
	path := writeRunpfile(t, "units:\n  a:\n    host:\n      command: echo a\n")
	_, code, _ := runApp(t, "list", "-f", path, "-o", "yaml")
	if code != exitCodeArg {
		t.Errorf("exit code = %d, want %d", code, exitCodeArg)
	}
}

// Units that are not running make status fail, so it works as a health check;
// the table (or JSON) is still printed on stdout.
func TestStatusExitCodeWhenNotRunning(t *testing.T) {
	path := writeRunpfile(t, "units:\n  a:\n    host:\n      command: echo a\n")
	stdout, code, err := runApp(t, "status", "-f", path, "-o", "json")
	if code != exitCodeCheck {
		t.Errorf("exit code = %d, want %d (%v)", code, exitCodeCheck, err)
	}
	var statuses []core.UnitStatus
	if jerr := json.Unmarshal([]byte(stdout), &statuses); jerr != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", jerr, stdout)
	}
	if len(statuses) != 1 || statuses[0].Name != "a" || statuses[0].State == core.UnitStateRunning {
		t.Errorf("unexpected statuses %+v", statuses)
	}
}

func TestValidateJSON(t *testing.T) {
	path := writeRunpfile(t, "units:\n  a:\n    depends_on: [nope]\n    host:\n      command: echo a\n")
	stdout, code, _ := runApp(t, "validate", "-f", path, "--output", "json")
	if code != exitCodeCheck {
		t.Errorf("exit code = %d, want %d", code, exitCodeCheck)
	}
	var report validationReport
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	if report.Valid || len(report.Errors) == 0 || !strings.Contains(report.Errors[0], "nope") {
		t.Errorf("unexpected report %+v", report)
	}
}

func TestDryRunJSONIsInStartOrder(t *testing.T) {
	path := writeRunpfile(t, "units:\n  api:\n    depends_on: [db]\n    host:\n      command: echo api\n  db:\n    host:\n      command: echo db\n")
	stdout, code, _ := runApp(t, "up", "-f", path, "--dry-run", "-o", "json")
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	var previews []core.UnitPreview
	if err := json.Unmarshal([]byte(stdout), &previews); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	if len(previews) != 2 || previews[0].Name != "db" || previews[0].Step != 1 || previews[1].Name != "api" || previews[1].Step != 2 {
		t.Errorf("unexpected order %+v", previews)
	}
	if len(previews[1].DependsOn) != 1 || previews[1].DependsOn[0] != "db" {
		t.Errorf("depends_on not reported: %+v", previews[1])
	}
}

func TestInitWritesValidRunpfile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "Runpfile")
	if _, code, _ := runApp(t, "init", "-f", path); code != 0 {
		t.Fatalf("init exit code = %d", code)
	}
	if _, code, _ := runApp(t, "validate", "-f", path); code != 0 {
		t.Errorf("the starter Runpfile is not valid (exit %d)", code)
	}
	if _, code, _ := runApp(t, "init", "-f", path); code != exitCodeArg {
		t.Errorf("init over an existing file: exit code = %d, want %d", code, exitCodeArg)
	}
	if _, code, _ := runApp(t, "init", "-f", path, "--force"); code != 0 {
		t.Errorf("init --force: exit code = %d, want 0", code)
	}
}

func TestReloadWithoutUp(t *testing.T) {
	path := writeRunpfile(t, "units:\n  a:\n    host:\n      command: echo a\n")
	_, code, err := runApp(t, "reload", "-f", path, "a")
	if code != exitCodeExec || err == nil || !strings.Contains(err.Error(), "No runp up is running") {
		t.Errorf("exit code = %d, err = %v", code, err)
	}
	_, code, err = runApp(t, "reload", "-f", path, "b")
	if code != exitCodeArg || err == nil || !strings.Contains(err.Error(), `did you mean "a"`) {
		t.Errorf("unknown unit: exit code = %d, err = %v", code, err)
	}
}

func TestPrintTableAlignsSeparator(t *testing.T) {
	var b bytes.Buffer
	printTable(&b, []string{"NAME", "STATE"}, [][]string{{"a-long-name", "running"}})
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("unexpected table %q", b.String())
	}
	if len(lines[1]) != len(lines[2]) {
		t.Errorf("separator width %d, row width %d:\n%s", len(lines[1]), len(lines[2]), b.String())
	}
}
