package engine

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// TestToolCapabilities_CoversRegistry pins the fail-closed contract: every tool
// the MCP layer can expose must have an owning capability. A tool that reaches
// production without a mapping is invisible to every agent (the exposure filter
// drops it), which would look like a mysterious missing feature rather than a
// grant decision.
func TestToolCapabilities_CoversRegistry(t *testing.T) {
	for _, tool := range []string{
		"corpit_whoami", "corpit_send_message", "corpit_read_file", "corpit_write_file",
		"corpit_run_shell", "corpit_run_python_script", "corpit_create_task",
		"corpit_create_subtask", "corpit_assign_task", "corpit_review_task",
		"corpit_create_room", "corpit_remove_member", "corpit_transition_phase",
		"corpit_grant_skill", "corpit_promote_skill", "corpit_update_plan",
		"corpit_get_task_result", "corpit_read_url", "corpit_skill_view",
	} {
		_, ok := toolCapabilities[tool]
		assert.True(t, ok, "%s must declare an owning capability", tool)
	}
}

// TestLevelCapabilities_ExecOnlyAtIC is the regression guard for the reported
// drift: "CEO became the executor". Execution is a producer capability; no
// directing level may hold it.
func TestLevelCapabilities_ExecOnlyAtIC(t *testing.T) {
	for _, lvl := range []string{"CEO", "VP", "Manager"} {
		caps := CapabilitiesForLevel(lvl)
		assert.False(t, hasCapability(caps, CapExecShell), "%s must not hold exec.shell", lvl)
		assert.False(t, hasCapability(caps, CapExecPython), "%s must not hold exec.python", lvl)
		assert.True(t, hasCapability(caps, CapFileWrite), "%s still writes decision artifacts", lvl)
	}

	ic := CapabilitiesForLevel("IC")
	assert.True(t, hasCapability(ic, CapExecShell))
	assert.True(t, hasCapability(ic, CapExecPython))
	assert.False(t, hasCapability(ic, CapTaskAssign), "IC must not assign work")
	assert.False(t, hasCapability(ic, CapRoomMembers), "IC must not manage room membership")
}

// TestToolsForCapabilities_NoEscalation asserts the derived surface never
// includes a tool whose capability is not granted.
func TestToolsForCapabilities_NoEscalation(t *testing.T) {
	tools := ToolsForCapabilities(CapabilitiesForLevel("CEO"))
	require.NotEmpty(t, tools)
	assert.NotContains(t, tools, "corpit_run_shell")
	assert.NotContains(t, tools, "corpit_run_python_script")
	assert.Contains(t, tools, "corpit_assign_task")
	assert.Contains(t, tools, "corpit_write_file")
}

// TestCapabilitiesForLevel_UnknownIsEmpty: a typo in level must not inherit
// any powers.
func TestCapabilitiesForLevel_UnknownIsEmpty(t *testing.T) {
	assert.Empty(t, CapabilitiesForLevel("CTO"))
	assert.Empty(t, CapabilitiesForLevel(""))
}

// TestNormalizeCapabilities_DropsUnknown covers config/template parsing.
func TestNormalizeCapabilities_DropsUnknown(t *testing.T) {
	got := NormalizeCapabilities([]string{"core", "exec.shell", "shell.exec", "core", " "})
	assert.Equal(t, []string{"core", "exec.shell"}, CapabilityStrings(got))
}

// TestRoleBoundaryReminder_StatesProhibition checks the per-turn contract.
func TestRoleBoundaryReminder_StatesProhibition(t *testing.T) {
	ceo := RoleBoundaryReminder(agent.LocaleZH, "Alice", "CEO", "CEO", CapabilitiesForLevel("CEO"))
	assert.Contains(t, ceo, "Alice")
	assert.Contains(t, ceo, "不执行命令")
	assert.NotContains(t, ceo, "exec.shell、")

	ic := RoleBoundaryReminder(agent.LocaleZH, "Bob", "后端工程师", "IC", CapabilitiesForLevel("IC"))
	assert.Contains(t, ic, "exec.shell")
	assert.NotContains(t, ic, "不执行命令")
}

// --- CheckCall: the per-call gate ---------------------------------------

// capabilityTestEngine creates one agent of the given level with an explicit
// config JSON and returns the engine plus the agent ID.
func capabilityTestEngine(t *testing.T, level, configJSON string) (*Engine, string) {
	t.Helper()
	eng, corp, db := ccReadyEngine(t)
	ag := &repository.Agent{
		CorpID: corp.ID, Name: "Agent-" + level, Role: "Test " + level, Level: level,
		Provider: "ccmock", Model: "cc", Config: configJSON, Status: "idle",
	}
	require.NoError(t, repository.NewAgentRepo(db.DB).Create(t.Context(), ag))
	return eng, ag.ID
}

// permTestEngine is the PermissionManager-only view of the same fixture.
func permTestEngine(t *testing.T, level, configJSON string) (*PermissionManager, string) {
	t.Helper()
	eng, agentID := capabilityTestEngine(t, level, configJSON)
	return eng.PermissionManager, agentID
}

// TestCheckCall_CapabilityGate is the core assertion of the drift fix: the
// same tool is allowed for a producer and denied for an executive.
func TestCheckCall_CapabilityGate(t *testing.T) {
	ctx := context.Background()

	icMgr, icID := permTestEngine(t, "IC", `{"capabilities":["core","exec.shell"]}`)
	res := icMgr.CheckCall(ctx, icID, "corpit_run_shell", map[string]any{"command": "go test ./..."})
	assert.True(t, res.Allowed, res.Reason)

	ceoMgr, ceoID := permTestEngine(t, "CEO", "")
	res = ceoMgr.CheckCall(ctx, ceoID, "corpit_run_shell", map[string]any{"command": "go test ./..."})
	assert.False(t, res.Allowed)
	assert.Contains(t, res.Reason, "exec.shell")
}

// TestCheckCall_ArgumentGuardRejectsBlacklist: capability is granted, the
// command is not. Argument-level denial must not depend on the model's
// cooperation.
func TestCheckCall_ArgumentGuardRejectsBlacklist(t *testing.T) {
	mgr, id := permTestEngine(t, "IC", `{"capabilities":["core","exec.shell"]}`)
	res := mgr.CheckCall(context.Background(), id, "corpit_run_shell", map[string]any{"command": "sudo rm -rf /"})
	assert.False(t, res.Allowed)
	assert.Contains(t, res.Reason, "blacklist")
}

// TestCheckCall_EmptyCommandRejected covers the empty-payload guard.
func TestCheckCall_EmptyCommandRejected(t *testing.T) {
	mgr, id := permTestEngine(t, "IC", `{"capabilities":["core","exec.shell"]}`)
	res := mgr.CheckCall(context.Background(), id, "corpit_run_shell", map[string]any{"command": "  "})
	assert.False(t, res.Allowed)
}

// TestCheckCall_UnmappedToolFallsThrough: test-only tools have no capability;
// the gate must not fabricate a denial (the matrix still applies).
func TestCheckCall_UnmappedToolFallsThrough(t *testing.T) {
	mgr, id := permTestEngine(t, "IC", "")
	res := mgr.CheckCall(context.Background(), id, "mc_echo", nil)
	assert.True(t, res.Allowed, res.Reason)
}

// --- Artifact contract --------------------------------------------------

// TestCheckArtifactType_ExecutiveCannotAuthorCode is the L2 gate: even with
// file.write granted, the file type decides who may produce it.
func TestCheckArtifactType_ExecutiveCannotAuthorCode(t *testing.T) {
	ctx := context.Background()
	eng, agentID := capabilityTestEngine(t, "CEO", "")
	scope := t.TempDir()

	err := eng.CheckArtifactType(ctx, agentID, filepath.Join(scope, "main.go"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "角色边界")

	assert.NoError(t, eng.CheckArtifactType(ctx, agentID, filepath.Join(scope, "DECISION.md")))
}

// TestCheckArtifactType_ProducerMayAuthorCode: the same path is fine for IC.
func TestCheckArtifactType_ProducerMayAuthorCode(t *testing.T) {
	eng, agentID := capabilityTestEngine(t, "IC", "")
	scope := t.TempDir()
	err := eng.CheckArtifactType(context.Background(), agentID, filepath.Join(scope, "main.go"))
	assert.NoError(t, err)
}
