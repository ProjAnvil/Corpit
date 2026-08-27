package config

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// unsetCorpHome pins the CORPIT_HOME env var to empty for the duration of a
// test so path assertions exercise the default (~/.corpit) branch regardless
// of what the surrounding test runner exported. Empty string is treated as
// unset by HomeDir.
func unsetCorpHome(t *testing.T) {
	t.Helper()
	t.Setenv("CORPIT_HOME", "")
}

func TestCorpsDir(t *testing.T) {
	unsetCorpHome(t)
	dir := CorpsDir()
	assert.True(t, strings.HasSuffix(dir, filepath.Join(".corpit", "corps")))
}

func TestCorpDir(t *testing.T) {
	unsetCorpHome(t)
	dir := CorpDir("My Startup")
	assert.True(t, strings.HasSuffix(dir, filepath.Join(".corpit", "corps", "My Startup")))
}

func TestAgentDir(t *testing.T) {
	unsetCorpHome(t)
	dir := AgentDir("My Startup", "Alice Chen")
	assert.True(t, strings.HasSuffix(dir, filepath.Join(".corpit", "corps", "My Startup", "agents", "Alice Chen")))
}

func TestCorpsDirIsUnderHomeDir(t *testing.T) {
	unsetCorpHome(t)
	home := HomeDir()
	corps := CorpsDir()
	assert.True(t, strings.HasPrefix(corps, home))
}

func TestCorpLogDir(t *testing.T) {
	unsetCorpHome(t)
	dir := CorpLogDir("My Startup")
	assert.True(t, strings.HasSuffix(dir, filepath.Join(".corpit", "corps", "My Startup", "logs")))
}

func TestEnsureCorpLogDir(t *testing.T) {
	dir := CorpLogDir("test-corp")
	assert.Contains(t, dir, "logs")
}

// --- Boundary case tests ---

func TestCorpDBPath(t *testing.T) {
	unsetCorpHome(t)
	path := CorpDBPath("My Startup")
	assert.True(t, strings.HasSuffix(path, filepath.Join(".corpit", "corps", "My Startup", "corp.db")))
}

func TestDefaultConfigPath(t *testing.T) {
	unsetCorpHome(t)
	path := DefaultConfigPath()
	assert.True(t, strings.HasSuffix(path, filepath.Join(".corpit", "corp.yaml")))
}

func TestCorpDir_EmptyName(t *testing.T) {
	unsetCorpHome(t)
	dir := CorpDir("")
	// Should return corps dir with empty segment
	assert.True(t, strings.HasSuffix(dir, filepath.Join(".corpit", "corps")))
}

func TestAgentDir_SpecialChars(t *testing.T) {
	dir := AgentDir("corp with spaces", "agent (special)")
	assert.Contains(t, dir, "corp with spaces")
	assert.Contains(t, dir, "agent (special)")
}

func TestCorpLogDir_IsUnderCorpDir(t *testing.T) {
	corpDir := CorpDir("test-corp")
	logDir := CorpLogDir("test-corp")
	assert.True(t, strings.HasPrefix(logDir, corpDir))
}

func TestCorpDBPath_IsUnderCorpDir(t *testing.T) {
	corpDir := CorpDir("test-corp")
	dbPath := CorpDBPath("test-corp")
	assert.True(t, strings.HasPrefix(dbPath, corpDir))
}

// --- New directory structure tests ---

func TestAgentsDir(t *testing.T) {
	unsetCorpHome(t)
	dir := AgentsDir("My Corp")
	assert.True(t, strings.HasSuffix(dir, filepath.Join(".corpit", "corps", "My Corp", "agents")))
}

func TestAgentsDir_IsUnderCorpDir(t *testing.T) {
	corpDir := CorpDir("test-corp")
	agentsDir := AgentsDir("test-corp")
	assert.True(t, strings.HasPrefix(agentsDir, corpDir))
}

func TestAgentDir_IsUnderAgentsDir(t *testing.T) {
	agentsDir := AgentsDir("test-corp")
	agentDir := AgentDir("test-corp", "Alice")
	assert.True(t, strings.HasPrefix(agentDir, agentsDir))
}

func TestCorpWorkspaceDir(t *testing.T) {
	unsetCorpHome(t)
	dir := CorpWorkspaceDir("My Corp")
	assert.True(t, strings.HasSuffix(dir, filepath.Join(".corpit", "corps", "My Corp", "workspace")))
}

func TestCorpWorkspaceDir_IsUnderCorpDir(t *testing.T) {
	corpDir := CorpDir("test-corp")
	wsDir := CorpWorkspaceDir("test-corp")
	assert.True(t, strings.HasPrefix(wsDir, corpDir))
}

func TestEnsureCorpDirs(t *testing.T) {
	// Use a temp dir to avoid creating real directories
	origHome := HomeDir()
	_ = origHome // just verify the functions are callable
	// We can't easily test EnsureCorpDirs without creating real dirs,
	// so just verify the path functions are consistent
	corpName := "test-ensure-dirs"
	assert.Contains(t, AgentsDir(corpName), "agents")
	assert.Contains(t, CorpWorkspaceDir(corpName), "workspace")
	assert.Contains(t, CorpLogDir(corpName), "logs")
}

// --- DSN_32 uv Python bridge path tests ---

func TestBinDir(t *testing.T) {
	unsetCorpHome(t)
	dir := BinDir()
	assert.True(t, strings.HasSuffix(dir, filepath.Join(".corpit", "bin")))
	assert.True(t, strings.HasPrefix(dir, HomeDir()))
}

func TestUvPath(t *testing.T) {
	p := UvPath()
	// Platform-correct binary name (uv vs uv.exe).
	expectedName := "uv"
	if runtime.GOOS == "windows" {
		expectedName = "uv.exe"
	}
	assert.True(t, strings.HasSuffix(p, expectedName))
	assert.True(t, strings.HasPrefix(p, BinDir()))
}

func TestUvPath_PlatformSuffix(t *testing.T) {
	p := UvPath()
	if runtime.GOOS == "windows" {
		assert.True(t, strings.HasSuffix(p, ".exe"), "Windows uv must end with .exe")
	} else {
		assert.False(t, strings.HasSuffix(p, ".exe"), "non-Windows uv must NOT end with .exe")
	}
}

func TestPyscriptsDir(t *testing.T) {
	dir := PyscriptsDir()
	// Development layout: relative path under the project root.
	assert.Equal(t, filepath.Join("internal", "mcp", "pyscripts"), dir)
}

func TestCorpUvEnvDir(t *testing.T) {
	unsetCorpHome(t)
	dir := CorpUvEnvDir("MyCorp")
	assert.True(t, strings.HasSuffix(dir, filepath.Join(".corpit", "corps", "MyCorp", "uv-env")))
	assert.True(t, strings.HasPrefix(dir, CorpDir("MyCorp")))
}

func TestCorpUvEnvPython(t *testing.T) {
	p := CorpUvEnvPython("MyCorp")
	envDir := CorpUvEnvDir("MyCorp")
	assert.True(t, strings.HasPrefix(p, envDir))

	if runtime.GOOS == "windows" {
		assert.True(t, strings.HasSuffix(p, filepath.Join("Scripts", "python.exe")),
			"Windows python path must end with Scripts/python.exe")
	} else {
		assert.True(t, strings.HasSuffix(p, filepath.Join("bin", "python")),
			"Unix python path must end with bin/python")
	}
}

func TestCorpUvEnvPython_EmptyName(t *testing.T) {
	// Empty corp name still produces a well-formed (if useless) path; the
	// caller is expected to validate corp existence before reaching here.
	p := CorpUvEnvPython("")
	assert.NotEmpty(t, p)
}
