package agent_test

import (
	"strings"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/stretchr/testify/assert"
)

func TestResolveLocale(t *testing.T) {
	cases := map[string]agent.Locale{
		"":        agent.LocaleZH,
		"zh-CN":   agent.LocaleZH,
		"zh":      agent.LocaleZH,
		"中文":      agent.LocaleZH,
		"en":      agent.LocaleEN,
		"EN-US":   agent.LocaleEN,
		"english": agent.LocaleEN,
		"fr":      agent.LocaleZH, // unknown falls back to the shipped default
	}
	for in, want := range cases {
		assert.Equal(t, want, agent.ResolveLocale(in), "input %q", in)
	}
}

// TestPromptBuilder_LocaleIsUniform asserts one language per prompt: no layer
// may leak the other locale's headings. Language mixing is what this refactor
// removes.
func TestPromptBuilder_LocaleIsUniform(t *testing.T) {
	profile := agent.Profile{
		ID: "a1", Name: "Alice", Role: "CEO", Department: "Executive",
		Level: agent.LevelCEO, Locale: "en",
	}

	en := agent.NewPromptBuilder(profile).
		WithCorp("Acme", "ship").
		WithPermissionTier("restricted").
		WithCapabilities([]string{"core", "file.write"}).
		WithWorkspaceContract(agent.WorkspaceContract{ScopeDir: "/ws"}).
		WithReportingLine(&agent.ReportingLine{}).
		Build()

	assert.Contains(t, en, "# Role Definition")
	assert.Contains(t, en, "# Reporting Line")
	assert.Contains(t, en, "# Your Authority")
	assert.Contains(t, en, "# Workspace Contract")
	assert.NotContains(t, en, "角色定义")
	assert.NotContains(t, en, "你的职权")

	profile.Locale = "zh-CN"
	zh := agent.NewPromptBuilder(profile).
		WithCorp("Acme", "ship").
		WithPermissionTier("restricted").
		WithCapabilities([]string{"core", "file.write"}).
		WithWorkspaceContract(agent.WorkspaceContract{ScopeDir: "/ws"}).
		WithReportingLine(&agent.ReportingLine{}).
		Build()

	assert.Contains(t, zh, "# 角色定义")
	assert.Contains(t, zh, "# 汇报关系")
	assert.Contains(t, zh, "# 你的职权")
	assert.NotContains(t, zh, "# Role Definition")
	assert.NotContains(t, zh, "# Your Authority")
}

// TestPromptBuilder_ReportingLine is the org-tree layer: an agent must be able
// to see who manages it and who it may delegate to.
func TestPromptBuilder_ReportingLine(t *testing.T) {
	profile := agent.Profile{ID: "ceo", Name: "Alice", Role: "CEO", Level: agent.LevelCEO, Locale: "en"}

	prompt := agent.NewPromptBuilder(profile).
		WithCorp("Acme", "ship").
		WithReportingLine(&agent.ReportingLine{
			Manager: nil,
			DirectReports: []agent.ColleagueInfo{
				{Name: "Bob", Role: "CTO", Level: agent.LevelVP},
				{Name: "Carol", Role: "PM", Level: agent.LevelManager},
			},
			Chain:           nil,
			DeptDescription: "Strategy and governance",
		}).
		Build()

	assert.Contains(t, prompt, "# Reporting Line")
	assert.Contains(t, prompt, "None (you report directly to the user)")
	assert.Contains(t, prompt, "Bob — CTO (VP)")
	assert.Contains(t, prompt, "Carol — PM (Manager)")
	assert.Contains(t, prompt, "Strategy and governance")
}

// TestPromptBuilder_ReportingLineNoReports: a leaf agent states "None" rather
// than omitting the section — absence would read as "unknown", not "nobody".
func TestPromptBuilder_ReportingLineNoReports(t *testing.T) {
	profile := agent.Profile{ID: "ic", Name: "Dan", Role: "SWE", Level: agent.LevelIC, Locale: "en"}
	mgr := agent.ColleagueInfo{Name: "Bob", Role: "CTO", Level: agent.LevelVP}

	prompt := agent.NewPromptBuilder(profile).
		WithReportingLine(&agent.ReportingLine{
			Manager:       &mgr,
			DirectReports: nil,
			Chain:         []agent.ColleagueInfo{mgr},
		}).
		Build()

	assert.Contains(t, prompt, "# Reporting Line")
	assert.Contains(t, prompt, "Bob (CTO, VP)")
	assert.Contains(t, prompt, "**Your direct reports**: None")
}

// TestPromptBuilder_GuidelinesOmitToolCatalogue pins the removal of the
// duplicated tool list: tool descriptions come from the tool schema, and the
// prose copy drifted (it still named Bash after Bash was deleted).
func TestPromptBuilder_GuidelinesOmitToolCatalogue(t *testing.T) {
	prompt := agent.NewPromptBuilder(agent.Profile{ID: "x", Name: "X", Role: "SWE", Locale: "en"}).
		Build()

	assert.NotContains(t, prompt, "## Available Tools")
	assert.NotContains(t, prompt, "NEVER use Bash")
	// Behavior rules survive the removal.
	assert.Contains(t, prompt, "Speak only when you add value")
	assert.True(t, strings.Contains(prompt, "[PASS]"))
}
