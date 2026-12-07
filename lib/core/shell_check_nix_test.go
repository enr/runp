//go:build darwin || freebsd || linux || netbsd || openbsd
// +build darwin freebsd linux netbsd openbsd

package core

import (
	"strings"
	"testing"
)

// Without bash in PATH, a host unit using the default shell fails with an
// explanation and the fix, not with a bare "executable file not found".
func TestResolveShellExplainsMissingBash(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	p := &HostProcess{CommandLine: "echo hi", id: "web"}
	_, _, err := p.resolveShell()
	if err == nil {
		t.Fatal("expected an error without bash in PATH")
	}
	for _, want := range []string{"bash not found", "shell.path"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	// An explicit shell is not checked here: the user chose it.
	p.Shell = Shell{Path: "/bin/sh", Args: []string{"-c"}}
	if _, _, err := p.resolveShell(); err != nil {
		t.Errorf("explicit shell: unexpected error %v", err)
	}
}
