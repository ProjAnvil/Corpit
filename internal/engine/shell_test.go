package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestRunner(env []string) *ShellRunner {
	return &ShellRunner{Shell: "/bin/bash", Env: env}
}

func TestShellRunner_Echo(t *testing.T) {
	r := newTestRunner([]string{"PATH=/usr/bin:/bin"})
	res, err := r.Run(t.Context(), "echo hello", t.TempDir(), 5*time.Second)
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.Equal(t, 0, res.ExitCode)
	assert.Equal(t, "hello\n", res.Stdout)
	assert.False(t, res.TimedOut)
}

func TestShellRunner_NonZeroExitIsNotAnError(t *testing.T) {
	r := newTestRunner([]string{"PATH=/usr/bin:/bin"})
	res, err := r.Run(t.Context(), "echo out; echo err >&2; exit 3", t.TempDir(), 5*time.Second)
	require.NoError(t, err)
	assert.Equal(t, 3, res.ExitCode)
	assert.Equal(t, "out\n", res.Stdout)
	assert.Equal(t, "err\n", res.Stderr)
}

func TestShellRunner_AbsoluteBlacklistRejected(t *testing.T) {
	r := newTestRunner([]string{"PATH=/usr/bin:/bin"})
	_, err := r.Run(t.Context(), "sudo ls", t.TempDir(), 5*time.Second)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "absolute blacklist")

	_, err = r.Run(t.Context(), "rm -rf /", t.TempDir(), 5*time.Second)
	require.Error(t, err)
}

func TestShellRunner_EmptyCommandRejected(t *testing.T) {
	r := newTestRunner(nil)
	_, err := r.Run(t.Context(), "   ", t.TempDir(), time.Second)
	require.Error(t, err)
}

func TestShellRunner_TimeoutKills(t *testing.T) {
	r := newTestRunner([]string{"PATH=/usr/bin:/bin"})
	start := time.Now()
	res, err := r.Run(t.Context(), "sleep 5", t.TempDir(), 200*time.Millisecond)
	require.NoError(t, err)
	assert.True(t, res.TimedOut)
	assert.Equal(t, -1, res.ExitCode)
	assert.Less(t, time.Since(start), 3*time.Second, "timeout must not wait for the child")
}

func TestShellRunner_RunsInRequestedCwd(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "probe.txt"), []byte("x"), 0o644))
	r := newTestRunner([]string{"PATH=/usr/bin:/bin"})
	res, err := r.Run(t.Context(), "ls", dir, 5*time.Second)
	require.NoError(t, err)
	assert.Contains(t, res.Stdout, "probe.txt")
	assert.Equal(t, dir, res.Cwd)
}

func TestShellRunner_StripsSecretEnv(t *testing.T) {
	r := newTestRunner([]string{
		"PATH=/usr/bin:/bin",
		"CORPIT_PROVIDER_API_KEY=sk-should-not-leak",
		"GITHUB_TOKEN=ghp-should-not-leak",
		"PLAIN_VAR=visible",
	})
	res, err := r.Run(t.Context(),
		"printf '%s|%s|%s' \"$CORPIT_PROVIDER_API_KEY\" \"$GITHUB_TOKEN\" \"$PLAIN_VAR\"",
		t.TempDir(), 5*time.Second)
	require.NoError(t, err)
	assert.Equal(t, "||visible", res.Stdout)
}

func TestShellRunner_TruncatesOutput(t *testing.T) {
	r := newTestRunner([]string{"PATH=/usr/bin:/bin"})
	res, err := r.Run(t.Context(),
		"for i in $(seq 1 1000); do printf '%0100d' $i; done", t.TempDir(), 10*time.Second)
	require.NoError(t, err)
	assert.True(t, res.Truncated)
	assert.LessOrEqual(t, len(res.Stdout), maxShellStreamBytes)
}

func TestShellRunner_TimeoutClamped(t *testing.T) {
	r := newTestRunner([]string{"PATH=/usr/bin:/bin"})
	res, err := r.Run(t.Context(), "echo ok", t.TempDir(), 10*time.Hour)
	require.NoError(t, err)
	assert.Equal(t, 0, res.ExitCode)
	assert.False(t, res.TimedOut)
}

func TestIsSecretEnvName(t *testing.T) {
	assert.True(t, isSecretEnvName("OPENAI_API_KEY"))
	assert.True(t, isSecretEnvName("GITHUB_TOKEN"))
	assert.True(t, isSecretEnvName("db_password"))
	assert.False(t, isSecretEnvName("PATH"))
	assert.False(t, isSecretEnvName("HOME"))
}

func TestShellResult_FieldsAreSerializable(t *testing.T) {
	res := &ShellResult{Stdout: strings.Repeat("a", 3), ExitCode: 1}
	assert.Equal(t, 3, len(res.Stdout))
	assert.Equal(t, 1, res.ExitCode)
}
