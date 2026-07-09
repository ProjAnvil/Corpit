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
	assert.Contains(t, prompt, "Your Execution Permission",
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
	assert.Contains(t, prompt, "Your Execution Permission")
}

// TestPromptBuilder_PermissionLayer_Supervised verifies the supervised tier.
func TestPromptBuilder_PermissionLayer_Supervised(t *testing.T) {
	prompt := agent.NewPromptBuilder(sampleProfile()).
		WithPermissionTier("supervised").
		Build()

	assert.Contains(t, prompt, "supervised")
	assert.Contains(t, prompt, "逐个批准")
}

// TestPromptBuilder_PermissionLayer_Empty verifies that an unset/empty tier
// produces NO permission-context layer (the caller is expected to pass a
// resolved tier; absence degrades gracefully to the old behavior). Rule 9 may
// still reference the section by name, so we assert the section header
// (markdown "# Your Execution Permission") is absent.
func TestPromptBuilder_PermissionLayer_Empty(t *testing.T) {
	prompt := agent.NewPromptBuilder(sampleProfile()).Build()

	assert.NotContains(t, prompt, "# Your Execution Permission",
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

	assert.Contains(t, prompt, "Never fabricate permission requests",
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
	assert.Contains(t, prompt, "Your Execution Permission",
		"rule 9 should reference the permission section")
}

// TestPromptBuilder_InviteRuleForbidsBash (DSN_29 P0-C) verifies that Work
// Principles rule 1 now explicitly forbids using Bash (or any built-in shell
// tool) to manage room membership. The previous rule text said "do NOT
// proactively invite" but did not name Bash, so Claude's agent — which has
// Bash as a default built-in — would attempt member management via Bash and
// fail. The fix preserves the "禁止主动 invite" semantics while adding the
// explicit tool-selection guard.
func TestPromptBuilder_InviteRuleForbidsBash(t *testing.T) {
	prompt := agent.NewPromptBuilder(sampleProfile()).
		WithPermissionTier("open").
		Build()

	// The rule must explicitly name Bash as forbidden for member management.
	assert.Contains(t, prompt, "NEVER use Bash",
		"Work Principles rule 1 must explicitly forbid Bash for member management")
	assert.Contains(t, prompt, "shell",
		"rule must cover shell/any built-in tool, not just Bash by name")
	assert.Contains(t, prompt, "corpit_invite_agent",
		"rule must point to corpit_invite_agent as the canonical invite tool")
	assert.Contains(t, prompt, "corpit_remove_member",
		"rule must point to corpit_remove_member for removal operations")
}

// TestPromptBuilder_InviteRule_PreservesNoProactiveInviteSemantics verifies the
// P0-C strengthening did not erode the original "禁止主动 invite" semantics:
// the rule still says "Do NOT proactively invite" and still gates the invite
// tool on explicit user request.
func TestPromptBuilder_InviteRule_PreservesNoProactiveInviteSemantics(t *testing.T) {
	prompt := agent.NewPromptBuilder(sampleProfile()).
		WithPermissionTier("open").
		Build()

	assert.Contains(t, prompt, "Do NOT proactively invite",
		"original 'no proactive invite' semantics must remain after P0-C strengthening")
	assert.Contains(t, prompt, "explicitly asks",
		"rule must still require explicit user request before inviting")
}

// TestBuildSkillsLayer_Level0_IndexOnly_NoContentBody guards the DSN_33 §6.3
// anti-bloat contract: skills registered the normal way (Name + Description
// set, Content empty — the bootAgent Level 0 index path) must produce ONLY the
// discovery index (bold name + one-line description) plus the progressive-
// disclosure guidance, never the skill body. This keeps the system prompt from
// growing linearly with skill-file size.
//
// The contrast sub-test verifies the §8.4 fallback: when Content IS populated
// (residual migration-conflict files), the body IS inlined — proving the
// `if s.Content != ""` branch is the sole gate that can emit a body. Together
// the two halves pin the contract: body appears iff Content is non-empty, and
// Level 0 skills have empty Content, therefore a Level 0 prompt carries no body.
func TestBuildSkillsLayer_Level0_IndexOnly_NoContentBody(t *testing.T) {
	// A body fragment that would only appear if skill Content were inlined.
	// It is NOT placed in any Level 0 skill's Content; the contrast sub-test
	// below proves the SAME fragment DOES appear when Content is populated.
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
	// regression that inlined content bypassing the `if s.Content != ""` gate.
	assert.NotContains(t, prompt, goBody,
		"Level 0 index must not inline skill body — anti-bloat contract (DSN_33 §6.3)")

	// --- Contrast (§8.4 fallback): non-empty Content MUST be inlined ---
	t.Run("contrast_content_nonempty_inlines_body", func(t *testing.T) {
		fallback := []agent.SkillContent{
			{Name: "go-dev", Description: "Go backend", Content: goBody},
		}
		fbPrompt := agent.NewPromptBuilder(sampleProfile()).
			WithSkills(fallback).
			Build()

		assert.Contains(t, fbPrompt, goBody,
			"§8.4 fallback: non-empty Content must be inlined so the agent still sees full instructions")
		assert.Contains(t, fbPrompt, "**go-dev**",
			"fallback skill must still appear in the Level 0 index alongside its inlined body")
	})
}
