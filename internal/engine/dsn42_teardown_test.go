package engine

// DSN_42 W1: provider teardown on agent exit paths. langchain providers own
// external MCP connections (stdio children / HTTP sessions); every exit
// path must close them BEFORE the runtime leaves the registry.

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

type countingCloseProvider struct {
	closes atomic.Int32
}

func (c *countingCloseProvider) Name() string { return "counting" }
func (c *countingCloseProvider) Ping(context.Context) error {
	return nil
}
func (c *countingCloseProvider) QuerySync(context.Context, string, *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	return nil, nil
}
func (c *countingCloseProvider) SupportsTools() bool { return false }
func (c *countingCloseProvider) Close() error {
	c.closes.Add(1)
	return nil
}

func TestFireAndShutdownClosesProvider(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	fired := ccCreateAgent(t, eng.DB, corp.ID, "TD-Fire", "R", "IC")

	prov := &countingCloseProvider{}
	rt := agent.NewRuntime(agent.Profile{ID: fired.ID, Name: fired.Name, Role: "R", Level: "IC"}, prov, nil)
	require.NoError(t, eng.AgentRegistry.Register(rt))

	require.NoError(t, eng.FireAndShutdown(ctx, fired.ID))
	assert.EqualValues(t, 1, prov.closes.Load(), "FireAndShutdown must close the provider exactly once")
	_, still := eng.AgentRegistry.Get(fired.ID)
	assert.False(t, still)
}

func TestCloseAgentProviderToleratesMissingRuntime(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	assert.NotPanics(t, func() { eng.closeAgentProvider("ghost-agent") })
}

func TestEngineStopClosesProvidersAndKeepsRegistry(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	prov := &countingCloseProvider{}
	rt := agent.NewRuntime(agent.Profile{ID: "td-stop", Name: "TD", Role: "R", Level: "IC"}, prov, nil)
	require.NoError(t, eng.AgentRegistry.Register(rt))

	require.NoError(t, eng.Stop())
	assert.EqualValues(t, 1, prov.closes.Load(), "Stop must close every registered provider")

	// Existing semantics: Stop keeps agents registered (Stop→Start must
	// keep working) — only their status flips offline.
	_, ok := eng.AgentRegistry.Get(rt.Profile.ID)
	assert.True(t, ok, "Stop must NOT unregister agents (restart path)")
}

func TestMcpRebootCandidate(t *testing.T) {
	// DSN_45: claude is gone; langchain is the only MCP-mounting engine.
	assert.False(t, mcpRebootCandidate(&repository.Agent{Provider: "claude"}))
	assert.True(t, mcpRebootCandidate(&repository.Agent{Provider: "langchain"}), "langchain mounts MCP via partners/mcp (DSN_42 W1)")
	assert.False(t, mcpRebootCandidate(&repository.Agent{Provider: "openai"}))
	assert.False(t, mcpRebootCandidate(&repository.Agent{Provider: "gemini"}))
	assert.False(t, mcpRebootCandidate(&repository.Agent{Provider: ""}))
}
