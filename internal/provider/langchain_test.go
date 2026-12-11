package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/projanvil/langchain-golang/core/runnables"
	"github.com/projanvil/langchain-golang/core/schema"
	coretools "github.com/projanvil/langchain-golang/core/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeChatModel is a minimal language.ChatModel implementation for unit tests.
// It returns Responses in order and returns itself from BindTools so that
// invocation state is shared across per-loop bind+invoke cycles.
//
// Streaming support (DSN_29 P0-A): when streamChunks is populated, Stream
// returns the per-response chunk slice via a SliceStream. Each entry in
// streamChunks corresponds to the same-indexed entry in responses (the
// assembled message for that turn). When streamChunks is nil, Stream returns
// "streaming not supported".
type fakeChatModel struct {
	mu           sync.Mutex
	responses    []messages.Message
	streamChunks [][]messages.Message // per-response chunks; len should equal len(responses) when set
	idx          int
	invocations  int
	inputs       [][]messages.Message
}

func (m *fakeChatModel) Invoke(ctx context.Context, input []messages.Message, opts ...runnables.Option) (messages.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.inputs = append(m.inputs, input)
	m.invocations++
	if m.idx >= len(m.responses) {
		return messages.Message{}, errors.New("fakeChatModel: no more responses")
	}
	resp := m.responses[m.idx]
	m.idx++
	return resp, nil
}

func (m *fakeChatModel) Batch(ctx context.Context, inputs [][]messages.Message, opts ...runnables.Option) ([]messages.Message, error) {
	out := make([]messages.Message, len(inputs))
	for i, in := range inputs {
		v, err := m.Invoke(ctx, in, opts...)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func (m *fakeChatModel) Stream(ctx context.Context, input []messages.Message, opts ...runnables.Option) (runnables.Stream[messages.Message], error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.inputs = append(m.inputs, input)
	m.invocations++
	if m.streamChunks == nil {
		return nil, errors.New("fakeChatModel: streaming not supported")
	}
	if m.idx >= len(m.responses) {
		return nil, errors.New("fakeChatModel: no more responses")
	}
	chunks := m.streamChunks[m.idx]
	resp := m.responses[m.idx]
	m.idx++
	if len(chunks) > 0 {
		return runnables.NewSliceStream(append([]messages.Message(nil), chunks...)), nil
	}
	// No chunk slice for this turn: emit the assembled response as a single
	// chunk.
	return runnables.NewSliceStream([]messages.Message{resp}), nil
}

func (m *fakeChatModel) InputSchema() schema.Schema { return schema.Object(map[string]schema.Schema{}) }
func (m *fakeChatModel) OutputSchema() schema.Schema {
	return schema.Object(map[string]schema.Schema{})
}

func (m *fakeChatModel) BindTools(boundTools []coretools.Tool) (language.ChatModel, error) {
	return m, nil
}
func (m *fakeChatModel) Capabilities() language.ChatModelCapabilities {
	caps := language.ChatModelCapabilities{ToolCalling: true}
	if m.streamChunks != nil {
		caps.Streaming = true
	}
	return caps
}

// Inputs returns a snapshot of every message list passed to Invoke or Stream.
// Group-chat decide tests use it to pin the decide stage to one bare model
// call and to inspect the prompt that reaches the model.
func (m *fakeChatModel) Inputs() [][]messages.Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([][]messages.Message, len(m.inputs))
	for i, in := range m.inputs {
		out[i] = append([]messages.Message(nil), in...)
	}
	return out
}

// Compile-time check that fakeChatModel satisfies language.ChatModel.
var _ language.ChatModel = (*fakeChatModel)(nil)

// fastLangChainRetryBackoff speeds up the retry backoff for the duration of
// a test. Tests that trigger retry-exhaustion paths use this so the full
// 1+2+4=7s backoff doesn't slow the suite. The original scale is restored
// via t.Cleanup.
func fastLangChainRetryBackoff(t *testing.T) {
	t.Helper()
	original := langchainRetryBackoffScale
	langchainRetryBackoffScale = 0.001 // 1+2+4=7ms instead of 7s
	t.Cleanup(func() { langchainRetryBackoffScale = original })
}

// TestBuildPartnerChatModel_Gemini covers the gemini partner branch of
// buildPartnerChatModel (DSN_46 T1): the partner must construct a chat model
// with no error, mirroring the anthropic/openai/ollama branches.
func TestBuildPartnerChatModel_Gemini(t *testing.T) {
	old, had := os.LookupEnv("LANGCHAIN_API_KEY")
	os.Unsetenv("LANGCHAIN_API_KEY")
	t.Cleanup(func() {
		if had {
			os.Setenv("LANGCHAIN_API_KEY", old)
		} else {
			os.Unsetenv("LANGCHAIN_API_KEY")
		}
	})

	cm, err := buildPartnerChatModel(PartnerGemini, &QueryOptions{Model: "gemini-2.5-flash"})
	require.NoError(t, err)
	require.NotNil(t, cm, "gemini partner must construct a chat model")
}

// TestBuildPartnerChatModel_OpenAICustomBaseURLUsesChatCompletions pins the
// DSN_46 compatibility rule: a custom BaseURL means a third-party
// OpenAI-compatible endpoint (DeepSeek, Zhipu, vLLM, ...). Those endpoints
// fully implement /chat/completions but commonly reject the Responses API.
// Only the first-party OpenAI endpoint keeps the Responses API.
func TestBuildPartnerChatModel_OpenAICustomBaseURLUsesChatCompletions(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"cc-1","object":"chat.completion","model":"deepseek-v4-pro","choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`))
	}))
	defer srv.Close()

	cm, err := buildPartnerChatModel(PartnerOpenAI, &QueryOptions{
		Model:   "deepseek-v4-pro",
		BaseURL: srv.URL,
		APIKey:  "sk-test",
	})
	require.NoError(t, err)

	out, err := cm.Invoke(context.Background(), []messages.Message{messages.Human("ping")})
	require.NoError(t, err)
	assert.Equal(t, "/chat/completions", gotPath,
		"a custom BaseURL must route to the Chat Completions API")
	assert.Equal(t, "pong", out.Content)
}

// TestResolveAPIStyle is the DSN_47 T1 table-driven spec for the pure
// three-level api_style resolution: explicit chat_completions > explicit
// responses > BaseURL-present heuristic (chat_completions) > default
// responses.
func TestResolveAPIStyle(t *testing.T) {
	tests := []struct {
		name string
		opts *QueryOptions
		want string
	}{
		{
			name: "explicit responses overrides base_url heuristic",
			opts: &QueryOptions{APIStyle: "responses", BaseURL: "http://gateway.example"},
			want: "responses",
		},
		{
			name: "explicit chat_completions without base_url",
			opts: &QueryOptions{APIStyle: "chat_completions"},
			want: "chat_completions",
		},
		{
			name: "automatic with base_url falls back to chat_completions",
			opts: &QueryOptions{BaseURL: "http://gateway.example"},
			want: "chat_completions",
		},
		{
			name: "automatic without base_url defaults to responses",
			opts: &QueryOptions{},
			want: "responses",
		},
		{
			name: "empty api_style is automatic (base_url heuristic)",
			opts: &QueryOptions{APIStyle: "", BaseURL: "http://gateway.example"},
			want: "chat_completions",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, resolveAPIStyle(tt.opts))
		})
	}
}

// TestBuildPartnerChatModel_OpenAIExplicitResponsesWithBaseURL is the DSN_47
// acceptance #1 black-box test: an explicit api_style=responses must override
// the BaseURL => chat-completions heuristic.
func TestBuildPartnerChatModel_OpenAIExplicitResponsesWithBaseURL(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp-1","model":"gpt-test","output":[{"id":"msg-1","type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}`))
	}))
	defer srv.Close()

	cm, err := buildPartnerChatModel(PartnerOpenAI, &QueryOptions{
		Model:    "gpt-test",
		BaseURL:  srv.URL,
		APIKey:   "sk-test",
		APIStyle: "responses",
	})
	require.NoError(t, err)

	out, err := cm.Invoke(context.Background(), []messages.Message{messages.Human("ping")})
	require.NoError(t, err)
	assert.Equal(t, "/responses", gotPath,
		"explicit api_style=responses must override the BaseURL chat-completions heuristic")
	assert.Equal(t, "ok", out.Content)
}

// TestNewWoCAProvider_InvalidAPIStyle_ReturnsError pins the DSN_47 T1
// construction-time validation: a non-empty api_style that is neither
// "responses" nor "chat_completions" fails fast instead of silently degrading.
func TestNewWoCAProvider_InvalidAPIStyle_ReturnsError(t *testing.T) {
	_, err := NewWoCAProvider(nil, &QueryOptions{Partner: PartnerOpenAI, APIStyle: "bogus"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "api_style")
}

// TestNewWoCAProvider_NonOpenAIPartnerIgnoresAPIStyle pins the other half of
// the DSN_47 §3.1 validation scope: api_style is only consumed by the openai
// partner — other partners ignore the field, so construction must succeed.
func TestNewWoCAProvider_NonOpenAIPartnerIgnoresAPIStyle(t *testing.T) {
	p, err := NewWoCAProvider(nil, &QueryOptions{
		Partner:    PartnerAnthropic,
		APIStyle:   "bogus",
		WorkingDir: t.TempDir(),
	})
	require.NoError(t, err, "non-openai partners must ignore api_style entirely")
	require.NotNil(t, p)
	require.NoError(t, p.Close())
}

// TestBuildPartnerChatModel_TemperatureForwarded pins the DSN_47 T2 wiring:
// QueryOptions.Temperature must reach the partner request body via
// modelconfig.WithTemperature. The >0-only semantics mean Temperature 0 is
// "unset" and no temperature key is sent.
func TestBuildPartnerChatModel_TemperatureForwarded(t *testing.T) {
	tests := []struct {
		name        string
		temperature float64
		wantPresent bool
		wantValue   float64
	}{
		{name: "positive temperature is forwarded", temperature: 0.7, wantPresent: true, wantValue: 0.7},
		{name: "zero temperature is omitted", temperature: 0, wantPresent: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotBody map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var captured map[string]any
				if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
					t.Errorf("decode request body: %v", err)
				}
				gotBody = captured
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"cc-1","object":"chat.completion","model":"deepseek-v4-pro","choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`))
			}))
			defer srv.Close()

			cm, err := buildPartnerChatModel(PartnerOpenAI, &QueryOptions{
				Model:       "deepseek-v4-pro",
				BaseURL:     srv.URL,
				APIKey:      "sk-test",
				Temperature: tt.temperature,
			})
			require.NoError(t, err)

			out, err := cm.Invoke(context.Background(), []messages.Message{messages.Human("ping")})
			require.NoError(t, err)
			require.NotNil(t, gotBody, "request body must have been captured")
			assert.Equal(t, "pong", out.Content)

			tempVal, present := gotBody["temperature"]
			if tt.wantPresent {
				require.True(t, present, "request body must contain a temperature key")
				assert.InDelta(t, tt.wantValue, tempVal.(float64), 1e-9,
					"temperature value must round-trip exactly")
			} else {
				assert.False(t, present,
					"request body must NOT contain a temperature key when Temperature == 0")
			}
		})
	}
}
