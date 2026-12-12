package engine_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runtimeNames returns the names of every agent currently registered.
func runtimeNames(eng *engine.Engine) []string {
	out := make([]string, 0)
	for _, rt := range eng.AgentRegistry.List() {
		if rt == nil {
			continue
		}
		out = append(out, rt.Profile.Name)
	}
	return out
}

// TestSwitchCorp_ReplacesTheRunningTeam is the core guarantee: after a switch,
// the registry holds the new corp's team and nothing from the old one. Without
// the explicit unregister, Stop() would leave the previous corp's agents in
// place (it keeps them registered on purpose so same-corp restarts work).
func TestSwitchCorp_ReplacesTheRunningTeam(t *testing.T) {
	eng, _ := newTestEngine(t)
	ctx := context.Background()

	// Alpha: an IT studio, seeded and booted like a normal startup.
	require.NoError(t, eng.SeedCorpFromTemplate(ctx, "it-studio", "Alpha", "a", nil))
	alphaID := eng.CorpID()
	require.NoError(t, eng.Start(ctx))
	require.NoError(t, eng.WaitForAgentBoots(ctx))
	require.Equal(t, 4, eng.AgentRegistry.Count())
	assert.Contains(t, runtimeNames(eng), "Alice Chen")

	// Beta: a game studio. Seeding moves the engine's corp pointer but does
	// not touch the running registry — exactly the situation SwitchCorp has
	// to recover from, so point the engine back at Alpha first.
	require.NoError(t, eng.SeedCorpFromTemplate(ctx, "game-studio", "Beta", "b", nil))
	betaID := eng.CorpID()
	require.NotEqual(t, alphaID, betaID)
	eng.SetCorpID(alphaID)

	require.NoError(t, eng.SwitchCorp(ctx, betaID))
	require.NoError(t, eng.WaitForAgentBoots(ctx))

	assert.Equal(t, betaID, eng.CorpID())
	names := runtimeNames(eng)
	assert.Len(t, names, 5, "only the new corp's team may be registered")
	assert.Contains(t, names, "Iris Lin")
	assert.NotContains(t, names, "Alice Chen", "the previous corp's agents must be gone")
}

func TestSwitchCorp_RejectsUnknownAndEmptyIDs(t *testing.T) {
	eng, _ := newTestEngine(t)
	ctx := context.Background()
	require.NoError(t, eng.SeedCorpFromTemplate(ctx, "it-studio", "Alpha", "a", nil))

	err := eng.SwitchCorp(ctx, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "corp id is required")

	err = eng.SwitchCorp(ctx, "does-not-exist")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "get corp")
}

func TestSwitchCorp_SameCorpIsANoOp(t *testing.T) {
	eng, _ := newTestEngine(t)
	ctx := context.Background()
	require.NoError(t, eng.SeedCorpFromTemplate(ctx, "it-studio", "Alpha", "a", nil))
	require.NoError(t, eng.Start(ctx))
	require.NoError(t, eng.WaitForAgentBoots(ctx))

	id := eng.CorpID()
	require.NoError(t, eng.SwitchCorp(ctx, id))
	require.NoError(t, eng.WaitForAgentBoots(ctx))

	assert.Equal(t, id, eng.CorpID())
	assert.Equal(t, 4, eng.AgentRegistry.Count(),
		"switching to the corp already running must not tear anything down")
}

// TestSwitchCorp_ToAnEmptyCorp covers a company created through the API: it
// has a row but no seeded team, so the registry must come back empty rather
// than keeping the previous corp's agents.
func TestSwitchCorp_ToAnEmptyCorp(t *testing.T) {
	eng, _ := newTestEngine(t)
	ctx := context.Background()

	require.NoError(t, eng.SeedCorpFromTemplate(ctx, "it-studio", "Alpha", "a", nil))
	require.NoError(t, eng.Start(ctx))
	require.NoError(t, eng.WaitForAgentBoots(ctx))
	require.Equal(t, 4, eng.AgentRegistry.Count())

	// A corp created the way POST /corps does: a record, no organization.
	empty, err := eng.CorpManager.CreateCorpWithTemplate(ctx, "game-studio", "Empty", "e", nil)
	require.NoError(t, err)

	require.NoError(t, eng.SwitchCorp(ctx, empty.ID))
	require.NoError(t, eng.WaitForAgentBoots(ctx))

	assert.Equal(t, empty.ID, eng.CorpID())
	assert.Empty(t, runtimeNames(eng), "a corp with no team must register no agents")
}

// TestSwitchCorp_TwiceInARow guards the state that accumulates across
// switches: each switch must leave exactly the target corp's team behind.
func TestSwitchCorp_TwiceInARow(t *testing.T) {
	eng, _ := newTestEngine(t)
	ctx := context.Background()

	require.NoError(t, eng.SeedCorpFromTemplate(ctx, "it-studio", "Alpha", "a", nil))
	alphaID := eng.CorpID()
	require.NoError(t, eng.SeedCorpFromTemplate(ctx, "game-studio", "Beta", "b", nil))
	betaID := eng.CorpID()
	eng.SetCorpID(alphaID)
	require.NoError(t, eng.Start(ctx))
	require.NoError(t, eng.WaitForAgentBoots(ctx))

	require.NoError(t, eng.SwitchCorp(ctx, betaID))
	require.NoError(t, eng.WaitForAgentBoots(ctx))
	assert.Len(t, runtimeNames(eng), 5)

	require.NoError(t, eng.SwitchCorp(ctx, alphaID))
	require.NoError(t, eng.WaitForAgentBoots(ctx))
	names := runtimeNames(eng)
	assert.Len(t, names, 4, "switching back must restore the first corp's team exactly")
	assert.Contains(t, names, "Alice Chen")
	assert.NotContains(t, names, "Iris Lin")
}

// TestSwitchCorp_ThenResumeStaysOnTheSameCorp pins the ResumeCorp fix: resume
// used to call Start(), which boots corps[0] and would silently move the user
// back to the first company after pause/resume.
func TestSwitchCorp_ThenResumeStaysOnTheSameCorp(t *testing.T) {
	eng, _ := newTestEngine(t)
	ctx := context.Background()

	require.NoError(t, eng.SeedCorpFromTemplate(ctx, "it-studio", "Alpha", "a", nil))
	alphaID := eng.CorpID()
	require.NoError(t, eng.SeedCorpFromTemplate(ctx, "game-studio", "Beta", "b", nil))
	betaID := eng.CorpID()
	eng.SetCorpID(alphaID)
	require.NoError(t, eng.Start(ctx))
	require.NoError(t, eng.WaitForAgentBoots(ctx))
	require.NoError(t, eng.SwitchCorp(ctx, betaID))
	require.NoError(t, eng.WaitForAgentBoots(ctx))

	// What ResumeCorp now does: restart the corp the engine was running.
	require.NoError(t, eng.Stop())
	require.NoError(t, eng.StartWithCorpID(ctx, eng.CorpID()))
	require.NoError(t, eng.WaitForAgentBoots(ctx))

	assert.Equal(t, betaID, eng.CorpID(), "resume must not fall back to the first corp row")
	assert.Len(t, runtimeNames(eng), 5)
	assert.NotEqual(t, alphaID, eng.CorpID())
}
