package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pvOpenAIAt builds an OpenAIProvider against srv, with env isolated.
func pvOpenAIAt(t *testing.T, srvURL string, tools []ToolDefinition, opts *QueryOptions) *OpenAIProvider {
	t.Helper()
	for _, k := range []string{"OPENAI_API_KEY", "OPENAI_BASE_URL"} {
		if old, had := os.LookupEnv(k); had {
			os.Unsetenv(k)
			t.Cleanup(func() { os.Setenv(k, old) })
		}
	}
	opts.BaseURL = srvURL
	opts.APIKey = "pv-key"
	p, err := NewOpenAIProvider(tools, opts)
	require.NoError(t, err)
	return p.(*OpenAIProvider)
}

func pvOpenAIOpts() *QueryOptions {
	return &QueryOptions{SystemPrompt: "pv sys", Model: "pv-model", MaxTurns: 4}
}

// pvSSEChunk writes one SSE data frame.
func pvSSEChunk(w http.ResponseWriter, payload string) {
	fmt.Fprintf(w, "data: %s\n\n", payload)
}

func TestOpenAIProvider_DefaultModelAndEnvFallback(t *testing.T) {
	os.Setenv("OPENAI_BASE_URL", "http://pv-env-base")
	t.Cleanup(func() { os.Unsetenv("OPENAI_BASE_URL") })
	p, err := NewOpenAIProvider(nil, &QueryOptions{})
	require.NoError(t, err)
	op := p.(*OpenAIProvider)
	assert.Equal(t, "gpt-4o", op.model, "empty model must default to gpt-4o")
}

func TestOpenAIProvider_QueryStream_TextDeltas(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		pvSSEChunk(w, `{"id":"1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"Hel"},"finish_reason":null}]}`)
		pvSSEChunk(w, `{"id":"1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"lo"},"finish_reason":"stop"}]}`)
		pvSSEChunk(w, `[DONE]`)
	}))
	defer srv.Close()

	p := pvOpenAIAt(t, srv.URL, nil, pvOpenAIOpts())

	var tokens []string
	msgs, err := p.QueryStream(context.Background(), "hi stream", &QueryOptions{Model: "pv-m"}, func(tok string) {
		tokens = append(tokens, tok)
	})
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	assert.Equal(t, "Hello", msgs[0].Content[0].Text)
	assert.Equal(t, []string{"Hel", "lo"}, tokens)
}

func TestOpenAIProvider_QueryStream_ToolRoundTrip(t *testing.T) {
	var calls int32
	var lastBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		require.Nil(t, json.NewDecoder(r.Body).Decode(&lastBody))
		w.Header().Set("Content-Type", "text/event-stream")
		if atomic.LoadInt32(&calls) == 1 {
			pvSSEChunk(w, `{"id":"1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_pv","type":"function","function":{"name":"pv_tool","arguments":"{\"x\":7}"}}]},"finish_reason":null}]}`)
			pvSSEChunk(w, `{"id":"1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`)
			pvSSEChunk(w, `[DONE]`)
			return
		}
		pvSSEChunk(w, `{"id":"2","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}`)
		pvSSEChunk(w, `[DONE]`)
	}))
	defer srv.Close()

	var handlerArgs map[string]any
	tools := []ToolDefinition{{
		Name: "pv_tool", Description: "pv desc", InputSchema: map[string]any{"type": "object"},
		Handler: func(_ context.Context, args map[string]any) (map[string]any, error) {
			handlerArgs = args
			return map[string]any{"doubled": args["x"].(float64) * 2}, nil
		},
	}}
	p := pvOpenAIAt(t, srv.URL, tools, pvOpenAIOpts())

	msgs, err := p.QueryStream(context.Background(), "use the tool", nil, nil)
	require.NoError(t, err)
	assert.Equal(t, int32(2), atomic.LoadInt32(&calls), "tool call must trigger a second round")
	require.NotNil(t, handlerArgs)
	assert.Equal(t, float64(7), handlerArgs["x"])

	require.Len(t, msgs, 2)
	assert.Equal(t, ContentToolUse, msgs[0].Content[0].Type)
	assert.Equal(t, "pv_tool", msgs[0].Content[0].ToolName)
	assert.Equal(t, "done", msgs[1].Content[0].Text)

	// Second request contains the assistant tool_call + tool result message.
	reqMsgs := lastBody["messages"].([]any)
	require.Len(t, reqMsgs, 4)
	lastMsg := reqMsgs[3].(map[string]any)
	assert.Equal(t, "tool", lastMsg["role"])
	assert.Contains(t, lastMsg["content"], "doubled")
	assert.Equal(t, "call_pv", lastMsg["tool_call_id"])
}

func TestOpenAIProvider_QueryStream_HTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"error":{"message":"pv rate limited"}}`))
	}))
	defer srv.Close()

	p := pvOpenAIAt(t, srv.URL, nil, pvOpenAIOpts())
	_, err := p.QueryStream(context.Background(), "hi", nil, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "openai stream")
}

func TestOpenAIProvider_QueryStream_EmptyStreamNoChoices(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		pvSSEChunk(w, `[DONE]`)
	}))
	defer srv.Close()

	p := pvOpenAIAt(t, srv.URL, nil, pvOpenAIOpts())
	msgs, err := p.QueryStream(context.Background(), "hi", nil, nil)
	require.NoError(t, err)
	assert.Empty(t, msgs, "stream with no accumulated choices must yield no messages")
}

func TestOpenAIProvider_QuerySync_NoChoicesBreaks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{}, "object": "chat.completion"})
	}))
	defer srv.Close()

	p := pvOpenAIAt(t, srv.URL, nil, pvOpenAIOpts())
	msgs, err := p.QuerySync(context.Background(), "hi", nil)
	require.NoError(t, err)
	assert.Empty(t, msgs)
}

func TestOpenAIProvider_QuerySync_TemperatureForwarded(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Nil(t, json.NewDecoder(r.Body).Decode(&body))
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"object": "chat.completion",
			"choices": []map[string]any{{
				"message":       map[string]any{"role": "assistant", "content": "ok"},
				"finish_reason": "stop",
			}},
		})
	}))
	defer srv.Close()

	opts := pvOpenAIOpts()
	opts.Temperature = 0.4
	p := pvOpenAIAt(t, srv.URL, nil, opts)
	_, err := p.QuerySync(context.Background(), "hi", nil)
	require.NoError(t, err)
	assert.InDelta(t, 0.4, body["temperature"], 1e-9)
	// Tools absent → params.Tools must be empty.
	assert.NotContains(t, body, "tools")
}

func TestOpenAIProvider_ExecuteTool_Branches(t *testing.T) {
	p := &OpenAIProvider{tools: []ToolDefinition{
		{Name: "pv_nohandler", Handler: nil},
		{
			Name: "pv_badargs", Handler: func(_ context.Context, _ map[string]any) (map[string]any, error) {
				return nil, errors.New("unreachable")
			},
		},
	}}

	res, err := p.executeTool(context.Background(), "1", "pv_nohandler", `{}`)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"error": "no handler"}, res)

	_, err = p.executeTool(context.Background(), "2", "pv_badargs", `not-json`)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "parse tool args")

	res, err = p.executeTool(context.Background(), "3", "pv_missing", `{}`)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"error": "unknown tool"}, res)
}

func TestOpenAIProvider_QuerySync_ToolHandlerErrorFedBack(t *testing.T) {
	var calls int32
	var lastBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		require.Nil(t, json.NewDecoder(r.Body).Decode(&lastBody))
		w.Header().Set("Content-Type", "application/json")
		if atomic.LoadInt32(&calls) == 1 {
			json.NewEncoder(w).Encode(map[string]any{
				"object": "chat.completion",
				"choices": []map[string]any{{
					"message": map[string]any{
						"role": "assistant",
						"tool_calls": []map[string]any{{
							"id":   "call_err",
							"type": "function",
							"function": map[string]any{
								"name":      "pv_failing",
								"arguments": `{}`,
							},
						}},
					},
					"finish_reason": "tool_calls",
				}},
			})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"object": "chat.completion",
			"choices": []map[string]any{{
				"message":       map[string]any{"role": "assistant", "content": "after failure"},
				"finish_reason": "stop",
			}},
		})
	}))
	defer srv.Close()

	tools := []ToolDefinition{{
		Name: "pv_failing", InputSchema: nil,
		Handler: func(_ context.Context, _ map[string]any) (map[string]any, error) {
			return nil, errors.New("pv: tool exploded")
		},
	}}
	p := pvOpenAIAt(t, srv.URL, tools, pvOpenAIOpts())

	msgs, err := p.QuerySync(context.Background(), "hi", nil)
	require.NoError(t, err)
	assert.Equal(t, int32(2), atomic.LoadInt32(&calls))
	require.Len(t, msgs, 2)
	assert.Equal(t, "after failure", msgs[1].Content[0].Text)

	toolMsg := lastBody["messages"].([]any)[3].(map[string]any)
	assert.Equal(t, "tool", toolMsg["role"])
	assert.Contains(t, toolMsg["content"], "pv: tool exploded")
	assert.True(t, strings.Contains(fmt.Sprint(toolMsg["content"]), "error"))
}
