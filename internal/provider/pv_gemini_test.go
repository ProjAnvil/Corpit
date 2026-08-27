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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genai"
)

// pvGeminiAt builds a GeminiProvider pointed at srv via the
// GOOGLE_GEMINI_BASE_URL env var honored by the genai SDK.
func pvGeminiAt(t *testing.T, srvURL string, tools []ToolDefinition, opts *QueryOptions) *GeminiProvider {
	t.Helper()
	envs := map[string]string{"GOOGLE_API_KEY": "", "GOOGLE_GEMINI_BASE_URL": ""}
	for k := range envs {
		if old, had := os.LookupEnv(k); had {
			os.Unsetenv(k)
			t.Cleanup(func() { os.Setenv(k, old) })
		}
	}
	os.Setenv("GOOGLE_GEMINI_BASE_URL", srvURL)
	t.Cleanup(func() { os.Unsetenv("GOOGLE_GEMINI_BASE_URL") })
	opts.APIKey = "pv-key"
	p, err := NewGeminiProvider(tools, opts)
	require.NoError(t, err)
	return p.(*GeminiProvider)
}

func pvGeminiOpts() *QueryOptions {
	return &QueryOptions{SystemPrompt: "pv sys", Model: "pv-model", MaxTurns: 4}
}

// pvGeminiResp builds a GenerateContentResponse payload.
func pvGeminiResp(parts string) string {
	return fmt.Sprintf(`{"candidates":[{"content":{"role":"model","parts":[%s]}}]}`, parts)
}

func TestGeminiProvider_Meta(t *testing.T) {
	p := pvGeminiAt(t, "http://pv-unused", nil, &QueryOptions{})
	assert.Equal(t, "gemini", p.Name())
	assert.True(t, p.SupportsTools())
	require.NoError(t, p.Close())
}

func TestGeminiProvider_DefaultModel(t *testing.T) {
	p := pvGeminiAt(t, "http://pv-unused", nil, &QueryOptions{})
	assert.Equal(t, "gemini-2.5-flash", p.model)
}

func TestGeminiProvider_Ping_Success(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, ":generateContent")
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(pvGeminiResp(`{"text":"pong"}`)))
	}))
	defer srv.Close()

	p := pvGeminiAt(t, srv.URL, nil, pvGeminiOpts())
	require.NoError(t, p.Ping(context.Background()))
}

func TestGeminiProvider_Ping_Error(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"error":{"code":403,"message":"pv key rejected","status":"PERMISSION_DENIED"}}`))
	}))
	defer srv.Close()

	p := pvGeminiAt(t, srv.URL, nil, pvGeminiOpts())
	err := p.Ping(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "gemini ping")
}

func TestGeminiProvider_QuerySync_Text(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Nil(t, json.NewDecoder(r.Body).Decode(&body))
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(pvGeminiResp(`{"text":"pv answer"}`)))
	}))
	defer srv.Close()

	opts := pvGeminiOpts()
	opts.Temperature = 0.6
	p := pvGeminiAt(t, srv.URL, nil, opts)

	msgs, err := p.QuerySync(context.Background(), "pv question", nil)
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	assert.Equal(t, RoleAssistant, msgs[0].Role)
	require.Len(t, msgs[0].Content, 1)
	assert.Equal(t, "pv answer", msgs[0].Content[0].Text)

	// System instruction + temperature + user content forwarded.
	assert.Equal(t, "pv sys", body["systemInstruction"].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"])
	assert.InDelta(t, 0.6, body["generationConfig"].(map[string]any)["temperature"], 1e-6)
	contents := body["contents"].([]any)
	require.Len(t, contents, 1)
	first := contents[0].(map[string]any)
	assert.Equal(t, "user", first["role"])
	assert.Equal(t, "pv question", first["parts"].([]any)[0].(map[string]any)["text"])
}

func TestGeminiProvider_QuerySync_FunctionCallRoundTrip(t *testing.T) {
	var calls int32
	var lastBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		require.Nil(t, json.NewDecoder(r.Body).Decode(&lastBody))
		w.Header().Set("Content-Type", "application/json")
		if atomic.LoadInt32(&calls) == 1 {
			w.Write([]byte(pvGeminiResp(`{"functionCall":{"name":"pv_tool","args":{"x":5}}}`)))
			return
		}
		w.Write([]byte(pvGeminiResp(`{"text":"pv done"}`)))
	}))
	defer srv.Close()

	var handlerArgs map[string]any
	tools := []ToolDefinition{{
		Name: "pv_tool", Description: "pv desc",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{"x": map[string]any{"type": "number"}}},
		Handler: func(_ context.Context, args map[string]any) (map[string]any, error) {
			handlerArgs = args
			return map[string]any{"plus1": args["x"].(float64) + 1}, nil
		},
	}}
	p := pvGeminiAt(t, srv.URL, tools, pvGeminiOpts())

	msgs, err := p.QuerySync(context.Background(), "pv q", nil)
	require.NoError(t, err)
	assert.Equal(t, int32(2), atomic.LoadInt32(&calls))
	require.NotNil(t, handlerArgs)
	assert.Equal(t, float64(5), handlerArgs["x"])

	require.Len(t, msgs, 2)
	assert.Equal(t, ContentToolUse, msgs[0].Content[0].Type)
	assert.Equal(t, "pv_tool", msgs[0].Content[0].ToolName)
	assert.Equal(t, "pv done", msgs[1].Content[0].Text)

	// Function declarations advertised on every request (checked on the latest).
	fd := lastBody["tools"].([]any)[0].(map[string]any)["functionDeclarations"].([]any)[0].(map[string]any)
	assert.Equal(t, "pv_tool", fd["name"])

	// Tool response fed back as a user-role functionResponse part.
	contents := lastBody["contents"].([]any)
	require.Len(t, contents, 3)
	respPart := contents[2].(map[string]any)["parts"].([]any)[0].(map[string]any)
	fr := respPart["functionResponse"].(map[string]any)
	assert.Equal(t, "pv_tool", fr["name"])
	assert.Contains(t, fmt.Sprint(fr["response"]), "plus1")
}

func TestGeminiProvider_QuerySync_NoCandidates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"candidates":[]}`))
	}))
	defer srv.Close()

	p := pvGeminiAt(t, srv.URL, nil, pvGeminiOpts())
	msgs, err := p.QuerySync(context.Background(), "q", nil)
	require.NoError(t, err)
	assert.Empty(t, msgs)
}

func TestGeminiProvider_QuerySync_Error(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"error":{"code":500,"message":"pv exploded","status":"INTERNAL"}}`))
	}))
	defer srv.Close()

	p := pvGeminiAt(t, srv.URL, nil, pvGeminiOpts())
	msgs, err := p.QuerySync(context.Background(), "q", &QueryOptions{Model: "pv-m9"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "gemini chat")
	assert.Empty(t, msgs)
}

func TestGeminiProvider_QueryStream_TextAndFunctionCalls(t *testing.T) {
	var calls int32
	var lastBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		require.Nil(t, json.NewDecoder(r.Body).Decode(&lastBody))
		w.Header().Set("Content-Type", "text/event-stream")
		if atomic.LoadInt32(&calls) == 1 {
			fmt.Fprintf(w, "data: %s\n\n", pvGeminiResp(`{"text":"par"}`))
			fmt.Fprintf(w, "data: %s\n\n", pvGeminiResp(`{"functionCall":{"name":"pv_tool","args":{"y":4}}}`))
			return
		}
		fmt.Fprintf(w, "data: %s\n\n", pvGeminiResp(`{"text":"tial"}`))
		fmt.Fprintf(w, "data: %s\n\n", pvGeminiResp(`{"text":""}`))
	}))
	defer srv.Close()

	var handlerArgs map[string]any
	tools := []ToolDefinition{{
		Name: "pv_tool", Description: "d", InputSchema: map[string]any{"type": "object"},
		Handler: func(_ context.Context, args map[string]any) (map[string]any, error) {
			handlerArgs = args
			return map[string]any{"half": args["y"].(float64) / 2}, nil
		},
	}}
	p := pvGeminiAt(t, srv.URL, tools, pvGeminiOpts())

	var tokens []string
	msgs, err := p.QueryStream(context.Background(), "pv q", nil, func(tok string) {
		tokens = append(tokens, tok)
	})
	require.NoError(t, err)
	assert.Equal(t, int32(2), atomic.LoadInt32(&calls))
	require.NotNil(t, handlerArgs)
	assert.Equal(t, float64(4), handlerArgs["y"])

	// First turn: text delta + tool_use block; second turn: rest of the text.
	require.Len(t, msgs, 2)
	assert.Equal(t, "par", msgs[0].Content[0].Text)
	assert.Equal(t, ContentToolUse, msgs[0].Content[1].Type)
	assert.Equal(t, "tial", msgs[1].Content[0].Text)
	assert.Equal(t, []string{"par", "tial"}, tokens)

	// Conversation history: model content + user functionResponse.
	contents := lastBody["contents"].([]any)
	require.Len(t, contents, 3)
	modelTurn := contents[1].(map[string]any)
	assert.Equal(t, "model", modelTurn["role"])
	respTurn := contents[2].(map[string]any)
	assert.Equal(t, "user", respTurn["role"])
}

func TestGeminiProvider_QueryStream_HTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte(`{"error":{"code":503,"message":"pv overloaded","status":"UNAVAILABLE"}}`))
	}))
	defer srv.Close()

	p := pvGeminiAt(t, srv.URL, nil, pvGeminiOpts())
	_, err := p.QueryStream(context.Background(), "q", nil, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "gemini stream")
}

func TestGeminiProvider_ExecuteTool_Branches(t *testing.T) {
	p := &GeminiProvider{tools: []ToolDefinition{
		{Name: "pv_nohandler", Handler: nil},
		{Name: "pv_ok", Handler: func(_ context.Context, args map[string]any) (map[string]any, error) {
			return map[string]any{"seen": args["k"]}, nil
		}},
	}}

	res, err := p.executeTool(context.Background(), &genai.FunctionCall{Name: "pv_nohandler"})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"error": "no handler"}, res)

	res, err = p.executeTool(context.Background(), &genai.FunctionCall{
		Name: "pv_ok", Args: map[string]any{"k": "v"},
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seen": "v"}, res)

	res, err = p.executeTool(context.Background(), &genai.FunctionCall{Name: "pv_missing"})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"error": "unknown tool"}, res)
}

func TestConvertGeminiMessage_Branches(t *testing.T) {
	// Nil content → empty assistant message.
	pm := convertGeminiMessage(&genai.Candidate{})
	assert.Equal(t, RoleAssistant, pm.Role)
	assert.Empty(t, pm.Content)

	// Text + functionCall parts.
	pm = convertGeminiMessage(&genai.Candidate{
		Content: &genai.Content{
			Role: "model",
			Parts: []*genai.Part{
				{Text: "pv text"},
				{FunctionCall: &genai.FunctionCall{Name: "pv_tool", Args: map[string]any{"a": 1.0}}},
				{Text: ""}, // empty text parts are dropped
			},
		},
	})
	require.Len(t, pm.Content, 2)
	assert.Equal(t, ContentText, pm.Content[0].Type)
	assert.Equal(t, "pv text", pm.Content[0].Text)
	assert.Equal(t, ContentToolUse, pm.Content[1].Type)
	assert.Equal(t, "pv_tool", pm.Content[1].ToolName)
	assert.Equal(t, map[string]any{"a": 1.0}, pm.Content[1].ToolArgs)
}

func TestConvertToGeminiSchema_Branches(t *testing.T) {
	assert.Nil(t, convertToGeminiSchema(nil))

	s := convertToGeminiSchema(map[string]any{"type": "object"})
	require.NotNil(t, s)
	assert.Equal(t, genai.Type("object"), s.Type)
}

func TestGeminiProvider_QuerySync_ToolHandlerErrorFedBack(t *testing.T) {
	var calls int32
	var lastBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		require.Nil(t, json.NewDecoder(r.Body).Decode(&lastBody))
		w.Header().Set("Content-Type", "application/json")
		if atomic.LoadInt32(&calls) == 1 {
			w.Write([]byte(pvGeminiResp(`{"functionCall":{"name":"pv_boom","args":{}}}`)))
			return
		}
		w.Write([]byte(pvGeminiResp(`{"text":"handled"}`)))
	}))
	defer srv.Close()

	tools := []ToolDefinition{{
		Name: "pv_boom", InputSchema: nil,
		Handler: func(_ context.Context, _ map[string]any) (map[string]any, error) {
			return nil, errors.New("pv: tool exploded")
		},
	}}
	p := pvGeminiAt(t, srv.URL, tools, pvGeminiOpts())

	msgs, err := p.QuerySync(context.Background(), "q", nil)
	require.NoError(t, err)
	assert.Equal(t, int32(2), atomic.LoadInt32(&calls))
	require.Len(t, msgs, 2)

	contents := lastBody["contents"].([]any)
	fr := contents[2].(map[string]any)["parts"].([]any)[0].(map[string]any)["functionResponse"].(map[string]any)
	assert.Contains(t, fmt.Sprint(fr["response"]), "pv: tool exploded")
}
