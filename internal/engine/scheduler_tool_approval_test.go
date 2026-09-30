package engine_test

// scheduler_tool_approval_test.go — every conversational scheduler must
// inject a per-turn, room-scoped ToolApprovalCallback next to its retry
// callback, so supervised-mode approvals raised during a turn carry the
// room that triggered it (no-room boot fallback stays for enforcer paths).

import (
	"context"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// approvalOptsProvider captures the per-call QueryOptions the runtime hands
// to the provider and returns a fixed reply.
type approvalOptsProvider struct {
	gotOpts chan *provider.QueryOptions
}

func newApprovalOptsProvider() *approvalOptsProvider {
	return &approvalOptsProvider{gotOpts: make(chan *provider.QueryOptions, 4)}
}

func (p *approvalOptsProvider) Name() string               { return "approval-opts" }
func (p *approvalOptsProvider) Ping(context.Context) error { return nil }
func (p *approvalOptsProvider) SupportsTools() bool        { return false }
func (p *approvalOptsProvider) Close() error               { return nil }
func (p *approvalOptsProvider) QuerySync(_ context.Context, _ string, opts *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	p.gotOpts <- opts
	return []provider.ProviderMessage{{
		Role: provider.RoleAssistant,
		Content: []provider.ContentBlock{
			{Type: provider.ContentText, Text: "ok"},
		},
	}}, nil
}

// fireApprovalCallback invokes the captured ToolApprovalCallback in a
// goroutine (it blocks on the approval manager), waits for the pending
// approval and asserts it carries roomID + agentName, then denies it.
func fireApprovalCallback(t *testing.T, mgr *engine.ToolApprovalManager, cb provider.ToolApprovalCallback, roomID, agentName string) {
	t.Helper()
	require.NotNil(t, cb, "scheduler must inject a ToolApprovalCallback")
	allowed := make(chan bool, 1)
	go func() {
		allow, err := cb("Bash", map[string]any{"command": "ls"})
		require.NoError(t, err)
		allowed <- allow
	}()

	require.Eventually(t, func() bool {
		return len(mgr.ListPending()) == 1
	}, 2*time.Second, 10*time.Millisecond)

	pending := mgr.ListPending()
	require.Len(t, pending, 1)
	assert.Equal(t, roomID, pending[0].RoomID, "pending approval must carry the room ID")
	assert.Equal(t, agentName, pending[0].AgentName, "pending approval must carry the agent display name")

	require.NoError(t, mgr.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionDeny}))
	select {
	case allow := <-allowed:
		assert.False(t, allow, "deny decision must map to allow=false")
	case <-time.After(2 * time.Second):
		t.Fatal("approval callback did not return after resolve")
	}
}

func registerApprovalOptsAgent(t *testing.T, db *storage.DB, corpID, name string, registry *engine.AgentRegistry) (*repository.Agent, *approvalOptsProvider) {
	t.Helper()
	ag := createTestAgent(t, db, corpID, name, "CEO", "CEO")
	prov := newApprovalOptsProvider()
	rt := agent.NewRuntime(agent.Profile{ID: ag.ID, Name: name, Role: "CEO", Level: agent.OrgLevel("CEO")}, prov, nil)
	require.NoError(t, registry.Register(rt))
	return ag, prov
}

// nextOpts pulls one captured QueryOptions payload from the provider.
func nextOpts(t *testing.T, p *approvalOptsProvider) *provider.QueryOptions {
	t.Helper()
	select {
	case opts := <-p.gotOpts:
		return opts
	case <-time.After(2 * time.Second):
		t.Fatal("scheduler never invoked the provider")
		return nil
	}
}

func TestEventDrivenScheduler_InjectsRoomScopedToolApproval(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	approvalMgr := engine.NewToolApprovalManager(eventBus)
	approvalMgr.SetTimeout(2 * time.Second)

	room, err := chatMgr.CreateRoom(ctx, "approvals-room", "test", "human")
	require.NoError(t, err)
	ag, prov := registerApprovalOptsAgent(t, db, corp.ID, "Alice", registry)

	cfg := engine.DefaultEventDrivenConfig()
	cfg.StreamOutput = false // deterministic sync Chat path
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.SetToolApprovalManager(approvalMgr)

	require.NoError(t, sched.RetryAgent(ctx, ag.ID, nil, "retry-msg-1"))

	opts := nextOpts(t, prov)
	fireApprovalCallback(t, approvalMgr, opts.ToolApprovalCallback, room.ID, "Alice")
}

func TestOrchestrationScheduler_InjectsRoomScopedToolApproval(t *testing.T) {
	db, corp, chatMgr, _, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	approvalMgr := engine.NewToolApprovalManager(eventBus)
	approvalMgr.SetTimeout(2 * time.Second)

	room, err := chatMgr.CreateRoom(ctx, "orch-approvals-room", "test", "human")
	require.NoError(t, err)
	ag, prov := registerApprovalOptsAgent(t, db, corp.ID, "Bob", registry)

	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID:       room.ID,
		Mode:         engine.ModeSequential,
		ChatMgr:      chatMgr,
		Registry:     registry,
		EventBus:     eventBus,
		MaxTurns:     5,
		ThinkTimeout: 5 * time.Second,
	})
	require.NoError(t, err)
	sched.SetToolApprovalManager(approvalMgr)

	trigger := &repository.Message{ID: repository.NewID(), RoomID: room.ID, SenderID: "human", Content: "hi"}
	require.NoError(t, sched.RetryAgent(ctx, ag.ID, trigger, "retry-msg-2"))

	opts := nextOpts(t, prov)
	fireApprovalCallback(t, approvalMgr, opts.ToolApprovalCallback, room.ID, "Bob")
}

func TestAutoChatScheduler_InjectsRoomScopedToolApproval(t *testing.T) {
	db, corp, chatMgr, _, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	approvalMgr := engine.NewToolApprovalManager(eventBus)
	approvalMgr.SetTimeout(2 * time.Second)

	room, err := chatMgr.CreateRoom(ctx, "dm-approvals-room", "test", "human")
	require.NoError(t, err)
	ag, prov := registerApprovalOptsAgent(t, db, corp.ID, "Carol", registry)

	cfg := engine.DefaultAutoChatConfig()
	cfg.StreamOutput = false // one-shot direct-reply path
	sched := engine.NewAutoChatScheduler(room.ID, cfg, chatMgr, registry, eventBus, nil, nil, nil, nil, nil)
	sched.SetToolApprovalManager(approvalMgr)

	trigger := &repository.Message{ID: repository.NewID(), RoomID: room.ID, SenderID: "human", Content: "hi"}
	require.NoError(t, sched.RetryAgent(ctx, ag.ID, trigger, "retry-msg-3"))

	opts := nextOpts(t, prov)
	fireApprovalCallback(t, approvalMgr, opts.ToolApprovalCallback, room.ID, "Carol")
}
