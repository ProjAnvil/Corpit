package engine

// DSN_47 T32 (§9.4): the external skill scan source is persisted on
// scheduler_configs.skill_scan_source and re-injected into the scanner at
// StartWithCorpID, so a custom path survives corp restarts.

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStartWithCorpID_LoadsPersistedSkillScanSource(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()

	scanDir := t.TempDir()
	require.NoError(t, eng.schedulerConfigRepo.UpdateSkillScanSource(ctx, corp.ID, scanDir))

	require.NoError(t, eng.StartWithCorpID(ctx, corp.ID))
	require.NoError(t, eng.WaitForAgentBoots(ctx))
	t.Cleanup(func() { eng.Stop() })

	got, ok := eng.ExternalSkillScanner.GetSource(config.SourceClaude)
	require.True(t, ok, "claude source must be configured")
	assert.Equal(t, scanDir, got, "boot must inject the persisted scan source into the scanner")
}

func TestStartWithCorpID_EmptyScanSourceKeepsDefault(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()

	// A stored empty value must NOT blank the scanner's default source.
	require.NoError(t, eng.schedulerConfigRepo.UpdateSkillScanSource(ctx, corp.ID, ""))

	require.NoError(t, eng.StartWithCorpID(ctx, corp.ID))
	require.NoError(t, eng.WaitForAgentBoots(ctx))
	t.Cleanup(func() { eng.Stop() })

	got, ok := eng.ExternalSkillScanner.GetSource(config.SourceClaude)
	require.True(t, ok, "claude source must stay configured")
	assert.NotEmpty(t, got, "empty stored value must keep the default ~/.claude/skills source")
}
