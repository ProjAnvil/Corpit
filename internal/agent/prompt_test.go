package agent_test

import (
	"strings"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/stretchr/testify/assert"
)

func sampleProfile() agent.Profile {
	return agent.Profile{
		ID:   "agent-1",
		Name: "Test Agent",
		Role: "engineer",
	}
}

// TestPromptBuilder_PermissionLayer_Open verifies PROD P2-1: an agent with the
// "open" tier gets an explicit permission-context section stating it can
// execute commands directly without approval, plus the anti-fabrication
// guideline.
func TestPromptBuilder_PermissionLayer_Open(t *testing.T) {
	prompt := agent.NewPromptBuilder(sampleProfile()).
		WithPermissionTier("open").
		Build()

	assert.Contains(t, prompt, "open", "open-tier prompt should mention the open tier")
	assert.Contains(t, prompt, "你的执行权限",
		"prompt should include the permission context section")
	// PROD P2-1 open: "directly execute ... without approval"
	assert.True(t,
		strings.Contains(prompt, "无需请求用户批准") || strings.Contains(prompt, "无需请求"),
		"open-tier prompt should state no approval is needed; got:\n%s", prompt)
}

// TestPromptBuilder_PermissionLayer_Restricted verifies the restricted tier
// injects its specific message.
func TestPromptBuilder_PermissionLayer_Restricted(t *testing.T) {
	prompt := agent.NewPromptBuilder(sampleProfile()).
		WithPermissionTier("restricted").
		Build()

	assert.Contains(t, prompt, "restricted")
	assert.Contains(t, prompt, "你的执行权限")
}

// TestPromptBuilder_PermissionLayer_Supervised verifies the supervised tier.
func TestPromptBuilder_PermissionLayer_Supervised(t *testing.T) {
	prompt := agent.NewPromptBuilder(sampleProfile()).
		WithPermissionTier("supervised").
		Build()

	assert.Contains(t, prompt, "supervised")
	assert.Contains(t, prompt, "需要用户批准")
}

// TestPromptBuilder_PermissionLayer_Empty verifies that an unset/empty tier
// produces NO permission-context layer (the caller is expected to pass a
// resolved tier; absence degrades gracefully to the old behavior). Rule 9 may
// still reference the section by name, so we assert the section header
// (markdown "# Your Execution Permission") is absent.
func TestPromptBuilder_PermissionLayer_Empty(t *testing.T) {
	prompt := agent.NewPromptBuilder(sampleProfile()).Build()

	assert.NotContains(t, prompt, "# 你的执行权限",
		"empty tier must not emit a permission layer section header")
}

// TestPromptBuilder_AntiFabricationGuideline verifies PROD P2-2: the
// anti-fabrication execution-behavior rule is always present in the
// guidelines, regardless of tier. It must instruct the agent (a) to call tools
// and report results rather than describe a permission flow, and (b) to report
// waiting honestly rather than fabricating approval/denial.
func TestPromptBuilder_AntiFabricationGuideline(t *testing.T) {
	prompt := agent.NewPromptBuilder(sampleProfile()).
		WithPermissionTier("open").
		Build()

	assert.Contains(t, prompt, "权限由系统处理",
		"anti-fabrication rule must be present")
	// PROD P2-2: "do not assume it was approved or denied — truthfully report"
	assert.True(t,
		strings.Contains(strings.ToLower(prompt), "truthfully") ||
			strings.Contains(prompt, "如实"),
		"anti-fabrication rule must instruct honest reporting; got:\n%s", prompt)
}

// TestPromptBuilder_Rule9PointsToPermissionTier verifies that rule 9 no longer
// contains the old vague "authorized permissions" phrasing and instead points
// to the injected permission section.
func TestPromptBuilder_Rule9PointsToPermissionTier(t *testing.T) {
	prompt := agent.NewPromptBuilder(sampleProfile()).
		WithPermissionTier("open").
		Build()

	assert.NotContains(t, prompt, "Stay within your authorized permissions",
		"old vague rule 9 must be gone")
	assert.Contains(t, prompt, "你的执行权限",
		"rule should reference the permission section by its localized title")
}

// TestPromptBuilder_InviteRuleUsesDedicatedTools verifies the membership rule
// names the dedicated tools and keeps shell out of membership management.
//
// The rule used to say "NEVER use Bash" — Bash no longer exists (DSN_45), so
// naming it documented a tool the model cannot call. The guard is now expressed
// against shell in general.
func TestPromptBuilder_InviteRuleUsesDedicatedTools(t *testing.T) {
	prompt := agent.NewPromptBuilder(sampleProfile()).
		WithPermissionTier("open").
		Build()

	assert.NotContains(t, prompt, "NEVER use Bash",
		"the removed built-in must not be named as if it still existed")
	assert.Contains(t, prompt, "shell",
		"rule must forbid shell-based membership management")
	assert.Contains(t, prompt, "corpit_invite_agent",
		"rule must point to corpit_invite_agent as the canonical invite tool")
	assert.Contains(t, prompt, "corpit_remove_member",
		"rule must point to corpit_remove_member for removal operations")
}

// TestPromptBuilder_InviteRule_PreservesNoProactiveInviteSemantics verifies the
// P0-C strengthening did not erode the original "no proactive invites" semantics:
// the rule still says "Do NOT proactively invite" and still gates the invite
// tool on explicit user request.
func TestPromptBuilder_InviteRule_PreservesNoProactiveInviteSemantics(t *testing.T) {
	prompt := agent.NewPromptBuilder(sampleProfile()).
		WithPermissionTier("open").
		Build()

	assert.Contains(t, prompt, "不主动邀请",
		"'no proactive invite' semantics must survive the rewrite")
	assert.Contains(t, prompt, "明确要求",
		"rule must still require an explicit user request before inviting")
}

// TestBuildSkillsLayer_Level0_IndexOnly_NoContentBody guards the DSN_33 §6.3
// anti-bloat contract: skills registered the normal way (Name + Description
// set, Content empty — the bootAgent Level 0 index path) must produce ONLY the
// discovery index (bold name + one-line description) plus the progressive-
// disclosure guidance, never the skill body. This keeps the system prompt from
// growing linearly with skill-file size.
//
// The contrast sub-test verifies that the dev-phase simplified model (DSN_33 §8)
// no longer inlines Content even when it is non-empty — the former §8.4
// inline-fallback was removed, so Content is always served on demand via
// corpit_skill_view regardless of whether it is populated.
func TestBuildSkillsLayer_Level0_IndexOnly_NoContentBody(t *testing.T) {
	// A body fragment that would only appear if skill Content were inlined.
	const goBody = "### Go Detailed Body\n\nDo the thing step by step."

	// --- Arrange: Level 0 index skills (Content empty = normal bootAgent path) ---
	level0Skills := []agent.SkillContent{
		{Name: "go-dev", Description: "Go backend development with Fiber"},
		{Name: "vue-front", Description: "Vue 3 frontend development"},
	}

	// --- Act ---
	prompt := agent.NewPromptBuilder(sampleProfile()).
		WithSkills(level0Skills).
		Build()

	// --- Assert: each skill renders as a compact index bullet ---
	assert.Contains(t, prompt, "- **go-dev** — Go backend development with Fiber",
		"Level 0 must render each skill as a single bullet: '- **name** — desc'")
	assert.Contains(t, prompt, "- **vue-front** — Vue 3 frontend development",
		"Level 0 must render each skill as a single bullet: '- **name** — desc'")

	// --- Assert: progressive-disclosure guidance present ---
	assert.Contains(t, prompt, "corpit_skill_view",
		"Level 0 index must direct agents to corpit_skill_view for full instructions")
	assert.Contains(t, prompt, "corpit_skills_list",
		"Level 0 index must mention corpit_skills_list for the live list")

	// --- Assert: NO skill body inlined (the anti-bloat contract) ---
	// The description must appear exactly once (as the index entry). A count > 1
	// would mean the description leaked into a body block.
	assert.Equal(t, 1, strings.Count(prompt, "Go backend development with Fiber"),
		"Level 0 description must appear exactly once — duplication would indicate a body leak")
	assert.Equal(t, 1, strings.Count(prompt, "Vue 3 frontend development"),
		"Level 0 description must appear exactly once — duplication would indicate a body leak")
	// goBody was never supplied as Content, so its presence would prove a
	// regression that inlined content bypassing the anti-bloat gate.
	assert.NotContains(t, prompt, goBody,
		"Level 0 index must not inline skill body — anti-bloat contract (DSN_33 §6.3)")

	// --- Contrast (§8 simplified): non-empty Content is ALSO not inlined ---
	// The former §8.4 inline-fallback was removed; Content is ignored by
	// buildSkillsLayer regardless of whether it is populated. This pins the
	// contract: there is no longer any code path that emits a skill body.
	t.Run("contrast_content_nonempty_still_not_inlined", func(t *testing.T) {
		withContent := []agent.SkillContent{
			{Name: "go-dev", Description: "Go backend", Content: goBody},
		}
		fbPrompt := agent.NewPromptBuilder(sampleProfile()).
			WithSkills(withContent).
			Build()

		assert.NotContains(t, fbPrompt, goBody,
			"non-empty Content must NOT be inlined — dev-phase simplified model serves it via corpit_skill_view only")
		assert.Contains(t, fbPrompt, "**go-dev**",
			"the skill must still appear in the Level 0 index regardless of Content")
	})
}
