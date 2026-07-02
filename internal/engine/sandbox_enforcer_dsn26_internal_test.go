package engine_test

// sandbox_enforcer_dsn26_internal_test.go — focused unit tests for the
// L2+L3 double-write (DSN_26 §9.2). These live in package engine_test but use
// the exported WriteMemoryForTest / NewSandboxEnforcerForTest helpers so they
// can drive writeMemory directly and inject a failing SandboxManager.

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// buildEnforcerForWriteMemory builds an enforcer + approval manager bound to
// an agent with an initialized sandbox policy. When closeDB is true the DB is
// closed before returning so AddTrustedZone will fail.
func buildEnforcerForWriteMemory(t *testing.T, closeDB bool) (*engine.SandboxEnforcer, *engine.ToolApprovalManager) {
	t.Helper()
	db, corp := setupChatTestDB(t)
	ctx := context.Background()

	sandboxRepo := repository.NewSandboxPolicyRepo(db.DB)
	eventBus := engine.NewEventBus()
	mgr := engine.NewSandboxManager(sandboxRepo, eventBus)
	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	wsDir := t.TempDir()
	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, wsDir, ""))

	approvalMgr := engine.NewToolApprovalManager(eventBus)
	enforcer := engine.NewSandboxEnforcerForTest(mgr, ag.ID, wsDir, approvalMgr, ag.Name, "open")

	if closeDB {
		require.NoError(t, db.Close())
	}
	return enforcer, approvalMgr
}

// writeMemory with allow=true and a failing L3 must NOT write the L2 rule, and
// must return a non-nil error (DSN_26 §9.2 atomicity).
func TestWriteMemory_L3Failure_L2NotWritten_ErrorReturned(t *testing.T) {
	enforcer, approvalMgr := buildEnforcerForWriteMemory(t, true /* close DB */)

	req := engine.SandboxRequest{
		AgentID:   enforcer.EnforcerAgentIDForTest(),
		Operation: engine.OpFileWrite,
		Path:      "/outside/zone-fail/file.txt",
	}
	err := enforcer.WriteMemoryForTest(
		context.Background(),
		req,
		engine.ScopeOutOfBounds,
		"", // zoneOverride
		filepath.Dir(filepath.Clean(req.Path)),
		true,
	)

	require.Error(t, err, "writeMemory must return the L3 error")
	assert.Contains(t, err.Error(), "add trusted zone")

	// L2 must NOT have been written.
	for _, r := range approvalMgr.ListSessionRules() {
		if r.AgentID == enforcer.EnforcerAgentIDForTest() {
			t.Fatalf("L2 rule should not exist when L3 failed, got %+v", r)
		}
	}
}

// writeMemory with allow=false writes nothing (L3 not attempted, L2 left to
// the caller for always_deny). It must return nil.
func TestWriteMemory_DenyWritesNothing(t *testing.T) {
	enforcer, approvalMgr := buildEnforcerForWriteMemory(t, true /* close DB */)

	req := engine.SandboxRequest{Operation: engine.OpFileWrite, Path: "/outside/x"}
	err := enforcer.WriteMemoryForTest(context.Background(), req, engine.ScopeOutOfBounds, "", "/outside", false)
	require.NoError(t, err)
	assert.Empty(t, approvalMgr.ListSessionRules(), "deny must not write any L2 rule via writeMemory")
}

// writeMemory with allow=true and a working L3 writes both L3 and L2.
func TestWriteMemory_HappyPath_WritesL2andL3(t *testing.T) {
	enforcer, approvalMgr := buildEnforcerForWriteMemory(t, false /* DB open */)

	req := engine.SandboxRequest{
		Operation: engine.OpFileWrite,
		Path:      "/outside/zone-ok/file.txt",
	}
	err := enforcer.WriteMemoryForTest(context.Background(), req, engine.ScopeOutOfBounds, "", "/outside/zone-ok", true)
	require.NoError(t, err)

	// L2 written.
	rules := approvalMgr.ListSessionRules()
	assert.NotEmpty(t, rules)

	// L3 written.
	zones, err := enforcer.ManagerForTest().ListTrustedZones(context.Background(), enforcer.EnforcerAgentIDForTest())
	require.NoError(t, err)
	found := false
	for _, z := range zones {
		if z.ZonePath == "/outside/zone-ok" {
			found = true
		}
	}
	assert.True(t, found, "L3 TrustedZone should be written on happy path")
}
