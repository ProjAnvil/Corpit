package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tests in this file close the gaps left by paths_test.go /
// claude_discover_test.go: the exported DiscoverClaudeConfig wrapper, the
// HomeDir error fallback, Ensure* error branches, and skill scanner failure
// paths.

func TestDiscoverClaudeConfig_WrapperReadsHome(t *testing.T) {
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude"), 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(home, ".claude", "settings.json"),
		[]byte(`{"env":{"ANTHROPIC_API_KEY":"sk-wrapper"}}`), 0o644))

	t.Setenv("HOME", home)
	t.Setenv("CORPIT_HOME", "") // not used by DiscoverClaudeConfig, keep env clean

	cc := DiscoverClaudeConfig()
	require.NotNil(t, cc)
	assert.Equal(t, "sk-wrapper", cc.APIKey)
}

func TestDiscoverClaudeConfig_WrapperMissingFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	assert.Nil(t, DiscoverClaudeConfig())
}

func TestHomeDir_UserHomeDirErrorFallsBackToCWD(t *testing.T) {
	// An empty HOME makes os.UserHomeDir fail; HomeDir must fall back to
	// the relative ".corpit" instead of erroring.
	t.Setenv("HOME", "")
	t.Setenv("CORPIT_HOME", "")
	assert.Equal(t, ".corpit", HomeDir())
}

func TestEnsureCorpsDir_CreatesDir(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	require.NoError(t, EnsureCorpsDir())
	info, err := os.Stat(CorpsDir())
	require.NoError(t, err)
	assert.True(t, info.IsDir())
}

func TestPIDFilePath(t *testing.T) {
	t.Setenv("CORPIT_HOME", "")
	assert.Contains(t, PIDFilePath(), "corpit.pid")
}

func TestAgentMemoryDir(t *testing.T) {
	t.Setenv("CORPIT_HOME", "")
	assert.True(t, filepath.IsAbs(AgentMemoryDir("c", "a")) ||
		AgentMemoryDir("c", "a") != "")
	assert.Contains(t, AgentMemoryDir("c", "a"), filepath.Join("agents", "a", "memory"))
}

func TestEnsureCorpDirs_ErrorWhenBlockedByFile(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	// Place a regular file where the agents directory should be created so
	// that MkdirAll fails and the error branch runs.
	require.NoError(t, os.MkdirAll(CorpDir("blocked"), 0o755))
	require.NoError(t, os.WriteFile(AgentsDir("blocked"), []byte("file"), 0o644))

	err := EnsureCorpDirs("blocked")
	require.Error(t, err)
}

func TestEnsureCorpLogDir_CreatesDir(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	require.NoError(t, EnsureCorpLogDir("c"))
	info, err := os.Stat(CorpLogDir("c"))
	require.NoError(t, err)
	assert.True(t, info.IsDir())
}

func TestLoad_UnmarshalError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.yaml")
	// `server` must be a map; a scalar forces viper's Unmarshal to fail.
	require.NoError(t, os.WriteFile(path, []byte("server: not-a-map\n"), 0o644))

	_, err := Load(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unmarshal config")
}

func TestLadyMDBPath(t *testing.T) {
	t.Setenv("CORPIT_HOME", "")
	assert.Contains(t, LadyMDBPath("MyCorp"), filepath.Join(".corpit", "corps", "MyCorp", "ladym.db"))
}

func TestEnsureCorpDirs_Success(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	require.NoError(t, EnsureCorpDirs("ok"))
	for _, dir := range []string{AgentsDir("ok"), CorpWorkspaceDir("ok"), CorpLogDir("ok")} {
		info, err := os.Stat(dir)
		require.NoError(t, err, dir)
		assert.True(t, info.IsDir(), dir)
	}
}

func TestDiscoverClaudeConfig_HomeLookupError(t *testing.T) {
	t.Setenv("HOME", "")
	assert.Nil(t, DiscoverClaudeConfig())
}

func TestScannerScanAll_DirError(t *testing.T) {
	dir := t.TempDir()
	blocked := filepath.Join(dir, "unreadable")
	require.NoError(t, os.MkdirAll(blocked, 0o000))
	t.Cleanup(func() { _ = os.Chmod(blocked, 0o755) })

	s := newExternalSkillScannerFromMap(map[ExternalSkillSource]string{
		SourceClaude: blocked,
	})
	_, err := s.ScanAll()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "scan claude")
}

func TestGetSkillContent_SourceScanError(t *testing.T) {
	s := newExternalSkillScannerFromMap(map[ExternalSkillSource]string{})
	_, err := s.GetSkillContent("whatever", SourceClaude)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not configured")
}

func TestScanDir_SkipsHiddenAndFiles(t *testing.T) {
	dir := t.TempDir()
	// Hidden entry — skipped by the dotfile branch.
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".hidden"), 0o755))
	// Regular file (not a directory) — skipped by the not-dir branch.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "plain.txt"), []byte("x"), 0o644))
	// A real skill so the scan still returns one result.
	skillDir := filepath.Join(dir, "real-skill")
	require.NoError(t, os.MkdirAll(skillDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\nname: real-skill\ndescription: d\n---\nbody"), 0o644))

	s := newExternalSkillScannerFromMap(map[ExternalSkillSource]string{
		SourceClaude: dir,
	})
	skills, err := s.ScanAll()
	require.NoError(t, err)
	require.Len(t, skills, 1)
	assert.Equal(t, "real-skill", skills[0].Name)
}

func TestScanDir_RootSymlinkResolveError(t *testing.T) {
	parent := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(parent, "inner"), 0o755))
	// Parent without +x makes EvalSymlinks on the child fail with EACCES
	// (a non-NotExist error), exercising the resolve-dir error branch.
	require.NoError(t, os.Chmod(parent, 0o600))
	t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })

	s := newExternalSkillScannerFromMap(map[ExternalSkillSource]string{
		SourceClaude: filepath.Join(parent, "inner"),
	})
	skills, err := s.ScanAll()
	require.Error(t, err)
	assert.Nil(t, skills)
}

func TestParseExternalSkillFile_SkillMDIsDirectory(t *testing.T) {
	dir := t.TempDir()
	// SKILL.md exists but is a directory: EvalSymlinks succeeds, ReadFile
	// fails, so parseExternalSkillFile must surface the error.
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "SKILL.md"), 0o755))

	_, err := parseExternalSkillFile(filepath.Join(dir, "SKILL.md"), "weird", SourceClaude)
	require.Error(t, err)
}

func TestScanDir_SkipsSkillDirWithBrokenSkillMD(t *testing.T) {
	dir := t.TempDir()
	// scanDir must skip (not fail on) a skill dir whose SKILL.md cannot be read.
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "weird", "SKILL.md"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "good"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "good", "SKILL.md"),
		[]byte("---\nname: good\ndescription: d\n---\nbody"), 0o644))

	s := newExternalSkillScannerFromMap(map[ExternalSkillSource]string{
		SourceClaude: dir,
	})
	skills, err := s.ScanAll()
	require.NoError(t, err)
	require.Len(t, skills, 1)
	assert.Equal(t, "good", skills[0].Name)
}
