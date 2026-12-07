package core

import (
	"errors"
	"strings"
	"testing"
)

func TestClosestMatch(t *testing.T) {
	candidates := []string{"up", "list", "ls", "status", "validate", "reload"}
	cases := map[string]string{
		"lst":      "list",
		"statsu":   "status",
		"vlaidate": "validate",
		"reloda":   "reload",
		"xyz":      "",
		"list":     "",
	}
	for in, want := range cases {
		if got := ClosestMatch(in, candidates); got != want {
			t.Errorf("ClosestMatch(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFriendlyLoadError(t *testing.T) {
	err := errors.New("yaml: unmarshal errors:\n  line 7: field hots not found in type core.RunpUnit\n  line 9: field comand not found in type core.HostProcess")
	got := FriendlyLoadError(err)
	for _, want := range []string{
		`line 7: unknown key "hots" in unit (did you mean "host"?)`,
		`line 9: unknown key "comand" in host (did you mean "command"?)`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "core.") {
		t.Errorf("Go type names leak into the message:\n%s", got)
	}
}

func TestYAMLKeysCoverUnitSections(t *testing.T) {
	keys := strings.Join(yamlKeysByType["RunpUnit"], " ")
	for _, k := range []string{"host", "container", "ssh_tunnel", "depends_on", "stop_timeout", "env_file", "ready"} {
		if !strings.Contains(" "+keys+" ", " "+k+" ") {
			t.Errorf("unit key %q not collected: %s", k, keys)
		}
	}
}
