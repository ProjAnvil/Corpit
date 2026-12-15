package engine

import (
	"context"
	"testing"

	wocaengine "github.com/projanvil/woca/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// bootCheckpointProvider is a stub AIProvider that also exposes the woca
// checkpoint capability, as a booted WoCAProvider does.
type bootCheckpointProvider struct {
	bootProviderStub
	pending []wocaengine.Interrupt
	answers []wocaengine.CardAnswer
}

func (p *bootCheckpointProvider) PendingInterrupts() []wocaengine.Interrupt {
	return p.pending
}

func (p *bootCheckpointProvider) ResumeFromCheckpoint(_ context.Context, answers ...wocaengine.CardAnswer) error {
	p.answers = append(p.answers, answers...)
	return nil
}

func bootCheckpointInterrupt() wocaengine.Interrupt {
	return wocaengine.Interrupt{
		Kind: "approvals",
		NS:   "card-boot-1",
		Approvals: &wocaengine.ApprovalsInterrupt{Asks: []wocaengine.AskView{
			{CallID: "call-boot-1", ToolName: "Write", ToolArgs: map[string]any{"file_path": "x.txt"}},
		}},
	}
}

// TestRecoverAgentCheckpoints_RegistersPausesOnApprovalChannel pins the boot
// recovery path: after an agent boots, its rehydrated pause becomes an
// approval card visible on the existing SSE channel.
func TestRecoverAgentCheckpoints_RegistersPausesOnApprovalChannel(t *testing.T) {
	e := newBootTestEngine()
	e.ToolApproval = NewToolApprovalManager(e.EventBus)
	p := &bootCheckpointProvider{pending: []wocaengine.Interrupt{bootCheckpointInterrupt()}}
	rt := agent.NewRuntime(agent.Profile{ID: "a1", Name: "Alice"}, p, nil)
	require.NoError(t, e.AgentRegistry.Register(rt))

	var events []Event
	e.EventBus.Subscribe(EventToolApprovalNeeded, func(ev Event) { events = append(events, ev) })

	got := e.recoverAgentCheckpoints(&repository.Agent{ID: "a1", Name: "Alice"})

	require.Len(t, got, 1, "boot must register the rehydrated pause as approvable")
	assert.Equal(t, "Write", got[0].ToolName)
	assert.Len(t, e.ToolApproval.ListPending(), 1, "the pause must reach /tool-approvals")
	require.Len(t, events, 1, "the pause must reach the approval SSE channel")
	assert.Equal(t, true, events[0].Data.(map[string]any)["checkpoint"])
}

// TestRecoverAgentCheckpoints_MissingCapabilityIsHarmless covers agents whose
// provider has no checkpoint seam and engines without an approval manager.
func TestRecoverAgentCheckpoints_MissingCapabilityIsHarmless(t *testing.T) {
	e := newBootTestEngine()
	e.ToolApproval = NewToolApprovalManager(e.EventBus)
	require.NoError(t, e.AgentRegistry.Register(agent.NewRuntime(
		agent.Profile{ID: "a2", Name: "Bob"}, bootProviderStub{}, nil)))

	assert.Empty(t, e.recoverAgentCheckpoints(&repository.Agent{ID: "a2", Name: "Bob"}))
	assert.Empty(t, e.ToolApproval.ListPending())
	e.ToolApproval = nil
	assert.Empty(t, e.recoverAgentCheckpoints(&repository.Agent{ID: "a2", Name: "Bob"}))
}
