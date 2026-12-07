package core

import (
	"fmt"
	"io/ioutil"
	mr "math/rand"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func captureOutput(f func(), t *testing.T) string {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	stderr := os.Stderr
	defer func() {
		os.Stdout = stdout
		os.Stderr = stderr
	}()
	os.Stdout = w
	os.Stderr = w
	// Read while f writes: a full pipe nobody reads blocks the writer.
	done := make(chan []byte)
	go func() {
		out, _ := ioutil.ReadAll(r)
		done <- out
	}()
	f()
	err = w.Close()
	if err != nil {
		t.Fatal(err)
	}
	return string(<-done)
}

// remove "\r", "\r\n" and "\n" from the string if at start or end
func noCR(s string) string {
	s = strings.TrimLeft(s, "\r\n")
	s = strings.TrimLeft(s, "\r")
	s = strings.TrimLeft(s, "\n")
	s = strings.TrimRight(s, "\r\n")
	s = strings.TrimRight(s, "\n")
	s = strings.TrimRight(s, "\r")
	return s
}

func TestCRLF(t *testing.T) {
	message := `hello world`
	longest := 7
	format := fmt.Sprintf(`%%%ds | `, longest)
	sut := CreateMainLogger(`name`, longest, format, true, false)

	// Not a terminal: no carriage returns, which would litter pipes and CI
	// logs. A terminal gets "\r" + label + line + "\r\n".
	expected := fmt.Sprintf("   name | %s\n", message)

	out := captureOutput(func() {
		sut.WriteLine(message)
	}, t)
	if out != expected {
		t.Logf("Expected : %q", expected)
		t.Logf("Got      : %q", out)
		t.Errorf("Error CRLF WriteLine")
	}
}

func TestWriteLinef(t *testing.T) {

	message := `hello world`
	expected := fmt.Sprintf("   name | %s\n", message)
	longest := 7
	format := fmt.Sprintf(`%%%ds | `, longest)
	sut := &clogger{idx: ci, proc: `name`, longest: longest, format: format, level: LogLevelDebug, colors: false}

	world := `world`

	var written int
	var err error
	out := captureOutput(func() {
		written, err = sut.WriteLinef(`hello %s`, world)
	}, t)
	if noCR(out) != noCR(expected) {
		t.Errorf("Expected output '%s', got '%s'", expected, out)
	}
	if written != len(message) {
		t.Errorf("Expected written '%d', got '%d'", len(message), written)
	}
	if err != nil {
		t.Errorf("Expected no error but got %v", err)
	}
}

func salt() string {
	i := mr.Int()
	return strconv.Itoa(i)
}
func TestWrite(t *testing.T) {

	message := fmt.Sprintf(`test-%s`, salt())
	expected := fmt.Sprintf("   test | %s\n", message)
	longest := 7
	format := fmt.Sprintf(`%%%ds | `, longest)
	sut := &clogger{idx: ci, proc: `test`, longest: longest, format: format, level: LogLevelDebug, colors: false}

	var written int
	var err error
	out := captureOutput(func() {
		written, err = sut.Write([]byte(message))
	}, t)
	if noCR(out) != noCR(expected) {
		t.Errorf("Expected output '%s', got '%s'", expected, out)
	}
	if written != len(message) {
		t.Errorf("Expected written '%d', got '%d'", len(message), written)
	}
	if err != nil {
		t.Errorf("Expected no error but got %v", err)
	}
}

func TestLogDebug(t *testing.T) {

	longest := 7
	format := fmt.Sprintf(`%%%ds | `, longest)
	sut := &clogger{idx: ci, proc: `name`, longest: longest, format: format, level: LogLevelInfo, colors: false}

	world := `world`

	var written int
	var err error
	out := captureOutput(func() {
		written, err = sut.Debugf(`hello %s`, world)
	}, t)
	if out != `` {
		t.Errorf("Expected no output, got '%s'", out)
	}
	if written != 0 {
		t.Errorf("Expected written '0', got '%d'", written)
	}
	if err != nil {
		t.Errorf("Expected no error but got %v", err)
	}
}

func TestDebug(t *testing.T) {
	longest := 7
	format := fmt.Sprintf(`%%%ds | `, longest)

	// Test with debug enabled.
	sut := &clogger{idx: ci, proc: `test`, longest: longest, format: format, level: LogLevelDebug, colors: false}
	message := `debug message`

	var written int
	var err error
	expected := fmt.Sprintf("   test | %s\n", message)
	out := captureOutput(func() {
		written, err = sut.Debug(message)
	}, t)

	if noCR(out) != noCR(expected) {
		t.Errorf("Expected output '%s', got '%s'", expected, out)
	}
	if written != len(message) {
		t.Errorf("Expected written '%d', got '%d'", len(message), written)
	}
	if err != nil {
		t.Errorf("Expected no error but got %v", err)
	}

	// Test with debug disabled.
	sut2 := &clogger{idx: ci, proc: `test2`, longest: longest, format: format, level: LogLevelInfo, colors: false}
	out2 := captureOutput(func() {
		written, err = sut2.Debug(message)
	}, t)

	if out2 != `` {
		t.Errorf("Expected no output when debug is false, got '%s'", out2)
	}
	if written != 0 {
		t.Errorf("Expected written '0' when debug is false, got '%d'", written)
	}
	if err != nil {
		t.Errorf("Expected no error but got %v", err)
	}
}

func TestResetColor(t *testing.T) {
	// ResetColor calls an external function, but we can verify that it doesn't cause a panic.
	// We can't directly check the output because it modifies terminal colors.
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("ResetColor caused a panic: %v", r)
		}
	}()

	ResetColor()
	// If we get here without a panic, the test has passed.
}

// TestWriteConcurrentNewlineRace verifies that Write's trailing "\r\n" is emitted
// atomically with its content. Before the fix the print was outside the mutex,
// so goroutines could interleave their newlines with another goroutine's content.
// Run with -race to surface the synchronisation issue.
func TestWriteConcurrentNewlineRace(t *testing.T) {
	const goroutines = 50
	longest := 4
	format := fmt.Sprintf(`%%%ds | `, longest)

	var wg sync.WaitGroup
	wg.Add(goroutines)

	out := captureOutput(func() {
		for i := 0; i < goroutines; i++ {
			go func(i int) {
				defer wg.Done()
				l := &clogger{
					idx:     0,
					proc:    fmt.Sprintf("%04d", i),
					longest: longest,
					format:  format,
					colors:  false,
				}
				// no trailing newline – triggers the unsynchronised fmt.Print("\r\n")
				l.Write([]byte("data"))
			}(i)
		}
		wg.Wait()
	}, t)

	// Every logical line must end with a newline.
	// Split on "\n" and verify each non-empty segment contains the separator " | ".
	lines := strings.Split(out, "\n")
	for _, line := range lines {
		if line == "" {
			continue
		}
		if !strings.Contains(line, " | ") {
			t.Errorf("line %q lacks \" | \" separator – newline was not emitted atomically with content", line)
		}
	}
}

func TestCreateMainLoggerConcurrentRace(t *testing.T) {
	const n = 50
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			CreateMainLogger("proc", 10, "%s | ", false, false)
		}()
	}
	wg.Wait()
}

// --- Bug-demonstration tests --------------------------------------------------
// Each test below is expected to FAIL on the current implementation.
// It documents a known defect and will pass once the defect is fixed.

// TestWriteCarriageReturnPassesThrough demonstrates that a \r inside process
// output is forwarded as-is by Write. In a real terminal the cursor jumps to
// column 0, so subsequent characters overwrite the label prefix.
func TestWriteCarriageReturnPassesThrough(t *testing.T) {
	longest := 4
	format := fmt.Sprintf(`%%%ds | `, longest)
	sut := &clogger{idx: 0, proc: "test", longest: longest, format: format, level: LogLevelDebug, colors: false}

	out := captureOutput(func() {
		sut.Write([]byte("before\rafter\n"))
	}, t)

	sep := " | "
	sepIdx := strings.Index(out, sep)
	if sepIdx < 0 {
		t.Fatalf("separator %q not found in output %q", sep, out)
	}
	content := strings.TrimRight(out[sepIdx+len(sep):], "\r\n")
	if strings.ContainsRune(content, '\r') {
		t.Errorf("bug: content %q contains \\r; in a real terminal this overwrites the label prefix", content)
	}
}

// TestWriteLineCarriageReturnPassesThrough is the same bug via WriteLine.
func TestWriteLineCarriageReturnPassesThrough(t *testing.T) {
	longest := 4
	format := fmt.Sprintf(`%%%ds | `, longest)
	sut := &clogger{idx: 0, proc: "test", longest: longest, format: format, level: LogLevelDebug, colors: false}

	out := captureOutput(func() {
		sut.WriteLine("before\rafter")
	}, t)

	sep := " | "
	sepIdx := strings.Index(out, sep)
	if sepIdx < 0 {
		t.Fatalf("separator %q not found in output %q", sep, out)
	}
	// Strip the trailing \r\n added by the logger before checking for mid-content \r.
	content := strings.TrimRight(out[sepIdx+len(sep):], "\r\n")
	if strings.ContainsRune(content, '\r') {
		t.Errorf("bug: content %q contains \\r; in a real terminal this overwrites the label prefix", content)
	}
}

// TestWriteDestructiveAnsiPassesThrough demonstrates that ANSI sequences that
// clear the screen or switch to the alternate buffer are forwarded as-is,
// destroying all visible terminal output.
// NOTE: this test was written when the bug existed; it now documents correct behaviour.
func TestWriteDestructiveAnsiPassesThrough(t *testing.T) {
	longest := 4
	format := fmt.Sprintf(`%%%ds | `, longest)
	sut := &clogger{idx: 0, proc: "test", longest: longest, format: format, level: LogLevelDebug, colors: false}

	clearScreen := "\x1b[2J\x1b[H"
	out := captureOutput(func() {
		sut.Write([]byte(clearScreen + "content\n"))
	}, t)

	if strings.Contains(out, "\x1b[2J") {
		t.Errorf("bug: destructive ANSI sequence %q forwarded to terminal as-is", clearScreen)
	}
}

// TestWriteBlankLinesDropped documents that bare \n lines in process output are
// intentionally discarded. In a multiplexed stream a label-less blank line is
// visually ambiguous (which process emitted it?), so dropping them is correct.
func TestWriteBlankLinesDropped(t *testing.T) {
	longest := 4
	format := fmt.Sprintf(`%%%ds | `, longest)
	sut := &clogger{idx: 0, proc: "test", longest: longest, format: format, level: LogLevelDebug, colors: false}

	out := captureOutput(func() {
		sut.Write([]byte("line1\n\nline2\n"))
	}, t)

	// Both content lines must appear; no bare blank line between them.
	if !strings.Contains(out, "test | line1") || !strings.Contains(out, "test | line2") {
		t.Errorf("expected both content lines in output, got %q", out)
	}
	if strings.Contains(out, "\n\n") {
		t.Errorf("blank lines from process output should be dropped in multiplexed stream, got %q", out)
	}
}

// TestWriteCursorUpStripped verifies that cursor-up sequences (\x1b[nA) emitted
// by a child process are stripped. In a multiplexed stream they would move the
// cursor into output belonging to other units, overwriting arbitrary lines.
func TestWriteCursorUpStripped(t *testing.T) {
	longest := 4
	format := fmt.Sprintf(`%%%ds | `, longest)
	sut := &clogger{idx: 0, proc: "test", longest: longest, format: format, level: LogLevelDebug, colors: false}

	out := captureOutput(func() {
		sut.Write([]byte("\x1b[50AUpward shift\n"))
	}, t)

	if strings.Contains(out, "\x1b[50A") {
		t.Errorf("cursor-up sequence \\x1b[50A was not stripped from output: %q", out)
	}
	if !strings.Contains(out, "Upward shift") {
		t.Errorf("text after cursor-up sequence should be preserved, got: %q", out)
	}
}

// --- Correctness tests for the new color-cycling behaviour -------------------

// TestColorPaletteCycling verifies that units beyond len(labelColors) receive
// bold=true and that the cycle repeats correctly on the third pass.
func TestColorPaletteCycling(t *testing.T) {
	mutex.Lock()
	savedCi := ci
	ci = 0
	mutex.Unlock()
	defer func() {
		mutex.Lock()
		ci = savedCi
		mutex.Unlock()
	}()

	n := len(labelColors)

	for i := 0; i < n; i++ {
		l := CreateMainLogger("p", 1, "%s", false, false).(*clogger)
		if l.bold {
			t.Errorf("unit %d (first cycle): want bold=false, got bold=true", i)
		}
		if l.idx != i {
			t.Errorf("unit %d (first cycle): want idx=%d, got %d", i, i, l.idx)
		}
	}

	for i := 0; i < n; i++ {
		l := CreateMainLogger("p", 1, "%s", false, false).(*clogger)
		if !l.bold {
			t.Errorf("unit %d (second cycle): want bold=true, got bold=false", n+i)
		}
		if l.idx != i {
			t.Errorf("unit %d (second cycle): want idx=%d, got %d", n+i, i, l.idx)
		}
	}

	l := CreateMainLogger("p", 1, "%s", false, false).(*clogger)
	if l.bold {
		t.Errorf("unit %d (third cycle): want bold=false, got bold=true", 2*n)
	}
}

// --- Fine bug-demonstration tests --------------------------------------------

func TestCreateProcessLogger(t *testing.T) {
	// Test createProcessLogger.
	logger := createProcessLogger("testproc", 10, LoggerConfig{
		Debug: true,
		Color: false,
	})

	if logger == nil {
		t.Error("createProcessLogger should return a non-nil logger")
	}

	// Verify that the logger works.
	message := "test message"
	expected := fmt.Sprintf("  testproc | %s\n", message)
	out := captureOutput(func() {
		logger.WriteLine(message)
	}, t)

	if noCR(out) != noCR(expected) {
		t.Errorf("Expected output '%s', got '%s'", expected, out)
	}

	// Test with an empty proc.
	logger2 := createProcessLogger("", 5, LoggerConfig{
		Debug: false,
		Color: true,
	})

	if logger2 == nil {
		t.Error("createProcessLogger should return a non-nil logger even with empty proc")
	}

	// Verify that nothing is written when debug is false.
	out2 := captureOutput(func() {
		logger2.Debug("should not appear")
	}, t)

	if out2 != "" {
		t.Errorf("Expected no output when debug is false, got '%s'", out2)
	}
}
