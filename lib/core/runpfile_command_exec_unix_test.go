//go:build darwin || freebsd || linux || netbsd || openbsd
// +build darwin freebsd linux netbsd openbsd

package core

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestExecCommandWrapper(t *testing.T) {
	useTestLogger(t, LoggerConfig{
		Debug: true,
		Color: false,
	})

	t.Run("Pid", func(t *testing.T) {
		cmd := exec.Command("echo", "test")
		wrapper := &ExecCommandWrapper{cmd: cmd}

		// Start the command to get a PID
		err := wrapper.Start()
		if err != nil {
			t.Fatalf("Failed to start command: %v", err)
		}

		pid := wrapper.Pid()
		if pid <= 0 {
			t.Errorf("Expected PID > 0, got %d", pid)
		}

		// Wait for command to finish (echo terminates quickly)
		wrapper.Wait()
	})

	t.Run("Stdout", func(t *testing.T) {
		cmd := exec.Command("echo", "test")
		wrapper := &ExecCommandWrapper{cmd: cmd}

		var buf bytes.Buffer
		wrapper.Stdout(&buf)

		err := wrapper.Run()
		if err != nil {
			t.Fatalf("Failed to run command: %v", err)
		}

		output := strings.TrimSpace(buf.String())
		if output != "test" {
			t.Errorf("Expected 'test', got '%s'", output)
		}
	})

	t.Run("Stderr", func(t *testing.T) {
		cmd := exec.Command("sh", "-c", "echo test >&2")
		wrapper := &ExecCommandWrapper{cmd: cmd}

		var buf bytes.Buffer
		wrapper.Stderr(&buf)

		err := wrapper.Run()
		if err != nil {
			t.Fatalf("Failed to run command: %v", err)
		}

		output := strings.TrimSpace(buf.String())
		if !strings.Contains(output, "test") {
			t.Errorf("Expected stderr to contain 'test', got '%s'", output)
		}
	})

	t.Run("Start", func(t *testing.T) {
		cmd := exec.Command("echo", "test")
		wrapper := &ExecCommandWrapper{cmd: cmd}

		err := wrapper.Start()
		if err != nil {
			t.Fatalf("Failed to start command: %v", err)
		}

		// Command should be running
		pid := wrapper.Pid()
		if pid <= 0 {
			t.Errorf("Expected PID > 0, got %d", pid)
		}

		// Wait for command to finish (echo terminates quickly)
		wrapper.Wait()
	})

	t.Run("Run", func(t *testing.T) {
		cmd := exec.Command("echo", "test")
		wrapper := &ExecCommandWrapper{cmd: cmd}

		err := wrapper.Run()
		if err != nil {
			t.Fatalf("Failed to run command: %v", err)
		}
	})

	t.Run("Stop terminates the process with SIGTERM", func(t *testing.T) {
		cmd := exec.Command("sleep", "10")
		wrapper := &ExecCommandWrapper{cmd: cmd}
		if err := wrapper.Start(); err != nil {
			t.Fatalf("Failed to start command: %v", err)
		}
		// Reap the process like the executor does: an unreaped process
		// stays a zombie and looks alive until the stop timeout.
		waitErr := make(chan error, 1)
		go func() { waitErr <- wrapper.Wait() }()

		start := time.Now()
		if err := wrapper.Stop(); err != nil {
			t.Errorf("Stop() should succeed, got error: %v", err)
		}

		assertTerminatedBySIGTERM(t, waitErr)
		// Stop's timeout is 5s: a graceful stop returns well before it.
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Errorf("Stop() took %v: the process was not stopped by SIGTERM", elapsed)
		}
	})

	t.Run("Wait", func(t *testing.T) {
		cmd := exec.Command("echo", "test")
		wrapper := &ExecCommandWrapper{cmd: cmd}

		err := wrapper.Start()
		if err != nil {
			t.Fatalf("Failed to start command: %v", err)
		}

		err = wrapper.Wait()
		if err != nil {
			t.Errorf("Wait() should succeed for successful command, got error: %v", err)
		}
	})

	t.Run("String", func(t *testing.T) {
		cmd := exec.Command("echo", "test", "args")
		cmd.Dir = "/tmp"
		wrapper := &ExecCommandWrapper{cmd: cmd}

		str := wrapper.String()
		if !strings.Contains(str, "ExecCommandWrapper") {
			t.Errorf("Expected String() to contain 'ExecCommandWrapper', got '%s'", str)
		}
		if !strings.Contains(str, "echo") {
			t.Errorf("Expected String() to contain 'echo', got '%s'", str)
		}
	})
}

func TestExecCommandStopper(t *testing.T) {
	useTestLogger(t, LoggerConfig{
		Debug: true,
		Color: false,
	})

	t.Run("Pid", func(t *testing.T) {
		cmd := exec.Command("echo", "test")
		err := cmd.Start()
		if err != nil {
			t.Fatalf("Failed to start command: %v", err)
		}
		defer func() {
			if cmd.Process != nil {
				cmd.Process.Kill()
			}
		}()

		stopper := &ExecCommandStopper{
			id:      "test-id",
			cmd:     cmd,
			timeout: 5 * time.Second,
		}

		pid := stopper.Pid()
		if pid <= 0 {
			t.Errorf("Expected PID > 0, got %d", pid)
		}

		// Wait for echo to finish (it terminates quickly)
		cmd.Wait()
	})

	t.Run("Stdout", func(t *testing.T) {
		cmd := exec.Command("echo", "test")
		stopper := &ExecCommandStopper{
			id:      "test-id",
			cmd:     cmd,
			timeout: 5 * time.Second,
		}

		var buf bytes.Buffer
		stopper.Stdout(&buf)

		// Stdout should be set (no error expected)
		if cmd.Stdout == nil {
			t.Error("Expected stdout to be set")
		}
	})

	t.Run("Stderr", func(t *testing.T) {
		cmd := exec.Command("echo", "test")
		stopper := &ExecCommandStopper{
			id:      "test-id",
			cmd:     cmd,
			timeout: 5 * time.Second,
		}

		var buf bytes.Buffer
		stopper.Stderr(&buf)

		// Stderr should be set (no error expected)
		if cmd.Stderr == nil {
			t.Error("Expected stderr to be set")
		}
	})

	t.Run("Start stops the process with SIGTERM", func(t *testing.T) {
		wrapper, waitErr := startReapedSleep(t)
		// As built by HostProcess.StopCommand: the stopper goes through the
		// wrapper, which knows when the executor has reaped the process.
		stopper := &ExecCommandStopper{
			id:      "test-id",
			wrapper: wrapper,
			timeout: 5 * time.Second,
		}

		start := time.Now()
		if err := stopper.Start(); err != nil {
			t.Errorf("Start() should succeed, got error: %v", err)
		}

		assertTerminatedBySIGTERM(t, waitErr)
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Errorf("Start() took %v: the process was not stopped by SIGTERM", elapsed)
		}
	})

	t.Run("Run stops the process with SIGTERM", func(t *testing.T) {
		wrapper, waitErr := startReapedSleep(t)
		// As built by HostProcess.StopCommand: the stopper goes through the
		// wrapper, which knows when the executor has reaped the process.
		stopper := &ExecCommandStopper{
			id:      "test-id",
			wrapper: wrapper,
			timeout: 5 * time.Second,
		}

		start := time.Now()
		if err := stopper.Run(); err != nil {
			t.Errorf("Run() should succeed, got error: %v", err)
		}

		assertTerminatedBySIGTERM(t, waitErr)
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Errorf("Run() took %v: the process was not stopped by SIGTERM", elapsed)
		}
	})

	t.Run("Stop stops the process with SIGTERM", func(t *testing.T) {
		wrapper, waitErr := startReapedSleep(t)
		// As built by HostProcess.StopCommand: the stopper goes through the
		// wrapper, which knows when the executor has reaped the process.
		stopper := &ExecCommandStopper{
			id:      "test-id",
			wrapper: wrapper,
			timeout: 5 * time.Second,
		}

		start := time.Now()
		if err := stopper.Stop(); err != nil {
			t.Errorf("Stop() should succeed, got error: %v", err)
		}

		assertTerminatedBySIGTERM(t, waitErr)
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Errorf("Stop() took %v: the process was not stopped by SIGTERM", elapsed)
		}
	})

	t.Run("Stop with nil process", func(t *testing.T) {
		cmd := exec.Command("echo", "test")
		stopper := &ExecCommandStopper{
			id:      "test-id",
			cmd:     cmd,
			timeout: 1 * time.Second,
		}

		// Stop should handle nil process gracefully
		err := stopper.Stop()
		if err != nil {
			t.Errorf("Stop() should handle nil process gracefully, got error: %v", err)
		}
	})

	t.Run("Wait", func(t *testing.T) {
		cmd := exec.Command("echo", "test")
		err := cmd.Run()
		if err != nil {
			t.Fatalf("Failed to run command: %v", err)
		}

		stopper := &ExecCommandStopper{
			id:      "test-id",
			cmd:     cmd,
			timeout: 1 * time.Second,
		}

		// Wait should succeed (process already exited)
		err = stopper.Wait()
		if err != nil {
			t.Errorf("Wait() should succeed, got error: %v", err)
		}
	})

	t.Run("String", func(t *testing.T) {
		cmd := exec.Command("echo", "test", "args")
		cmd.Dir = "/tmp"
		stopper := &ExecCommandStopper{
			id:      "test-id",
			cmd:     cmd,
			timeout: 5 * time.Second,
		}

		str := stopper.String()
		if !strings.Contains(str, "ExecCommandStopper") {
			t.Errorf("Expected String() to contain 'ExecCommandStopper', got '%s'", str)
		}
		if !strings.Contains(str, "echo") {
			t.Errorf("Expected String() to contain 'echo', got '%s'", str)
		}
	})
}

// When the shell exits on SIGTERM but a child ignores it, the child must be
// killed at the end of the stop timeout, not left running.
func TestStopProcessKillsGroupAfterLeaderExit(t *testing.T) {
	useTestLogger(t, LoggerConfig{})
	started := filepath.Join(t.TempDir(), "child-started")
	cmd := exec.Command("bash", "-c", `sh -c 'trap "" TERM; touch `+started+`; sleep 60' & wait`)
	configureProcessAttributes(cmd)
	w := &ExecCommandWrapper{cmd: cmd}
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	pgid := cmd.Process.Pid
	t.Cleanup(func() { syscall.Kill(-pgid, syscall.SIGKILL) })
	go w.Wait()
	// The child ignoring SIGTERM must be running before the stop.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("child not started")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// The child ignores SIGTERM: stopProcess must SIGKILL the group once the
	// (short) timeout expires.
	if err := stopProcess(w.startedProcess(), w.hasExited, 200*time.Millisecond, "tree"); err != nil {
		t.Logf("stopProcess: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for syscall.Kill(-pgid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatal("a process of the group survived the stop")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// startReapedSleep starts a long-running process and reaps it in the
// background, as the executor does; the returned channel gets Wait's result.
func startReapedSleep(t *testing.T) (*ExecCommandWrapper, <-chan error) {
	t.Helper()
	cmd := exec.Command("sleep", "10")
	wrapper := &ExecCommandWrapper{cmd: cmd}
	if err := wrapper.Start(); err != nil {
		t.Fatalf("Failed to start command: %v", err)
	}
	waitErr := make(chan error, 1)
	go func() { waitErr <- wrapper.Wait() }()
	t.Cleanup(func() { cmd.Process.Kill() })
	return wrapper, waitErr
}

// assertTerminatedBySIGTERM fails the test unless the process reaped on
// waitErr was terminated by SIGTERM (not by SIGKILL after the timeout).
func assertTerminatedBySIGTERM(t *testing.T, waitErr <-chan error) {
	t.Helper()
	select {
	case err := <-waitErr:
		exitErr, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("expected the process to be terminated by a signal, got %v", err)
		}
		ws, ok := exitErr.Sys().(syscall.WaitStatus)
		if !ok || !ws.Signaled() || ws.Signal() != syscall.SIGTERM {
			t.Errorf("expected termination by SIGTERM, got %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("process still running after Stop")
	}
}
