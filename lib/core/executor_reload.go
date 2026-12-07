package core

import (
	"errors"
	"fmt"
	"time"
)

// unitInstances tracks, for each unit, the running instance of its process,
// so that "runp reload" can replace it inside the runp up process without
// affecting the other units.
//
// Every start of a unit belongs to a generation; reloading a unit begins a new
// generation, and the exit of an instance of an older generation is expected:
// it is neither reported as an error nor seen by the unit's dependents.

// unitGeneration returns the current generation of unit name.
func (e *RunpfileExecutor) unitGeneration(name string) int {
	e.ctrlMu.Lock()
	defer e.ctrlMu.Unlock()
	return e.generations[name]
}

// superseded reports whether gen is no longer the current generation of name.
func (e *RunpfileExecutor) superseded(name string, gen int) bool {
	return e.unitGeneration(name) != gen
}

// setUnitStarting records whether unit name is waiting to start.
func (e *RunpfileExecutor) setUnitStarting(name string, starting bool) {
	e.ctrlMu.Lock()
	defer e.ctrlMu.Unlock()
	if e.starting == nil {
		e.starting = map[string]bool{}
	}
	e.starting[name] = starting
}

// unitStarted records the exit channel of the instance of name just started
// and wakes a reload waiting for it.
func (e *RunpfileExecutor) unitStarted(name string, exited <-chan struct{}) {
	e.ctrlMu.Lock()
	defer e.ctrlMu.Unlock()
	if e.exitChans == nil {
		e.exitChans = map[string]<-chan struct{}{}
	}
	e.exitChans[name] = exited
	e.starting[name] = false
	if ch, ok := e.startWaiters[name]; ok {
		close(ch)
		delete(e.startWaiters, name)
	}
}

// beginReload starts a new generation of unit name. It returns the exit
// channel of the current instance (nil when the unit never started) and a
// channel closed when the next instance starts.
func (e *RunpfileExecutor) beginReload(name string) (<-chan struct{}, <-chan struct{}, error) {
	e.ctrlMu.Lock()
	defer e.ctrlMu.Unlock()
	if e.states == nil || e.closed || e.isAborted() || GetApplicationContext().IsShuttingDown() {
		return nil, nil, errShuttingDown
	}
	if e.skipped[name] {
		return nil, nil, fmt.Errorf("unit %q was skipped: its preconditions are not satisfied", name)
	}
	if e.starting[name] {
		return nil, nil, fmt.Errorf("unit %q is still starting", name)
	}
	if _, busy := e.startWaiters[name]; busy {
		return nil, nil, fmt.Errorf("unit %q is already being reloaded", name)
	}
	if e.generations == nil {
		e.generations = map[string]int{}
	}
	if e.startWaiters == nil {
		e.startWaiters = map[string]chan struct{}{}
	}
	e.generations[name]++
	started := make(chan struct{})
	e.startWaiters[name] = started
	if e.reloadsInFlight == 0 {
		e.reloadIdle = make(chan struct{})
	}
	e.reloadsInFlight++
	return e.exitChans[name], started, nil
}

func (e *RunpfileExecutor) endReload(name string) {
	e.ctrlMu.Lock()
	defer e.ctrlMu.Unlock()
	delete(e.startWaiters, name)
	e.reloadsInFlight--
	if e.reloadsInFlight == 0 {
		close(e.reloadIdle)
	}
}

// waitUntilIdle blocks until no process is running and no reload is in
// progress; afterwards reloads are refused.
func (e *RunpfileExecutor) waitUntilIdle() {
	for {
		e.running.Wait()
		e.ctrlMu.Lock()
		if e.reloadsInFlight == 0 {
			e.closed = true
			e.ctrlMu.Unlock()
			return
		}
		idle := e.reloadIdle
		e.ctrlMu.Unlock()
		<-idle
	}
}

// readinessResolver returns the function resolving the readiness awaited by
// the dependents of name, or a no-op if nothing awaits it.
func (e *RunpfileExecutor) readinessResolver(name string) func(error) {
	e.ctrlMu.Lock()
	defer e.ctrlMu.Unlock()
	if st, ok := e.states[name]; ok {
		return st.resolve
	}
	return func(error) {}
}

// ReloadUnit stops the running instance of unit name, if any, and starts it
// again. The other units are not affected. It returns once the new instance
// has started or, for units with a ready condition, once it is ready.
func (e *RunpfileExecutor) ReloadUnit(name string) error {
	unit, ok := e.rf.Units[name]
	if !ok {
		return fmt.Errorf("unit %q not found in Runpfile", name)
	}
	if unit.SSHTunnel != nil {
		return fmt.Errorf("%w: unit %q is an SSH tunnel", ErrReloadNotSupported, name)
	}
	exited, started, err := e.beginReload(name)
	if err != nil {
		return err
	}
	defer e.endReload(name)

	ui.WriteLinef("Reloading unit %s", name)
	process := unit.Process()
	if exited != nil {
		if _, running := GetApplicationContext().GetRunningProcesses()[process.ID()]; running {
			stopRunningProcess(process)
		}
		wait := process.StopTimeout() + 10*time.Second
		select {
		case <-exited:
		case <-time.After(wait):
			return fmt.Errorf("unit %q did not stop within %s", name, wait)
		}
	}

	result := make(chan error, 1)
	go func() {
		result <- e.runUnit(unit, e.readinessResolver(name))
	}()
	select {
	case <-started:
		if !unit.Ready.IsSet() {
			return nil
		}
		err = <-result
	case err = <-result:
	}
	if err != nil && !errors.Is(err, errShuttingDown) {
		// e.g. a failed readiness: do not leave a broken instance running.
		if _, running := GetApplicationContext().GetRunningProcesses()[process.ID()]; running {
			stopRunningProcess(process)
		}
	}
	return err
}
