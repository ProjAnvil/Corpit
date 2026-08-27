package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pvAnthropicMsg is a minimal Anthropic Messages API response payload.
func pvAnthropicMsg(blocks string, stopReason string) string {
	return fmt.Sprintf(`{"id":"msg_pv","type":"message","role":"assistant","model":"pv-model","content":[%s],"stop_reason":%q,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`, blocks, stopReason)
}

func pvClaudeAPIOpts() *QueryOptions {
	return &QueryOptions{SystemPrompt: "pv sys", Model: "pv-model", MaxTurns: 4}
}

// pvClaudeAPIAt builds a ClaudeAPIProvider bound to srv with env isolated.
func pvClaudeAPIAt(t *testing.T, srvURL string, tools []ToolDefinition, opts *QueryOptions) *ClaudeAPIProvider {
	t.Helper()
	if old, had := os.LookupEnv("ANTHROPIC_API_KEY"); had {
		os.Unsetenv("ANTHROPIC_API_KEY")
		t.Cleanup(func() { os.Setenv("ANTHROPIC_API_KEY", old) })
	}
	opts.BaseURL = srvURL
	opts.APIKey = "pv-key"
	p, err := NewClaudeAPIProvider(tools, opts)
	require.NoError(t, err)
	return p.(*ClaudeAPIProvider)
}

func TestClaudeAPIProvider_Meta(t *testing.T) {
	p := pvClaudeAPIAt(t, "http://pv-unused", nil, pvClaudeAPIOpts())
	assert.Equal(t, "claude-api", p.Name())
	assert.True(t, p.SupportsTools())
	require.NoError(t, p.Close())
}

func TestClaudeAPIProvider_New_APIKeyFromEnvAndDefaultModel(t *testing.T) {
	os.Setenv("ANTHROPIC_API_KEY", "pv-env-key")
	t.Cleanup(func() { os.Unsetenv("ANTHROPIC_API_KEY") })

	// Empty model → SDK default sonnet model.
	p, err := NewClaudeAPIProvider(nil, &QueryOptions{})
	require.NoError(t, err)
	cp := p.(*ClaudeAPIProvider)
	assert.Equal(t, string(anthropic.ModelClaudeSonnet4_6), cp.model)

	// Empty opts.APIKey falls back to the env var above (no panic, no error).
	_, err = NewClaudeAPIProvider(nil, &QueryOptions{Model: "pv-m"})
	require.NoError(t, err)
}

func TestClaudeAPIProvider_Ping(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(pvAnthropicMsg(`{"type":"text","text":"pong"}`, "end_turn")))
	}))
	defer srv.Close()

	p := pvClaudeAPIAt(t, srv.URL, nil, pvClaudeAPIOpts())
	require.NoError(t, p.Ping(context.Background()))
}

func TestClaudeAPIProvider_Ping_Error(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"type":"error","error":{"type":"api_error","message":"pv down"}}`))
	}))
	defer srv.Close()

	p := pvClaudeAPIAt(t, srv.URL, nil, pvClaudeAPIOpts())
	err := p.Ping(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "claude-api ping")
}

func TestClaudeAPIProvider_QuerySync_Text(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Nil(t, json.NewDecoder(r.Body).Decode(&body))
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(pvAnthropicMsg(`{"type":"text","text":"pv answer"}`, "end_turn")))
	}))
	defer srv.Close()

	opts := pvClaudeAPIOpts()
	opts.Temperature = 0.5
	p := pvClaudeAPIAt(t, srv.URL, nil, opts)

	msgs, err := p.QuerySync(context.Background(), "pv question", nil)
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	assert.Equal(t, RoleAssistant, msgs[0].Role)
	require.Len(t, msgs[0].Content, 1)
	assert.Equal(t, ContentText, msgs[0].Content[0].Type)
	assert.Equal(t, "pv answer", msgs[0].Content[0].Text)

	// Request shape: system prompt, temperature, user message.
	assert.Equal(t, "pv sys", body["system"].([]any)[0].(map[string]any)["text"])
	assert.InDelta(t, 0.5, body["temperature"], 1e-9)
	userMsg := body["messages"].([]any)[0].(map[string]any)
	assert.Equal(t, "user", userMsg["role"])
}

func TestClaudeAPIProvider_QuerySync_ToolRoundTrip(t *testing.T) {
	var calls int32
	var lastBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		require.Nil(t, json.NewDecoder(r.Body).Decode(&lastBody))
		w.Header().Set("Content-Type", "application/json")
		if atomic.LoadInt32(&calls) == 1 {
			w.Write([]byte(pvAnthropicMsg(
				`{"type":"tool_use","id":"tu_pv","name":"pv_tool","input":{"x":3}}`, "tool_use")))
			return
		}
		w.Write([]byte(pvAnthropicMsg(`{"type":"text","text":"pv done"}`, "end_turn")))
	}))
	defer srv.Close()

	var handlerArgs map[string]any
	tools := []ToolDefinition{{
		Name: "pv_tool", Description: "pv desc",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{"x": map[string]any{"type": "number"}}},
		Handler: func(_ context.Context, args map[string]any) (map[string]any, error) {
			handlerArgs = args
			return map[string]any{"tripled": args["x"].(float64) * 3}, nil
		},
	}}
	p := pvClaudeAPIAt(t, srv.URL, tools, pvClaudeAPIOpts())

	msgs, err := p.QuerySync(context.Background(), "pv q", nil)
	require.NoError(t, err)
	assert.Equal(t, int32(2), atomic.LoadInt32(&calls))
	require.NotNil(t, handlerArgs)
	assert.Equal(t, float64(3), handlerArgs["x"])

	require.Len(t, msgs, 2)
	assert.Equal(t, ContentToolUse, msgs[0].Content[0].Type)
	assert.Equal(t, "pv_tool", msgs[0].Content[0].ToolName)
	assert.Equal(t, map[string]any{"x": float64(3)}, msgs[0].Content[0].ToolArgs)
	assert.Equal(t, "pv done", msgs[1].Content[0].Text)

	// Tools were advertised on every request (checked on the latest one).
	tool := lastBody["tools"].([]any)[0].(map[string]any)
	assert.Equal(t, "pv_tool", tool["name"])

	// Second request replays the assistant tool_use and the tool_result.
	reqMsgs := lastBody["messages"].([]any)
	require.Len(t, reqMsgs, 3)
	resultMsg := reqMsgs[2].(map[string]any)
	assert.Equal(t, "user", resultMsg["role"])
	blocks := resultMsg["content"].([]any)
	tb := blocks[0].(map[string]any)
	assert.Equal(t, "tool_result", tb["type"])
	assert.Equal(t, "tu_pv", tb["tool_use_id"])
	assert.Contains(t, fmt.Sprint(tb["content"]), "tripled")
}

func TestClaudeAPIProvider_QuerySync_Error(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"pv bad"}}`))
	}))
	defer srv.Close()

	p := pvClaudeAPIAt(t, srv.URL, nil, pvClaudeAPIOpts())
	msgs, err := p.QuerySync(context.Background(), "q", &QueryOptions{Model: "pv-m2"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "claude-api chat")
	assert.Empty(t, msgs)
}

func TestClaudeAPIProvider_ExecuteTool_Branches(t *testing.T) {
	p := &ClaudeAPIProvider{tools: []ToolDefinition{
		{Name: "pv_nohandler", Handler: nil},
		{Name: "pv_badjson", Handler: func(_ context.Context, _ map[string]any) (map[string]any, error) {
			return nil, errors.New("unreachable")
		}},
	}}

	res, err := p.executeTool(context.Background(), "pv_nohandler", "1", json.RawMessage(`{}`))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"error": "no handler"}, res)

	_, err = p.executeTool(context.Background(), "pv_badjson", "2", json.RawMessage(`not-json`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "parse tool args")

	res, err = p.executeTool(context.Background(), "pv_missing", "3", json.RawMessage(`{}`))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"error": "unknown tool"}, res)
}

// pvSSE writes an Anthropic-style SSE frame.
func pvSSE(w http.ResponseWriter, event, data string) {
	fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
}

func TestClaudeAPIProvider_QueryStream_TextDeltas(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		pvSSE(w, "message_start", `{"type":"message_start","message":{"id":"msg_pv","type":"message","role":"assistant","model":"pv-model","content":[{"type":"text","text":""}],"stop_reason":null,"usage":{"input_tokens":1,"output_tokens":1}}}`)
		pvSSE(w, "content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
		pvSSE(w, "content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"stre"}}`)
		pvSSE(w, "content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"amed"}}`)
		pvSSE(w, "message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":2}}`)
		pvSSE(w, "message_stop", `{"type":"message_stop"}`)
	}))
	defer srv.Close()

	p := pvClaudeAPIAt(t, srv.URL, nil, pvClaudeAPIOpts())

	var tokens []string
	msgs, err := p.QueryStream(context.Background(), "pv q", &QueryOptions{Model: "pv-m3"}, func(tok string) {
		tokens = append(tokens, tok)
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"stre", "amed"}, tokens)
	require.Len(t, msgs, 1)
	assert.Equal(t, RoleAssistant, msgs[0].Role)
}

func TestClaudeAPIProvider_QueryStream_ToolRoundTrip(t *testing.T) {
	var calls int32
	var lastBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		require.Nil(t, json.NewDecoder(r.Body).Decode(&lastBody))
		w.Header().Set("Content-Type", "text/event-stream")
		if atomic.LoadInt32(&calls) == 1 {
			pvSSE(w, "message_start", `{"type":"message_start","message":{"id":"msg_pv","type":"message","role":"assistant","model":"pv-model","content":[{"type":"tool_use","id":"tu_pv2","name":"pv_tool","input":{"y":2}}],"stop_reason":null,"usage":{"input_tokens":1,"output_tokens":1}}}`)
			pvSSE(w, "content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu_pv2","name":"pv_tool","input":{"y":2}}}`)
			pvSSE(w, "message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":1}}`)
			pvSSE(w, "message_stop", `{"type":"message_stop"}`)
			return
		}
		pvSSE(w, "message_start", `{"type":"message_start","message":{"id":"msg_pv2","type":"message","role":"assistant","model":"pv-model","content":[{"type":"text","text":"streamed done"}],"stop_reason":null,"usage":{"input_tokens":1,"output_tokens":1}}}`)
		pvSSE(w, "message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":1}}`)
		pvSSE(w, "message_stop", `{"type":"message_stop"}`)
	}))
	defer srv.Close()

	var handlerArgs map[string]any
	tools := []ToolDefinition{{
		Name: "pv_tool", Description: "pv desc", InputSchema: map[string]any{"type": "object"},
		Handler: func(_ context.Context, args map[string]any) (map[string]any, error) {
			handlerArgs = args
			return map[string]any{"squared": args["y"].(float64) * args["y"].(float64)}, nil
		},
	}}
	p := pvClaudeAPIAt(t, srv.URL, tools, pvClaudeAPIOpts())

	msgs, err := p.QueryStream(context.Background(), "pv q", nil, nil)
	require.NoError(t, err)
	assert.Equal(t, int32(2), atomic.LoadInt32(&calls), "tool_use must trigger a second round")
	require.NotNil(t, handlerArgs)
	assert.Equal(t, float64(2), handlerArgs["y"])

	require.Len(t, msgs, 2)
	assert.Equal(t, ContentToolUse, msgs[0].Content[0].Type)
	assert.Equal(t, "streamed done", msgs[1].Content[0].Text)

	// Tool result is fed back on the second request.
	reqMsgs := lastBody["messages"].([]any)
	require.Len(t, reqMsgs, 3)
	tb := reqMsgs[2].(map[string]any)["content"].([]any)[0].(map[string]any)
	assert.Equal(t, "tool_result", tb["type"])
	assert.Contains(t, fmt.Sprint(tb["content"]), "squared")
}

func TestClaudeAPIProvider_QueryStream_HTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"type":"error","error":{"type":"authentication_error","message":"pv key"}}`))
	}))
	defer srv.Close()

	p := pvClaudeAPIAt(t, srv.URL, nil, pvClaudeAPIOpts())
	_, err := p.QueryStream(context.Background(), "q", nil, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "claude-api stream")
}

func TestClaudeAPIProvider_QueryStream_NoMessageStartBreaks(t *testing.T) {
	// A stream with only ping events never populates fullMsg → clean break.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		pvSSE(w, "ping", `{"type":"ping"}`)
	}))
	defer srv.Close()

	p := pvClaudeAPIAt(t, srv.URL, nil, pvClaudeAPIOpts())
	msgs, err := p.QueryStream(context.Background(), "q", nil, nil)
	require.NoError(t, err)
	assert.Empty(t, msgs, "stream without message_start must return no messages")
}

func TestConvertAnthropicMessage_BlockTypes(t *testing.T) {
	msg := &anthropic.Message{
		ID:   "msg_x",
		Role: "assistant",
		Content: []anthropic.ContentBlockUnion{
			{Type: "text", Text: "pv text"},
			{
				Type:  "tool_use",
				ID:    "tu_x",
				Name:  "pv_tool",
				Input: json.RawMessage(`{"k":"v"}`),
			},
			{Type: "thinking", Thinking: "pv thinking"},
			{Type: "unknown_kind"},
		},
	}
	pm := convertAnthropicMessage(msg)
	assert.Equal(t, RoleAssistant, pm.Role)
	require.Len(t, pm.Content, 3)
	assert.Equal(t, ContentBlock{Type: ContentText, Text: "pv text"}, pm.Content[0])
	assert.Equal(t, ContentToolUse, pm.Content[1].Type)
	assert.Equal(t, "pv_tool", pm.Content[1].ToolName)
	assert.Equal(t, map[string]any{"k": "v"}, pm.Content[1].ToolArgs)
	assert.Equal(t, ContentThinking, pm.Content[2].Type)
	assert.Equal(t, "pv thinking", pm.Content[2].Text)
}
