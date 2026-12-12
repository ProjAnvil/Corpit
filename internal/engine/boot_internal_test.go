package engine

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

func newBootTestEngine() *Engine {
	return &Engine{
		EventBus:      NewEventBus(),
		AgentRegistry: NewAgentRegistry(),
		logger:        slog.Default(),
	}
}

type bootProviderStub struct{}

func (bootProviderStub) Name() string               { return "stub" }
func (bootProviderStub) Ping(context.Context) error { return nil }
func (bootProviderStub) QuerySync(context.Context, string, *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	return nil, nil
}
func (bootProviderStub) SupportsTools() bool { return false }
func (bootProviderStub) Close() error        { return nil }

func TestPublishBootState_TracksProgressAndHistory(t *testing.T) {
	e := newBootTestEngine()
	e.bootMu.Lock()
	e.bootTotal = 2
	e.bootRunning = true
	e.bootPending = map[string]string{"a1": "Alice", "a2": "Bob"}
	e.bootMu.Unlock()

	var got []Event
	e.EventBus.Subscribe(EventAgentBootState, func(ev Event) { got = append(got, ev) })

	require.True(t, e.AgentBooting("a1"))
	e.publishBootState("a1", "Alice", BootPhaseBooting, "")
	e.publishBootState("a2", "Bob", BootPhaseBooting, "")
	e.finishAgentBoot(&repository.Agent{ID: "a1", Name: "Alice"}, nil)
	e.finishAgentBoot(&repository.Agent{ID: "a2", Name: "Bob"}, errors.New("assembly failed"))

	st := e.BootStatus()
	assert.Equal(t, 2, st.Total)
	assert.Equal(t, 0, st.Pending)
	assert.Equal(t, 1, st.Booted)
	assert.Equal(t, 1, st.Failed)
	assert.Len(t, st.Events, 4)
	assert.Equal(t, BootPhaseFailed, st.Events[3].Phase)
	assert.Equal(t, "assembly failed", st.Events[3].Error)
	assert.False(t, e.AgentBooting("a1"))

	require.Len(t, got, 4)
	ready := got[2].Data.(map[string]any)
	assert.Equal(t, BootPhaseReady, ready["phase"])
	assert.Equal(t, 1, ready["booted"])
	assert.Equal(t, "a1", got[2].AgentID)
}

func TestStartAgentBoots_NoBootableAgentsCompletesImmediately(t *testing.T) {
	e := newBootTestEngine()
	var phases []string
	e.EventBus.Subscribe(EventAgentBootState, func(ev Event) {
		phases = append(phases, ev.Data.(map[string]any)["phase"].(string))
	})

	e.startAgentBoots([]*repository.Agent{
		{ID: "fired", Name: "Fired", Status: string(agent.StatusOffline)},
	})
	require.NoError(t, e.WaitForAgentBoots(context.Background()))

	st := e.BootStatus()
	assert.False(t, st.Running)
	assert.Equal(t, 0, st.Total)
	assert.Equal(t, []string{BootPhaseComplete}, phases)
}

func TestWaitForAgentBoots_RespectsContext(t *testing.T) {
	e := newBootTestEngine()
	e.bootMu.Lock()
	e.bootDone = make(chan struct{})
	e.bootMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	assert.ErrorIs(t, e.WaitForAgentBoots(ctx), context.DeadlineExceeded)
}

func TestCancelAgentBoots_ClearsPendingAndCancels(t *testing.T) {
	e := newBootTestEngine()
	_, cancel := context.WithCancel(context.Background())
	cancelled := false
	e.bootMu.Lock()
	e.bootCancel = func() { cancelled = true; cancel() }
	e.bootPending = map[string]string{"a1": "Alice"}
	e.bootRunning = true
	e.bootMu.Unlock()

	e.cancelAgentBoots()
	assert.True(t, cancelled)
	assert.False(t, e.BootStatus().Running)
	assert.False(t, e.AgentBooting("a1"))
}

func TestTopicTracker_SetProviderKeepsFirstRuntime(t *testing.T) {
	tt := NewTopicTracker(5, nil, nil, nil)
	first := &bootProviderStub{}
	tt.SetProvider(first)
	assert.NotNil(t, tt.prov)
	tt.SetProvider(&bootProviderStub{})
	assert.Same(t, first, tt.prov)
}
