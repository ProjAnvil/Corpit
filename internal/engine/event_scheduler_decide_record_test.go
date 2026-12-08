package engine_test

import (
	"context"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestEventScheduler_DecideRecord_Silence proves the group-chat decide stage
// persists its verdict and publishes agent.participation even when the agent
// stays silent. Silence returns before the answer path, so a record written
// only after the answer would never exist for this branch.
func TestEventScheduler_DecideRecord_Silence(t *testing.T) {
	rec, evtData := runDecideRecordTurn(t, &provider.ReplyDecision{
		Reply:    false,
		Reason:   "the question belongs to the backend team",
		Thinking: "I read the last three messages. Nobody asked me directly, and Bob already owns this topic. I should stay silent.",
	})

	assert.Equal(t, "SILENCE", rec.FinalAction)
	assert.Equal(t, "SILENCE", rec.MonologueAction)
	assert.Equal(t, "the question belongs to the backend team", rec.Reasoning)
	assert.Contains(t, rec.ThinkingText, "Bob already owns this topic")
	assert.Equal(t, "CONSIDER", rec.Decision)
	assert.Equal(t, "event_scheduler", rec.SelectedBy)
	assert.False(t, rec.CreatedAt.IsZero(), "CreatedAt must be backfilled for the SSE payload")

	// The SSE payload must match the row the REST endpoint reads later.
	assert.Equal(t, rec, evtData)
}

// TestEventScheduler_DecideRecord_Reply proves a REPLY verdict is recorded at
// the decide point, before the answer is drafted. The thinking page must show
// the decision even if the answer call later fails.
func TestEventScheduler_DecideRecord_Reply(t *testing.T) {
	rec, evtData := runDecideRecordTurn(t, &provider.ReplyDecision{
		Reply:    true,
		Reason:   "I own the deployment plan",
		Thinking: "This is a direct question about my release checklist. I should answer with the current dates.",
	})

	assert.Equal(t, "REPLY", rec.FinalAction)
	assert.Equal(t, "REPLY", rec.MonologueAction)
	assert.Equal(t, "I own the deployment plan", rec.Reasoning)
	assert.Contains(t, rec.ThinkingText, "release checklist")
	assert.Equal(t, rec, evtData)
}

// runDecideRecordTurn drives one group-room turn through the event-driven
// scheduler and returns the persisted record plus the agent.participation
// payload. It verifies the REST-visible row matches the SSE payload.
func runDecideRecordTurn(t *testing.T, decision *provider.ReplyDecision) (*repository.DecisionRecord, *repository.DecisionRecord) {
	t.Helper()
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag := createTestAgent(t, db, corp.ID, "Alice", "CEO", "CEO")
	base := newMockProvider("Here is the deployment plan.")
	prov := &decidingMockProvider{mockAIProvider: base, decision: decision}
	rt := agent.NewRuntime(agent.Profile{
		ID: ag.ID, Name: "Alice", Role: "CEO",
	}, prov, nil)
	require.NoError(t, registry.Register(rt))
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))

	repo := repository.NewDecisionRecordRepo(db.DB)

	participation := make(chan engine.Event, 8)
	eventBus.Subscribe(engine.EventParticipation, func(e engine.Event) { participation <- e })

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.SetDecisionRepo(repo)
	sched.Start(ctx)
	defer sched.Stop()

	msg, err := chatMgr.SendMessage(ctx, room.ID, "human", "what is the release date?", repository.MessageTypeText)
	require.NoError(t, err)

	var evt engine.Event
	select {
	case evt = <-participation:
	case <-time.After(5 * time.Second):
		t.Fatal("expected agent.participation from the decide stage")
	}

	payload, ok := evt.Data.(*repository.DecisionRecord)
	require.True(t, ok, "agent.participation must carry the decision record")
	require.NotEmpty(t, payload.ID, "the record must have an ID before it is published")
	assert.Equal(t, ag.ID, payload.AgentID)
	assert.Equal(t, room.ID, payload.RoomID)
	assert.Equal(t, msg.ID, payload.EventID, "EventID must point at the trigger message")

	stored, err := repo.GetByID(ctx, payload.ID)
	require.NoError(t, err, "the decide record must be persisted")
	assert.Equal(t, payload.ThinkingText, stored.ThinkingText)
	assert.Equal(t, payload.Reasoning, stored.Reasoning)
	assert.Equal(t, payload.FinalAction, stored.FinalAction)
	assert.True(t, stored.CreatedAt.Equal(payload.CreatedAt))

	return stored, payload
}
