package provider

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/projanvil/langchain-golang/core/runnables"
	coretools "github.com/projanvil/langchain-golang/core/tools"
	"github.com/projanvil/woca/engine"
	wocaperm "github.com/projanvil/woca/engine/permissions"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rehydrateInputModel is INPUT-DRIVEN and stateless, following woca
// v0.4.2's hostplane_rehydrate_test.go: it answers from the shape of the
// conversation (pending tool call until its tool result appears, terminal
// text afterwards), never from a script position. A script-positioned fake
// re-issues the same tool call on the fresh model of the restarted
// process and creates a same-shaped NEW pause.
type rehydrateInputModel struct {
	*language.FakeChatModel
	toolName string
}

const rehydrateCallID = "c1"

func newRehydrateInputModel(toolName string) *rehydrateInputModel {
	return &rehydrateInputModel{
		FakeChatModel: language.NewFakeChatModel(
			language.WithCapabilities(language.ChatModelCapabilities{ToolCalling: true})),
		toolName: toolName,
	}
}

func (m *rehydrateInputModel) Invoke(_ context.Context, in []messages.Message, _ ...runnables.Option) (messages.Message, error) {
	for _, msg := range in {
		if msg.Role == messages.RoleTool && msg.ToolCallID == rehydrateCallID {
			return messages.AI("written after the restart approval"), nil
		}
	}
	return messages.Message{Role: messages.RoleAI, Content: "Writing.", ToolCalls: []messages.ToolCall{
		{ID: rehydrateCallID, Name: m.toolName, Args: map[string]any{"file_path": "x.txt", "content": "hi"}},
	}}, nil
}

func (m *rehydrateInputModel) Stream(ctx context.Context, in []messages.Message, opts ...runnables.Option) (runnables.Stream[messages.Message], error) {
	msg, err := m.Invoke(ctx, in, opts...)
	if err != nil {
		return nil, err
	}
	return runnables.NewSliceStream([]messages.Message{msg}), nil
}

func (m *rehydrateInputModel) BindTools([]coretools.Tool) (language.ChatModel, error) { return m, nil }

// rehydrateTerminalObserver is an engine.EventPlugin that captures the
// terminal RunEventEnd envelope of the resumed run. Corpit's
// ResumeFromCheckpoint drains the continuation stream in a goroutine, so
// the observer is the only way to assert the terminal state without
// touching production code.
type rehydrateTerminalObserver struct {
	mu     sync.Mutex
	result *engine.Result
	done   chan struct{}
}

func (o *rehydrateTerminalObserver) Name() string { return "corpit-rehydrate-terminal-observer" }

func (o *rehydrateTerminalObserver) Observe(_ context.Context, ev engine.RunEvent) {
	if ev.Kind != engine.RunEventEnd {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.result == nil {
		o.result = ev.Result
		close(o.done)
	}
}

func (o *rehydrateTerminalObserver) wait(t *testing.T) *engine.Result {
	t.Helper()
	select {
	case <-o.done:
	case <-time.After(30 * time.Second):
		t.Fatal("the resumed run never emitted a terminal result")
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.result
}

// TestWocaRehydrateResumeFromCheckpointAcrossProcesses is the real
// cross-process checkpoint path on Corpit's own seam: two independent
// engine assemblies sharing only {ConfigRoot}/checkpoints/checkpoints.db
// and the WithThreadID(agent_id) thread. The first process parks at an
// approval card and dies; the restarted process sees the card through
// WoCAProvider.PendingInterrupts() and drives the run to a successful
// terminal result through WoCAProvider.ResumeFromCheckpoint().
func TestWocaRehydrateResumeFromCheckpointAcrossProcesses(t *testing.T) {
	const (
		threadID = "agent-rehydrate-integration"
		toolName = "corpit_rehydrate_probe"
	)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	root := t.TempDir()
	dir := filepath.Join(root, "checkpoints")
	opts := &QueryOptions{
		AgentID:      threadID,
		Partner:      PartnerAnthropic,
		Model:        "m",
		SystemPrompt: "you are a corp agent",
		WorkingDir:   t.TempDir(),
		ConfigRoot:   root,
		MaxTurns:     6,
	}
	require.Equal(t, dir, wocaCheckpointDir(opts), "both processes must share one checkpoint dir")

	var toolRuns atomic.Int64
	newDecls := func() []ToolDefinition {
		return []ToolDefinition{{
			Name:        toolName,
			Description: "write probe",
			Handler: func(context.Context, map[string]any) (map[string]any, error) {
				toolRuns.Add(1)
				return map[string]any{"ok": true}, nil
			},
		}}
	}
	// TEST-ONLY FIXTURE (not a statement about production wiring): this
	// integration test targets the cross-process checkpoint mechanics on an
	// arbitrary host tool name, so it installs one explicit woca ask rule to
	// manufacture a controllable approval card. Production wiring is covered
	// separately by TestWocaRehydrateSupervisedPermissionTiers below, which
	// uses only wocaEngineOptions with no injected rule.
	askRule := engine.WithPermissionRules(wocaperm.Rules{Ask: []string{toolName}})

	// ── Process 1: park at the approval card and die ──────────────────
	model1 := newRehydrateInputModel(toolName)
	decls1, err := wocaToolDecls(newDecls())
	require.NoError(t, err)
	base1 := wocaEngineOptions(model1, PartnerAnthropic, decls1, opts)
	var spec1 engine.Options
	for _, fn := range base1 {
		fn(&spec1)
	}
	require.NotNil(t, spec1.Storage.Saver, "the first process must use the durable saver")
	eng1, err := wocaNewEngine(ctx, append(append([]engine.Option(nil), base1...), askRule)...)
	require.NoError(t, err, "the first process must assemble on the durable saver")
	p1 := &WoCAProvider{eng: eng1, chatModel: model1, opts: opts, checkpointDir: dir}

	s1, err := eng1.Session(ctx)
	require.NoError(t, err)
	require.Equal(t, threadID, s1.ID(), "WithThreadID must pin the first process's session")
	evs, err := s1.Ask(ctx, "write the file")
	require.NoError(t, err)
	parked := false
	var parkedView engine.Interrupt
	for ev := range evs {
		if ev.Type == engine.EventInterrupt && ev.Interrupt != nil {
			parked, parkedView = true, *ev.Interrupt
			s1.CancelTurn() // model the process death with the pause unresolved
		}
	}
	require.True(t, parked, "the first process must park at the approval card")
	require.NotEmpty(t, parkedView.Kind, "the parked card must carry a view")
	require.NoError(t, s1.Close(), "the first process must exit without answering the card")
	require.NoError(t, p1.Close(), "the first process must close its saver handle")
	assert.Equal(t, int64(0), toolRuns.Load(), "the tool must not run before approval")
	_, err = os.Stat(filepath.Join(dir, "checkpoints.db"))
	require.NoError(t, err, "the durable checkpoint database must survive the first process")

	// ── Process 2: rehydrate from the same dir, knowing only the thread ──
	// wocaEngineOptions re-acquires the process-level saver from the same
	// checkpoints.db file (p1.Close released the previous handle), so the
	// two engines share no in-memory state.
	model2 := newRehydrateInputModel(toolName)
	decls2, err := wocaToolDecls(newDecls())
	require.NoError(t, err)
	observer := &rehydrateTerminalObserver{done: make(chan struct{})}
	base2 := wocaEngineOptions(model2, PartnerAnthropic, decls2, opts)
	base2 = append(base2, askRule, engine.WithPlugins(observer))
	var spec2 engine.Options
	for _, fn := range base2 {
		fn(&spec2)
	}
	require.NotNil(t, spec2.Storage.Saver, "the restarted process must use the durable saver")
	require.NotSame(t, spec1.Storage.Saver, spec2.Storage.Saver,
		"the two processes must not share an in-memory saver instance")
	eng2, err := wocaNewEngine(ctx, base2...)
	require.NoError(t, err, "the restarted process must assemble on the same durable saver")
	p2 := &WoCAProvider{eng: eng2, chatModel: model2, opts: opts, checkpointDir: dir}
	defer p2.Close()

	cards := p2.PendingInterrupts()
	require.Len(t, cards, 1, "the rehydrated session must see the checkpointed pause card")
	assert.Equal(t, parkedView.Kind, cards[0].Kind, "the rehydrated card must match the parked view")
	require.NotEmpty(t, cards[0].NS, "the rehydrated card must carry its NS key")
	require.Equal(t, "approvals", cards[0].Kind, "the card must be an approvals card")
	require.NotNil(t, cards[0].Approvals)
	require.Len(t, cards[0].Approvals.Asks, 1)
	assert.Equal(t, toolName, cards[0].Approvals.Asks[0].ToolName)

	// Use Corpit's own Interrupt -> CardAnswer mapping, with an allow
	// approval callback (the same shape ToolApprovalManager.Resolve feeds).
	answers := wocaCardAnswers(cards[0], func(string, map[string]any) (bool, error) {
		return true, nil
	})
	require.Len(t, answers, 1)
	assert.Equal(t, cards[0].NS, answers[0].Key, "the answer must address the rehydrated card")

	require.NoError(t, p2.ResumeFromCheckpoint(ctx, answers...),
		"Corpit's checkpoint write path must start the continuation")
	final := observer.wait(t)
	require.NotNil(t, final, "the resumed run must produce a terminal result")
	assert.False(t, final.IsError, "the continuation must not end in an error result: %+v", final)
	assert.Contains(t, final.Text, "written after the restart approval",
		"the continuation must carry the post-approval model reply")
	assert.Equal(t, int64(1), toolRuns.Load(), "the approved tool must execute exactly once after restart")
	assert.Empty(t, p2.PendingInterrupts(), "no pause card may remain after the terminal result")

	// A second resume must refuse: the thread has no paused checkpoint left.
	probeSession, err := eng2.Session(ctx)
	require.NoError(t, err)
	defer probeSession.Close()
	_, err = probeSession.ResumeFromCheckpoint(ctx, answers...)
	require.Error(t, err, "a completed thread must not be resumable again")
	assert.Contains(t, err.Error(), "no paused checkpoint")
}

// TestWocaRehydrateDifferentCheckpointDirSeesNoPause is the negative
// control for the test above: when the restarted process points at a
// different ConfigRoot (hence a different checkpoints.db), the same
// WithThreadID thread has no card. This proves the durable saver, not
// process-global state, carries the pause.
func TestWocaRehydrateDifferentCheckpointDirSeesNoPause(t *testing.T) {
	const toolName = "corpit_rehydrate_other_dir"
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	decls, err := wocaToolDecls([]ToolDefinition{{
		Name: toolName,
		Handler: func(context.Context, map[string]any) (map[string]any, error) {
			return map[string]any{"ok": true}, nil
		},
	}})
	require.NoError(t, err)
	askRule := engine.WithPermissionRules(wocaperm.Rules{Ask: []string{toolName}})
	// TEST-ONLY FIXTURE: see the note in
	// TestWocaRehydrateResumeFromCheckpointAcrossProcesses. The card here is
	// a controlled fixture for the negative-control assertion about durable
	// databases, not a claim about production permission wiring.
	newOpts := func(root string) *QueryOptions {
		return &QueryOptions{
			AgentID: "agent-rehydrate-other-dir", Partner: PartnerAnthropic, Model: "m",
			WorkingDir: t.TempDir(), ConfigRoot: root, MaxTurns: 6,
		}
	}

	first := newOpts(t.TempDir())
	model1 := newRehydrateInputModel(toolName)
	eng1, err := wocaNewEngine(ctx, append(wocaEngineOptions(model1, PartnerAnthropic, decls, first), askRule)...)
	require.NoError(t, err)
	p1 := &WoCAProvider{eng: eng1, chatModel: model1, opts: first, checkpointDir: wocaCheckpointDir(first)}
	s1, err := eng1.Session(ctx)
	require.NoError(t, err)
	evs, err := s1.Ask(ctx, "write the file")
	require.NoError(t, err)
	parked := false
	for ev := range evs {
		if ev.Type == engine.EventInterrupt {
			parked = true
			s1.CancelTurn()
		}
	}
	require.True(t, parked, "setup: the first process must park")
	require.NoError(t, s1.Close())
	require.NoError(t, p1.Close())

	second := newOpts(t.TempDir())
	model2 := newRehydrateInputModel(toolName)
	eng2, err := wocaNewEngine(ctx, append(wocaEngineOptions(model2, PartnerAnthropic, decls, second), askRule)...)
	require.NoError(t, err)
	p2 := &WoCAProvider{eng: eng2, chatModel: model2, opts: second, checkpointDir: wocaCheckpointDir(second)}
	defer p2.Close()
	assert.Empty(t, p2.PendingInterrupts(),
		"the pause must not leak between distinct durable checkpoint databases")
}

// TestWocaRehydrateSupervisedPermissionTiers pins the PRODUCTION host-plane
// permission wiring: no engine option is injected, only wocaEngineOptions.
// In the supervised tier, a sensitive tool (toolPermissionMap entry whose
// Action != ActionRead, e.g. corpit_run_shell / corpit_create_task) must
// park on an approval card that PendingInterrupts() can rehydrate, while a
// read-only or unmapped tool completes the turn with no card. The bypass
// tier keeps its namespace allowlist behaviour unchanged.
func TestWocaRehydrateSupervisedPermissionTiers(t *testing.T) {
	const (
		sensitiveTool = "corpit_run_shell"    // toolPermissionMap: ActionExecute
		readOnlyTool  = "corpit_list_members" // toolPermissionMap: ActionRead
		unmappedTool  = "corpit_whoami"       // no toolPermissionMap entry
	)

	newFixture := func(t *testing.T, mode, tool string) (*WoCAProvider, *engine.Engine, *atomic.Int64) {
		t.Helper()
		var runs atomic.Int64
		// The production path derives ApprovalRequired in AsProviderTools
		// from toolPermissionMap (non-read Action), then passes the same
		// ToolDefinitions down to wocaEngineOptions. Reproduce that shape
		// here with no injected engine option.
		tds := []ToolDefinition{{
			Name:             tool,
			ApprovalRequired: tool == sensitiveTool,
			Handler: func(context.Context, map[string]any) (map[string]any, error) {
				runs.Add(1)
				return map[string]any{"ok": true}, nil
			},
		}}
		decls, err := wocaToolDecls(tds)
		require.NoError(t, err)
		opts := &QueryOptions{
			AgentID: "agent-permission-tier", Partner: PartnerAnthropic, Model: "m",
			PermissionMode: mode, WorkingDir: t.TempDir(),
			ConfigRoot: t.TempDir(), MaxTurns: 6,
		}
		model := newRehydrateInputModel(tool)
		eng, err := wocaNewEngine(context.Background(), wocaEngineOptions(model, PartnerAnthropic, decls, opts, tds...)...)
		require.NoError(t, err, "the production options must assemble an engine")
		return &WoCAProvider{
			eng: eng, chatModel: model, opts: opts, checkpointDir: wocaCheckpointDir(opts),
		}, eng, &runs
	}

	assertCompletesWithoutCard := func(t *testing.T, mode, tool string) {
		t.Helper()
		p, _, runs := newFixture(t, mode, tool)
		defer p.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		msgs, err := p.QuerySync(ctx, "use the tool", nil)
		require.NoError(t, err, "a non-asked tool call must complete the turn")
		assert.NotEmpty(t, msgs)
		assert.Equal(t, int64(1), runs.Load(), "the tool must execute exactly once")
		assert.Empty(t, p.PendingInterrupts(), "no approval card may be created")
		assert.Contains(t, strings.Join(flattenText(msgs), " "),
			"written after the restart approval", "the model must reach its post-tool reply")
	}

	t.Run("supervised sensitive tool parks on a rehydratable approval card", func(t *testing.T) {
		p, eng, runs := newFixture(t, "supervised", sensitiveTool)
		defer p.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		s, err := eng.Session(ctx)
		require.NoError(t, err)
		evs, err := s.Ask(ctx, "run the command")
		require.NoError(t, err)
		var view *engine.Interrupt
		for ev := range evs {
			if ev.Type == engine.EventInterrupt && ev.Interrupt != nil {
				v := *ev.Interrupt
				view = &v
				s.CancelTurn() // leave the card unresolved, as a process exit would
			}
		}
		require.NoError(t, s.Close())
		require.NotNil(t, view, "the supervised tier must park a sensitive tool call")
		assert.Contains(t, []string{"approvals", "permission"}, view.Kind,
			"the parked view must be a permission/approval card")
		require.NotEmpty(t, view.NS, "the parked card must carry its NS key")
		assert.Zero(t, runs.Load(), "the sensitive tool must not execute before approval")

		cards := p.PendingInterrupts()
		require.NotEmpty(t, cards, "the supervised tier must produce a rehydratable card")
		assert.Equal(t, view.Kind, cards[0].Kind, "the rehydrated card must match the parked view")
		assert.NotEmpty(t, cards[0].NS, "the rehydrated card must carry its NS key")
	})

	t.Run("supervised read-only tool produces no card", func(t *testing.T) {
		assertCompletesWithoutCard(t, "supervised", readOnlyTool)
	})

	t.Run("supervised unmapped tool produces no card", func(t *testing.T) {
		assertCompletesWithoutCard(t, "supervised", unmappedTool)
	})

	t.Run("bypass tier allows even a sensitive tool", func(t *testing.T) {
		assertCompletesWithoutCard(t, "", sensitiveTool)
	})

	t.Run("bypass tier keeps the namespace allowlist", func(t *testing.T) {
		var spec engine.Options
		for _, fn := range wocaPermissionOptions(&QueryOptions{}) {
			fn(&spec)
		}
		assert.Equal(t, "bypassPermissions", string(spec.Permission.Mode))
		require.Equal(t, []string{"corpit_.*", "mcp__.*"}, spec.Permission.Rules.Allow)
		assert.Empty(t, spec.Permission.Rules.Ask, "the bypass tier must not arm ask rules")
		action, ok := spec.Permission.Rules.Action(sensitiveTool, nil)
		require.True(t, ok, "the allowlist must match the sensitive tool")
		assert.Equal(t, wocaperm.ActionAllow, action)
	})
}

func flattenText(msgs []ProviderMessage) []string {
	var out []string
	for _, m := range msgs {
		for _, b := range m.Content {
			out = append(out, b.Text)
		}
	}
	return out
}
