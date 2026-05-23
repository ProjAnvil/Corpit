package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCreateWorkspace_CorpBasedLayout(t *testing.T) {
	baseDir := t.TempDir()
	wm := NewWorkspaceManager(baseDir)

	ws, err := wm.CreateWorkspace("Corpit IT", "Alice Chen", "CEO", "Executive", "claude", "claude-sonnet-4-20250514")
	require.NoError(t, err)
	require.NotNil(t, ws)

	expectedPath := filepath.Join(baseDir, "Corpit IT", "agents", "Alice Chen")
	assert.Equal(t, expectedPath, ws.Path)

	// Verify directory structure
	for _, sub := range []string{"skills", "memory", "output", "inbox"} {
		info, err := os.Stat(filepath.Join(ws.Path, sub))
		require.NoError(t, err, "subdirectory %s should exist", sub)
		assert.True(t, info.IsDir())
	}

	// Verify .agent.yaml exists
	_, err = os.Stat(filepath.Join(ws.Path, ".agent.yaml"))
	require.NoError(t, err)
}

func TestCreateWorkspace_MultipleAgentsInSameCorp(t *testing.T) {
	baseDir := t.TempDir()
	wm := NewWorkspaceManager(baseDir)

	ws1, err := wm.CreateWorkspace("TestCorp", "Alice", "CEO", "Exec", "claude", "model-1")
	require.NoError(t, err)

	ws2, err := wm.CreateWorkspace("TestCorp", "Bob", "Engineer", "Eng", "openai", "gpt-4")
	require.NoError(t, err)

	// Both under TestCorp directory
	assert.Equal(t, filepath.Join(baseDir, "TestCorp", "agents", "Alice"), ws1.Path)
	assert.Equal(t, filepath.Join(baseDir, "TestCorp", "agents", "Bob"), ws2.Path)

	// Both directories exist independently
	_, err = os.Stat(ws1.Path)
	require.NoError(t, err)
	_, err = os.Stat(ws2.Path)
	require.NoError(t, err)
}

func TestCreateWorkspace_DifferentCorps(t *testing.T) {
	baseDir := t.TempDir()
	wm := NewWorkspaceManager(baseDir)

	ws1, err := wm.CreateWorkspace("Corp A", "Alice", "CEO", "Exec", "claude", "model-1")
	require.NoError(t, err)

	ws2, err := wm.CreateWorkspace("Corp B", "Alice", "CTO", "Tech", "openai", "gpt-4")
	require.NoError(t, err)

	assert.NotEqual(t, ws1.Path, ws2.Path)
	assert.Equal(t, filepath.Join(baseDir, "Corp A", "agents", "Alice"), ws1.Path)
	assert.Equal(t, filepath.Join(baseDir, "Corp B", "agents", "Alice"), ws2.Path)
}

func TestGetWorkspacePath(t *testing.T) {
	wm := NewWorkspaceManager("/base")
	path := wm.GetWorkspacePath("My Corp", "Bob Wu")
	assert.Equal(t, filepath.Join("/base", "My Corp", "agents", "Bob Wu"), path)
}

func TestLoadSkills_FromCorpLayout(t *testing.T) {
	baseDir := t.TempDir()
	wm := NewWorkspaceManager(baseDir)

	ws, err := wm.CreateWorkspace("TestCorp", "Agent", "Role", "Dept", "claude", "model")
	require.NoError(t, err)

	// Manually create skill files for testing
	os.WriteFile(filepath.Join(ws.Path, "skills", "golang.md"), []byte("# golang\n"), 0644)
	os.WriteFile(filepath.Join(ws.Path, "skills", "testing.md"), []byte("# testing\n"), 0644)

	skills, err := wm.LoadSkills(ws.Path)
	require.NoError(t, err)
	assert.Len(t, skills, 2)

	names := make(map[string]bool)
	for _, s := range skills {
		names[s.Name] = true
	}
	assert.True(t, names["golang"])
	assert.True(t, names["testing"])
}

// --- Corp Workspace (Sandbox) tests ---

func TestGetCorpWorkspacePath(t *testing.T) {
	wm := NewWorkspaceManager("/base")
	path := wm.GetCorpWorkspacePath("My Corp")
	assert.Equal(t, filepath.Join("/base", "My Corp", "workspace"), path)
}

func TestEnsureCorpWorkspace(t *testing.T) {
	baseDir := t.TempDir()
	wm := NewWorkspaceManager(baseDir)

	err := wm.EnsureCorpWorkspace("TestCorp")
	require.NoError(t, err)

	wsPath := filepath.Join(baseDir, "TestCorp", "workspace")
	info, err := os.Stat(wsPath)
	require.NoError(t, err)
	assert.True(t, info.IsDir())
}

func TestEnsureCorpWorkspace_Idempotent(t *testing.T) {
	baseDir := t.TempDir()
	wm := NewWorkspaceManager(baseDir)

	require.NoError(t, wm.EnsureCorpWorkspace("TestCorp"))
	require.NoError(t, wm.EnsureCorpWorkspace("TestCorp"))

	wsPath := filepath.Join(baseDir, "TestCorp", "workspace")
	info, err := os.Stat(wsPath)
	require.NoError(t, err)
	assert.True(t, info.IsDir())
}

func TestCreateWorkspace_AgentDirUnderAgentsSubdir(t *testing.T) {
	baseDir := t.TempDir()
	wm := NewWorkspaceManager(baseDir)

	ws, err := wm.CreateWorkspace("TestCorp", "Agent1", "Dev", "Eng", "claude", "model")
	require.NoError(t, err)

	// Verify the path contains "agents" subdir
	assert.Contains(t, ws.Path, filepath.Join("TestCorp", "agents", "Agent1"))
}

func TestCorpWorkspaceAndAgentDirSeparate(t *testing.T) {
	baseDir := t.TempDir()
	wm := NewWorkspaceManager(baseDir)

	// Create agent workspace
	ws, err := wm.CreateWorkspace("TestCorp", "Agent1", "Dev", "Eng", "claude", "model")
	require.NoError(t, err)

	// Create corp workspace
	require.NoError(t, wm.EnsureCorpWorkspace("TestCorp"))

	corpWS := wm.GetCorpWorkspacePath("TestCorp")

	// Verify they are different directories
	assert.NotEqual(t, ws.Path, corpWS)
	assert.Contains(t, ws.Path, "agents")
	assert.Contains(t, corpWS, "workspace")

	// Both should exist
	_, err = os.Stat(ws.Path)
	require.NoError(t, err)
	_, err = os.Stat(corpWS)
	require.NoError(t, err)
}
