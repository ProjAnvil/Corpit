package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pvOllamaAt builds an OllamaProvider bound to srv, ignoring env vars.
func pvOllamaAt(t *testing.T, srvURL string, tools []ToolDefinition, opts *QueryOptions) *OllamaProvider {
	t.Helper()
	old, had := os.LookupEnv("OLLAMA_HOST")
	os.Unsetenv("OLLAMA_HOST")
	t.Cleanup(func() {
		if had {
			os.Setenv("OLLAMA_HOST", old)
		} else {
			os.Unsetenv("OLLAMA_HOST")
		}
	})
	opts.BaseURL = srvURL
	p, err := NewOllamaProvider(tools, opts)
	require.NoError(t, err)
	return p.(*OllamaProvider)
}

func pvOllamaQueryOpts() *QueryOptions {
	return &QueryOptions{SystemPrompt: "pv sys", Model: "pv-model", MaxTurns: 4}
}

func TestOllamaProvider_DefaultBaseURLWhenEnvUnset(t *testing.T) {
	old, had := os.LookupEnv("OLLAMA_HOST")
	os.Unsetenv("OLLAMA_HOST")
	t.Cleanup(func() {
		if had {
			os.Setenv("OLLAMA_HOST", old)
		} else {
			os.Unsetenv("OLLAMA_HOST")
		}
	})
	p, err := NewOllamaProvider(nil, &QueryOptions{})
	require.NoError(t, err)
	op := p.(*OllamaProvider)
	assert.Equal(t, "http://localhost:11434", op.baseURL)
}

func TestOllamaProvider_BaseURLFromEnv(t *testing.T) {
	os.Setenv("OLLAMA_HOST", "http://pv-env-host:1234")
	t.Cleanup(func() { os.Unsetenv("OLLAMA_HOST") })
	p, err := NewOllamaProvider(nil, &QueryOptions{})
	require.NoError(t, err)
	op := p.(*OllamaProvider)
	assert.Equal(t, "http://pv-env-host:1234", op.baseURL)
}

func TestOllamaProvider_Ping_StatusError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	p := pvOllamaAt(t, srv.URL, nil, pvOllamaQueryOpts())
	err := p.Ping(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "status 403")
}

func TestOllamaProvider_Ping_TransportError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	srv.Close()

	p := pvOllamaAt(t, srv.URL, nil, pvOllamaQueryOpts())
	err := p.Ping(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ollama ping")
}

func TestOllamaProvider_PingInvalidURL(t *testing.T) {
	p := pvOllamaAt(t, "http://pv-invalid-url\x7f", nil, pvOllamaQueryOpts())
	err := p.Ping(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ollama ping")
}

func TestOllamaProvider_QueryStream_HappyPath(t *testing.T) {
	var body ollamaRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Nil(t, json.NewDecoder(r.Body).Decode(&body))
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Write([]byte("\n"))                  // blank line skipped
		w.Write([]byte("{\"not\":\"json\"\n")) // malformed line skipped
		w.Write([]byte("{\"message\":{\"role\":\"assistant\",\"content\":\"Hel\"},\"done\":false}\n"))
		w.Write([]byte("{\"message\":{\"role\":\"assistant\",\"content\":\"lo\"},\"done\":true}\n"))
	}))
	defer srv.Close()

	tools := []ToolDefinition{{
		Name: "pv_tool", Description: "pv desc",
		InputSchema: map[string]any{"type": "object"},
	}}
	p := pvOllamaAt(t, srv.URL, tools, pvOllamaQueryOpts())

	var tokens []string
	msgs, err := p.QueryStream(context.Background(), "hi stream", &QueryOptions{Model: "pv-override"}, func(tok string) {
		tokens = append(tokens, tok)
	})
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	assert.Equal(t, RoleAssistant, msgs[0].Role)
	assert.Equal(t, "Hello", msgs[0].Content[0].Text)
	assert.Equal(t, []string{"Hel", "lo"}, tokens)

	// Request shape: streaming enabled, override model, tools attached.
	assert.True(t, body.Stream)
	assert.Equal(t, "pv-override", body.Model)
	require.Len(t, body.Tools, 1)
	assert.Equal(t, "pv_tool", body.Tools[0].Function.Name)
	require.Len(t, body.Messages, 2)
	assert.Equal(t, "system", body.Messages[0].Role)
	assert.Equal(t, "pv sys", body.Messages[0].Content)
	assert.Equal(t, "hi stream", body.Messages[1].Content)
}

func TestOllamaProvider_QueryStream_ErrorChunk(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("{\"error\":\"pv stream exploded\"}\n"))
	}))
	defer srv.Close()

	p := pvOllamaAt(t, srv.URL, nil, pvOllamaQueryOpts())
	_, err := p.QueryStream(context.Background(), "hi", nil, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "pv stream exploded")
}

func TestOllamaProvider_QueryStream_HTTPStatusError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		w.Write([]byte("pv bad gateway"))
	}))
	defer srv.Close()

	p := pvOllamaAt(t, srv.URL, nil, pvOllamaQueryOpts())
	_, err := p.QueryStream(context.Background(), "hi", nil, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "502")
	assert.Contains(t, err.Error(), "pv bad gateway")
}

func TestOllamaProvider_QueryStream_TransportError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	srv.Close()
	p := pvOllamaAt(t, srv.URL, nil, pvOllamaQueryOpts())
	_, err := p.QueryStream(context.Background(), "hi", nil, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "http request")
}

func TestOllamaProvider_QueryStream_InvalidURL(t *testing.T) {
	p := pvOllamaAt(t, "http://pv-invalid-url\x7f", nil, pvOllamaQueryOpts())
	_, err := p.QueryStream(context.Background(), "hi", nil, nil)
	require.Error(t, err)
}

func TestOllamaProvider_Chat_OllamaErrorField(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"error": "pv model missing"})
	}))
	defer srv.Close()

	p := pvOllamaAt(t, srv.URL, nil, pvOllamaQueryOpts())
	_, err := p.QuerySync(context.Background(), "hi", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "pv model missing")
}

func TestOllamaProvider_Chat_InvalidJSONBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("<<not-json>>"))
	}))
	defer srv.Close()

	p := pvOllamaAt(t, srv.URL, nil, pvOllamaQueryOpts())
	_, err := p.QuerySync(context.Background(), "hi", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unmarshal response")
}

func TestOllamaProvider_Chat_TransportError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	srv.Close()
	p := pvOllamaAt(t, srv.URL, nil, pvOllamaQueryOpts())
	_, err := p.QuerySync(context.Background(), "hi", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "http request")
}

func TestOllamaProvider_Chat_TemperatureForwarded(t *testing.T) {
	var body ollamaRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Nil(t, json.NewDecoder(r.Body).Decode(&body))
		json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]any{"role": "assistant", "content": "ok"},
			"done":    true,
		})
	}))
	defer srv.Close()

	opts := pvOllamaQueryOpts()
	opts.Temperature = 0.7
	p := pvOllamaAt(t, srv.URL, nil, opts)
	_, err := p.QuerySync(context.Background(), "hi", nil)
	require.NoError(t, err)
	require.NotNil(t, body.Options)
	assert.InDelta(t, 0.7, body.Options.Temperature, 1e-9)
}

func TestOllamaProvider_QuerySync_ToolHandlerErrorSurfaced(t *testing.T) {
	var calls int32
	var lastReq ollamaRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		require.Nil(t, json.NewDecoder(r.Body).Decode(&lastReq))
		if atomic.LoadInt32(&calls) == 1 {
			json.NewEncoder(w).Encode(map[string]any{
				"message": map[string]any{
					"role": "assistant",
					"tool_calls": []map[string]any{{
						"function": map[string]any{
							"name":      "pv_failing",
							"arguments": map[string]any{"x": 1},
						},
					}},
				},
				"done": true,
			})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]any{"role": "assistant", "content": "recovered"},
			"done":    true,
		})
	}))
	defer srv.Close()

	tools := []ToolDefinition{{
		Name: "pv_failing", Description: "d", InputSchema: map[string]any{"type": "object"},
		Handler: func(_ context.Context, _ map[string]any) (map[string]any, error) {
			return nil, errors.New("pv: handler exploded")
		},
	}}
	p := pvOllamaAt(t, srv.URL, tools, pvOllamaQueryOpts())

	msgs, err := p.QuerySync(context.Background(), "hi", nil)
	require.NoError(t, err)
	assert.Equal(t, int32(2), atomic.LoadInt32(&calls))
	require.Len(t, msgs, 2)
	assert.Equal(t, ContentToolUse, msgs[0].Content[0].Type)
	assert.Equal(t, "recovered", msgs[1].Content[0].Text)

	// The tool-role message fed back to Ollama carries the handler error.
	toolMsg := lastReq.Messages[len(lastReq.Messages)-1]
	assert.Equal(t, "tool", toolMsg.Role)
	assert.Contains(t, toolMsg.Content, "pv: handler exploded")
}

func TestOllamaProvider_ExecuteTool_Branches(t *testing.T) {
	p := &OllamaProvider{tools: []ToolDefinition{
		{Name: "pv_nohandler", InputSchema: nil, Handler: nil},
	}}

	res, err := p.executeTool(context.Background(), ollamaToolCall{Function: ollamaToolFunc{Name: "pv_nohandler"}})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"error": "no handler"}, res)

	res, err = p.executeTool(context.Background(), ollamaToolCall{Function: ollamaToolFunc{Name: "pv_missing"}})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"error": "unknown tool"}, res)

	wantErr := errors.New("pv: boom")
	p.tools = append(p.tools, ToolDefinition{
		Name: "pv_ok", Handler: func(_ context.Context, args map[string]any) (map[string]any, error) {
			return map[string]any{"echo": args["v"]}, nil
		},
	})
	_ = wantErr
	res, err = p.executeTool(context.Background(), ollamaToolCall{
		Function: ollamaToolFunc{Name: "pv_ok", Arguments: map[string]any{"v": 42}},
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"echo": 42}, res)
}

func TestOllamaProvider_QuerySync_NoToolCallsSingleRound(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&calls, 1)
		json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]any{"role": "assistant", "content": "single"},
			"done":    true,
		})
	}))
	defer srv.Close()

	p := pvOllamaAt(t, srv.URL, nil, pvOllamaQueryOpts())
	msgs, err := p.QuerySync(context.Background(), "hi", &QueryOptions{Model: "pv-m"})
	require.NoError(t, err)
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls))
	require.Len(t, msgs, 1)
	assert.Equal(t, "single", msgs[0].Content[0].Text)
	assert.False(t, strings.Contains("", "x"))
}
