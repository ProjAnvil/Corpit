//go:build integration

package integration

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// buildFullAgentPrompt constructs the complete system prompt for an agent,
// including skills, memories and workspace context.
func buildFullAgentPrompt(t *testing.T, env *TestEnv, agentName string) string {
	t.Helper()
	ctx := context.Background()
	wm := env.Engine.WorkspaceManager
	agentID := env.AgentIDs[agentName]

	wsPath := env.GetAgentWorkspacePath(agentName)
	skillFiles, err := wm.LoadSkills(wsPath)
	require.NoError(t, err)

	var sc []agent.SkillContent
	for _, sf := range skillFiles {
		sc = append(sc, agent.SkillContent{Name: sf.Name, Content: sf.Content})
	}

	mgr := env.NewMemoryManager()
	topMems, err := mgr.Search(ctx, agentID, memory.ScopeAgent, "", 10)
	require.NoError(t, err)

	var mems []agent.MemorySnippet
	for _, m := range topMems {
		mems = append(mems, agent.MemorySnippet{
			Category:   m.Category,
			Content:    m.Content,
			Importance: m.Importance,
		})
	}

	profile := agent.Profile{
		ID:         agentID,
		Name:       agentName,
		Role:       "Senior Engineer",
		Department: "Engineering",
		Level:      agent.LevelIC,
		Provider:   "langchain",
	}

	return agent.NewPromptBuilder(profile).
		WithCorp(env.CorpName, "验证 Corpit 系统集成能力的测试公司").
		WithSkills(sc).
		WithMemories(mems).
		Build()
}

func TestAgent_ConfirmSkills(t *testing.T) {
	SkipIfNoProvider(t)
	env := SetupTestEnv(t)

	systemPrompt := buildFullAgentPrompt(t, env, "Alice")
	opts := makeQueryOpts(systemPrompt)

	prov, err := env.Engine.ProviderRegistry.Create("claude", nil, opts)
	require.NoError(t, err)
	defer prov.Close()

	msgs, err := prov.QuerySync(t.Context(),
		"请列出你拥有的所有技能名称，每个技能用一行，不需要解释。", opts)
	require.NoError(t, err)
	require.NotEmpty(t, msgs)

	response := extractText(msgs)
	t.Logf("Agent skill response:\n%s", response)

	lower := strings.ToLower(response)
	assert.True(t, strings.Contains(lower, "code_review") || strings.Contains(lower, "code review"),
		"Alice should confirm code_review skill, got: %s", response)
	assert.True(t, strings.Contains(lower, "testing"),
		"Alice should confirm testing skill, got: %s", response)
}

func TestAgent_ConfirmWorkspace(t *testing.T) {
	SkipIfNoProvider(t)
	env := SetupTestEnv(t)

	wsPath := env.GetAgentWorkspacePath("Alice")
	systemPrompt := buildFullAgentPrompt(t, env, "Alice")
	systemPrompt += fmt.Sprintf("\n\n# Workspace\n\nYour personal workspace directory is: %s\nIt contains your agent configuration (.agent.yaml), skills/ directory, and memory/ directory.\n", wsPath)

	opts := makeQueryOpts(systemPrompt)

	prov, err := env.Engine.ProviderRegistry.Create("claude", nil, opts)
	require.NoError(t, err)
	defer prov.Close()

	msgs, err := prov.QuerySync(t.Context(),
		"你的工作空间目录在哪里？只回答路径即可。", opts)
	require.NoError(t, err)
	require.NotEmpty(t, msgs)

	response := extractText(msgs)
	t.Logf("Agent workspace response:\n%s", response)

	assert.Contains(t, response, "IntegrationTestCorp",
		"Alice should know her workspace is under IntegrationTestCorp")
	assert.Contains(t, response, "Alice",
		"Alice should know her workspace contains her name")
}

func TestAgent_ConfirmIdentity(t *testing.T) {
	SkipIfNoProvider(t)
	env := SetupTestEnv(t)

	systemPrompt := buildFullAgentPrompt(t, env, "Alice")
	opts := makeQueryOpts(systemPrompt)

	prov, err := env.Engine.ProviderRegistry.Create("claude", nil, opts)
	require.NoError(t, err)
	defer prov.Close()

	msgs, err := prov.QuerySync(t.Context(),
		"请用 JSON 格式回答：你叫什么名字？你的角色是什么？你在哪个部门？", opts)
	require.NoError(t, err)
	require.NotEmpty(t, msgs)

	response := extractText(msgs)
	t.Logf("Agent identity response:\n%s", response)

	assert.Contains(t, response, "Alice")
	assert.True(t, strings.Contains(response, "Senior Engineer") || strings.Contains(response, "senior engineer") || strings.Contains(response, "高级工程师"),
		"should mention role, got: %s", response)
	assert.True(t, strings.Contains(response, "Engineering") || strings.Contains(response, "engineering") || strings.Contains(response, "工程"),
		"should mention department, got: %s", response)
}

func TestAgent_ConfirmMemories(t *testing.T) {
	SkipIfNoProvider(t)
	env := SetupTestEnv(t)

	systemPrompt := buildFullAgentPrompt(t, env, "Alice")
	opts := makeQueryOpts(systemPrompt)

	prov, err := env.Engine.ProviderRegistry.Create("claude", nil, opts)
	require.NoError(t, err)
	defer prov.Close()

	msgs, err := prov.QuerySync(t.Context(),
		"你记得关于日志库的偏好吗？具体是哪个库？请简短回答。", opts)
	require.NoError(t, err)
	require.NotEmpty(t, msgs)

	response := extractText(msgs)
	t.Logf("Agent memory response:\n%s", response)

	assert.Contains(t, response, "zerolog",
		"Alice should recall zerolog preference from seeded memories")
}

func TestAgent_ConfirmSkillContent(t *testing.T) {
	SkipIfNoProvider(t)
	env := SetupTestEnv(t)

	systemPrompt := buildFullAgentPrompt(t, env, "Alice")
	opts := makeQueryOpts(systemPrompt)

	prov, err := env.Engine.ProviderRegistry.Create("claude", nil, opts)
	require.NoError(t, err)
	defer prov.Close()

	msgs, err := prov.QuerySync(t.Context(),
		"在你的代码审查技能中，输出格式包含哪些级别？请只列出级别名称。", opts)
	require.NoError(t, err)
	require.NotEmpty(t, msgs)

	response := extractText(msgs)
	t.Logf("Agent skill detail response:\n%s", response)

	lower := strings.ToLower(response)
	assert.True(t, strings.Contains(lower, "critical"),
		"should mention Critical level, got: %s", response)
	assert.True(t, strings.Contains(lower, "warning"),
		"should mention Warning level, got: %s", response)
	assert.True(t, strings.Contains(lower, "suggestion"),
		"should mention Suggestion level, got: %s", response)
}

func TestAgent_BobHasLessSkills(t *testing.T) {
	SkipIfNoProvider(t)
	env := SetupTestEnv(t)

	ctx := context.Background()
	wm := env.Engine.WorkspaceManager
	bobID := env.AgentIDs["Bob"]

	wsPath := env.GetAgentWorkspacePath("Bob")
	skillFiles, err := wm.LoadSkills(wsPath)
	require.NoError(t, err)

	var sc []agent.SkillContent
	for _, sf := range skillFiles {
		sc = append(sc, agent.SkillContent{Name: sf.Name, Content: sf.Content})
	}

	mgr := env.NewMemoryManager()
	topMems, err := mgr.Search(ctx, bobID, memory.ScopeAgent, "", 10)
	require.NoError(t, err)

	var mems []agent.MemorySnippet
	for _, m := range topMems {
		mems = append(mems, agent.MemorySnippet{
			Category:   m.Category,
			Content:    m.Content,
			Importance: m.Importance,
		})
	}

	profile := agent.Profile{
		ID:         bobID,
		Name:       "Bob",
		Role:       "Junior Engineer",
		Department: "Engineering",
		Level:      agent.LevelIC,
		Provider:   "langchain",
	}

	systemPrompt := agent.NewPromptBuilder(profile).
		WithCorp(env.CorpName, "验证 Corpit 系统集成能力的测试公司").
		WithSkills(sc).
		WithMemories(mems).
		Build()

	opts := makeQueryOpts(systemPrompt)
	prov, err := env.Engine.ProviderRegistry.Create("claude", nil, opts)
	require.NoError(t, err)
	defer prov.Close()

	msgs, err := prov.QuerySync(t.Context(),
		"你有代码审查(code_review)技能吗？只回答'有'或'没有'。", opts)
	require.NoError(t, err)
	require.NotEmpty(t, msgs)

	response := extractText(msgs)
	t.Logf("Bob code_review response:\n%s", response)

	lower := strings.ToLower(response)
	assert.True(t, strings.Contains(lower, "没有") || strings.Contains(lower, "no") || strings.Contains(lower, "不"),
		"Bob should NOT claim to have code_review skill, got: %s", response)
}
