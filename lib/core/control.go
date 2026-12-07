package core

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The control channel lets "runp reload", run in another shell, ask the
// "runp up" process of the same Runpfile to restart a unit. It is made of
// files in the PID directory of the Runpfile, so it works on every platform:
//
//	<pidDir>/.runp-up.pid           PID of the running "runp up"
//	<pidDir>/control/<id>.reload    request: the name of the unit to reload
//	<pidDir>/control/<id>.result    answer: "ok" or "error\n<message>"
//
// Files are written to a temporary name and renamed, so that the reader never
// sees a partial file.

// upPIDName is the PID file name (without extension) of the runp up process.
const upPIDName = ".runp-up"

const (
	controlDirName      = "control"
	reloadRequestSuffix = ".reload"
	reloadResultSuffix  = ".result"
	controlPollInterval = 100 * time.Millisecond
)

// ErrUpNotRunning is returned by RequestReload when no runp up process is
// running for the Runpfile.
var ErrUpNotRunning = errors.New("runp up is not running for this Runpfile")

func controlDir(pidDir string) string {
	return filepath.Join(pidDir, controlDirName)
}

// isUpRunning reports whether a runp up process is serving the control
// channel of pidDir.
func isUpRunning(pidDir string) bool {
	if pidDir == "" {
		return false
	}
	_, state, err := probePIDFile(pidDir, upPIDName)
	return err == nil && state == pidFileRunning
}

// writeFileAtomic writes data to a temporary file and renames it to path.
func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func newRequestID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// RequestReload asks the runp up process running the Runpfile whose PID
// directory is pidDir to restart unitName, and waits for the outcome.
// It returns ErrUpNotRunning when no runp up is running for the Runpfile.
func RequestReload(pidDir, unitName string, timeout time.Duration) error {
	if !isUpRunning(pidDir) {
		return ErrUpNotRunning
	}
	dir := controlDir(pidDir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("cannot create control directory: %w", err)
	}
	id, err := newRequestID()
	if err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(dir, id+reloadRequestSuffix), []byte(unitName)); err != nil {
		return fmt.Errorf("cannot send reload request: %w", err)
	}
	resultPath := filepath.Join(dir, id+reloadResultSuffix)
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(resultPath)
		if err == nil {
			os.Remove(resultPath)
			return parseReloadResult(string(data))
		}
		if !isUpRunning(pidDir) {
			os.Remove(filepath.Join(dir, id+reloadRequestSuffix))
			return errors.New("runp up exited before completing the reload")
		}
		time.Sleep(controlPollInterval)
	}
	os.Remove(filepath.Join(dir, id+reloadRequestSuffix))
	return fmt.Errorf("no answer from runp up after %s", timeout)
}

func parseReloadResult(s string) error {
	status, msg, _ := strings.Cut(s, "\n")
	if strings.TrimSpace(status) == "ok" {
		return nil
	}
	if msg == "" {
		msg = "reload failed"
	}
	if strings.HasPrefix(msg, ErrReloadNotSupported.Error()) {
		return fmt.Errorf("%w%s", ErrReloadNotSupported, strings.TrimPrefix(msg, ErrReloadNotSupported.Error()))
	}
	return errors.New(msg)
}

func formatReloadResult(err error) string {
	if err == nil {
		return "ok\n"
	}
	return "error\n" + err.Error()
}

// serveControl publishes the PID of this process and serves reload requests
// until the returned function is called. It returns a no-op when there is no
// PID directory or another runp up already serves the Runpfile.
func (e *RunpfileExecutor) serveControl() func() {
	pidDir := e.PIDDir
	if pidDir == "" {
		return func() {}
	}
	if isUpRunning(pidDir) {
		ui.WriteLinef("Another runp up is running for this Runpfile: runp reload will address that one")
		return func() {}
	}
	if err := WritePIDFile(pidDir, upPIDName, os.Getpid()); err != nil {
		ui.Debugf("Cannot write runp up PID file: %v (runp reload disabled)", err)
		return func() {}
	}
	dir := controlDir(pidDir)
	// Requests left by an earlier run are stale.
	os.RemoveAll(dir)

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(controlPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				e.handleControlRequests(dir)
			}
		}
	}()
	return func() {
		close(stop)
		<-done
		removePIDFileIfOwned(pidDir, upPIDName, os.Getpid())
		os.RemoveAll(dir)
	}
}

// handleControlRequests serves the pending reload requests in dir, each in
// its own goroutine.
func (e *RunpfileExecutor) handleControlRequests(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, reloadRequestSuffix) {
			continue
		}
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		os.Remove(path)
		if err != nil {
			continue
		}
		id := strings.TrimSuffix(name, reloadRequestSuffix)
		unitName := strings.TrimSpace(string(data))
		go func() {
			err := e.ReloadUnit(unitName)
			if err != nil {
				ui.WriteLinef("Reload of unit %s failed: %v", unitName, err)
			}
			writeFileAtomic(filepath.Join(dir, id+reloadResultSuffix), []byte(formatReloadResult(err)))
		}()
	}
}
