package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bww/impatient"
)

// NewExecutor creates new RunpfileExecutor
func NewExecutor(rf *Runpfile) *RunpfileExecutor {
	pidDir := ""
	if rf.Root != "" {
		if d, err := PIDDirForRunpfile(rf); err == nil {
			pidDir = d
		}
	}
	return &RunpfileExecutor{
		rf:                  rf,
		LoggerFactory:       createProcessLogger,
		environmentSettings: loadEnvironmentSettings(),
		newPipe:             os.Pipe,
		PIDDir:              pidDir,
		longest:             longestUnitName(rf),
		aborted:             make(chan struct{}),
	}
}

func longestUnitName(rf *Runpfile) int {
	ln := 0
	for _, unit := range rf.Units {
		if len(unit.Name) > ln {
			ln = len(unit.Name)
		}
	}
	return ln
}

// RunpfileExecutor Executor implementation for Runpfile.
type RunpfileExecutor struct {
	rf                  *Runpfile
	LoggerFactory       func(string, int, LoggerConfig) Logger
	longest             int
	environmentSettings *EnvironmentSettings
	newPipe             func() (*os.File, *os.File, error)
	PIDDir              string

	// running tracks every started process until it has exited, so that
	// Start does not return while children are still alive.
	running sync.WaitGroup
	// dryRun disables precondition checks with side effects (e.g. the SSH
	// tunnel test_command, which connects to the jump server).
	dryRun bool
	// aborted is closed when a unit fails to start; units not yet started
	// are then skipped.
	aborted   chan struct{}
	abortOnce sync.Once

	// exitErrs collects the units whose process exited with an error outside
	// a shutdown, so that Start reports them even when nothing depends on them.
	exitMu   sync.Mutex
	exitErrs []error

	// ctrlMu guards the state used by runp reload (see executor_reload.go).
	ctrlMu          sync.Mutex
	states          map[string]*unitReadiness
	skipped         map[string]bool
	generations     map[string]int
	starting        map[string]bool
	exitChans       map[string]<-chan struct{}
	startWaiters    map[string]chan struct{}
	reloadsInFlight int
	reloadIdle      chan struct{}
	closed          bool
}

// recordExitError notes that a unit's process exited with an error.
func (e *RunpfileExecutor) recordExitError(err error) {
	e.exitMu.Lock()
	defer e.exitMu.Unlock()
	e.exitErrs = append(e.exitErrs, err)
}

// exitErrorCount returns the number of units whose process exited with an error.
func (e *RunpfileExecutor) exitErrorCount() int {
	e.exitMu.Lock()
	defer e.exitMu.Unlock()
	return len(e.exitErrs)
}

// longestName returns the longest unit name length. It is computed before any
// unit goroutine starts and never written afterwards, so reads are race-free.
func (e *RunpfileExecutor) longestName() int {
	return e.longest
}

func (e *RunpfileExecutor) initializeUnits() {
	if e.longest == 0 {
		e.longest = longestUnitName(e.rf)
	}
	if e.aborted == nil {
		e.aborted = make(chan struct{})
	}
	for _, unit := range e.rf.Units {
		unit.bindVars(e.rf.Vars)
		unit.secretKey = e.rf.SecretKey
		unit.environmentSettings = e.environmentSettings
		unit.process = nil
		if unit.Host != nil {
			unit.Host.secretKey = unit.secretKey
			unit.Host.stopTimeout = unit.StopTimeout
			unit.Host.pidDir = e.PIDDir
			unit.Host.environmentSettings = e.environmentSettings
			unit.Host.envFiles = unit.EnvFile
			unit.Host.envFileRoot = unitRoot(unit, e.rf.Root)
		}
		if unit.Container != nil {
			unit.Container.secretKey = unit.secretKey
			unit.Container.stopTimeout = unit.StopTimeout
			unit.Container.environmentSettings = e.environmentSettings
			unit.Container.envFiles = unit.EnvFile
			unit.Container.envFileRoot = unitRoot(unit, e.rf.Root)
		}
		if unit.SSHTunnel != nil {
			unit.SSHTunnel.secretKey = unit.secretKey
			unit.SSHTunnel.stopTimeout = unit.StopTimeout
			unit.SSHTunnel.environmentSettings = e.environmentSettings
		}
		if err := resolveUnitWorkingDir(unit, e.rf.Root); err != nil {
			ui.WriteLinef("%v", err)
		}
		// Propagate unit-level preconditions to the process. LoadRunpfileFromPath
		// does this during loading, but units created directly (e.g. in tests or
		// restarted by ReloadUnit) rely on this path to have preconditions applied.
		if p := unit.Process(); p != nil {
			p.SetPreconditions(unit.Preconditions)
		}
	}
}

// validateBeforeStart runs the checks that need the final vars, so that an
// invalid unit stops runp up before any unit starts.
func (e *RunpfileExecutor) validateBeforeStart(skipped map[string]bool) error {
	// An undefined var would otherwise reach commands as "{undefined:name}".
	if errs := validateVariableRefs(e.rf); len(errs) > 0 {
		for _, err := range errs {
			ui.WriteLinef("%v", err)
		}
		return fmt.Errorf("cannot start: %d undefined variable reference(s)", len(errs))
	}
	// An invalid duration would otherwise be replaced silently by a default.
	if errs := validateDurations(activeUnits(e.rf, skipped), true); len(errs) > 0 {
		for _, err := range errs {
			ui.WriteLinef("%v", err)
		}
		return fmt.Errorf("cannot start: %d invalid duration(s)", len(errs))
	}
	// An invalid resource would otherwise fail its unit after others started,
	// or be taken as available (impatient, on an unsupported scheme).
	if errs := validateResources(activeUnits(e.rf, skipped), true); len(errs) > 0 {
		for _, err := range errs {
			ui.WriteLinef("%v", err)
		}
		return fmt.Errorf("cannot start: %d invalid resource(s)", len(errs))
	}
	// A missing env_file would otherwise fail its unit after others started.
	if errs := validateUnitEnvFiles(activeUnits(e.rf, skipped), true); len(errs) > 0 {
		for _, err := range errs {
			ui.WriteLinef("%v", err)
		}
		return fmt.Errorf("cannot start: %d invalid env_file(s)", len(errs))
	}
	return nil
}

// unitRoot returns the directory of the Runpfile defining the unit.
func unitRoot(unit *RunpUnit, defaultRoot string) string {
	if unit.root != "" {
		return unit.root
	}
	return defaultRoot
}

func (e *RunpfileExecutor) skippedUnits() map[string]bool {
	skipped := make(map[string]bool)
	for _, unit := range e.rf.Units {
		if pr := e.unitPreconditions(unit); pr != nil && pr.Vote != Proceed {
			skipped[unit.Name] = true
			ui.WriteLinef("Preconditions not satisfied for unit %s (%s): %v", unit.Name, pr.Vote, pr.Reasons)
		}
	}
	return skipped
}

func (e *RunpfileExecutor) unitPreconditions(unit *RunpUnit) *PreconditionVerifyResult {
	if unit.Host != nil {
		pr := unit.Host.VerifyPreconditions()
		return &pr
	}
	if unit.Container != nil {
		pr := unit.Container.VerifyPreconditions()
		return &pr
	}
	if unit.SSHTunnel != nil {
		if e.dryRun {
			pr := unit.SSHTunnel.preconditions.Verify()
			return &pr
		}
		pr := unit.SSHTunnel.VerifyPreconditions()
		return &pr
	}
	return nil
}

// abort stops the running processes of this Runpfile and prevents units not
// yet started from starting. It is called when a unit fails to start, so that
// runp does not exit leaving the units already started orphaned.
func (e *RunpfileExecutor) abort() {
	e.abortOnce.Do(func() {
		close(e.aborted)
		running := GetApplicationContext().GetRunningProcesses()
		own := make(map[string]RunpProcess)
		for _, unit := range e.rf.Units {
			p := unit.Process()
			if p == nil {
				continue
			}
			if rp, ok := running[p.ID()]; ok && rp == p {
				own[p.ID()] = p
			}
		}
		stopInReverseOrder(own, GetApplicationContext().getStopOrder())
	})
}

func (e *RunpfileExecutor) isAborted() bool {
	select {
	case <-e.aborted:
		return true
	default:
		return false
	}
}

// outputDrainGrace is how long, after a process exits, its remaining output
// is awaited before its dependents are released.
const outputDrainGrace = 200 * time.Millisecond

// errShuttingDown marks units that were not started, or were stopped,
// because another unit failed and runp is stopping everything.
var errShuttingDown = errors.New("runp is shutting down")

// unitReadiness is resolved once per unit with the outcome its dependents
// wait for: nil when the unit is ready, or the reason it never will be.
type unitReadiness struct {
	once sync.Once
	done chan struct{}
	err  error
}

func newUnitReadiness() *unitReadiness {
	return &unitReadiness{done: make(chan struct{})}
}

func (r *unitReadiness) resolve(err error) {
	r.once.Do(func() {
		r.err = err
		close(r.done)
	})
}

// Start starts all units and blocks until every started process has exited.
//
// Each unit starts as soon as all the units it depends_on are ready,
// independently of unrelated units. A unit is ready when its ready condition
// is satisfied or, for units without a ready condition, when its process has
// exited successfully. When a dependency fails (it cannot start, its ready
// condition fails or it exits with an error) its dependents are not started,
// the units already running are stopped and Start returns an error.
func (e *RunpfileExecutor) Start() error {
	e.initializeUnits()
	skipped := e.skippedUnits()
	reportSkippedUnits(skipped)
	warnInsecureSSHTunnels(e.rf.Units, skipped)

	if err := e.validateBeforeStart(skipped); err != nil {
		return err
	}

	// Validates depends_on references and cycles; the layers only give a
	// deterministic launch order, readiness is tracked per unit.
	layers, err := TopologicalLayers(e.rf.Units, skipped)
	if err != nil {
		return fmt.Errorf("cannot start: %w", err)
	}

	warnBlockingDependencies(e.rf.Units, skipped)

	GetApplicationContext().SetStopOrder(e.stopOrder(layers))

	states := make(map[string]*unitReadiness)
	for _, layer := range layers {
		for _, name := range layer {
			states[name] = newUnitReadiness()
		}
	}
	e.ctrlMu.Lock()
	e.states = states
	e.skipped = skipped
	e.ctrlMu.Unlock()

	// runp reload, run in another shell, restarts units through this process.
	stopControl := e.serveControl()
	defer stopControl()

	var mu sync.Mutex
	var errs []error
	fail := func(err error) {
		if !errors.Is(err, errShuttingDown) {
			mu.Lock()
			errs = append(errs, err)
			mu.Unlock()
		}
		e.abort()
	}

	var wg sync.WaitGroup
	for _, layer := range layers {
		for _, name := range layer {
			wg.Add(1)
			go func(u *RunpUnit, ready *unitReadiness) {
				defer wg.Done()
				e.launchUnit(u, ready, states, skipped, fail)
			}(e.rf.Units[name], states[name])
		}
	}
	wg.Wait()
	e.waitUntilIdle()

	e.exitMu.Lock()
	exitErrs := append([]error{}, e.exitErrs...)
	e.exitMu.Unlock()
	return startOutcome(errs, exitErrs)
}

// startOutcome summarizes the failures of a run on one line, naming the
// units: "1 unit failed to start: ...; 2 units exited with an error: ...".
func startOutcome(startErrs, exitErrs []error) error {
	var parts []string
	if len(startErrs) > 0 {
		parts = append(parts, fmt.Sprintf("%s failed to start: %s", plural(len(startErrs), "unit"), joinErrors(startErrs)))
	}
	if len(exitErrs) > 0 {
		parts = append(parts, fmt.Sprintf("%s exited with an error: %s", plural(len(exitErrs), "unit"), joinErrors(exitErrs)))
	}
	if len(parts) == 0 {
		return nil
	}
	return errors.New(strings.Join(parts, "; "))
}

func joinErrors(errs []error) string {
	msgs := make([]string, 0, len(errs))
	for _, err := range errs {
		msgs = append(msgs, err.Error())
	}
	sort.Strings(msgs)
	return strings.Join(msgs, ", ")
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// activeUnits returns a Runpfile holding the units of rf not in skipped.
func activeUnits(rf *Runpfile, skipped map[string]bool) *Runpfile {
	units := make(map[string]*RunpUnit, len(rf.Units))
	for name, unit := range rf.Units {
		if !skipped[name] {
			units[name] = unit
		}
	}
	return &Runpfile{Vars: rf.Vars, Root: rf.Root, Units: units}
}

// reportSkippedUnits logs the units skipped for unsatisfied preconditions.
func reportSkippedUnits(skipped map[string]bool) {
	if len(skipped) == 0 {
		return
	}
	names := make([]string, 0, len(skipped))
	for name := range skipped {
		names = append(names, name)
	}
	sort.Strings(names)
	ui.WriteLinef("Skipping %s (preconditions not satisfied): %s", plural(len(names), "unit"), strings.Join(names, ", "))
}

// stopOrder returns the process IDs of each layer, in launch order.
func (e *RunpfileExecutor) stopOrder(layers [][]string) [][]string {
	stopOrder := make([][]string, 0, len(layers))
	for _, layer := range layers {
		ids := make([]string, 0, len(layer))
		for _, name := range layer {
			if p := e.rf.Units[name].Process(); p != nil {
				ids = append(ids, p.ID())
			}
		}
		stopOrder = append(stopOrder, ids)
	}
	return stopOrder
}

// launchUnit waits for the dependencies of u, then runs it, resolving ready
// in every case and reporting failures through fail.
func (e *RunpfileExecutor) launchUnit(u *RunpUnit, ready *unitReadiness, states map[string]*unitReadiness, skipped map[string]bool, fail func(error)) {
	gen := e.unitGeneration(u.Name)
	e.setUnitStarting(u.Name, true)
	defer e.setUnitStarting(u.Name, false)
	// Dependents must never wait forever, whatever happens here; once the
	// unit has been reloaded, its new instance resolves the readiness.
	defer func() {
		if !e.superseded(u.Name, gen) {
			ready.resolve(fmt.Errorf("unit %s did not start", u.Name))
		}
	}()
	defer func() {
		if r := recover(); r != nil {
			ui.WriteLinef("Panic in goroutine for unit %s: %v", u.Name, r)
			fail(fmt.Errorf("panic in goroutine for unit %s: %v", u.Name, r))
			GetApplicationContext().TriggerShutdown()
		}
	}()
	if err := e.awaitDependencies(u, states, skipped); err != nil {
		ready.resolve(err)
		if !errors.Is(err, errShuttingDown) {
			ui.WriteLinef("%v", err)
		}
		fail(err)
		return
	}
	if err := e.runUnit(u, ready.resolve); err != nil {
		ready.resolve(err)
		fail(err)
	}
}

// warnBlockingDependencies notes the dependencies without a ready condition:
// their dependents start only after they exit successfully, which is never
// for a long-running service.
func warnBlockingDependencies(units map[string]*RunpUnit, skipped map[string]bool) {
	names := make([]string, 0, len(units))
	for name := range units {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if skipped[name] {
			continue
		}
		for _, dep := range units[name].DependsOn {
			if d, ok := units[dep]; ok && !skipped[dep] && !d.Ready.IsSet() {
				ui.WriteLinef("Unit %s starts after %s exits successfully (%s has no ready condition)", name, dep, dep)
			}
		}
	}
}

// awaitDependencies blocks until every dependency of u is ready. It returns an
// error if a dependency failed or runp is stopping.
func (e *RunpfileExecutor) awaitDependencies(u *RunpUnit, states map[string]*unitReadiness, skipped map[string]bool) error {
	for _, dep := range u.DependsOn {
		if skipped[dep] {
			continue
		}
		st := states[dep]
		select {
		case <-st.done:
			if st.err != nil {
				return fmt.Errorf("unit %s not started: dependency %s failed: %v", u.Name, dep, st.err)
			}
		case <-e.aborted:
			return fmt.Errorf("unit %s not started: %w", u.Name, errShuttingDown)
		}
	}
	return nil
}

// startUnit starts unit and returns once it is ready (see runUnit).
func (e *RunpfileExecutor) startUnit(unit *RunpUnit) error {
	return e.runUnit(unit, func(error) {})
}

// runUnit starts the unit's process. ready is called once the outcome
// relevant to dependents is known:
//   - units with a ready condition: when the condition is satisfied or fails;
//     runUnit then returns while the process keeps running.
//   - other units: when the process exits (with its exit error); runUnit
//     returns after the exit.
//
// The returned error reports failures to start the process (ready is not
// called in that case) and readiness failures (ready is called with the
// same cause): the caller stops the running units.
func (e *RunpfileExecutor) runUnit(unit *RunpUnit, ready func(error)) error {
	gen := e.unitGeneration(unit.Name)
	logger := e.LoggerFactory(unit.Name, e.longestName(), processLoggerConfiguration)
	process := unit.Process()
	logger.WriteLinef("Starting unit %s (working directory: %s)", unit.Name, process.Dir())

	appContext := GetApplicationContext()
	appContext.RegisterRunningProcess(process)

	cmd, err := e.setupProcessCommand(unit, process, logger, appContext)
	if err != nil {
		return err
	}

	if err := e.handleAwaitResources(process, logger, appContext); err != nil {
		return err
	}

	logger.Debugf("Command for process %s: %v", process.ID(), cmd)

	if err := e.verifyProcessStartability(process, logger, appContext); err != nil {
		return err
	}

	if e.isAborted() {
		appContext.RemoveRunningProcess(process)
		return fmt.Errorf("unit %s not started: %w", unit.Name, errShuttingDown)
	}

	r, w, err := e.newPipe()
	if err != nil {
		appContext.RemoveRunningProcess(process)
		return fmt.Errorf("os.Pipe: %w", err)
	}
	cmd.Stdout(w)
	cmd.Stderr(w)

	var pwg sync.WaitGroup
	pwg.Add(1)

	if err := e.startProcessCommand(cmd, unit, process, logger, appContext, w, &pwg); err != nil {
		r.Close()
		return err
	}

	e.running.Add(1)
	// exitErr is written by the monitor goroutine before pwg.Done and read
	// only after pwg.Wait.
	var exitErr error
	e.monitorProcessExit(cmd, process, logger, appContext, &pwg, &exitErr, gen)
	// exited receives the exit error once the process has exited, so that a
	// pending readiness condition does not outlive the process.
	exited := make(chan error, 1)
	instanceDone := make(chan struct{})
	go func() {
		pwg.Wait()
		// The write end is closed only once the command has exited: in-process
		// commands (SSH tunnels) keep writing their log to it while they run.
		// A child process has its own copy, so its output ends as before.
		w.Close()
		exited <- exitErr
		close(instanceDone)
		e.running.Done()
	}()
	e.unitStarted(unit.Name, instanceDone)
	if e.isAborted() {
		// abort ran between the check above and the start: stop this unit too.
		stopRunningProcess(process)
		go e.readProcessOutput(r, process, logger)
		return fmt.Errorf("unit %s stopped: %w", unit.Name, errShuttingDown)
	}

	if rc := unit.Ready.expand(unit.vars); rc.IsSet() {
		return e.awaitReadyCondition(unit, rc, r, exited, process, logger, ready)
	}

	// Readiness depends on the exit of the process, not on the end of its
	// output: a background child (e.g. a daemon started by the command) may
	// keep the pipe open long after the process has exited.
	outputDone := make(chan struct{})
	go func() {
		e.readProcessOutput(r, process, logger)
		close(outputDone)
	}()
	pwg.Wait()
	select {
	case <-outputDone:
	case <-time.After(outputDrainGrace):
	}
	if e.superseded(unit.Name, gen) {
		// Stopped by runp reload: the new instance resolves the readiness.
		return nil
	}
	if exitErr != nil {
		ready(fmt.Errorf("process exited with error: %w", exitErr))
	} else {
		ready(nil)
	}
	return nil
}

// awaitReadyCondition reads the output of a started unit and waits for its
// ready condition. Output is read in a background goroutine so that
// AwaitReady can scan it for the ready pattern; it returns as soon as
// readiness is known, while the process keeps running (tracked by e.running).
func (e *RunpfileExecutor) awaitReadyCondition(unit *RunpUnit, rc ReadyCondition, r *os.File, exited <-chan error, process RunpProcess, logger Logger, ready func(error)) error {
	lineCh := make(chan string, 128)
	go e.readProcessOutputToChannel(r, process, logger, lineCh)
	if err := AwaitReady(rc, lineCh, exited, logger); err != nil {
		if e.isAborted() || GetApplicationContext().IsShuttingDown() {
			// The process was stopped by the shutdown, not a real failure.
			return fmt.Errorf("unit %s not ready: %w", unit.Name, errShuttingDown)
		}
		logger.WriteLinef("✗ %s readiness check failed: %v", unit.Name, err)
		readyErr := fmt.Errorf("readiness check failed: %w", err)
		ready(readyErr)
		// A failed readiness fails the run even without dependents: the
		// caller stops the running units.
		return fmt.Errorf("unit %s: %w", unit.Name, readyErr)
	}
	ready(nil)
	return nil
}

func (e *RunpfileExecutor) setupProcessCommand(unit *RunpUnit, process RunpProcess, logger Logger, appContext *ApplicationContext) (RunpCommand, error) {
	cmd, err := process.StartCommand()
	if err != nil {
		logger.WriteLinef("Failed to build command for unit %s: %v", unit.Name, err)
		appContext.AddReport(err.Error())
		appContext.RemoveRunningProcess(process)
		return nil, err
	}
	return cmd, nil
}

func (e *RunpfileExecutor) startProcessCommand(cmd RunpCommand, unit *RunpUnit, process RunpProcess, logger Logger, appContext *ApplicationContext, w *os.File, pwg *sync.WaitGroup) error {
	if err := process.PreStart(); err != nil {
		w.Close()
		logger.WriteLinef("Pre-start hook failed for unit %s: %v", unit.Name, err)
		appContext.RemoveRunningProcess(process)
		pwg.Done()
		return err
	}
	err := cmd.Start()
	if err != nil {
		w.Close()
		logger.WriteLinef("Failed to start process %s: starting process %s: %v", unit.Name, unit.Name, err)
		appContext.RemoveRunningProcess(process)
		pwg.Done()
		return err
	}
	logger.Debugf("Process %s started successfully", process.ID())
	process.OnStarted(cmd.Pid())
	return nil
}

func (e *RunpfileExecutor) handleAwaitResources(process RunpProcess, logger Logger, appContext *ApplicationContext) error {
	if !process.ShouldWait() {
		return nil
	}

	start := time.Now()
	resources := []string{}
	if process.AwaitResource() != "" {
		resources = append(resources, process.AwaitResource())
	}

	duration, err := time.ParseDuration(process.AwaitTimeout())
	if err != nil {
		logger.WriteLinef("Invalid await timeout duration format '%s': %v", process.AwaitTimeout(), err)
		appContext.AddReport(err.Error())
		appContext.RemoveRunningProcess(process)
		return err
	}

	err = e.await(duration, resources)
	if err != nil {
		if err == impatient.ErrTimeout {
			logger.WriteLinef("Timeout exceeded while awaiting resources for process %s: %v", process.ID(), err)
		} else {
			logger.WriteLinef("Error occurred while awaiting resources for process %s: %v", process.ID(), err)
		}
		logger.WriteLinef("awaiting resources for process %s (resource: %s, timeout: %s): %v", process.ID(), process.AwaitResource(), process.AwaitTimeout(), err)
		appContext.AddReport(err.Error())
		appContext.RemoveRunningProcess(process)
		return err
	}

	diff := time.Since(start)
	logger.WriteLinef("Process %s starting at %v (waited %v for resource: %s)", process.ID(), time.Now(), diff, process.AwaitResource())
	return nil
}

// warnInsecureSSHTunnels prints a stderr warning for every non-skipped SSH
// tunnel unit that has insecure_ignore_host_key: true. The warning is written
// directly to os.Stderr so it is always visible regardless of log level.
func warnInsecureSSHTunnels(units map[string]*RunpUnit, skipped map[string]bool) {
	for name, unit := range units {
		if skipped[name] {
			continue
		}
		if unit.SSHTunnel != nil && unit.SSHTunnel.InsecureIgnoreHostKey {
			fmt.Fprintf(os.Stderr,
				"WARNING: insecure_ignore_host_key is enabled for unit %s — host key verification is disabled (MITM risk)\n",
				name)
		}
	}
}

// await waits for resources (or for duration when there are none). It is
// cancelled when the executor aborts, so a failed unit does not leave other
// units waiting until their await timeout.
func (e *RunpfileExecutor) await(duration time.Duration, resources []string) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-e.aborted:
			cancel()
		case <-ctx.Done():
		}
	}()
	ui.WriteLinef(`Awaiting resources for %s: %v resources %v`, duration, len(resources), resources)
	if len(resources) < 1 {
		ui.WriteLinef("No resources specified, waiting for duration: %s", duration)
		select {
		case <-time.After(duration):
			return nil
		case <-ctx.Done():
			return fmt.Errorf("await cancelled: %w", errShuttingDown)
		}
	}
	ui.WriteLinef("Awaiting %d resource(s) for %s: %v", len(resources), duration, resources)
	if err := impatient.Await(ctx, resources, duration); err != nil {
		if e.isAborted() {
			return fmt.Errorf("await cancelled: %w", errShuttingDown)
		}
		return err
	}
	return nil
}
