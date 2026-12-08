package core

import (
	"slices"
	"testing"
	"time"
)

// stubProcess is a minimal RunpProcess whose methods do nothing.
type stubProcess struct {
	id string
}

func (s *stubProcess) ID() string { return s.id }
func (s *stubProcess) VerifyPreconditions() PreconditionVerifyResult {
	return PreconditionVerifyResult{}
}
func (s *stubProcess) SetPreconditions(Preconditions)     {}
func (s *stubProcess) SetID(id string)                    { s.id = id }
func (s *stubProcess) StartCommand() (RunpCommand, error) { return nil, nil }
func (s *stubProcess) StopCommand() (RunpCommand, error)  { return nil, nil }
func (s *stubProcess) StopTimeout() time.Duration         { return 0 }
func (s *stubProcess) Dir() string                        { return "" }
func (s *stubProcess) SetDir(string)                      {}
func (s *stubProcess) ShouldWait() bool                   { return false }
func (s *stubProcess) AwaitResource() string              { return "" }
func (s *stubProcess) AwaitTimeout() string               { return "" }
func (s *stubProcess) IsStartable() (bool, error)         { return true, nil }
func (s *stubProcess) PreStart() error                    { return nil }
func (s *stubProcess) OnStarted(_ int)                    {}
func (s *stubProcess) PostStop()                          {}

// newTestApplicationContext returns an ApplicationContext of its own for a
// test: the global one returned by GetApplicationContext is shared by every
// test, and state left there by a test makes the assertions of the others
// pass or fail regardless of the code under test.
func newTestApplicationContext() *ApplicationContext {
	return &ApplicationContext{
		runningProcesses: make(map[string]RunpProcess),
		shutdownCh:       make(chan struct{}),
	}
}

func TestGetRunningProcesses_NewContext_IsEmptyNonNilMap(t *testing.T) {
	ctx := newTestApplicationContext()

	processes := ctx.GetRunningProcesses()

	if processes == nil {
		t.Fatal("GetRunningProcesses should return a non-nil map")
	}
	if len(processes) != 0 {
		t.Errorf("expected no processes, got %v", processes)
	}
}

func TestRegisterRunningProcess_TwoProcesses_BothReturnedByID(t *testing.T) {
	ctx := newTestApplicationContext()
	proc1 := &stubProcess{id: "proc1"}
	proc2 := &stubProcess{id: "proc2"}

	ctx.RegisterRunningProcess(proc1)
	ctx.RegisterRunningProcess(proc2)

	processes := ctx.GetRunningProcesses()
	if len(processes) != 2 {
		t.Fatalf("expected 2 processes, got %v", processes)
	}
	if processes["proc1"] != proc1 || processes["proc2"] != proc2 {
		t.Errorf("processes not registered under their ID: %v", processes)
	}
}

func TestGetReport_NewContext_IsEmptyNonNilSlice(t *testing.T) {
	ctx := newTestApplicationContext()

	report := ctx.GetReport()

	if report == nil {
		t.Fatal("GetReport should return a non-nil slice")
	}
	if len(report) != 0 {
		t.Errorf("expected empty report, got %q", report)
	}
}

func TestAddReport_SeveralMessages_KeptInInsertionOrder(t *testing.T) {
	ctx := newTestApplicationContext()

	ctx.AddReport("first message")
	ctx.AddReport("second message")
	ctx.AddReport("third message")

	want := []string{"first message", "second message", "third message"}
	if got := ctx.GetReport(); !slices.Equal(got, want) {
		t.Errorf("report = %q, want %q", got, want)
	}
}

func TestAddReport_EmptyMessage_IsKept(t *testing.T) {
	ctx := newTestApplicationContext()

	ctx.AddReport("")

	if got := ctx.GetReport(); !slices.Equal(got, []string{""}) {
		t.Errorf("report = %q, want one empty entry", got)
	}
}

func TestIsShuttingDown_NewContext_IsFalse(t *testing.T) {
	ctx := newTestApplicationContext()

	if ctx.IsShuttingDown() {
		t.Error("a new context must not be shutting down")
	}
}

func TestSetShuttingDown_CalledTwice_StaysTrue(t *testing.T) {
	ctx := newTestApplicationContext()

	ctx.SetShuttingDown()
	if !ctx.IsShuttingDown() {
		t.Fatal("expected IsShuttingDown true after SetShuttingDown")
	}
	ctx.SetShuttingDown()
	if !ctx.IsShuttingDown() {
		t.Error("expected IsShuttingDown to stay true after a second SetShuttingDown")
	}
}

func TestTriggerShutdown(t *testing.T) {
	ctx := newTestApplicationContext()

	select {
	case <-ctx.ShutdownChan():
		t.Error("shutdown channel should not be closed initially")
	default:
	}

	ctx.TriggerShutdown()

	select {
	case <-ctx.ShutdownChan():
	default:
		t.Error("shutdown channel should be closed after TriggerShutdown")
	}

	// calling again must not panic
	ctx.TriggerShutdown()
}
