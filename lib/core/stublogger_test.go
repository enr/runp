package core

import (
	"bytes"
	"fmt"
	"sync"
	"testing"
)

var (
	// testLoggerMu guards the testLogger variable: executors started by a
	// test may still create loggers while the next test swaps it.
	testLoggerMu sync.Mutex
	// testLogger is the logger of the running test. Tests get a fresh one
	// from useTestLogger, so lines written by other tests are never seen.
	testLogger = &stubLogger{}
)

// useTestLogger installs a fresh stubLogger as the main logger and as the
// logger returned by createStubLogger, and restores the previous ones when
// the test ends. Assertions on output must use the returned logger (or
// testLogger, which points to it for the duration of the test).
func useTestLogger(t *testing.T, cfg LoggerConfig) *stubLogger {
	t.Helper()
	l := &stubLogger{}
	testLoggerMu.Lock()
	prevLogger := testLogger
	testLogger = l
	testLoggerMu.Unlock()
	prevUI, prevCfg := ui, processLoggerConfiguration
	ConfigureUI(l, cfg)
	t.Cleanup(func() {
		ConfigureUI(prevUI, prevCfg)
		testLoggerMu.Lock()
		testLogger = prevLogger
		testLoggerMu.Unlock()
	})
	return l
}

type stubLogger struct {
	output []string
}

func (l *stubLogger) Debugf(format string, a ...interface{}) (int, error) {
	return l.WriteLine(fmt.Sprintf(format, a...))
}

func (l *stubLogger) WriteLinef(format string, a ...interface{}) (int, error) {
	return l.WriteLine(fmt.Sprintf(format, a...))
}

func (l *stubLogger) Debug(line string) (int, error) {
	return l.WriteLine(line)
}

func (l *stubLogger) WriteLine(line string) (int, error) {
	if len(line) == 0 {
		return 0, nil
	}
	mutex.Lock()
	l.output = append(l.output, line)
	mutex.Unlock()
	return len(line), nil
}

// Write stores each non-empty line of p, newline included.
func (l *stubLogger) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	buf := bytes.NewBuffer(p)
	for {
		line, err := buf.ReadBytes('\n')
		if len(line) > 1 {
			mutex.Lock()
			l.output = append(l.output, string(line))
			mutex.Unlock()
		}
		if err != nil {
			break
		}
	}
	return len(p), nil
}

func (l *stubLogger) outputLines() []string {
	mutex.Lock()
	defer mutex.Unlock()
	return append([]string{}, l.output...)
}

// createStubLogger is a LoggerFactory returning the running test's logger.
func createStubLogger(proc string, longest int, lc LoggerConfig) Logger {
	testLoggerMu.Lock()
	defer testLoggerMu.Unlock()
	return testLogger
}
