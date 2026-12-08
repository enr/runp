package core

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// mockRunpCommand is a RunpCommand returning the configured errors.
type mockRunpCommand struct {
	pid      int
	startErr error
	waitErr  error
	stopErr  error
	started  bool
	waited   bool
	stopped  bool
	stdout   bytes.Buffer
	stderr   bytes.Buffer
}

func (m *mockRunpCommand) Pid() int {
	return m.pid
}

func (m *mockRunpCommand) Stdout(stdout io.Writer) {
	if stdout != nil {
		m.stdout.Reset()
		m.stdout.WriteString("mock stdout")
	}
}

func (m *mockRunpCommand) Stderr(stderr io.Writer) {
	if stderr != nil {
		m.stderr.Reset()
		m.stderr.WriteString("mock stderr")
	}
}

func (m *mockRunpCommand) Start() error {
	if m.startErr != nil {
		return m.startErr
	}
	m.started = true
	return nil
}

func (m *mockRunpCommand) Run() error {
	if err := m.Start(); err != nil {
		return err
	}
	return m.Wait()
}

func (m *mockRunpCommand) Stop() error {
	if m.stopErr != nil {
		return m.stopErr
	}
	m.stopped = true
	return nil
}

func (m *mockRunpCommand) Wait() error {
	if m.waitErr != nil {
		return m.waitErr
	}
	m.waited = true
	return nil
}

// mockRunpProcess is a RunpProcess returning the configured values.
type mockRunpProcess struct {
	id            string
	dir           string
	shouldWait    bool
	awaitResource string
	awaitTimeout  string
	startable     bool
	startableErr  error
	startCmd      RunpCommand
	startCmdErr   error
	stopCmd       RunpCommand
	stopCmdErr    error
	preconditions Preconditions
}

func (m *mockRunpProcess) ID() string {
	return m.id
}

func (m *mockRunpProcess) SetID(id string) {
	m.id = id
}

func (m *mockRunpProcess) VerifyPreconditions() PreconditionVerifyResult {
	return m.preconditions.Verify()
}

func (m *mockRunpProcess) SetPreconditions(preconditions Preconditions) {
	m.preconditions = preconditions
}

func (m *mockRunpProcess) StartCommand() (RunpCommand, error) {
	if m.startCmdErr != nil {
		return nil, m.startCmdErr
	}
	return m.startCmd, nil
}

func (m *mockRunpProcess) StopCommand() (RunpCommand, error) {
	if m.stopCmdErr != nil {
		return nil, m.stopCmdErr
	}
	return m.stopCmd, nil
}

func (m *mockRunpProcess) StopTimeout() time.Duration {
	return 5 * time.Second
}

func (m *mockRunpProcess) Dir() string {
	return m.dir
}

func (m *mockRunpProcess) SetDir(dir string) {
	m.dir = dir
}

func (m *mockRunpProcess) ShouldWait() bool {
	return m.shouldWait
}

func (m *mockRunpProcess) AwaitResource() string {
	return m.awaitResource
}

func (m *mockRunpProcess) AwaitTimeout() string {
	return m.awaitTimeout
}

func (m *mockRunpProcess) IsStartable() (bool, error) {
	return m.startable, m.startableErr
}

func (m *mockRunpProcess) PreStart() error { return nil }
func (m *mockRunpProcess) OnStarted(_ int) {}
func (m *mockRunpProcess) PostStop()       {}

func TestRunpfileExecutor_longestName(t *testing.T) {
	useTestLogger(t, LoggerConfig{
		Debug: false,
		Color: false,
	})

	rf := &Runpfile{
		Units: map[string]*RunpUnit{
			"short":        {Name: "short"},
			"verylongname": {Name: "verylongname"},
			"medium":       {Name: "medium"},
		},
	}
	executor := NewExecutor(rf)
	longest := executor.longestName()
	if longest != 12 {
		t.Errorf("Expected longest name length 12, got %d", longest)
	}
}

func TestRunpfileExecutor_longestName_Cached(t *testing.T) {
	useTestLogger(t, LoggerConfig{
		Debug: false,
		Color: false,
	})

	rf := &Runpfile{
		Units: map[string]*RunpUnit{
			"test": {Name: "test"},
		},
	}
	executor := NewExecutor(rf)
	executor.longest = 10
	longest := executor.longestName()
	if longest != 10 {
		t.Errorf("Expected cached longest name length 10, got %d", longest)
	}
}

func TestRunpfileExecutor_setupProcessCommand(t *testing.T) {
	useTestLogger(t, LoggerConfig{
		Debug: false,
		Color: false,
	})

	rf := &Runpfile{}
	executor := NewExecutor(rf)
	appContext := newTestApplicationContext()

	mockCmd := &mockRunpCommand{pid: 123}
	mockProcess := &mockRunpProcess{
		id:        "test-process",
		startCmd:  mockCmd,
		startable: true,
	}

	unit := &RunpUnit{
		Name: "test-unit",
	}

	cmd, err := executor.setupProcessCommand(unit, mockProcess, testLogger, appContext)
	if err != nil {
		t.Fatalf("setupProcessCommand() error = %v", err)
	}
	if cmd != mockCmd {
		t.Errorf("setupProcessCommand() = %v, want the process start command %v", cmd, mockCmd)
	}
	if report := appContext.GetReport(); len(report) != 0 {
		t.Errorf("no report expected on success, got %q", report)
	}
}

func TestRunpfileExecutor_setupProcessCommand_Error(t *testing.T) {
	useTestLogger(t, LoggerConfig{
		Debug: false,
		Color: false,
	})

	rf := &Runpfile{}
	executor := NewExecutor(rf)
	appContext := newTestApplicationContext()

	expectedErr := errors.New("command build error")
	mockProcess := &mockRunpProcess{
		id:          "test-process",
		startCmdErr: expectedErr,
		startable:   true,
	}

	unit := &RunpUnit{
		Name: "test-unit",
	}

	appContext.RegisterRunningProcess(mockProcess)
	cmd, err := executor.setupProcessCommand(unit, mockProcess, testLogger, appContext)
	if !errors.Is(err, expectedErr) {
		t.Errorf("setupProcessCommand() error = %v, want %v", err, expectedErr)
	}
	if cmd != nil {
		t.Error("setupProcessCommand() should return nil command on error")
	}
	if report := appContext.GetReport(); !slices.Equal(report, []string{expectedErr.Error()}) {
		t.Errorf("report = %q, want the build error", report)
	}
	if _, running := appContext.GetRunningProcesses()["test-process"]; running {
		t.Error("a process whose command cannot be built must not stay registered as running")
	}
}

func TestRunpfileExecutor_verifyProcessStartability(t *testing.T) {
	useTestLogger(t, LoggerConfig{
		Debug: false,
		Color: false,
	})

	rf := &Runpfile{}
	executor := NewExecutor(rf)
	appContext := newTestApplicationContext()

	tests := []struct {
		name      string
		startable bool
		startErr  error
		wantErr   bool
	}{
		{
			name:      "startable",
			startable: true,
			wantErr:   false,
		},
		{
			name:      "not startable",
			startable: false,
			wantErr:   true,
		},
		{
			name:      "error checking startability",
			startable: false,
			startErr:  errors.New("check error"),
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockProcess := &mockRunpProcess{
				id:           "test-process",
				startable:    tt.startable,
				startableErr: tt.startErr,
			}
			logger := testLogger
			err := executor.verifyProcessStartability(mockProcess, logger, appContext)
			if (err != nil) != tt.wantErr {
				t.Errorf("verifyProcessStartability() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestRunpfileExecutor_isGracefulShutdown(t *testing.T) {
	useTestLogger(t, LoggerConfig{
		Debug: false,
		Color: false,
	})

	rf := &Runpfile{}
	executor := NewExecutor(rf)
	mockProcess := &mockRunpProcess{id: "test-process"}
	logger := testLogger

	tests := []struct {
		name     string
		err      error
		expected bool
	}{
		{
			name:     "not an ExitError",
			err:      errors.New("generic error"),
			expected: false,
		},
		{
			name:     "nil error",
			err:      nil,
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := executor.isGracefulShutdown(tt.err, mockProcess, logger)
			if result != tt.expected {
				t.Errorf("isGracefulShutdown() = %v, want %v", result, tt.expected)
			}
		})
	}
}

func TestRunpfileExecutor_isGracefulShutdown_ExitError(t *testing.T) {
	useTestLogger(t, LoggerConfig{
		Debug: false,
		Color: false,
	})
	appContext := newTestApplicationContext()
	appContext.Lock()
	wasShuttingDown := appContext.shuttingDown
	appContext.shuttingDown = false
	appContext.Unlock()
	t.Cleanup(func() {
		appContext.Lock()
		appContext.shuttingDown = wasShuttingDown
		appContext.Unlock()
	})

	mockProcess := &mockRunpProcess{id: "test-process"}
	err := exec.Command("sh", "-c", "exit 143").Run() // 143 = 128 + 15 (SIGTERM)
	exitErr, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("expected *exec.ExitError, got %T", err)
	}

	// Outside a shutdown, a process terminated by a signal is an error
	// (e.g. killed by the OOM killer) and must be reported.
	executor := NewExecutor(&Runpfile{})
	if executor.isGracefulShutdown(exitErr, mockProcess, testLogger) {
		t.Error("exit code 143 outside a shutdown must not be considered graceful")
	}

	// While runp is stopping the units, it is the expected outcome.
	close(executor.aborted)
	if !executor.isGracefulShutdown(exitErr, mockProcess, testLogger) {
		t.Error("exit during an abort must be considered graceful")
	}
}

func TestRunpfileExecutor_handleProcessError(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{
			name: "SyscallError",
			err:  &os.SyscallError{Syscall: "test", Err: errors.New("syscall error")},
		},
		{
			name: "generic error",
			err:  errors.New("generic error"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := useTestLogger(t, LoggerConfig{})
			executor := NewExecutor(&Runpfile{})
			appContext := newTestApplicationContext()

			executor.handleProcessError(tt.err, &mockRunpProcess{id: "test-process"}, log, appContext)

			report := appContext.GetReport()
			if len(report) != 1 {
				t.Fatalf("expected exactly one report entry, got %q", report)
			}
			if !strings.HasPrefix(report[0], "test-process ") || !strings.Contains(report[0], tt.err.Error()) {
				t.Errorf("report entry %q must name the process and the error %q", report[0], tt.err)
			}
			if !slices.ContainsFunc(log.outputLines(), func(l string) bool {
				return strings.Contains(l, "test-process") && strings.Contains(l, tt.err.Error())
			}) {
				t.Errorf("error not logged, output: %q", log.outputLines())
			}
		})
	}
}

func TestRunpfileExecutor_readProcessOutput_LogsEveryLine(t *testing.T) {
	useTestLogger(t, LoggerConfig{})
	executor := NewExecutor(&Runpfile{})
	// The process logger only receives the process output.
	log := &stubLogger{}

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("Failed to create pipe: %v", err)
	}
	defer r.Close()
	go func() {
		w.WriteString("line 1\nline 2\r\nline 3\n")
		w.Close()
	}()

	executor.readProcessOutput(r, &mockRunpProcess{id: "test-process"}, log)

	want := []string{"line 1\n", "line 2\n", "line 3\n"}
	if got := log.outputLines(); !slices.Equal(got, want) {
		t.Errorf("logged lines = %q, want %q", got, want)
	}
}

func TestRunpfileExecutor_startProcessCommand(t *testing.T) {
	useTestLogger(t, LoggerConfig{
		Debug: false,
		Color: false,
	})

	rf := &Runpfile{}
	executor := NewExecutor(rf)
	appContext := newTestApplicationContext()
	mockProcess := &mockRunpProcess{id: "test-process"}
	logger := testLogger

	tests := []struct {
		name    string
		cmd     RunpCommand
		wantErr bool
	}{
		{
			name:    "success",
			cmd:     &mockRunpCommand{},
			wantErr: false,
		},
		{
			name:    "start error",
			cmd:     &mockRunpCommand{startErr: errors.New("start failed")},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			unit := &RunpUnit{Name: "test-unit"}
			r, w, _ := os.Pipe()
			defer r.Close()
			defer w.Close()

			var pwg sync.WaitGroup
			pwg.Add(1)

			err := executor.startProcessCommand(tt.cmd, unit, mockProcess, logger, appContext, w, &pwg)
			if (err != nil) != tt.wantErr {
				t.Errorf("startProcessCommand() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestRunpfileExecutor_handleAwaitResources(t *testing.T) {
	useTestLogger(t, LoggerConfig{
		Debug: false,
		Color: false,
	})

	rf := &Runpfile{}
	executor := NewExecutor(rf)
	logger := testLogger

	tests := []struct {
		name         string
		process      RunpProcess
		wantErr      bool
		shouldWait   bool
		awaitTimeout string
	}{
		{
			name:         "no await",
			process:      &mockRunpProcess{shouldWait: false},
			wantErr:      false,
			shouldWait:   false,
			awaitTimeout: "",
		},
		{
			name:         "await with valid timeout",
			process:      &mockRunpProcess{shouldWait: true, awaitTimeout: "100ms"},
			wantErr:      false,
			shouldWait:   true,
			awaitTimeout: "100ms",
		},
		{
			name:         "await with invalid timeout",
			process:      &mockRunpProcess{shouldWait: true, awaitTimeout: "invalid"},
			wantErr:      true,
			shouldWait:   true,
			awaitTimeout: "invalid",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			appContext := newTestApplicationContext()
			err := executor.handleAwaitResources(tt.process, logger, appContext)
			if (err != nil) != tt.wantErr {
				t.Errorf("handleAwaitResources() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestRunpfileExecutor_startUnit_PipeError(t *testing.T) {
	useTestLogger(t, LoggerConfig{
		Debug: false,
		Color: false,
	})

	mockCmd := &mockRunpCommand{}
	mockProcess := &mockRunpProcess{
		id:        "test-process",
		startCmd:  mockCmd,
		startable: true,
	}
	unit := &RunpUnit{
		Name:    "test-unit",
		process: mockProcess,
	}

	rf := &Runpfile{
		Units: map[string]*RunpUnit{"test-unit": unit},
		Vars:  map[string]string{},
	}
	executor := NewExecutor(rf)
	executor.newPipe = func() (*os.File, *os.File, error) {
		return nil, nil, errors.New("fd exhausted")
	}

	err := executor.startUnit(unit)
	if err == nil {
		t.Error("startUnit() should return an error when os.Pipe() fails")
	}
}

func TestRunpfileExecutor_StartReturnsErrorOnUnitFailure(t *testing.T) {
	useTestLogger(t, LoggerConfig{
		Debug: false,
		Color: false,
	})

	// Start() resets unit.process, so we must use a real Host with a
	// nonexistent executable to force StartCommand() to return an error.
	unit := &RunpUnit{
		Name: "failing-unit",
		Host: &HostProcess{
			Executable: "/nonexistent/executable/that/does/not/exist",
		},
	}
	rf := &Runpfile{
		Units: map[string]*RunpUnit{
			"failing-unit": unit,
		},
		Vars: map[string]string{},
	}
	executor := NewExecutor(rf)

	err := executor.Start()
	if err == nil {
		t.Error("Start() should return an error when a unit fails to start")
	}
}

func TestRunpfileExecutor_skippedUnits(t *testing.T) {
	useTestLogger(t, LoggerConfig{Debug: false, Color: false})

	makeFailingHost := func() *HostProcess {
		h := &HostProcess{Executable: "echo"}
		h.SetPreconditions(Preconditions{
			EnvVars: EnvVarsPrecondition{
				EnvVars: []EnvVarCheck{
					{Name: "RUNP_TEST_NONEXISTENT_12345", Condition: EnvVarConditionIsSet},
				},
			},
		})
		return h
	}

	rf := &Runpfile{
		Units: map[string]*RunpUnit{
			"skipped-a": {Name: "skipped-a", Host: makeFailingHost()},
			"skipped-b": {Name: "skipped-b", Host: makeFailingHost()},
			"ok":        {Name: "ok"},
		},
	}
	executor := NewExecutor(rf)
	skipped := executor.skippedUnits()

	if !skipped["skipped-a"] {
		t.Error("expected skipped-a to be in skipped set")
	}
	if !skipped["skipped-b"] {
		t.Error("expected skipped-b to be in skipped set")
	}
	if skipped["ok"] {
		t.Error("expected ok to NOT be in skipped set")
	}
	if len(skipped) != 2 {
		t.Errorf("expected 2 skipped units, got %d", len(skipped))
	}
}

func TestWarnInsecureSSHTunnels(t *testing.T) {
	units := map[string]*RunpUnit{
		"secure-tunnel": {
			Name:      "secure-tunnel",
			SSHTunnel: &SSHTunnelProcess{InsecureIgnoreHostKey: false},
		},
		"insecure-tunnel": {
			Name:      "insecure-tunnel",
			SSHTunnel: &SSHTunnelProcess{InsecureIgnoreHostKey: true},
		},
		"skipped-insecure": {
			Name:      "skipped-insecure",
			SSHTunnel: &SSHTunnelProcess{InsecureIgnoreHostKey: true},
		},
		"host-unit": {
			Name: "host-unit",
			Host: &HostProcess{},
		},
	}
	skipped := map[string]bool{"skipped-insecure": true}

	// Redirect stderr to capture the warning output.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldStderr := os.Stderr
	os.Stderr = w
	t.Cleanup(func() { os.Stderr = oldStderr })

	warnInsecureSSHTunnels(units, skipped)

	w.Close()
	os.Stderr = oldStderr
	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := buf.String()

	if !strings.Contains(output, "unit insecure-tunnel") {
		t.Errorf("expected warning for insecure-tunnel, got: %q", output)
	}
	if strings.Contains(output, "unit secure-tunnel") {
		t.Errorf("unexpected warning for secure-tunnel, got: %q", output)
	}
	if strings.Contains(output, "skipped-insecure") {
		t.Errorf("skipped unit should not produce a warning, got: %q", output)
	}
	if strings.Contains(output, "host-unit") {
		t.Errorf("host unit should not produce a warning, got: %q", output)
	}
	if !strings.Contains(output, "WARNING") {
		t.Errorf("expected WARNING prefix in output, got: %q", output)
	}
}

// A line longer than any internal buffer must not stop the reading of the
// output: the process would block writing to a full pipe.
func TestReadProcessOutput_LongLine(t *testing.T) {
	useTestLogger(t, LoggerConfig{Debug: false, Color: false})
	long := strings.Repeat("a", 200*1024)
	input := long + "\nafter\r\nlast"
	lineCh := make(chan string, 16)
	done := make(chan struct{})
	go func() {
		readProcessOutputInternal(strings.NewReader(input), &mockRunpProcess{id: "p"}, testLogger, lineCh)
		close(done)
	}()
	var got []string
	for line := range lineCh {
		got = append(got, line)
	}
	<-done
	want := []string{long, "after", "last"}
	if len(got) != len(want) {
		t.Fatalf("got %d lines, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d: got %d bytes, want %d bytes", i, len(got[i]), len(want[i]))
		}
	}
}
