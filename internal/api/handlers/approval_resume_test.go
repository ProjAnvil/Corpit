package handlers_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	wocaengine "github.com/projanvil/woca/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// resumeProviderStub models a woca provider with a checkpoint-rehydrated
// pause. It satisfies engine.CheckpointResumeProvider.
type resumeProviderStub struct {
	pending   []wocaengine.Interrupt
	answers   []wocaengine.CardAnswer
	resumeErr error
}

func (p *resumeProviderStub) PendingInterrupts() []wocaengine.Interrupt {
	return p.pending
}

func (p *resumeProviderStub) ResumeFromCheckpoint(_ context.Context, answers ...wocaengine.CardAnswer) error {
	if p.resumeErr != nil {
		return p.resumeErr
	}
	p.answers = append(p.answers, answers...)
	return nil
}

func resumeInterrupt() wocaengine.Interrupt {
	return wocaengine.Interrupt{
		Kind: "approvals",
		NS:   "card-1",
		Approvals: &wocaengine.ApprovalsInterrupt{Asks: []wocaengine.AskView{
			{CallID: "call-1", ToolName: "Write", ToolArgs: map[string]any{"file_path": "x.txt"}},
		}},
	}
}

func firstApprovalID(t *testing.T, env *testEnv) string {
	t.Helper()
	resp := doGet(t, env.app, "/api/v1/tool-approvals")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	list, ok := readBody(t, resp)["approvals"].([]any)
	require.True(t, ok, "response should have an approvals array")
	require.Len(t, list, 1, "the checkpoint pause must be listed as an approval card")
	card := list[0].(map[string]any)
	assert.Equal(t, "Write", card["tool_name"])
	return card["id"].(string)
}

// TestResolveToolApproval_ResumesCheckpointPause proves the unchanged
// request body reaches the durable resume path and the card disappears.
func TestResolveToolApproval_ResumesCheckpointPause(t *testing.T) {
	env := setupEnv(t)
	require.NotNil(t, env.eng.ToolApproval)
	p := &resumeProviderStub{pending: []wocaengine.Interrupt{resumeInterrupt()}}
	env.eng.ToolApproval.RegisterCheckpointProvider("agent-1", "Alice", p)

	id := firstApprovalID(t, env)
	resp := doPost(t, env.app, http.MethodPost,
		"/api/v1/tool-approvals/"+id+"/resolve",
		`{"decision":"allow","message":"looks safe"}`,
	)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	require.Len(t, p.answers, 1, "resolve must drive one checkpoint resume")
	assert.Equal(t, "card-1", p.answers[0].Key)
	value, ok := p.answers[0].Value.(wocaengine.ApprovalAnswer)
	require.True(t, ok, "an approvals card must resume with an ApprovalAnswer")
	assert.Equal(t, wocaengine.AskDecisionView{Outcome: "allow"}, value.Decisions["call-1"])
	assert.Empty(t, env.eng.ToolApproval.ListPending(), "the card must leave /tool-approvals")
}

// TestResolveToolApproval_CheckpointResumeFailureKeepsCard pins the error
// path: the handler surfaces the failure and the card stays actionable.
func TestResolveToolApproval_CheckpointResumeFailureKeepsCard(t *testing.T) {
	env := setupEnv(t)
	require.NotNil(t, env.eng.ToolApproval)
	p := &resumeProviderStub{
		pending:   []wocaengine.Interrupt{resumeInterrupt()},
		resumeErr: errors.New("checkpoint disappeared"),
	}
	env.eng.ToolApproval.RegisterCheckpointProvider("agent-1", "Alice", p)

	id := firstApprovalID(t, env)
	resp := doPost(t, env.app, http.MethodPost,
		"/api/v1/tool-approvals/"+id+"/resolve", `{"decision":"deny"}`)
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.Len(t, env.eng.ToolApproval.ListPending(), 1, "a failed resume must keep the card")
}
