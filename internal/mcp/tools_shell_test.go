package mcp

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/engine"
)

// runShellViaBridge invokes corpit_run_shell through the production bridge
// handler (permission + rate limit + audit + handler).
//
// The caller is IC1 by default: shell execution is an IC capability, so a
// CEO-level caller must be denied before reaching this handler. Tests that
// exercise the denial use runShellAsCEO.
func runShellViaBridge(t *testing.T, env *mcTestEnv, args map[string]any) (map[string]any, error) {
	t.Helper()
	return runShellAs(t, env, "IC1", args)
}

// runShellAs invokes the shell tool as the named agent.
func runShellAs(t *testing.T, env *mcTestEnv, agentKey string, args map[string]any) (map[string]any, error) {
	t.Helper()
	h := env.server.bridgeHandler(env.mcSession(agentKey), "corpit_run_shell")
	return h(t.Context(), args)
}

// TestMcRunShell_ExecutiveDenied pins the capability gate: a CEO holds no
// exec.shell, so the call is rejected at the bridge even though the tool
// exists in the registry.
func TestMcRunShell_ExecutiveDenied(t *testing.T) {
	env := mcNewEnv(t)
	_, err := runShellAs(t, env, "CEO", map[string]any{"command": "pwd"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no capability grants tool corpit_run_shell")
}

func TestMcRunShell_RunsInScope(t *testing.T) {
	env := mcNewEnv(t)
	scopeDir, err := env.eng.ResolveAgentScopeDir(t.Context(), env.agents["IC1"].ID)
	require.NoError(t, err)

	raw, err := runShellViaBridge(t, env, map[string]any{"command": "pwd"})
	require.NoError(t, err)
	res := unwrapBridgeResult(t, raw)
	assert.Equal(t, float64(0), res["exit_code"])
	assert.Contains(t, res["stdout"], scopeDir)
}

func TestMcRunShell_SubdirCwd(t *testing.T) {
	env := mcNewEnv(t)
	_, err := writeViaBridge(t, env, "proj/main.txt", "x")
	require.NoError(t, err)

	raw, err := runShellViaBridge(t, env, map[string]any{"command": "ls", "cwd": "proj"})
	require.NoError(t, err)
	res := unwrapBridgeResult(t, raw)
	assert.Contains(t, res["stdout"], "main.txt")
}

func TestMcRunShell_RejectsScopeEscape(t *testing.T) {
	env := mcNewEnv(t)
	_, err := runShellViaBridge(t, env, map[string]any{"command": "ls", "cwd": "../.."})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "escapes")
}

func TestMcRunShell_RejectsBlacklistedCommand(t *testing.T) {
	env := mcNewEnv(t)
	_, err := runShellViaBridge(t, env, map[string]any{"command": "sudo ls"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "absolute blacklist")
}

func TestMcRunShell_RequiresCommand(t *testing.T) {
	env := mcNewEnv(t)
	_, err := runShellViaBridge(t, env, map[string]any{})
	require.Error(t, err)
}

func TestMcRunShell_NonZeroExitSurfaced(t *testing.T) {
	env := mcNewEnv(t)
	raw, err := runShellViaBridge(t, env, map[string]any{"command": "exit 7"})
	require.NoError(t, err)
	res := unwrapBridgeResult(t, raw)
	assert.Equal(t, float64(7), res["exit_code"])
}

func TestMcRunShell_ToolRegistered(t *testing.T) {
	env := mcNewEnv(t)
	assert.True(t, env.server.tools.Has("corpit_run_shell"))
	perm, ok := toolPermissionMap["corpit_run_shell"]
	require.True(t, ok, "shell tool must declare a permission requirement")
	assert.Equal(t, engine.ResourceFile, perm.Resource)
	assert.Equal(t, engine.ActionExecute, perm.Action)
}
