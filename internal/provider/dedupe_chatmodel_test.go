package provider

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/projanvil/langchain-golang/core/messages"
)

func TestSanitizeDropsDuplicateToolResultsAndToolCalls(t *testing.T) {
	d := &dedupeChatModel{}
	in := []messages.Message{
		{Role: messages.RoleHuman, Content: "hi"},
		{Role: messages.RoleAI, ToolCalls: []messages.ToolCall{
			{ID: "call_1", Name: "echo", Args: map[string]any{"text": "a"}},
			{ID: "call_1", Name: "echo", Args: map[string]any{"text": "a"}}, // duplicate block (the bug)
			{ID: "call_2", Name: "other"},
		}},
		{Role: messages.RoleTool, ToolCallID: "call_1", Content: `{"echo":"a"}`},
		{Role: messages.RoleTool, ToolCallID: "call_1", Content: `{"echo":"a"}`}, // duplicate result
		{Role: messages.RoleTool, ToolCallID: "call_2", Content: "{}"},
	}

	out := d.sanitize(in)
	require.Len(t, out, 4, "5 in — only the duplicate tool_result drops")

	var ai messages.Message = out[1]
	assert.Equal(t, []messages.ToolCall{
		{ID: "call_1", Name: "echo", Args: map[string]any{"text": "a"}},
		{ID: "call_2", Name: "other"},
	}, ai.ToolCalls, "duplicate tool_use entries collapse to first occurrence")

	toolResults := map[string]int{}
	for _, m := range out {
		if m.Role == messages.RoleTool {
			toolResults[m.ToolCallID]++
		}
	}
	assert.Equal(t, 1, toolResults["call_1"], "exactly one tool_result per tool_call_id")
	assert.Equal(t, 1, toolResults["call_2"])
}

func TestSanitizeKeepsCleanHistoryUntouched(t *testing.T) {
	d := &dedupeChatModel{}
	in := []messages.Message{
		{Role: messages.RoleHuman, Content: "hi"},
		{Role: messages.RoleAI, Content: "text then tool", ToolCalls: []messages.ToolCall{{ID: "c1", Name: "echo"}}},
		{Role: messages.RoleTool, ToolCallID: "c1", Content: "ok"},
		{Role: messages.RoleAI, Content: "done"},
	}
	out := d.sanitize(in)
	assert.Len(t, out, 4)
	assert.Equal(t, in, out)
}

func TestSanitizeAnonymousToolCallDupes(t *testing.T) {
	d := &dedupeChatModel{}
	in := []messages.Message{
		{Role: messages.RoleAI, ToolCalls: []messages.ToolCall{
			{Name: "echo"}, {Name: "echo"}, // no ids — dedupe by name
			{Name: "other"},
		}},
	}
	out := d.sanitize(in)
	assert.Len(t, out[0].ToolCalls, 2, "anon dupes collapse by name; distinct names survive")
}
