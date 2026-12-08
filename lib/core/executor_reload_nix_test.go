//go:build darwin || freebsd || linux || netbsd || openbsd
// +build darwin freebsd linux netbsd openbsd

package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// waitForLines waits until path holds at least n lines.
func waitForLines(t *testing.T, path string, n int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil && strings.Count(string(data), "\n") >= n {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s: fewer than %d lines after %s", path, n, timeout)
}

// untilReleased returns a shell command that keeps running until the file
// release exists: units stay up exactly as long as the test needs them,
// without a sleep sized for the machine speed.
func untilReleased(release string) string {
	return "while [ ! -f " + release + " ]; do sleep 0.02; done"
}

func releaseUnits(t *testing.T, release string) {
	t.Helper()
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func countLines(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	return strings.Count(string(data), "\n")
}

// Reloading a unit restarts it without stopping the other units, and the
// stopped instance is not reported as a failure.
func TestReloadUnit_RestartsOnlyThatUnit(t *testing.T) {
	notShuttingDown(t)
	dir := t.TempDir()
	starts := filepath.Join(dir, "starts")
	other := filepath.Join(dir, "other")
	release := filepath.Join(dir, "release")
	sut := newLifetimeExecutor(t, `
units:
  svc:
    host:
      command: "echo x >> `+starts+` && `+untilReleased(release)+`"
  other:
    host:
      command: "echo x >> `+other+` && `+untilReleased(release)+`"
`)
	done := make(chan error, 1)
	go func() { done <- sut.Start() }()
	waitForLines(t, starts, 1, 5*time.Second)
	waitForLines(t, other, 1, 5*time.Second)

	if err := sut.ReloadUnit("svc"); err != nil {
		t.Fatalf("ReloadUnit: %v", err)
	}
	waitForLines(t, starts, 2, 5*time.Second)
	releaseUnits(t, release)
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Start reported an error after a reload: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Start did not return")
	}
	if n := countLines(t, starts); n != 2 {
		t.Errorf("svc started %d times, want 2", n)
	}
	if n := countLines(t, other); n != 1 {
		t.Errorf("other started %d times, want 1 (must not be affected)", n)
	}
}

// Start must not return while the last running unit is being reloaded.
func TestReloadUnit_KeepsStartAliveDuringRestart(t *testing.T) {
	notShuttingDown(t)
	dir := t.TempDir()
	starts := filepath.Join(dir, "starts")
	sut := newLifetimeExecutor(t, `
units:
  svc:
    host:
      command: "echo x >> `+starts+` && sleep 1"
`)
	done := make(chan error, 1)
	go func() { done <- sut.Start() }()
	waitForLines(t, starts, 1, 5*time.Second)
	if err := sut.ReloadUnit("svc"); err != nil {
		t.Fatalf("ReloadUnit: %v", err)
	}
	if err := <-done; err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if n := countLines(t, starts); n != 2 {
		t.Errorf("svc started %d times, want 2", n)
	}
}

// A dependent waiting for a dependency to exit successfully must not be
// failed by the reload of that dependency: it waits for the new instance.
func TestReloadUnit_DependentsWaitForNewInstance(t *testing.T) {
	notShuttingDown(t)
	dir := t.TempDir()
	starts := filepath.Join(dir, "starts")
	marker := filepath.Join(dir, "dependent-ran")
	sut := newLifetimeExecutor(t, `
units:
  migrate:
    host:
      command: "echo x >> `+starts+` && sleep 1"
  api:
    depends_on: [migrate]
    host:
      command: "touch `+marker+`"
`)
	done := make(chan error, 1)
	go func() { done <- sut.Start() }()
	waitForLines(t, starts, 1, 5*time.Second)
	if err := sut.ReloadUnit("migrate"); err != nil {
		t.Fatalf("ReloadUnit: %v", err)
	}
	if err := <-done; err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Error("dependent did not start after the reloaded dependency completed")
	}
}

func TestReloadUnit_Errors(t *testing.T) {
	sut := newLifetimeExecutor(t, `
units:
  svc:
    host:
      command: "true"
`)
	if err := sut.ReloadUnit("nope"); err == nil {
		t.Error("expected an error for an unknown unit")
	}
	sut.rf.Units["tunnel"] = &RunpUnit{Name: "tunnel", SSHTunnel: &SSHTunnelProcess{}}
	if err := sut.ReloadUnit("tunnel"); !errors.Is(err, ErrReloadNotSupported) {
		t.Errorf("expected ErrReloadNotSupported, got %v", err)
	}
}

func TestRequestReload_NoUpRunning(t *testing.T) {
	if err := RequestReload(t.TempDir(), "svc", time.Second); !errors.Is(err, ErrUpNotRunning) {
		t.Errorf("expected ErrUpNotRunning, got %v", err)
	}
	if err := RequestReload("", "svc", time.Second); !errors.Is(err, ErrUpNotRunning) {
		t.Errorf("expected ErrUpNotRunning for an empty PID dir, got %v", err)
	}
}

// RequestReload, as used by "runp reload", reaches the executor through the
// control channel served by Start.
func TestRequestReload_ThroughControlChannel(t *testing.T) {
	notShuttingDown(t)
	dir := t.TempDir()
	starts := filepath.Join(dir, "starts")
	release := filepath.Join(dir, "release")
	sut := newLifetimeExecutor(t, `
units:
  svc:
    host:
      command: "echo x >> `+starts+` && `+untilReleased(release)+`"
`)
	sut.PIDDir = filepath.Join(dir, "pids")
	done := make(chan error, 1)
	go func() { done <- sut.Start() }()
	waitForLines(t, starts, 1, 5*time.Second)

	if err := RequestReload(sut.PIDDir, "svc", 10*time.Second); err != nil {
		t.Fatalf("RequestReload: %v", err)
	}
	if err := RequestReload(sut.PIDDir, "nope", 10*time.Second); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("expected a not found error, got %v", err)
	}
	waitForLines(t, starts, 2, 5*time.Second)
	releaseUnits(t, release)
	if err := <-done; err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if n := countLines(t, starts); n != 2 {
		t.Errorf("svc started %d times, want 2", n)
	}
	if isUpRunning(sut.PIDDir) {
		t.Error("runp up PID file left behind after Start returned")
	}
}
