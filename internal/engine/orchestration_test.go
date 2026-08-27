package engine

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseMode_Valid(t *testing.T) {
	cases := []string{"freeform", "sequential", "concurrent", "handoff", "groupchat"}
	for _, s := range cases {
		t.Run(s, func(t *testing.T) {
			m, err := ParseMode(s)
			require.NoError(t, err)
			assert.Equal(t, s, m.String())
		})
	}
}

func TestParseMode_Invalid(t *testing.T) {
	cases := []string{"", "FREEFORM", "magentic", "auto", "event_driven", "random"}
	for _, s := range cases {
		t.Run(s, func(t *testing.T) {
			_, err := ParseMode(s)
			require.Error(t, err)
		})
	}
}

func TestChatOrchestrationMode_NeedsOrchestrationScheduler(t *testing.T) {
	assert.False(t, ModeFreeform.NeedsOrchestrationScheduler())
	assert.True(t, ModeSequential.NeedsOrchestrationScheduler())
	assert.True(t, ModeConcurrent.NeedsOrchestrationScheduler())
	assert.True(t, ModeHandoff.NeedsOrchestrationScheduler())
	assert.True(t, ModeGroupChat.NeedsOrchestrationScheduler())
}

func TestChatOrchestrationMode_IsCentralLoop(t *testing.T) {
	assert.False(t, ModeFreeform.IsCentralLoop())
	assert.True(t, ModeSequential.IsCentralLoop())
	assert.False(t, ModeConcurrent.IsCentralLoop())
	assert.True(t, ModeHandoff.IsCentralLoop())
	assert.False(t, ModeGroupChat.IsCentralLoop())
}

func TestMarshalConfig_Empty(t *testing.T) {
	s, err := MarshalConfig(ChatOrchestrationConfig{})
	require.NoError(t, err)
	assert.Equal(t, "", s)
}

func TestMarshalConfig_RoundTrip(t *testing.T) {
	original := ChatOrchestrationConfig{
		AgentOrder:    []string{"a", "b", "c"},
		Rounds:        2,
		SelectPerTurn: 3,
	}
	s, err := MarshalConfig(original)
	require.NoError(t, err)
	require.NotEmpty(t, s)

	got, err := UnmarshalConfig(s)
	require.NoError(t, err)
	assert.Equal(t, original, got)
}

func TestUnmarshalConfig_Empty(t *testing.T) {
	got, err := UnmarshalConfig("")
	require.NoError(t, err)
	assert.Equal(t, ChatOrchestrationConfig{}, got)
}

func TestUnmarshalConfig_Invalid(t *testing.T) {
	_, err := UnmarshalConfig("{not json")
	require.Error(t, err)
}
