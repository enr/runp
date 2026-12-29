package core

import (
	"context"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
	"time"

	"github.com/bww/impatient"
)

const defaultReadyTimeout = 30 * time.Second

// readyCmdPollInterval is how often ready.cmd is run until it succeeds.
// It is a variable so that tests can poll faster.
var readyCmdPollInterval = time.Second

// ReadyCondition describes when a unit is considered ready for its dependents
// to start. At most one of Output, Cmd, Resource, or Delay should be set; if
// multiple are set, Output takes priority, then Cmd, then Resource, then Delay.
type ReadyCondition struct {
	// Delay waits a fixed duration after the process starts, e.g. "5s".
	// The unit is considered ready after the duration elapses.
	Delay string `yaml:"delay"`
	// Output is a substring matched against lines from the process stdout/stderr.
	// The unit is considered ready when a line containing this string appears.
	Output string `yaml:"output"`
	// Cmd is a shell command polled every second. The unit is considered ready
	// when the command exits with code 0.
	Cmd string `yaml:"cmd"`
	// Resource is a URL polled every second, with the same schemes as
	// await.resource: file, tcp, tcp4, tcp6, unix, http and https. The unit is
	// considered ready when the resource is available (for http and https, when
	// it answers with a 2xx status).
	Resource string `yaml:"resource"`
	// Timeout is the maximum time to wait for readiness (default: 30s).
	// Applies to all condition types.
	Timeout string `yaml:"timeout"`
}

// expand returns a copy of rc with {{vars}} references resolved.
func (rc ReadyCondition) expand(vars map[string]string) ReadyCondition {
	pre := newCliPreprocessor(vars)
	return ReadyCondition{
		Delay:    pre.process(rc.Delay),
		Output:   pre.process(rc.Output),
		Cmd:      pre.process(rc.Cmd),
		Resource: pre.process(rc.Resource),
		Timeout:  pre.process(rc.Timeout),
	}
}

// IsSet reports whether any readiness condition is configured.
func (rc ReadyCondition) IsSet() bool {
	return rc.Delay != "" || rc.Output != "" || rc.Cmd != "" || rc.Resource != ""
}

// usesDelay reports whether Delay is the condition in effect: the other ones
// take priority over it.
func (rc ReadyCondition) usesDelay() bool {
	return rc.Delay != "" && rc.Output == "" && rc.Cmd == "" && rc.Resource == ""
}

func (rc ReadyCondition) parseTimeout() time.Duration {
	if rc.Timeout != "" {
		d, err := time.ParseDuration(rc.Timeout)
		if err == nil {
			return d
		}
	}
	return defaultReadyTimeout
}

// AwaitReady blocks until the ReadyCondition is satisfied or the timeout is
// reached. outputCh receives lines from the process stdout/stderr and is
// consumed only by the ready.output condition; it may be nil for the other
// condition types.
//
// exited receives the exit error of the process (nil for a successful exit)
// when it terminates; it may be nil. A process that exits while a ready.delay,
// ready.cmd or ready.resource condition is pending is ready if it exited successfully (it
// completed its work) and failed otherwise.
func AwaitReady(rc ReadyCondition, outputCh <-chan string, exited <-chan error, logger Logger) error {
	if !rc.IsSet() {
		return nil
	}
	timeout := rc.parseTimeout()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	if rc.Output != "" {
		logger.WriteLinef("Waiting for output pattern %q (timeout: %s)...", rc.Output, timeout)
		if err := awaitReadyFromOutput(ctx, rc.Output, outputCh); err != nil {
			return err
		}
		logger.WriteLinef("Ready: output pattern %q matched", rc.Output)
		return nil
	}
	if rc.Cmd != "" {
		logger.WriteLinef("Waiting for command %q to succeed (timeout: %s)...", rc.Cmd, timeout)
		if err := awaitReadyFromCmd(ctx, rc.Cmd, exited); err != nil {
			return err
		}
		logger.WriteLinef("Ready: command %q succeeded", rc.Cmd)
		return nil
	}
	if rc.Resource != "" {
		logger.WriteLinef("Waiting for resource %s (timeout: %s)...", rc.Resource, timeout)
		if err := awaitReadyFromResource(ctx, rc.Resource, exited); err != nil {
			return err
		}
		logger.WriteLinef("Ready: resource %s available", rc.Resource)
		return nil
	}
	d, err := time.ParseDuration(rc.Delay)
	if err != nil {
		return fmt.Errorf("invalid ready delay %q: %w", rc.Delay, err)
	}
	logger.WriteLinef("Waiting %s before signaling ready...", d)
	if err := awaitReadyFromDelay(ctx, d, exited); err != nil {
		return err
	}
	logger.WriteLinef("Ready: delay %s elapsed", d)
	return nil
}

// awaitReadyFromOutput blocks until a line from outputCh contains pattern, or
// until ctx is cancelled.
func awaitReadyFromOutput(ctx context.Context, pattern string, outputCh <-chan string) error {
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("ready_output: timeout waiting for pattern %q: %w", pattern, ctx.Err())
		case line, ok := <-outputCh:
			if !ok {
				return fmt.Errorf("ready_output: process exited before pattern %q appeared in output", pattern)
			}
			if strings.Contains(line, pattern) {
				return nil
			}
		}
	}
}

// readyOnExit is the outcome of a pending readiness condition when the process
// exits with exitErr.
func readyOnExit(exitErr error) error {
	if exitErr == nil {
		return nil
	}
	return fmt.Errorf("process exited before being ready: %w", exitErr)
}

// awaitReadyFromCmd polls cmdLine every readyCmdPollInterval until it exits with code 0,
// the process exits or ctx is cancelled.
func awaitReadyFromCmd(ctx context.Context, cmdLine string, exited <-chan error) error {
	shell := defaultShell()
	ticker := time.NewTicker(readyCmdPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("ready_cmd: timeout waiting for command %q: %w", cmdLine, ctx.Err())
		case err := <-exited:
			return readyOnExit(err)
		case <-ticker.C:
			args := append(shell.Args, cmdLine)
			cmd := exec.CommandContext(ctx, shell.Path, args...)
			if err := cmd.Run(); err == nil {
				return nil
			}
		}
	}
}

// checkResourceURL returns an error if resource can never become available: it
// is malformed, or its scheme is not supported.
func checkResourceURL(resource string) error {
	u, err := url.Parse(resource)
	if err != nil {
		return err
	}
	switch u.Scheme {
	case "file", "unix":
		if u.Path == "" {
			return fmt.Errorf("missing path, expected %s:///path", u.Scheme)
		}
	case "tcp", "tcp4", "tcp6":
		if u.Port() == "" {
			return fmt.Errorf("missing port, expected %s://host:port/", u.Scheme)
		}
	case "http", "https":
		if u.Host == "" {
			return fmt.Errorf("missing host, expected %s://host/path", u.Scheme)
		}
	default:
		return fmt.Errorf("unsupported scheme %q, expected one of file, tcp, tcp4, tcp6, unix, http, https", u.Scheme)
	}
	return nil
}

// awaitReadyFromResource blocks until resource is available, the process exits
// or ctx is cancelled.
func awaitReadyFromResource(ctx context.Context, resource string, exited <-chan error) error {
	// impatient may report success for an unsupported scheme.
	if err := checkResourceURL(resource); err != nil {
		return fmt.Errorf("invalid ready resource %q: %w", resource, err)
	}
	// impatient reports success also when its context is cancelled: it gets one
	// cancelled only on return, so that a nil result always means available.
	pollCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	available := make(chan error, 1)
	go func() {
		available <- impatient.Await(pollCtx, []string{resource}, 0)
	}()
	select {
	case <-ctx.Done():
		return fmt.Errorf("ready_resource: timeout waiting for %s: %w", resource, ctx.Err())
	case err := <-exited:
		return readyOnExit(err)
	case err := <-available:
		return err
	}
}

// awaitReadyFromDelay blocks for delay, until the process exits or until ctx
// is cancelled.
func awaitReadyFromDelay(ctx context.Context, delay time.Duration, exited <-chan error) error {
	select {
	case err := <-exited:
		return readyOnExit(err)
	case <-ctx.Done():
		return fmt.Errorf("ready_delay: context cancelled while waiting %s: %w", delay, ctx.Err())
	case <-time.After(delay):
		return nil
	}
}
