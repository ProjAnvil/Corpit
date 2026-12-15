package provider

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	lgcheckpoint "github.com/projanvil/langchain-golang/langgraph/checkpoint"
	"github.com/projanvil/woca/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestWocaCheckpointOptions_WiresSaverThreadAndDeferred pins the durable
// checkpoint seam: a saver, a thread pinned to the agent id, and the
// deferred-interrupt posture (mutually exclusive with a sync handler).
func TestWocaCheckpointOptions_WiresSaverThreadAndDeferred(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CORPIT_HOME", home)
	opts := &QueryOptions{AgentID: "agent-42"}

	var got engine.Options
	for _, fn := range wocaCheckpointOptions(opts) {
		fn(&got)
	}

	assert.Equal(t, "agent-42", got.ThreadID, "thread identity must equal the agent id")
	require.NotNil(t, got.Storage.Saver, "a durable checkpoint saver must be injected")
	assert.True(t, got.Interrupts.Deferred, "deferred interrupts must park pauses")
	assert.Nil(t, got.Interrupts.Handler, "a sync handler is mutually exclusive with deferred interrupts")
	wantDir := filepath.Join(home, "checkpoints")
	assert.Equal(t, wantDir, got.CheckpointDir, "checkpoint dir must follow CORPIT_HOME")
	_, err := os.Stat(filepath.Join(wantDir, "checkpoints.db"))
	require.NoError(t, err, "one durable checkpoints.db must exist under the checkpoint dir")
}

// TestWocaCheckpointOptions_UsesConfigRootAndSharesProcessSaver pins the
// per-corp root override and the process-level saver singleton.
func TestWocaCheckpointOptions_UsesConfigRootAndSharesProcessSaver(t *testing.T) {
	root := t.TempDir()
	opts := &QueryOptions{AgentID: "agent-7", ConfigRoot: root}

	first, second := engine.Options{}, engine.Options{}
	for _, fn := range wocaCheckpointOptions(opts) {
		fn(&first)
	}
	for _, fn := range wocaCheckpointOptions(opts) {
		fn(&second)
	}

	assert.Equal(t, filepath.Join(root, "checkpoints"), first.CheckpointDir)
	assert.Same(t, first.Storage.Saver, second.Storage.Saver,
		"all agent engines in one process must share one saver")
	_, err := os.Stat(filepath.Join(root, "checkpoints", "checkpoints.db"))
	require.NoError(t, err, "config root must carry the durable checkpoint database")
}

// TestWocaEngineOptions_WiresCheckpointSeam proves the assembled engine
// options carry the seam, not just the standalone helper.
func TestWocaEngineOptions_WiresCheckpointSeam(t *testing.T) {
	root := t.TempDir()
	opts := &QueryOptions{AgentID: "agent-77", ConfigRoot: root, Partner: PartnerAnthropic}

	var got engine.Options
	for _, fn := range wocaEngineOptions(&fakeChatModel{}, PartnerAnthropic, nil, opts) {
		fn(&got)
	}

	assert.Equal(t, "agent-77", got.ThreadID, "assembled engine must pin the agent thread")
	require.NotNil(t, got.Storage.Saver, "assembled engine must carry the durable saver")
	assert.True(t, got.Interrupts.Deferred, "assembled engine must park interrupts")
	assert.Nil(t, got.Interrupts.Handler, "the legacy sync handler must be removed")
	assert.Equal(t, filepath.Join(root, "checkpoints"), got.CheckpointDir)
}

// TestWocaCheckpointSaver_RoundTripsCheckpoint proves the saver built with
// woca's typed serde is durable, not an in-process MemorySaver.
func TestWocaCheckpointSaver_RoundTripsCheckpoint(t *testing.T) {
	dir := t.TempDir()
	saver, err := acquireWocaCheckpointSaver(dir)
	require.NoError(t, err)
	defer releaseWocaCheckpointSaver(dir)

	ctx := context.Background()
	cp := lgcheckpoint.Checkpoint{
		V: 1, ID: lgcheckpoint.NewID(1), TS: time.Now(),
		ChannelValues: map[string]any{"messages": []string{"durable"}},
	}
	stored, err := saver.Put(ctx, lgcheckpoint.Config{ThreadID: "agent-42"}, cp,
		lgcheckpoint.Metadata{Source: "loop", Step: 0, RunID: "run-1"}, nil)
	require.NoError(t, err)
	require.NotEmpty(t, stored.CheckpointID, "Put must return a checkpoint id")

	got, err := saver.GetTuple(ctx, lgcheckpoint.Config{ThreadID: "agent-42"})
	require.NoError(t, err)
	require.NotNil(t, got, "the checkpoint must be readable from the same saver")
	msgs, _ := got.Checkpoint.ChannelValues["messages"].([]string)
	require.Equal(t, []string{"durable"}, msgs, "typed channel values must survive serialization")
	_, err = os.Stat(filepath.Join(dir, "checkpoints.db"))
	require.NoError(t, err, "the checkpoint must live in the durable database")
}

// fakeCheckpointSession is the woca session subset used by the checkpoint
// seam. Injected so forwarding can be asserted without assembling an engine.
type fakeCheckpointSession struct {
	pending          []engine.Interrupt
	askEvents        []engine.Event
	resumeCalls      [][]engine.CardAnswer
	resumeFromCalls  [][]engine.CardAnswer
	resumeFromEvents []engine.Event
	blockResume      bool
	done             chan struct{}
	closed           bool
}

func (f *fakeCheckpointSession) PendingInterrupts() []engine.Interrupt { return f.pending }

func (f *fakeCheckpointSession) Resume(_ context.Context, answers ...engine.CardAnswer) error {
	f.resumeCalls = append(f.resumeCalls, answers)
	return nil
}

func (f *fakeCheckpointSession) ResumeFromCheckpoint(_ context.Context, answers ...engine.CardAnswer) (<-chan engine.Event, error) {
	f.resumeFromCalls = append(f.resumeFromCalls, answers)
	ch := make(chan engine.Event, len(f.resumeFromEvents))
	for _, ev := range f.resumeFromEvents {
		ch <- ev
	}
	if !f.blockResume {
		close(ch)
	}
	return ch, nil
}

func (f *fakeCheckpointSession) Ask(_ context.Context, _ string, _ ...engine.TurnOption) (<-chan engine.Event, error) {
	ch := make(chan engine.Event, len(f.askEvents))
	for _, ev := range f.askEvents {
		ch <- ev
	}
	close(ch)
	return ch, nil
}

func (f *fakeCheckpointSession) Close() error {
	f.closed = true
	if f.done != nil {
		close(f.done)
	}
	return nil
}

func wocaFakeProvider(s *fakeCheckpointSession) *WoCAProvider {
	s.done = make(chan struct{})
	return &WoCAProvider{
		opts: &QueryOptions{},
		openSession: func(context.Context) (wocaCheckpointSession, error) {
			return s, nil
		},
	}
}

// TestWoCAProvider_PendingInterruptsForwards pins the capability probe's
// read path: a fresh session on the pinned thread is opened and closed.
func TestWoCAProvider_PendingInterruptsForwards(t *testing.T) {
	view := engine.Interrupt{Kind: "approvals", NS: "card-1", Approvals: &engine.ApprovalsInterrupt{
		Asks: []engine.AskView{{CallID: "call-1", ToolName: "Write"}},
	}}
	s := &fakeCheckpointSession{pending: []engine.Interrupt{view}}
	p := wocaFakeProvider(s)

	got := p.PendingInterrupts()

	require.Len(t, got, 1, "pending checkpoint interrupts must be forwarded")
	assert.Equal(t, "card-1", got[0].NS)
	assert.True(t, s.closed, "the probe session must be closed")
}

// TestWoCAProvider_ResumeFromCheckpointForwards pins the write path: the
// answers reach the checkpointed run and its event stream is drained.
func TestWoCAProvider_ResumeFromCheckpointForwards(t *testing.T) {
	s := &fakeCheckpointSession{resumeFromEvents: []engine.Event{
		{Type: engine.EventResult, Result: &engine.Result{Text: "done"}},
	}}
	p := wocaFakeProvider(s)
	ans := engine.CardAnswer{Key: "card-1", Value: engine.ApprovalAnswer{
		Decisions: map[string]engine.AskDecisionView{"call-1": {Outcome: "allow"}},
	}}

	require.NoError(t, p.ResumeFromCheckpoint(context.Background(), ans))
	require.Len(t, s.resumeFromCalls, 1, "ResumeFromCheckpoint must be called once")
	require.Len(t, s.resumeFromCalls[0], 1)
	assert.Equal(t, "card-1", s.resumeFromCalls[0][0].Key)
	<-s.done
	assert.True(t, s.closed, "the continuation session must be closed after drain")
}

// TestWoCAProvider_ResumeFromCheckpointClosesSessionOnTimeout proves the
// continuation is bounded: a stalled event stream must not leak the session
// or its drain goroutine.
func TestWoCAProvider_ResumeFromCheckpointClosesSessionOnTimeout(t *testing.T) {
	s := &fakeCheckpointSession{blockResume: true}
	p := wocaFakeProvider(s)
	p.resumeTimeout = 20 * time.Millisecond

	require.NoError(t, p.ResumeFromCheckpoint(context.Background()))
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
		t.Fatal("the bounded continuation must close its session on timeout")
	}
	assert.True(t, s.closed, "timeout must close the continuation session")
}

// TestWoCAProvider_ResumeFromCheckpointReportsRepause proves a re-paused
// continuation is observable (audit hook + log) and exits cleanly instead
// of being swallowed by the drain loop.
func TestWoCAProvider_ResumeFromCheckpointReportsRepause(t *testing.T) {
	view := engine.Interrupt{Kind: "approvals", NS: "card-2", Approvals: &engine.ApprovalsInterrupt{
		Asks: []engine.AskView{{CallID: "call-2", ToolName: "Write"}},
	}}
	s := &fakeCheckpointSession{resumeFromEvents: []engine.Event{
		{Type: engine.EventInterrupt, Interrupt: &view},
	}}
	p := wocaFakeProvider(s)
	var observed []engine.Interrupt
	p.repauseObserver = func(i engine.Interrupt) { observed = append(observed, i) }

	require.NoError(t, p.ResumeFromCheckpoint(context.Background()))
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
		t.Fatal("a re-paused continuation must exit its drain goroutine")
	}
	require.Len(t, observed, 1, "the re-pause must be reported, not swallowed")
	assert.Equal(t, "card-2", observed[0].NS)
	assert.True(t, s.closed, "the session must be closed after a re-pause")
}

// TestWoCAProvider_AskAnswersDeferredInterrupts keeps the human approval
// callback semantics under the deferred posture: an EventInterrupt is
// answered through Session.Resume with the callback's decision.
func TestWoCAProvider_AskAnswersDeferredInterrupts(t *testing.T) {
	view := engine.Interrupt{Kind: "approvals", NS: "card-1", Approvals: &engine.ApprovalsInterrupt{
		Asks: []engine.AskView{{CallID: "call-1", ToolName: "Write", ToolArgs: map[string]any{"path": "x"}}},
	}}
	s := &fakeCheckpointSession{askEvents: []engine.Event{
		{Type: engine.EventInterrupt, Interrupt: &view},
		{Type: engine.EventResult, Result: &engine.Result{Text: "written"}},
	}}
	p := wocaFakeProvider(s)
	p.opts.ToolApprovalCallback = func(string, map[string]any) (bool, error) { return true, nil }

	msgs, err := p.QuerySync(context.Background(), "write", nil)

	require.NoError(t, err)
	require.NotEmpty(t, msgs, "the turn must complete after the pause is answered")
	require.Len(t, s.resumeCalls, 1, "the parked interrupt must be resumed")
	require.Len(t, s.resumeCalls[0], 1)
	assert.Equal(t, "card-1", s.resumeCalls[0][0].Key)
	ans, ok := s.resumeCalls[0][0].Value.(engine.ApprovalAnswer)
	require.True(t, ok, "the resume value must be an approvals answer")
	assert.Equal(t, "allow", ans.Decisions["call-1"].Outcome, "the callback's allow must reach the card")
}
