package core

import (
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sync"
	"time"
)

// Shell represents the shell used to invoke command.
type Shell struct {
	Path string
	Args []string
}

// HostProcess implements RunpProcess.
type HostProcess struct {
	// command line
	CommandLine string `yaml:"command"`
	// executable
	Executable string
	Args       []string
	Shell      Shell
	// generic
	WorkingDir string `yaml:"workdir"`
	Env        map[string]string
	Await      AwaitCondition

	id string
	// mu guards cmd, written when the unit starts and read on shutdown.
	mu                  sync.Mutex
	cmd                 *ExecCommandWrapper
	vars                map[string]string
	preconditions       Preconditions
	secretKey           string
	stopTimeout         string
	pidDir              string
	startedPid          int
	environmentSettings *EnvironmentSettings
	// envFiles are the unit's env_file entries, relative to envFileRoot.
	envFiles    EnvFiles
	envFileRoot string
}

// PreStart implements RunpProcess. No-op for host processes.
func (p *HostProcess) PreStart() error {
	return nil
}

// OnStarted writes a PID file when a PID directory is configured.
func (p *HostProcess) OnStarted(pid int) {
	p.startedPid = pid
	if p.pidDir != "" && pid > 0 {
		if err := WritePIDFile(p.pidDir, p.id, pid); err != nil {
			ui.Debugf("Failed to write PID file for unit %s: %v", p.id, err)
		}
	}
}

// PostStop removes the PID file written by OnStarted, unless it has since
// been replaced by another instance of the unit (e.g. by runp reload).
func (p *HostProcess) PostStop() {
	if p.pidDir != "" && p.startedPid > 0 {
		removePIDFileIfOwned(p.pidDir, p.id, p.startedPid)
	}
}

// ID for the sub process
func (p *HostProcess) ID() string {
	return p.id
}

// SetID for the sub process
func (p *HostProcess) SetID(id string) {
	p.id = id
}

// SetPreconditions set preconditions.
func (p *HostProcess) SetPreconditions(preconditions Preconditions) {
	p.preconditions = preconditions
}

// VerifyPreconditions check if process can be started
func (p *HostProcess) VerifyPreconditions() PreconditionVerifyResult {
	return p.preconditions.Verify()
}

// StopTimeout duration to wait to force kill process
func (p *HostProcess) StopTimeout() time.Duration {
	if p.stopTimeout != "" {
		d, err := time.ParseDuration(p.stopTimeout)
		if err != nil {
			return time.Duration(5) * time.Second
		}
		return d
	}
	return time.Duration(5) * time.Second
}

// StartCommand returns the command starting the process.
func (p *HostProcess) StartCommand() (RunpCommand, error) {
	var cmd *exec.Cmd
	var err error
	if p.Executable != "" {
		cmd, err = p.buildCmdExecutable()
	} else {
		cmd, err = p.buildCmdCommandline()
	}
	if err != nil {
		return nil, err
	}
	cmd.Dir = p.resolveWorkingDir()
	if cmd.Dir != "" {
		if fi, err := os.Stat(cmd.Dir); err != nil || !fi.IsDir() {
			return nil, fmt.Errorf("working directory for process %s does not exist or is not a directory: %s", p.ID(), cmd.Dir)
		}
	}
	// Configure process attributes for proper signal handling
	configureProcessAttributes(cmd)
	wrapper := &ExecCommandWrapper{cmd: cmd}
	p.mu.Lock()
	p.cmd = wrapper
	p.mu.Unlock()
	return wrapper, nil
}

// StopCommand returns the command stopping the process.
func (p *HostProcess) StopCommand() (RunpCommand, error) {
	p.mu.Lock()
	wrapper := p.cmd
	p.mu.Unlock()
	if wrapper == nil {
		return &ExecCommandStopper{id: p.id, timeout: p.StopTimeout()}, nil
	}
	return &ExecCommandStopper{
		id:      p.id,
		wrapper: wrapper,
		timeout: p.StopTimeout(),
	}, nil
}

// Dir for the sub process
func (p *HostProcess) Dir() string {
	return p.WorkingDir
}

// SetDir for the sub process
func (p *HostProcess) SetDir(wd string) {
	p.WorkingDir = wd
}

// String representation of process
func (p *HostProcess) String() string {
	return fmt.Sprintf("%T{id=%s}", p, p.ID())
}

func (p *HostProcess) buildCmdExecutable() (*exec.Cmd, error) {
	cliPreprocessor := newCliPreprocessor(p.vars)
	exe := cliPreprocessor.process(p.Executable)
	p1, err := exec.LookPath(exe)
	if err != nil {
		ui.Debugf("Executable '%s' not found in PATH", exe)
		resolvedWorkingDir := p.resolveWorkingDir()
		m := filepath.FromSlash(path.Join(resolvedWorkingDir, exe))
		p2, err := exec.LookPath(m)
		if err != nil {
			return nil, fmt.Errorf("executable for process %s not found (tried: %s, %s): %w", p.ID(), exe, m, err)
		}
		exe = p2
	} else {
		exe = p1
	}
	ui.Debugf("Resolved executable path: %s", exe)
	env, err := p.environment()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, cliPreprocessor.processArgs(p.Args)...)
	cmd.Env = env
	return cmd, nil
}

func (p *HostProcess) buildCmdCommandline() (*exec.Cmd, error) {
	// if commandline, use shell
	exe, args, err := p.resolveShell()
	if err != nil {
		return nil, err
	}
	ui.Debugf("Process %s will be started with variables: %v", p.ID(), p.vars)
	ui.Debugf("Process %s will be started using shell: %s %q", p.ID(), exe, args)
	env, err := p.environment()
	if err != nil {
		return nil, err
	}
	cliPreprocessor := newCliPreprocessor(p.vars)
	cmd := exec.Command(exe, cliPreprocessor.processArgs(args)...)
	cmd.Env = env
	return cmd, nil
}

func (p *HostProcess) resolveShell() (string, []string, error) {
	shellCommand := p.CommandLine
	shell := defaultShell()
	if p.Shell.Path != "" {
		// The args are expanded with the command line by the caller.
		shell = Shell{Path: newCliPreprocessor(p.vars).process(p.Shell.Path), Args: p.Shell.Args}
	} else if _, err := exec.LookPath(shell.Path); err != nil {
		// Minimal images (e.g. Alpine) often have no bash: say so plainly
		// instead of failing with a bare "executable file not found".
		return "", nil, fmt.Errorf("unit %s: %s not found in PATH: command is run with %q by default; install it, or set shell.path on the unit (e.g. shell: {path: /bin/sh, args: [-c]})", p.ID(), shell.Path, shell.Path)
	}
	return shell.Path, append(shell.Args, shellCommand), nil
}

// resolveEnvironment returns the env block of the process with its values
// resolved, ignoring the unit's env_file.
func (p *HostProcess) resolveEnvironment() []string {
	return envAsArray(p.resolveEnvBlock(newCliPreprocessor(p.vars), nil))
}

// environment returns the environment of the process: the variables of the
// unit's env_file (later files win), overridden by the env block, whose
// values can reference the env_file variables as ${NAME}.
func (p *HostProcess) environment() ([]string, error) {
	pre := newCliPreprocessor(p.vars)
	fileEnv, err := loadEnvFiles(p.envFiles, p.envFileRoot, pre)
	if err != nil {
		return nil, fmt.Errorf("unit %s: %w", p.ID(), err)
	}
	env := map[string]string{}
	for k, v := range fileEnv {
		env[k] = v
	}
	for k, v := range p.resolveEnvBlock(pre, fileEnv) {
		env[k] = v
	}
	return envAsArray(env), nil
}

func (p *HostProcess) resolveEnvBlock(pre *cliPreprocessor, fileEnv map[string]string) map[string]string {
	processedEnv := map[string]string{}
	for k, v := range p.Env {
		processedEnv[k] = resolveEnvValueWith(pre, v, fileEnv)
	}
	return processedEnv
}

func (p *HostProcess) resolveWorkingDir() string {
	if p.WorkingDir == "" {
		return ""
	}
	cliPreprocessor := newCliPreprocessor(p.vars)
	return cliPreprocessor.process(p.WorkingDir)
}

// ShouldWait returns if the process has await set.
func (p *HostProcess) ShouldWait() bool {
	return (p.Await.Timeout != "")
}

// AwaitResource returns the await resource.
func (p *HostProcess) AwaitResource() string {
	return newCliPreprocessor(p.vars).process(p.Await.Resource)
}

// AwaitTimeout returns the await timeout.
func (p *HostProcess) AwaitTimeout() string {
	return newCliPreprocessor(p.vars).process(p.Await.Timeout)
}

// IsStartable always true.
func (p *HostProcess) IsStartable() (bool, error) {
	return true, nil
}
