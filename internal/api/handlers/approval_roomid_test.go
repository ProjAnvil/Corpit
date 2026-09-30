package handlers_test

// approval_roomid_test.go — the pending-approvals listing must surface
// room_id so the frontend can attribute an approval card to its room without
// a fallback heuristic.

import (
	"net/http"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListPendingApprovals_IncludesRoomID(t *testing.T) {
	env := setupEnv(t)
	require.NotNil(t, env.eng.ToolApproval)

	done := make(chan struct{})
	go func() {
		defer close(done)
		env.eng.ToolApproval.RequestApprovalBoundary(
			"room-xyz", "agent-9", "Zoe", "Bash", "",
			map[string]any{"command": "rm -rf /tmp/x"},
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
	assert.Equal(t, "room-xyz", first["room_id"], "room_id must be surfaced in JSON")
	assert.Equal(t, "Bash", first["tool_name"])

	pending := env.eng.ToolApproval.ListPending()
	require.Len(t, pending, 1)
	require.NoError(t, env.eng.ToolApproval.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionDeny}))
	<-done
}

// Legacy (no-room) approvals omit room_id entirely.
func TestListPendingApprovals_LegacyOmitsRoomID(t *testing.T) {
	env := setupEnv(t)
	require.NotNil(t, env.eng.ToolApproval)

	done := make(chan struct{})
	go func() {
		defer close(done)
		env.eng.ToolApproval.RequestApproval("agent-10", "Yan", "Write", nil)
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

	_, present := first["room_id"]
	assert.False(t, present, "legacy approval should not emit room_id (omitempty)")

	pending := env.eng.ToolApproval.ListPending()
	require.Len(t, pending, 1)
	require.NoError(t, env.eng.ToolApproval.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionDeny}))
	<-done
}
