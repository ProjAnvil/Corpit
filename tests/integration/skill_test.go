//go:build integration

package integration

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadSkills_ParsesCorrectly(t *testing.T) {
	env := SetupTestEnv(t)
	wm := env.Engine.WorkspaceManager

	wsPath := env.GetAgentWorkspacePath("Alice")
	skills, err := wm.LoadSkills(wsPath)
	require.NoError(t, err)
	require.Len(t, skills, 2, "Alice should have 2 skills")

	skillMap := make(map[string]engine.SkillFile)
	for _, s := range skills {
		skillMap[s.Name] = s
	}

	cr, ok := skillMap["code_review"]
	require.True(t, ok, "code_review skill should exist")
	assert.Equal(t, "1.0", cr.Version)
	assert.Empty(t, cr.Depends)

	ts, ok := skillMap["testing"]
	require.True(t, ok, "testing skill should exist")
	assert.Equal(t, "1.0", ts.Version)
	assert.Equal(t, []string{"code_review"}, ts.Depends)
}

func TestLoadSkills_DependencyOrder(t *testing.T) {
	env := SetupTestEnv(t)
	wm := env.Engine.WorkspaceManager

	wsPath := env.GetAgentWorkspacePath("Alice")
	skills, err := wm.LoadSkills(wsPath)
	require.NoError(t, err)
	require.Len(t, skills, 2)

	var crIdx, tsIdx int
	for i, s := range skills {
		switch s.Name {
		case "code_review":
			crIdx = i
		case "testing":
			tsIdx = i
		}
	}
	assert.Less(t, crIdx, tsIdx, "code_review should appear before testing in topological order")
}

func TestLoadSkills_EmptySkillsDir(t *testing.T) {
	env := SetupTestEnv(t)
	wm := env.Engine.WorkspaceManager

	corpWsPath := filepath.Join(env.RootDir, "corps", env.CorpName, "workspace")
	skills, err := wm.LoadSkills(corpWsPath)
	require.NoError(t, err)
	assert.Nil(t, skills, "empty/nonexistent skills dir should return nil")
}

func TestLoadSkills_ContentIntact(t *testing.T) {
	env := SetupTestEnv(t)
	wm := env.Engine.WorkspaceManager

	wsPath := env.GetAgentWorkspacePath("Alice")
	skills, err := wm.LoadSkills(wsPath)
	require.NoError(t, err)

	for _, s := range skills {
		assert.NotEmpty(t, s.Content, "skill %s should have non-empty content", s.Name)
		switch s.Name {
		case "code_review":
			assert.Contains(t, s.Content, "Code Review Skill")
		case "testing":
			assert.Contains(t, s.Content, "Testing Skill")
			assert.Contains(t, s.Content, "table-driven tests")
		}
	}
}

func TestLoadSkills_BobHasOnlyTestingSkill(t *testing.T) {
	env := SetupTestEnv(t)
	wm := env.Engine.WorkspaceManager

	wsPath := env.GetAgentWorkspacePath("Bob")
	skills, err := wm.LoadSkills(wsPath)
	require.NoError(t, err)
	require.Len(t, skills, 1, "Bob should have 1 skill")
	assert.Equal(t, "testing", skills[0].Name)
}

func TestSkillInjection_IntoSystemPrompt(t *testing.T) {
	env := SetupTestEnv(t)
	wm := env.Engine.WorkspaceManager

	wsPath := env.GetAgentWorkspacePath("Alice")
	skillFiles, err := wm.LoadSkills(wsPath)
	require.NoError(t, err)

	var sc []agent.SkillContent
	for _, sf := range skillFiles {
		sc = append(sc, agent.SkillContent{Name: sf.Name, Content: sf.Content})
	}

	profile := agent.Profile{
		Name: "Alice",
		Role: "Senior Engineer",
	}
	prompt := agent.NewPromptBuilder(profile).
		WithCorp(env.CorpName, "Integration testing corp").
		WithSkills(sc).
		Build()

	assert.NotEmpty(t, prompt)
	assert.True(t, strings.Contains(prompt, "code_review") || strings.Contains(prompt, "Code Review"),
		"system prompt should contain code_review skill content")
	assert.True(t, strings.Contains(prompt, "testing") || strings.Contains(prompt, "Testing Skill"),
		"system prompt should contain testing skill content")
}

func TestSkillWithRealProvider(t *testing.T) {
	SkipIfNoProvider(t)

	env := SetupTestEnv(t)
	wm := env.Engine.WorkspaceManager

	wsPath := env.GetAgentWorkspacePath("Alice")
	skillFiles, err := wm.LoadSkills(wsPath)
	require.NoError(t, err)

	var sc []agent.SkillContent
	for _, sf := range skillFiles {
		sc = append(sc, agent.SkillContent{Name: sf.Name, Content: sf.Content})
	}

	profile := agent.Profile{
		ID:       env.AgentIDs["Alice"],
		Name:     "Alice",
		Role:     "Senior Engineer",
		Provider: "langchain",
	}
	systemPrompt := agent.NewPromptBuilder(profile).
		WithCorp(env.CorpName, "Integration testing corp").
		WithSkills(sc).
		Build()

	opts := makeQueryOpts(systemPrompt)
	prov, err := env.Engine.ProviderRegistry.Create("claude", nil, opts)
	require.NoError(t, err)
	defer prov.Close()

	msgs, err := prov.QuerySync(t.Context(), "请用一句话总结你的代码审查能力", opts)
	require.NoError(t, err)
	require.NotEmpty(t, msgs, "provider should return at least one message")

	response := extractText(msgs)
	assert.NotEmpty(t, response, "response should not be empty")
	t.Logf("Provider response: %s", response)
}
