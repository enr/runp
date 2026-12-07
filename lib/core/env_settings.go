package core

import (
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sync"

	"github.com/enr/go-files/files"
	"github.com/mitchellh/go-homedir"
	yaml "gopkg.in/yaml.v3"
)

// EnvironmentSettings represents settings for the current box.
type EnvironmentSettings struct {
	ContainerRunnerExe string `yaml:"container_runner"`
}

// LoadEnvironmentSettings loads and returns the environment settings from ~/.runp/settings.yaml.
func LoadEnvironmentSettings() *EnvironmentSettings {
	return loadEnvironmentSettings()
}

// defaultContainerRunner is docker, or podman when podman is installed and
// docker is not. It is computed once per run.
var defaultContainerRunner = sync.OnceValue(func() string {
	return pickContainerRunner(exec.LookPath)
})

func pickContainerRunner(lookPath func(string) (string, error)) string {
	if _, err := lookPath("docker"); err != nil {
		if _, err := lookPath("podman"); err == nil {
			return "podman"
		}
	}
	return "docker"
}

func loadEnvironmentSettings() *EnvironmentSettings {
	var es = &EnvironmentSettings{
		ContainerRunnerExe: defaultContainerRunner(),
	}
	esPath, err := environmentSettingsPath()
	if err != nil {
		ui.WriteLinef("Failed to resolve environment settings path: %v", err)
		return es
	}
	if !files.Exists(esPath) {
		ui.Debugf("Environment settings file not found: %s, using defaults", esPath)
		return es
	}
	if !files.IsRegular(esPath) {
		ui.WriteLinef("Invalid environment settings file: %s", esPath)
		return es
	}
	ui.Debugf("Loading environment settings from file: %s", esPath)
	f, err := os.ReadFile(esPath)
	if err != nil {
		ui.WriteLinef("Failed to load environment settings file %s: %v", esPath, err)
		return es
	}
	return settingsFromBytes(f, es)
}

func settingsFromBytes(f []byte, es *EnvironmentSettings) *EnvironmentSettings {
	// Decode into the struct, not into the pointer: a null document would
	// otherwise set es to nil.
	if err := yaml.Unmarshal(f, es); err != nil {
		ui.WriteLinef("Failed to parse environment settings file: %v", err)
		return es
	}
	ui.Debugf("Using environment settings: %+v", es)
	return es
}

func environmentSettingsPath() (string, error) {
	home, err := homedir.Dir()
	if err != nil {
		return "", err
	}
	return filepath.FromSlash(path.Join(home, `.runp`, `settings.yaml`)), nil
}
