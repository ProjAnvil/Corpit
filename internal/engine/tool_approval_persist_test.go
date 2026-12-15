package engine_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	wocaengine "github.com/projanvil/woca/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/engine"
)

// fakeResumeProvider models a woca provider that rehydrated a pause from a
// durable checkpoint after a process restart.
type fakeResumeProvider struct {
	mu        sync.Mutex
	pending   []wocaengine.Interrupt
	answers   []wocaengine.CardAnswer
	resumeErr error
	degraded  bool
}

func (f *fakeResumeProvider) CheckpointDegraded() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.degraded
}

func (f *fakeResumeProvider) setPending(views ...wocaengine.Interrupt) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pending = views
}

func (f *fakeResumeProvider) PendingInterrupts() []wocaengine.Interrupt {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]wocaengine.Interrupt(nil), f.pending...)
}

func (f *fakeResumeProvider) ResumeFromCheckpoint(_ context.Context, answers ...wocaengine.CardAnswer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.resumeErr != nil {
		return f.resumeErr
	}
	f.answers = append(f.answers, answers...)
	return nil
}

func (f *fakeResumeProvider) recordedAnswers() []wocaengine.CardAnswer {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]wocaengine.CardAnswer(nil), f.answers...)
}

func approvalsInterrupt() wocaengine.Interrupt {
	return wocaengine.Interrupt{
		Kind: "approvals",
		NS:   "card-1",
		Approvals: &wocaengine.ApprovalsInterrupt{Asks: []wocaengine.AskView{
			{CallID: "call-1", ToolName: "Write", ToolArgs: map[string]any{"file_path": "x.txt"}},
		}},
	}
}

// TestListPending_MergesCheckpointInterrupt proves a cross-process pause is
// registered as an ordinary approval card on the existing SSE channel.
func TestListPending_MergesCheckpointInterrupt(t *testing.T) {
	m, eb := newTestApprovalManager(t)
	p := &fakeResumeProvider{pending: []wocaengine.Interrupt{approvalsInterrupt()}}
	var events []engine.Event
	eb.Subscribe(engine.EventToolApprovalNeeded, func(ev engine.Event) { events = append(events, ev) })

	registered := m.RegisterCheckpointProvider("agent-9", "Alice", p)

	require.Len(t, registered, 1, "one pause ask must become one approval card")
	assert.Equal(t, "Write", registered[0].ToolName)
	assert.Equal(t, "agent-9", registered[0].AgentID)
	assert.Equal(t, "Alice", registered[0].AgentName)
	pending := m.ListPending()
	require.Len(t, pending, 1, "ListPending must merge checkpoint pauses")
	assert.Equal(t, registered[0].ID, pending[0].ID)
	require.Len(t, events, 1, "the pause must reach the existing approval SSE channel")
	assert.Equal(t, engine.EventToolApprovalNeeded, events[0].Type)
	data := events[0].Data.(map[string]any)
	assert.Equal(t, pending[0].ID, data["approval_id"], "SSE data must carry the approval id")
	assert.Equal(t, true, data["checkpoint"], "checkpoint-originated cards must be marked")
}

// TestRegisterCheckpointProvider_IsIdempotent pins stable ids so repeated
// boot registrations never duplicate a card.
func TestRegisterCheckpointProvider_IsIdempotent(t *testing.T) {
	m, _ := newTestApprovalManager(t)
	p := &fakeResumeProvider{pending: []wocaengine.Interrupt{approvalsInterrupt()}}

	first := m.RegisterCheckpointProvider("agent-9", "Alice", p)
	second := m.RegisterCheckpointProvider("agent-9", "Alice", p)

	require.Len(t, first, 1)
	require.Len(t, second, 1)
	assert.Equal(t, first[0].ID, second[0].ID, "the same card must keep the same id")
	assert.Len(t, m.ListPending(), 1, "registration must not duplicate cards")
}

// TestResolve_CheckpointPauseResumesRun proves the CardAnswer ↔
// ApprovalAnswer mapping and the ResumeFromCheckpoint handoff.
func TestResolve_CheckpointPauseResumesRun(t *testing.T) {
	m, eb := newTestApprovalManager(t)
	p := &fakeResumeProvider{pending: []wocaengine.Interrupt{approvalsInterrupt()}}
	m.RegisterCheckpointProvider("agent-9", "Alice", p)
	var resolved []engine.Event
	eb.Subscribe(engine.EventToolApprovalResolved, func(ev engine.Event) { resolved = append(resolved, ev) })

	id := m.ListPending()[0].ID
	require.NoError(t, m.Resolve(id, engine.ApprovalResponse{Decision: engine.DecisionAlwaysAllow, Message: "trusted"}))

	answers := p.recordedAnswers()
	require.Len(t, answers, 1, "resolve must drive exactly one checkpoint resume")
	assert.Equal(t, "card-1", answers[0].Key, "the answer must address the parked card")
	value, ok := answers[0].Value.(wocaengine.ApprovalAnswer)
	require.True(t, ok, "an approvals card must resume with an ApprovalAnswer")
	assert.Equal(t, wocaengine.AskDecisionView{Outcome: "allow", Grant: "session"}, value.Decisions["call-1"])
	assert.Empty(t, m.ListPending(), "the card must leave the pending view")
	require.Len(t, resolved, 1, "resolve must publish the resolved event")
	assert.Equal(t, "always_allow", resolved[0].Data.(map[string]any)["decision"])
	require.Len(t, m.ListSessionRules(), 1, "an always decision must still persist a session rule")
}

// TestResolve_CheckpointPauseDeny maps deny onto the deny outcome.
func TestResolve_CheckpointPauseDeny(t *testing.T) {
	m, _ := newTestApprovalManager(t)
	p := &fakeResumeProvider{pending: []wocaengine.Interrupt{approvalsInterrupt()}}
	m.RegisterCheckpointProvider("agent-9", "Alice", p)

	require.NoError(t, m.Resolve(m.ListPending()[0].ID, engine.ApprovalResponse{Decision: engine.DecisionDeny}))

	value := p.recordedAnswers()[0].Value.(wocaengine.ApprovalAnswer)
	assert.Equal(t, wocaengine.AskDecisionView{Outcome: "deny"}, value.Decisions["call-1"])
}

// TestResolve_CheckpointMultiAskCardIsPerAsk pins the A' display/approval
// contract: one card per ask, one CallID per resume answer, and the sibling
// card goes away (woca denies the unanswered asks of the same round).
func TestResolve_CheckpointMultiAskCardIsPerAsk(t *testing.T) {
	m, eb := newTestApprovalManager(t)
	i := approvalsInterrupt()
	i.Approvals.Asks = append(i.Approvals.Asks, wocaengine.AskView{
		CallID: "call-2", ToolName: "Bash", ToolArgs: map[string]any{"command": "ls"},
	})
	p := &fakeResumeProvider{pending: []wocaengine.Interrupt{i}}
	registered := m.RegisterCheckpointProvider("agent-9", "Alice", p)
	var resolved []engine.Event
	eb.Subscribe(engine.EventToolApprovalResolved, func(ev engine.Event) { resolved = append(resolved, ev) })

	require.Len(t, registered, 2, "each ask of the round must have its own card")
	assert.Equal(t, "Write", registered[0].ToolName)
	assert.Equal(t, "Bash", registered[1].ToolName)
	assert.Equal(t, map[string]any{"command": "ls"}, registered[1].Input)
	assert.NotEqual(t, registered[0].ID, registered[1].ID)
	require.NoError(t, m.Resolve(registered[0].ID, engine.ApprovalResponse{Decision: engine.DecisionAlwaysAllow}))

	value := p.recordedAnswers()[0].Value.(wocaengine.ApprovalAnswer)
	require.Len(t, value.Decisions, 1, "only the resolved ask must be decided")
	assert.Equal(t, wocaengine.AskDecisionView{Outcome: "allow", Grant: "session"}, value.Decisions["call-1"])
	assert.Empty(t, m.ListPending(), "sibling cards of one round must be dropped")
	require.Len(t, resolved, 2, "dropped siblings must still be closed on the SSE channel")
	rules := m.ListSessionRules()
	require.Len(t, rules, 1)
	assert.Equal(t, "Write", rules[0].ToolName, "session rules must use the real tool name")
}

// TestRegisterCheckpointProvider_ReconcilesStaleCards pins the reconcile
// contract: a pause that the provider no longer reports must leave the
// pending view and be closed on the SSE channel.
func TestRegisterCheckpointProvider_ReconcilesStaleCards(t *testing.T) {
	m, eb := newTestApprovalManager(t)
	p := &fakeResumeProvider{pending: []wocaengine.Interrupt{approvalsInterrupt()}}
	m.RegisterCheckpointProvider("agent-9", "Alice", p)
	var resolved []engine.Event
	eb.Subscribe(engine.EventToolApprovalResolved, func(ev engine.Event) { resolved = append(resolved, ev) })

	p.setPending()
	m.RegisterCheckpointProvider("agent-9", "Alice", p)

	assert.Empty(t, m.ListPending(), "a stale checkpoint card must be removed")
	require.Len(t, resolved, 1, "the stale card must be closed on the SSE channel")
	assert.Equal(t, true, resolved[0].Data.(map[string]any)["timed_out"],
		"an external resume must not look like a human decision")
}

// TestRegisterCheckpointProvider_PublishesOnlyNewCards pins that repeated
// registration does not spam the approval-card channel.
func TestRegisterCheckpointProvider_PublishesOnlyNewCards(t *testing.T) {
	m, eb := newTestApprovalManager(t)
	p := &fakeResumeProvider{pending: []wocaengine.Interrupt{approvalsInterrupt()}}
	var events []engine.Event
	eb.Subscribe(engine.EventToolApprovalNeeded, func(ev engine.Event) { events = append(events, ev) })

	m.RegisterCheckpointProvider("agent-9", "Alice", p)
	m.RegisterCheckpointProvider("agent-9", "Alice", p)
	m.RegisterCheckpointProvider("agent-9", "Alice", p)

	assert.Len(t, events, 1, "SSE must publish only newly registered cards")
}

// TestCheckpointDegraded_IsDistinguishable lets callers tell "no approvals"
// from "checkpoint persistence unavailable".
func TestCheckpointDegraded_IsDistinguishable(t *testing.T) {
	m, _ := newTestApprovalManager(t)
	assert.False(t, m.CheckpointDegraded(), "no provider means no degradation")
	healthy := &fakeResumeProvider{pending: []wocaengine.Interrupt{approvalsInterrupt()}}
	m.RegisterCheckpointProvider("agent-healthy", "Alice", healthy)
	assert.False(t, m.CheckpointDegraded(), "a healthy saver must not report degradation")

	degraded := &fakeResumeProvider{degraded: true}
	m.RegisterCheckpointProvider("agent-degraded", "Bob", degraded)
	assert.True(t, m.CheckpointDegraded(), "a degraded saver must be observable")
}

// TestResolve_CheckpointResumeFailureKeepsPause keeps the card actionable
// when the continuation cannot start.
func TestResolve_CheckpointResumeFailureKeepsPause(t *testing.T) {
	m, _ := newTestApprovalManager(t)
	p := &fakeResumeProvider{
		pending:   []wocaengine.Interrupt{approvalsInterrupt()},
		resumeErr: errors.New("no paused checkpoint"),
	}
	m.RegisterCheckpointProvider("agent-9", "Alice", p)

	id := m.ListPending()[0].ID
	assert.ErrorContains(t, m.Resolve(id, engine.ApprovalResponse{Decision: engine.DecisionAllow}), "no paused checkpoint")
	assert.Len(t, m.ListPending(), 1, "a failed resume must keep the approval card")
}

// TestListPending_KeepsInMemoryAndCheckpointCardsTogether covers the merge
// with the legacy in-memory pending map.
func TestListPending_KeepsInMemoryAndCheckpointCardsTogether(t *testing.T) {
	m, _ := newTestApprovalManager(t)
	p := &fakeResumeProvider{pending: []wocaengine.Interrupt{approvalsInterrupt()}}
	m.RegisterCheckpointProvider("agent-9", "Alice", p)

	done := make(chan struct{})
	go func() {
		defer close(done)
		m.RequestApproval("agent-1", "Bob", "Bash", map[string]any{"command": "ls"})
	}()
	require.Eventually(t, func() bool { return len(m.ListPending()) == 2 }, time.Second, 5*time.Millisecond)

	for _, card := range m.ListPending() {
		require.NoError(t, m.Resolve(card.ID, engine.ApprovalResponse{Decision: engine.DecisionDeny}))
	}
	<-done
	assert.Empty(t, m.ListPending(), "both lanes must be drained")
	assert.Len(t, p.recordedAnswers(), 1, "only the checkpoint card resumes a run")
}
