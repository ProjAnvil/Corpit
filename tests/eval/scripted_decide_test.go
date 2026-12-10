//go:build eval

package eval

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

func newDecideCtx(trigger string) *provider.DecideContext {
	return &provider.DecideContext{TriggerMessage: trigger}
}

func TestScriptedDecideExplicitDecision(t *testing.T) {
	source := NewScriptSource()
	source.AddAgent("Bob")
	source.Add(ScriptedRule{
		Once: true, ForAgent: "Bob", Match: "risk-review",
		Decision: &ScriptedDecision{Reply: true, Reason: "my domain"},
		Reply:    "answer",
	})
	p := NewScriptedProvider(source, nil, &provider.QueryOptions{SystemPrompt: "- **Name**: Bob"})

	dec, err := p.DecideReply(context.Background(), newDecideCtx("风险盘点 risk-review 请回答"))
	require.NoError(t, err)
	require.NotNil(t, dec)
	assert.True(t, dec.Reply)
	assert.Equal(t, "my domain", dec.Reason)

	// peek must not consume: the answer stage still matches the rule.
	rule, ok := source.match("Bob", "…risk-review…")
	require.True(t, ok, "decide must leave the rule for the answer stage")
	assert.Equal(t, "answer", rule.Reply)
}

func TestScriptedDecideSilenceSemantics(t *testing.T) {
	source := NewScriptSource()
	source.AddAgent("Alice")
	source.AddAgent("Diana")
	// Matched rule WITHOUT explicit Decision → silence (conservative
	// default keeps pre-decider broadcast behaviour; no opt-in, no voice).
	source.Add(ScriptedRule{ForAgent: "Alice", Match: "risk", Reply: "would have replied"})
	p := NewScriptedProvider(source, nil, &provider.QueryOptions{SystemPrompt: "- **Name**: Alice"})

	dec, err := p.DecideReply(context.Background(), newDecideCtx("risk question"))
	require.NoError(t, err)
	require.NotNil(t, dec)
	assert.False(t, dec.Reply)
	assert.Contains(t, dec.Reason, "no explicit decision")

	// No rule match at all → silence.
	d2, err := NewScriptedProvider(source, nil, &provider.QueryOptions{SystemPrompt: "- **Name**: Diana"}).
		DecideReply(context.Background(), newDecideCtx("risk question"))
	require.NoError(t, err)
	assert.False(t, d2.Reply)
	assert.Contains(t, d2.Reason, "no rule matched")

	// Nil context → silence, never an error (ReplyDecider contract).
	dec3, err := p.DecideReply(context.Background(), nil)
	require.NoError(t, err)
	assert.False(t, dec3.Reply)
}

func TestExactlyOneReplierMetric(t *testing.T) {
	deps := &EvalDeps{AgentNameToID: map[string]string{"Alice": "ag-1", "Bob": "ag-2"}}

	one := &EvalTrace{
		Deps: deps,
		AgentMessages: []*repository.Message{
			{SenderID: "ag-2", Content: "要点总结"},
		},
	}
	res := ExactlyOneAgentRepliedMetric().Evaluate(one)
	assert.True(t, res.Passed)
	assert.Contains(t, res.Reason, "Bob(1 msgs)")

	two := &EvalTrace{
		Deps: deps,
		AgentMessages: []*repository.Message{
			{SenderID: "ag-1", Content: "我也来说"},
			{SenderID: "ag-1", Content: "补充"},
			{SenderID: "ag-2", Content: "要点总结"},
		},
	}
	res2 := ExactlyOneAgentRepliedMetric().Evaluate(two)
	assert.False(t, res2.Passed)
	assert.Contains(t, res2.Reason, "diffusion")
}

// TestScriptSourceResolveAgentLocalizedIdentity pins the identity anchor for
// both prompt locales.  The production default is zh-CN, so an English-only
// anchor leaves every ForAgent rule unmatched and the whole scripted harness
// goes silent.
func TestScriptSourceResolveAgentLocalizedIdentity(t *testing.T) {
	source := NewScriptSource()
	source.AddAgent("Alice")
	source.AddAgent("Bob")

	cases := []struct {
		name   string
		prompt string
		want   string
	}{
		{"english identity", "## Identity\n- **Name**: Bob\n- **Position**: VP", "Bob"},
		{"chinese identity", "## 身份\n- **姓名**: Alice\n- **职位**: CEO", "Alice"},
		{"colleague line is not identity", "## 同事\n- **Bob** — VP（Engineering）", ""},
		{"no identity row", "plain prompt without an identity layer", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, source.resolveAgent(tc.prompt),
				"the identity row must resolve for the seeded locale")
		})
	}
}

// TestScriptedProviderMatchesRealChinesePrompt drives the production
// PromptBuilder, so a change in the identity layer format breaks a fast unit
// test instead of the four-minute harness.
func TestScriptedProviderMatchesRealChinesePrompt(t *testing.T) {
	source := NewScriptSource()
	source.AddAgent("Bob")
	source.Add(ScriptedRule{ForAgent: "Bob", Match: "deploy", Reply: "deployed"})

	prompt := agent.NewPromptBuilder(agent.Profile{
		ID: "b", Name: "Bob", Role: "VP", Locale: "zh-CN",
	}).Build()
	p := NewScriptedProvider(source, nil, &provider.QueryOptions{SystemPrompt: prompt})

	msgs, err := p.QuerySync(context.Background(), "please deploy the service", nil)
	require.NoError(t, err)
	require.NotEmpty(t, msgs)
	last := msgs[len(msgs)-1]
	require.NotEmpty(t, last.Content)
	assert.Equal(t, "deployed", last.Content[0].Text,
		"the ForAgent rule must match against the production prompt")
}
