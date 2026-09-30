package handlers_test

// approval_boundary_test.go — DSN_26 I7: verify the tool-approval endpoints
// carry the boundary context (BoundaryKey) end-to-end. PendingApproval and
// SessionRule both grew a boundary_key field in I3/I4; this test pins the
// JSON contract so the frontend (I8) can rely on it.

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/engine"
)

const (
	eventuallyTimeout = 1 * time.Second
	eventuallyTick    = 5 * time.Millisecond
)

// Listing pending approvals must surface the boundary_key when one is set.
func TestListPendingApprovals_IncludesBoundaryKey(t *testing.T) {
	env := setupEnv(t)
	require.NotNil(t, env.eng.ToolApproval)

	done := make(chan struct{})
	go func() {
		defer close(done)
		env.eng.ToolApproval.RequestApprovalBoundary(
			"", "agent-1", "Alice", "Write", "/outside/A",
			map[string]any{"command": "rm -rf /outside/A/x"},
		)
	}()

	require.Eventually(t, func() bool {
		return len(env.eng.ToolApproval.ListPending()) == 1
	}, eventuallyTimeout, eventuallyTick)

	resp := doGet(t, env.app, "/api/v1/tool-approvals")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)

	rawList, ok := body["approvals"].([]any)
	require.True(t, ok, "response should have an approvals array")
	require.Len(t, rawList, 1)
	first := rawList[0].(map[string]any)
	assert.Equal(t, "/outside/A", first["boundary_key"], "boundary_key must be surfaced in JSON")
	assert.Equal(t, "Write", first["tool_name"])

	pending := env.eng.ToolApproval.ListPending()
	require.Len(t, pending, 1)
	require.NoError(t, env.eng.ToolApproval.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionDeny}))
	<-done
}

// Resolving an approval with always_allow must persist a boundary-scoped
// SessionRule (boundary_key carried through to the rule).
func TestResolveToolApproval_AlwaysAllow_PersistsBoundaryKey(t *testing.T) {
	env := setupEnv(t)
	require.NotNil(t, env.eng.ToolApproval)

	done := make(chan struct{})
	go func() {
		defer close(done)
		env.eng.ToolApproval.RequestApprovalBoundary(
			"", "agent-2", "Bob", "Write", "/outside/B",
			map[string]any{"path": "/outside/B/file.txt"},
		)
	}()

	require.Eventually(t, func() bool {
		return len(env.eng.ToolApproval.ListPending()) == 1
	}, eventuallyTimeout, eventuallyTick)

	pending := env.eng.ToolApproval.ListPending()[0]
	require.Equal(t, "/outside/B", pending.BoundaryKey)

	resp := doPost(t, env.app, http.MethodPost,
		"/api/v1/tool-approvals/"+pending.ID+"/resolve",
		`{"decision":"always_allow","message":"trusted"}`,
	)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	<-done

	rulesResp := doGet(t, env.app, "/api/v1/tool-approvals/rules")
	require.Equal(t, http.StatusOK, rulesResp.StatusCode)
	rulesBody := readBody(t, rulesResp)
	rawRules, ok := rulesBody["rules"].([]any)
	require.True(t, ok)
	require.Len(t, rawRules, 1)
	rule := rawRules[0].(map[string]any)
	assert.Equal(t, "/outside/B", rule["boundary_key"], "rule must carry the boundary_key")
	assert.Equal(t, "always_allow", rule["decision"])
}

// A legacy (no-boundary) approval still works — boundary_key is absent in JSON.
func TestListPendingApprovals_LegacyNoBoundaryKey(t *testing.T) {
	env := setupEnv(t)
	require.NotNil(t, env.eng.ToolApproval)

	done := make(chan struct{})
	go func() {
		defer close(done)
		env.eng.ToolApproval.RequestApproval("agent-3", "Carol", "Bash", nil)
	}()

	require.Eventually(t, func() bool {
		return len(env.eng.ToolApproval.ListPending()) == 1
	}, eventuallyTimeout, eventuallyTick)

	resp := doGet(t, env.app, "/api/v1/tool-approvals")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	rawList, _ := body["approvals"].([]any)
	require.Len(t, rawList, 1)
	first := rawList[0].(map[string]any)

	_, present := first["boundary_key"]
	assert.False(t, present, "legacy approval should not emit boundary_key (omitempty)")

	pending := env.eng.ToolApproval.ListPending()
	require.Len(t, pending, 1)
	require.NoError(t, env.eng.ToolApproval.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionDeny}))
	<-done
}
