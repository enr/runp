package main

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/urfave/cli/v2"
)

// starterRunpfile is written by runp init. It must stay valid: runp up runs
// it as is (the container unit is commented out, so that no container engine
// is needed to try it).
const starterRunpfile = `# Runpfile: the processes of your development environment.
# Docs: https://enr.github.io/runp/
#
#   runp up          start every unit (Ctrl-C stops them all)
#   runp ls          list the units
#   runp validate    check this file
name: my-project
description: Development environment

# Variables, usable as {{vars name}} and overridable with --var name=value.
vars:
  greeting: hello

units:
  # A process running on this machine.
  web:
    description: Example web server
    host:
      command: echo "{{vars greeting}} from web" && sleep 5
      # workdir: backend
      env:
        # Inherit PATH to find the tools you use (node, python, ...).
        PATH: $PATH
    # Dependents of this unit start once its output contains "web".
    ready:
      output: web
      timeout: 30s

  # A process that starts once web is ready.
  worker:
    description: Example background job
    depends_on: [web]
    host:
      command: echo "worker started after web"

  # A container (needs docker or podman):
  # db:
  #   container:
  #     image: docker.io/library/postgres:16
  #     ports:
  #       - "5432:5432"
  #     env:
  #       POSTGRES_PASSWORD: dev
`

func doInit(c *cli.Context) error {
	path := c.String("file")
	if _, err := os.Stat(path); err == nil && !c.Bool("force") {
		return exitErrorf(exitCodeArg, "%s already exists\n  → Use --force to overwrite it, or --file to choose another path", path)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return exitErrorf(exitCodeArg, "Cannot check %s: %v", path, err)
	}
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return exitErrorf(exitCodeArg, "Cannot create directory %s: %v", dir, err)
		}
	}
	if err := os.WriteFile(path, []byte(starterRunpfile), 0644); err != nil {
		return exitErrorf(exitCodeArg, "Cannot write %s: %v", path, err)
	}
	ui.WriteLinef("Created %s", path)
	ui.WriteLinef("Next: edit it, then run `runp up`%s", fileHint(path))
	return nil
}

// fileHint returns " -f <path>" when path is not the default Runpfile.
func fileHint(path string) string {
	if path == configFileBaseName {
		return ""
	}
	return " -f " + path
}
