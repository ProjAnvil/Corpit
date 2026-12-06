package engine

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ProjAnvil/Corpit/internal/agent"
)

func TestParticipationFromConfig(t *testing.T) {
	def := agent.DefaultParticipationConfig()

	// Absent → defaults (never the zero struct).
	for _, json := range []string{``, `{}`, `{"workspace_scope":"src"}`, `not json`} {
		got := participationFromConfig(json)
		assert.Equal(t, def, got, "config %q must resolve to defaults", json)
	}

	// Present → wholesale replace, zero fields included (operator owns
	// every field).
	got := participationFromConfig(`{"participation":{"consider_threshold":0.1,"mention_override":false}}`)
	assert.InDelta(t, 0.1, got.ConsiderThreshold, 0.001)
	assert.False(t, got.MentionOverride, "explicit false must win over the default true")
	assert.InDelta(t, 0.0, got.ReplyNowThreshold, 0.001, "wholesale replace keeps unset fields zero")

	// The realistic override: defaults with one knob.
	full := def
	full.ConsiderThreshold = 0.2
	got2 := participationFromConfig(`{"participation":{"reply_now_threshold":0.75,"consider_threshold":0.2,"mention_override":true,"graph_weight":0.45,"semantic_weight":0.35,"topic_weight":0.2,"max_replies_per_minute":3,"proactive_enabled":true,"silence_trigger_mins":30}}`)
	assert.Equal(t, full, got2)
}

// TestBootAgentParticipationDefaults pins the zero-value fix end-to-end:
// every booted runtime carries non-zero Participation (MentionOverride on),
// without which the @mention 0.85 boost silently never applies.
func TestBootAgentParticipationDefaults(t *testing.T) {
	// Boot path resolution itself is covered by the registry suite; here we
	// pin the resolver the boot path calls, which is the contract that
	// keeps Profile.Participation non-zero.
	got := participationFromConfig(`{}`)
	assert.True(t, got.MentionOverride)
	assert.NotZero(t, got.ReplyNowThreshold)
	assert.NotZero(t, got.ConsiderThreshold)
}
