package engine_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestConversationConfigFromSettings_PropagatesStreamOutput (DSN_29 P0-B)
// verifies that ConversationConfigFromSettings reads sc.StreamOutput from the
// database and surfaces it on the returned RoomConversationConfig. Before the
// fix this method ignored StreamOutput, so the event-driven scheduler that
// consumes the config silently kept the default and never honored the corp-wide
// streaming toggle.
func TestConversationConfigFromSettings_PropagatesStreamOutput(t *testing.T) {
	tests := []struct {
		name     string
		enabled  bool
		expected bool
	}{
		{name: "streaming enabled", enabled: true, expected: true},
		{name: "streaming disabled", enabled: false, expected: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			eng, corp, db := setupGroupChatEngine(t)
			defer eng.Stop()

			// Seed a scheduler_configs row with the StreamOutput flag set.
			// Create() writes all fields, so the row is authoritative.
			repo := repository.NewSchedulerConfigRepo(db.DB)
			require.NoError(t, repo.Create(context.Background(), &repository.SchedulerConfig{
				CorpID:       corp.ID,
				StreamOutput: tc.enabled,
			}))

			cfg := eng.ConversationConfigFromSettings()
			assert.Equal(t, tc.expected, cfg.StreamOutput,
				"ConversationConfigFromSettings must propagate sc.StreamOutput")
		})
	}
}

// TestConversationConfigFromSettings_NoRow_FallsBackToDefault verifies the
// "no scheduler_configs row" path returns the default (StreamOutput=true) so
// fresh installs stream by default — matching AutoChatConfigFromSettings.
func TestConversationConfigFromSettings_NoRow_FallsBackToDefault(t *testing.T) {
	eng, _, _ := setupGroupChatEngine(t)
	defer eng.Stop()

	cfg := eng.ConversationConfigFromSettings()
	// DefaultConversationConfig sets StreamOutput=true; the engine returns
	// this when no row is found (GetByCorpID errors → early return).
	assert.True(t, cfg.StreamOutput,
		"no scheduler_configs row should yield the default (StreamOutput=true)")
}

// TestEventDrivenConfigFromSettings_PropagatesStreamOutput (DSN_29 P0-B) is the
// event-driven scheduler counterpart. The event_scheduler is the consumer of
// EventDrivenConfig, so this is the path that actually drives streaming in
// event-driven rooms.
func TestEventDrivenConfigFromSettings_PropagatesStreamOutput(t *testing.T) {
	eng, corp, db := setupGroupChatEngine(t)
	defer eng.Stop()

	repo := repository.NewSchedulerConfigRepo(db.DB)
	require.NoError(t, repo.Create(context.Background(), &repository.SchedulerConfig{
		CorpID:       corp.ID,
		StreamOutput: false,
	}))

	cfg := eng.EventDrivenConfigFromSettings()
	assert.False(t, cfg.StreamOutput,
		"EventDrivenConfigFromSettings must propagate sc.StreamOutput=false")
}

// TestEventDrivenConfigFromSettings_Default_True verifies the default-streams
// behavior: a fresh corp with no row gets StreamOutput=true, matching the
// AutoChatConfig default. This is the contract event_scheduler relies on.
func TestEventDrivenConfigFromSettings_Default_True(t *testing.T) {
	eng, _, _ := setupGroupChatEngine(t)
	defer eng.Stop()

	cfg := eng.EventDrivenConfigFromSettings()
	assert.True(t, cfg.StreamOutput,
		"fresh corp should default to streaming; got StreamOutput=false")
}

// TestAutoChatConfigFromSettings_PropagatesStreamOutput_Regression is a
// regression guard for the existing AutoChat path: it should still honor the
// StreamOutput toggle. This test predates P0-B but lives here as a sibling so
// the three "FromSettings → StreamOutput" wirings are visible in one place.
func TestAutoChatConfigFromSettings_PropagatesStreamOutput_Regression(t *testing.T) {
	eng, corp, db := setupGroupChatEngine(t)
	defer eng.Stop()

	repo := repository.NewSchedulerConfigRepo(db.DB)
	require.NoError(t, repo.Create(context.Background(), &repository.SchedulerConfig{
		CorpID:       corp.ID,
		StreamOutput: false,
	}))

	cfg := eng.AutoChatConfigFromSettings()
	assert.False(t, cfg.StreamOutput,
		"AutoChatConfigFromSettings must still propagate sc.StreamOutput (P0-B regression guard)")
}
