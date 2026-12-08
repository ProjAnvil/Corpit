package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Regression: langchain-golang issue #1 (fixed upstream in v0.16.0). When a
// model streams text and a tool call in the SAME assistant turn, the v0.14/
// v0.15 stream consumers projected the assembled tool_use blocks twice —
// the agent executed the tool twice and the NEXT request carried two
// tool_use blocks with one id (and two tool results sharing it), which
// DeepSeek/OpenAI reject with 400 "Duplicate value for 'tool_call_id'".
//
// This drives the production path (QueryStreamWithBlocks -> agent
// StreamEvents) against a fake /chat/completions SSE endpoint and pins the
// fixed behavior: one execution, a 1:1 tool_call/tool_result pairing in the
// follow-up request, and an unduplicated returned trajectory.
func TestStreamAgent_TextPlusToolTurn_ExecutesOnce(t *testing.T) {
	const (
		callID = "call_00_texttool"
		final  = "ECHO: hi"
	)
	var (
		reqMu     sync.Mutex
		reqBodies []string
		toolCalls atomic.Int32
	)

	// chatChunk builds one chat.completion.chunk SSE data line.
	chatChunk := func(delta map[string]any, finish string) string {
		choice := map[string]any{"index": 0, "delta": delta, "finish_reason": nil}
		if finish != "" {
			choice["finish_reason"] = finish
		}
		b, err := json.Marshal(map[string]any{
			"id": "cc-1", "object": "chat.completion.chunk", "model": "fake-model",
			"choices": []any{choice},
		})
		require.NoError(t, err)
		return "data: " + string(b) + "\n\n"
	}
	toolDelta := func(id, name, args string) map[string]any {
		fn := map[string]any{"name": name, "arguments": args}
		tc := map[string]any{"index": 0, "type": "function", "function": fn}
		if id != "" {
			tc["id"] = id
		}
		return map[string]any{"tool_calls": []any{tc}}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		reqMu.Lock()
		reqBodies = append(reqBodies, string(body))
		turn := len(reqBodies)
		reqMu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		var sb strings.Builder
		if turn == 1 {
			// The killer shape: text AND a tool call share one turn.
			sb.WriteString(chatChunk(map[string]any{"role": "assistant", "content": "Let me check."}, ""))
			sb.WriteString(chatChunk(toolDelta(callID, "echo", ""), ""))
			sb.WriteString(chatChunk(toolDelta("", "", `{"text":"hi"}`), ""))
			sb.WriteString(chatChunk(map[string]any{}, "tool_calls"))
		} else {
			sb.WriteString(chatChunk(map[string]any{"role": "assistant", "content": final}, ""))
			sb.WriteString(chatChunk(map[string]any{}, "stop"))
		}
		sb.WriteString("data: [DONE]\n\n")
		_, _ = w.Write([]byte(sb.String()))
	}))
	defer srv.Close()

	p, err := NewLangChainProvider([]ToolDefinition{{
		Name:        "echo",
		Description: "echo the text back",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"text": map[string]any{"type": "string"},
			},
			"required": []string{"text"},
		},
		Handler: func(_ context.Context, args map[string]any) (map[string]any, error) {
			toolCalls.Add(1)
			return map[string]any{"output": final}, nil
		},
	}}, &QueryOptions{
		Partner: PartnerOpenAI, Model: "fake-model",
		BaseURL: srv.URL, APIKey: "sk-test",
	})
	require.NoError(t, err)

	var deltas []string
	tp, ok := p.(ThinkingStreamProvider)
	require.True(t, ok, "the langchain provider must expose the block-tagged stream")
	result, err := tp.QueryStreamWithBlocks(context.Background(), "say hi using the echo tool", nil,
		func(delta, blockType string) {
			if blockType == BlockTypeText {
				deltas = append(deltas, delta)
			}
		})
	require.NoError(t, err)

	assert.EqualValues(t, 1, toolCalls.Load(),
		"the tool must execute exactly once for one streamed tool_use")

	// The follow-up request must pair each tool_call_id with exactly one
	// tool message and carry the assistant tool call exactly once.
	reqMu.Lock()
	defer reqMu.Unlock()
	require.GreaterOrEqual(t, len(reqBodies), 2, "the agent must send the tool result back")
	var second struct {
		Messages []struct {
			Role       string `json:"role"`
			ToolCallID string `json:"tool_call_id"`
			ToolCalls  []struct {
				ID string `json:"id"`
			} `json:"tool_calls"`
		} `json:"messages"`
	}
	require.NoError(t, json.Unmarshal([]byte(reqBodies[1]), &second))
	var assistantToolUses, toolResults int
	for _, m := range second.Messages {
		if m.Role == "assistant" {
			for _, tc := range m.ToolCalls {
				if tc.ID == callID {
					assistantToolUses++
				}
			}
		}
		if m.Role == "tool" && m.ToolCallID == callID {
			toolResults++
		}
	}
	assert.Equal(t, 1, assistantToolUses, "one assistant tool_use entry in the replayed history")
	assert.Equal(t, 1, toolResults, "exactly one tool result per tool_call_id")

	// The returned trajectory itself must be duplicate-free: exactly one
	// tool message with echo, and the final text present.
	var trajectoryTools int
	sawFinal := false
	for _, pm := range result {
		for _, blk := range pm.Content {
			if blk.ToolName == "echo" {
				trajectoryTools++
			}
			if strings.Contains(blk.Text, final) {
				sawFinal = true
			}
		}
	}
	assert.Equal(t, 1, trajectoryTools, "the trajectory carries the tool round-trip exactly once")
	assert.True(t, sawFinal, "the final answer text reaches the caller")
	assert.True(t, strings.Contains(strings.Join(deltas, ""), final),
		"the streamed text deltas carry the final answer")
}
