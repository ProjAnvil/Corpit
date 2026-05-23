//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/ProjAnvil/Corpit/internal/engine"
)

func TestWorkspace_CreateStructure(t *testing.T) {
	env := SetupTestEnv(t)

	wsPath := env.GetAgentWorkspacePath("Alice")

	expectedDirs := []string{"skills", "memory", "output", "inbox"}
	for _, dir := range expectedDirs {
		dirPath := filepath.Join(wsPath, dir)
		info, err := os.Stat(dirPath)
		require.NoError(t, err, "directory %s should exist", dir)
		assert.True(t, info.IsDir(), "%s should be a directory", dir)
	}
}

func TestWorkspace_AgentYAML(t *testing.T) {
	env := SetupTestEnv(t)

	wsPath := env.GetAgentWorkspacePath("Alice")
	yamlPath := filepath.Join(wsPath, ".agent.yaml")

	data, err := os.ReadFile(yamlPath)
	require.NoError(t, err)

	var cfg engine.AgentLocalConfig
	err = yaml.Unmarshal(data, &cfg)
	require.NoError(t, err)

	assert.Equal(t, "Alice", cfg.Name)
	assert.Equal(t, "Senior Engineer", cfg.Role)
	assert.Equal(t, "Engineering", cfg.Department)
	assert.Equal(t, "claude", cfg.Provider)
}

func TestWorkspace_GetCorpWorkspacePath(t *testing.T) {
	env := SetupTestEnv(t)
	wm := env.Engine.WorkspaceManager

	corpWsPath := wm.GetCorpWorkspacePath(env.CorpName)
	assert.Contains(t, corpWsPath, env.CorpName)
	assert.Contains(t, corpWsPath, "workspace")

	info, err := os.Stat(corpWsPath)
	require.NoError(t, err)
	assert.True(t, info.IsDir())
}

func TestWorkspace_MultipleAgents(t *testing.T) {
	env := SetupTestEnv(t)

	alicePath := env.GetAgentWorkspacePath("Alice")
	bobPath := env.GetAgentWorkspacePath("Bob")

	assert.NotEqual(t, alicePath, bobPath, "agents should have separate workspace paths")

	_, err := os.Stat(alicePath)
	require.NoError(t, err, "Alice workspace should exist")

	_, err = os.Stat(bobPath)
	require.NoError(t, err, "Bob workspace should exist")

	// Verify each has its own .agent.yaml
	for _, agentName := range []string{"Alice", "Bob"} {
		wsPath := env.GetAgentWorkspacePath(agentName)
		yamlPath := filepath.Join(wsPath, ".agent.yaml")
		data, err := os.ReadFile(yamlPath)
		require.NoError(t, err, "%s should have .agent.yaml", agentName)

		var cfg engine.AgentLocalConfig
		err = yaml.Unmarshal(data, &cfg)
		require.NoError(t, err)
		assert.Equal(t, agentName, cfg.Name, "agent name in YAML should match")
	}
}

func TestWorkspace_SkillRoundTrip(t *testing.T) {
	env := SetupTestEnv(t)
	wm := env.Engine.WorkspaceManager

	// Create a new workspace with a fresh agent
	ws, err := wm.CreateWorkspace(env.CorpName, "Charlie", "QA Engineer", "Engineering", "claude", "")
	require.NoError(t, err)

	// Write a skill file
	skillContent := `---
name: qa_automation
description: QA automation skill
version: "1.0"
depends: []
---

# QA Automation

Automated testing and quality assurance procedures.
`
	skillsDir := filepath.Join(ws.Path, "skills")
	err = os.WriteFile(filepath.Join(skillsDir, "qa_automation.md"), []byte(skillContent), 0o644)
	require.NoError(t, err)

	// Load skills back
	skills, err := wm.LoadSkills(ws.Path)
	require.NoError(t, err)
	require.Len(t, skills, 1)

	assert.Equal(t, "qa_automation", skills[0].Name)
	assert.Equal(t, "QA automation skill", skills[0].Description)
	assert.Equal(t, "1.0", skills[0].Version)
	assert.Contains(t, skills[0].Content, "QA Automation")
	assert.Contains(t, skills[0].Content, "quality assurance")
}

func TestWorkspace_CorpitHomeDirOverride(t *testing.T) {
	env := SetupTestEnv(t)

	// CORPIT_HOME should point to our test root
	assert.Equal(t, env.RootDir, os.Getenv("CORPIT_HOME"))

	// All config paths should derive from the test root
	from := func(base string) bool {
		return len(base) >= len(env.RootDir) && base[:len(env.RootDir)] == env.RootDir
	}

	corpDir := filepath.Join(env.RootDir, "corps", env.CorpName)
	assert.True(t, from(corpDir), "corp dir should be under test root")

	// Verify the agent workspace paths are under the test root
	alicePath := env.GetAgentWorkspacePath("Alice")
	assert.True(t, from(alicePath), "Alice workspace should be under test root")
}
