package engine

import (
	"bytes"
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// This file closes small scheduler gaps left after the coverage sweep:
// WithCorpLogger wiring, every logCorp level branch, and the work-cycle
// helpers tryAssignNextTask / pollAssignWork / idleMonitor guard paths.

func scvCaptureLogger() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})), &buf
}

func TestEventDrivenSchedulerWithCorpLoggerAndLevels(t *testing.T) {
	l, buf := scvCaptureLogger()
	s := (&EventDrivenScheduler{}).WithCorpLogger(l)
	require.NotNil(t, s.corpLogger)

	for _, lvl := range []struct {
		name  string
		call  func()
		level string
	}{
		{"debug", func() { s.logCorp(slog.LevelDebug, "m", "k", "v") }, "level=DEBUG"},
		{"info", func() { s.logCorp(slog.LevelInfo, "m", "k", "v") }, "level=INFO"},
		{"warn", func() { s.logCorp(slog.LevelWarn, "m", "k", "v") }, "level=WARN"},
		{"error", func() { s.logCorp(slog.LevelError, "m", "k", "v") }, "level=ERROR"},
	} {
		buf.Reset()
		lvl.call()
		assert.Contains(t, buf.String(), lvl.level, lvl.name)
		assert.Contains(t, buf.String(), "component=event_scheduler")
	}

	// No corp logger configured → silent no-op.
	(&EventDrivenScheduler{}).logCorp(slog.LevelInfo, "m")
}

func TestOrchestrationSchedulerWithCorpLogger(t *testing.T) {
	l, buf := scvCaptureLogger()
	s := (&OrchestrationScheduler{}).WithCorpLogger(l)
	require.NotNil(t, s.corpLogger)
	s.corpLogger.Warn("hello")
	assert.Contains(t, buf.String(), "component=orchestration_scheduler")
}

func TestAutoChatSchedulerLogCorpNilBranch(t *testing.T) {
	// The nil-corpLogger early return is the remaining uncovered branch.
	(&AutoChatScheduler{}).logCorp(slog.LevelInfo, "m")
}

// tryAssignNextTask: busy agent, no created tasks, and the happy path.
func TestWorkCycleTryAssignNextTaskBranches(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	env := scvWorkEnv(t, db)
	ctx := context.Background()
	cfg := DefaultWorkCycleConfig()
	wcs := NewWorkCycleScheduler(env.eng, cfg)

	// Busy agent returns immediately (no created task is consumed).
	wcs.SimulateActiveLoad(env.agentID, cfg.MaxConcurrentPerAgent)
	wcs.tryAssignNextTask(ctx, env.agentID)

	// No created tasks at all.
	wcs.SimulateActiveLoad(env.agentID, 0)
	wcs.tryAssignNextTask(ctx, env.agentID)

	// Happy path: a created, unassigned task gets assigned to the agent.
	task, err := env.eng.TaskManager.CreateTask(ctx, "next-up", "work", "human", 2, env.roomID)
	require.NoError(t, err)
	wcs.tryAssignNextTask(ctx, env.agentID)
	got, err := env.eng.TaskManager.GetTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusAssigned, got.Status)
	assert.Equal(t, env.agentID, got.AssignedTo)
}

// pollAssignWork error branch: a closed DB makes ListTasks fail silently.
func TestWorkCyclePollAssignWorkListError(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	env := scvWorkEnv(t, db)

	wcs := NewWorkCycleScheduler(env.eng, DefaultWorkCycleConfig())
	require.NoError(t, db.Close())
	// Must not panic; the error branch returns after logging.
	wcs.pollAssignWork(context.Background())
}

// idleMonitor with idleTimeout<=0 exits immediately; with cancellation it
// also exits promptly (the 30s idle branch itself is too slow to unit-test).
func TestEventDrivenIdleMonitorExits(t *testing.T) {
	s := &EventDrivenScheduler{idleTimeout: 0}
	done := make(chan struct{})
	go func() { s.idleMonitor(context.Background()); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("idleMonitor with idleTimeout<=0 must return immediately")
	}

	s2 := &EventDrivenScheduler{idleTimeout: time.Hour}
	ctx, cancel := context.WithCancel(context.Background())
	done2 := make(chan struct{})
	go func() { s2.idleMonitor(ctx); close(done2) }()
	cancel()
	select {
	case <-done2:
	case <-time.After(2 * time.Second):
		t.Fatal("idleMonitor must exit on context cancellation")
	}
}

// scvWorkEnv is a minimal internal-package work-scheduler environment on a
// single in-memory DB (full schema).
func scvWorkEnv(t *testing.T, db *storage.DB) *scvWorkEnvOut {
	t.Helper()
	t.Setenv("CORPIT_HOME", t.TempDir())

	eng := NewEngine(nil, db.DB, db.DB)
	ctx := context.Background()
	corp := &repository.Corp{Name: "ScvCorp", Mission: "test", Config: "{}"}
	require.NoError(t, eng.CorpManager.CreateCorpRecord(ctx, corp))
	eng.SetCorpID(corp.ID)
	eng.SetCorpInfo(corp.Name, corp.Mission)
	eng.InitManagers()

	room, err := eng.ChatRoomManager.CreateRoom(ctx, "scv-room", "work", "system")
	require.NoError(t, err)

	ag := &repository.Agent{CorpID: corp.ID, Name: "ScvAgent", Role: "Engineer", Level: "IC", Provider: "mock", Status: "idle", Config: "{}"}
	require.NoError(t, repository.NewAgentRepo(eng.DB).Create(ctx, ag))
	require.NoError(t, eng.AgentRegistry.Register(scvNewRuntime(ag.ID, ag.Name)))
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, ag.ID))

	t.Cleanup(func() {
		eng.Stop()
	})
	return &scvWorkEnvOut{eng: eng, roomID: room.ID, agentID: ag.ID}
}

type scvWorkEnvOut struct {
	eng     *Engine
	roomID  string
	agentID string
}

// scvStubProvider is a minimal AIProvider for registry wiring.
type scvStubProvider struct{}

func (scvStubProvider) Name() string               { return "scv-stub" }
func (scvStubProvider) Ping(context.Context) error { return nil }
func (scvStubProvider) SupportsTools() bool        { return false }
func (scvStubProvider) Close() error               { return nil }
func (scvStubProvider) QuerySync(context.Context, string, *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	return nil, nil
}

func scvNewRuntime(agentID, name string) *agent.Runtime {
	return agent.NewRuntime(agent.Profile{ID: agentID, Name: name, Role: "Engineer", Level: agent.LevelIC}, scvStubProvider{}, nil)
}
