package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Shell execution surface (DSN: native bash tool).
//
// Contract: the command runs with the agent's working scope as its working
// directory. Scope confinement is a convenience boundary, not a security
// boundary — a shell can still address absolute paths, so callers MUST treat
// the absolute command blacklist below as the only hard prohibition.
const (
	// DefaultShellTimeout bounds a command that the caller did not bound.
	DefaultShellTimeout = 120 * time.Second
	// MaxShellTimeout is the hard ceiling for a single command.
	MaxShellTimeout = 600 * time.Second
	// maxShellStreamBytes caps each captured stream independently.
	maxShellStreamBytes = 64 * 1024
)

// ShellResult is the outcome of one command.
type ShellResult struct {
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	ExitCode   int    `json:"exit_code"`
	DurationMS int64  `json:"duration_ms"`
	TimedOut   bool   `json:"timed_out,omitzero"`
	Truncated  bool   `json:"truncated,omitzero"`
	Cwd        string `json:"cwd"`
	Command    string `json:"command"`
}

// ShellRunner executes one shell command inside an already resolved working
// directory. It exists so the executor can be tested without an Engine.
type ShellRunner struct {
	// Shell is the interpreter binary; defaults to /bin/bash.
	Shell string
	// Env is the parent environment; nil means os.Environ().
	Env []string
	// Now is injectable for tests.
	Now func() time.Time
}

// NewShellRunner returns a runner with production defaults.
func NewShellRunner() *ShellRunner {
	return &ShellRunner{Shell: "/bin/bash", Now: time.Now}
}

// Run executes command with cwd as the working directory and the given
// timeout. A non-zero exit status is NOT an error: it is reported in
// ShellResult.ExitCode so the model can read the output and react.
func (r *ShellRunner) Run(ctx context.Context, command, cwd string, timeout time.Duration) (*ShellResult, error) {
	if strings.TrimSpace(command) == "" {
		return nil, errors.New("command is required")
	}
	if reason, hit := IsAbsoluteCommandBlacklist(command); hit {
		return nil, fmt.Errorf("command rejected by absolute blacklist: %s", reason)
	}
	if timeout <= 0 {
		timeout = DefaultShellTimeout
	}
	timeout = min(timeout, MaxShellTimeout)

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	shell := r.Shell
	if shell == "" {
		shell = "/bin/bash"
	}
	cmd := exec.CommandContext(runCtx, shell, "-c", command)
	cmd.Dir = cwd
	cmd.Env = r.env()
	// Isolate the child into its own process group so a timeout kills the
	// whole tree, not just the interpreter.
	setProcessGroup(cmd)

	stdout := &cappedBuffer{limit: maxShellStreamBytes}
	stderr := &cappedBuffer{limit: maxShellStreamBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	started := r.now()
	err := cmd.Start()
	if err != nil {
		return nil, fmt.Errorf("start shell: %w", err)
	}
	waitErr := cmd.Wait()
	elapsed := r.now().Sub(started)

	res := &ShellResult{
		Stdout:     stdout.String(),
		Stderr:     stderr.String(),
		ExitCode:   0,
		DurationMS: elapsed.Milliseconds(),
		Truncated:  stdout.truncated() || stderr.truncated(),
		Cwd:        cwd,
		Command:    command,
	}

	if runCtx.Err() == context.DeadlineExceeded {
		res.TimedOut = true
		res.ExitCode = -1
		return res, nil
	}
	if waitErr != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](waitErr); ok {
			res.ExitCode = exitErr.ExitCode()
			return res, nil
		}
		return nil, fmt.Errorf("run shell: %w", waitErr)
	}
	return res, nil
}

func (r *ShellRunner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// env returns the child environment with credential-shaped variables removed.
func (r *ShellRunner) env() []string {
	parent := r.Env
	if parent == nil {
		parent = os.Environ()
	}
	out := make([]string, 0, len(parent))
	for _, kv := range parent {
		name, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if isSecretEnvName(name) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// isSecretEnvName reports whether an environment variable looks like a
// credential. Shell commands inherit the server process environment, so
// anything key-shaped is withheld from the child by default.
func isSecretEnvName(name string) bool {
	up := strings.ToUpper(name)
	for _, marker := range []string{"KEY", "TOKEN", "SECRET", "PASSWORD", "CREDENTIAL"} {
		if strings.Contains(up, marker) {
			return true
		}
	}
	return false
}

// cappedBuffer keeps at most limit bytes and records that it dropped data.
type cappedBuffer struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	limit   int
	dropped bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	room := b.limit - b.buf.Len()
	if room <= 0 {
		b.dropped = true
		return len(p), nil
	}
	if len(p) > room {
		b.buf.Write(p[:room])
		b.dropped = true
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *cappedBuffer) truncated() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.dropped
}

// RunShell runs command in the agent's working scope. cwdRel optionally
// narrows the working directory to a subdirectory of that scope; absolute
// paths and ".." escapes are rejected by ResolveScopedPath.
//
// This is the single production entry point used by the corpit_run_shell MCP
// tool.
func (e *Engine) RunShell(ctx context.Context, agentID, command, cwdRel string, timeoutSec int) (*ShellResult, error) {
	scopeDir, err := e.ResolveAgentScopeDir(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("resolve working scope: %w", err)
	}
	cwd := scopeDir
	if strings.TrimSpace(cwdRel) != "" {
		cwd, err = ResolveScopedPath(scopeDir, cwdRel)
		if err != nil {
			return nil, err
		}
		fi, statErr := os.Stat(cwd)
		if statErr != nil {
			return nil, fmt.Errorf("cwd does not exist: %s", cwdRel)
		}
		if !fi.IsDir() {
			return nil, fmt.Errorf("cwd is not a directory: %s", cwdRel)
		}
	}
	timeout := DefaultShellTimeout
	if timeoutSec > 0 {
		timeout = time.Duration(timeoutSec) * time.Second
	}
	if e.ShellRunner == nil {
		e.ShellRunner = NewShellRunner()
	}
	// The scope directory is created on demand: a fresh agent workspace may
	// not exist yet, and a missing cwd surfaces as a misleading
	// "fork/exec: no such file or directory".
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		return nil, fmt.Errorf("create cwd: %w", err)
	}
	return e.ShellRunner.Run(ctx, command, cwd, timeout)
}
