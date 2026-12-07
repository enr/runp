package core

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
)

// monitorProcessExit waits for cmd in the background. The exit error is
// stored in *exitErr (if not nil) before pwg is released.
func (e *RunpfileExecutor) monitorProcessExit(cmd RunpCommand, process RunpProcess, logger Logger, appContext *ApplicationContext, pwg *sync.WaitGroup, exitErr *error, gen int) {
	exit := make(chan error, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				ui.WriteLinef("Panic waiting for process %s to finish: %v", process.ID(), r)
				exit <- fmt.Errorf("panic waiting for process to finish: %v", r)
			}
		}()
		exit <- cmd.Wait()
		// The command line holds expanded vars (possibly secrets): it is
		// logged only at debug level, when the process starts.
		logger.Debugf("Process %s finished", process.ID())
	}()

	go func() {
		defer pwg.Done()
		defer appContext.RemoveRunningProcess(process)
		defer process.PostStop()
		defer func() {
			if r := recover(); r != nil {
				ui.WriteLinef("Panic in lifecycle handler for process %s: %v", process.ID(), r)
				appContext.AddReport(fmt.Sprintf("panic in lifecycle handler for process %s: %v", process.ID(), r))
				appContext.TriggerShutdown()
			}
		}()

		err := <-exit
		if exitErr != nil {
			*exitErr = err
		}
		if err != nil {
			if e.isGracefulShutdown(err, process, logger) {
				return
			}
			if e.superseded(process.ID(), gen) {
				logger.Debugf("Process %s stopped for reload: %v", process.ID(), err)
				return
			}
			e.handleProcessError(err, process, logger, appContext)
			e.recordExitError(fmt.Errorf("%s %s", process.ID(), describeExit(err)))
		} else {
			logger.WriteLinef("Process %s completed successfully", process.ID())
		}
	}()
}

func (e *RunpfileExecutor) verifyProcessStartability(process RunpProcess, logger Logger, appContext *ApplicationContext) error {
	startable, err := process.IsStartable()
	if err != nil {
		logger.WriteLinef("Failed to verify startability for process %s: %v (startability check)", process.ID(), err)
		appContext.RemoveRunningProcess(process)
		return err
	}
	if !startable {
		logger.WriteLinef("Process %s cannot be started", process.ID())
		appContext.RemoveRunningProcess(process)
		return fmt.Errorf("process %s cannot be started", process.ID())
	}
	return nil
}

// isGracefulShutdown reports whether a process exit is the expected effect of
// runp stopping it: runp is shutting down (Ctrl-C, or a unit failed to start)
// and the process exited, typically by signal. Outside a shutdown a process
// killed by a signal (e.g. by the OOM killer) is an error and is reported.
func (e *RunpfileExecutor) isGracefulShutdown(err error, process RunpProcess, logger Logger) bool {
	exitErr, ok := err.(*exec.ExitError)
	if !ok {
		return false
	}
	if !GetApplicationContext().IsShuttingDown() && !e.isAborted() {
		return false
	}
	// On Windows a killed process may exit with code 1: during a shutdown
	// every *exec.ExitError is considered graceful.
	logger.Debugf("Process %s terminated during shutdown (graceful shutdown): %s (exit code %d)", process.ID(), err, exitErr.ExitCode())
	return true
}

func (e *RunpfileExecutor) handleProcessError(err error, process RunpProcess, logger Logger, appContext *ApplicationContext) {
	logger.WriteLinef("✗ %s %s", process.ID(), describeExit(err))
	appContext.AddReport(fmt.Sprintf("%s %s", process.ID(), describeExit(err)))
	if appContext.IsShuttingDown() || e.isAborted() {
		return
	}
	// A failed unit does not stop the others: say so, so that a quiet
	// terminal is not mistaken for a hang.
	others := 0
	for id := range appContext.GetRunningProcesses() {
		if id != process.ID() {
			others++
		}
	}
	if others > 0 {
		ui.WriteLinef("%s still running: runp will exit with an error when they finish (Ctrl-C to stop now)", plural(others, "other unit"))
	}
}

// describeExit describes how a process ended, e.g. "exited with code 7
// (command not found)" or "was killed by signal: killed".
func describeExit(err error) string {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code := exitErr.ExitCode()
		if code < 0 {
			return "was " + strings.TrimPrefix(exitErr.Error(), "signal: ") + " (killed by signal)"
		}
		switch code {
		case 126:
			return fmt.Sprintf("exited with code %d (command not executable)", code)
		case 127:
			return fmt.Sprintf("exited with code %d (command not found)", code)
		}
		return fmt.Sprintf("exited with code %d", code)
	}
	return "failed: " + err.Error()
}
