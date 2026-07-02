package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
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
// invocation state is shared across CreateAgent's per-loop bind+invoke cycles.
type fakeChatModel struct {
	mu          sync.Mutex
	responses   []messages.Message
	idx         int
	invocations int
}

func (m *fakeChatModel) Invoke(ctx context.Context, input []messages.Message, opts ...runnables.Option) (messages.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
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
	return nil, errors.New("fakeChatModel: streaming not supported")
}

func (m *fakeChatModel) InputSchema() schema.Schema { return schema.Object(map[string]schema.Schema{}) }
func (m *fakeChatModel) OutputSchema() schema.Schema {
	return schema.Object(map[string]schema.Schema{})
}

func (m *fakeChatModel) BindTools(boundTools []coretools.Tool) (language.ChatModel, error) {
	return m, nil
}
func (m *fakeChatModel) Capabilities() language.ChatModelCapabilities {
	return language.ChatModelCapabilities{ToolCalling: true}
}

// Compile-time check that fakeChatModel satisfies language.ChatModel.
var _ language.ChatModel = (*fakeChatModel)(nil)

func TestNewLangChainProvider_MissingPartner_ReturnsError(t *testing.T) {
	_, err := NewLangChainProvider(nil, &QueryOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "partner field required")
}

func TestNewLangChainProvider_InvalidPartner_ReturnsError(t *testing.T) {
	_, err := NewLangChainProvider(nil, &QueryOptions{Partner: "gemini"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported partner")
}

func TestLangChainProvider_NameAndSupportsTools(t *testing.T) {
	p := &LangChainProvider{opts: &QueryOptions{}}
	assert.Equal(t, "langchain", p.Name())
	assert.True(t, p.SupportsTools())
	assert.NoError(t, p.Close())
}

// TestLangChainProvider_QuerySync_EchoTool runs an end-to-end agent loop with
// a fake ChatModel that first requests a tool call, then returns a final text
// answer. The Corpit tool handler is exercised through the langchain ToolNode.
func TestLangChainProvider_QuerySync_EchoTool(t *testing.T) {
	model := &fakeChatModel{
		responses: []messages.Message{
			{
				Role: messages.RoleAI,
				ToolCalls: []messages.ToolCall{
					{ID: "call_1", Name: "echo", Args: map[string]any{"tool_input": "hi"}},
				},
			},
			messages.AI("done"),
		},
	}

	echoCalled := false
	tools := []ToolDefinition{
		{
			Name:        "echo",
			Description: "echoes its input",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tool_input": map[string]any{"type": "string"},
				},
				"required": []string{"tool_input"},
			},
			Handler: func(ctx context.Context, args map[string]any) (map[string]any, error) {
				echoCalled = true
				return map[string]any{"output": args["tool_input"]}, nil
			},
		},
	}

	p := &LangChainProvider{
		chatModel: model,
		tools:     tools,
		opts:      &QueryOptions{SystemPrompt: "you are helpful"},
	}

	out, err := p.QuerySync(context.Background(), "hello", nil)
	require.NoError(t, err)
	require.True(t, echoCalled, "echo tool handler should have been called by the agent loop")
	require.NotEmpty(t, out, "QuerySync should return messages")

	// The fake model should have been invoked twice (tool-call turn + final turn).
	assert.GreaterOrEqual(t, model.invocations, 2)
}

// TestLangChainProvider_QueryStream_DoesNotEchoPrompt is the end-to-end
// regression test for the prompt-echo bug. It runs the full agent loop through
// QueryStream with a fake ChatModel and asserts that:
//
//   (a) the tokens delivered to the StreamCallback, concatenated, do NOT
//       contain the input prompt text (the bug symptom: chat bubble echoing
//       the prompt verbatim);
//   (b) the returned []ProviderMessage does not contain any RoleUser message;
//   (c) the assistant's actual reply text IS delivered to cb and present in
//       the result.
//
// langchain-golang's Agent.Invoke returns the full trajectory
// (state["messages"], create_agent.go:488-495), which includes the input
// HumanMessage(prompt). If fromLangChainMessages fails to filter input roles,
// the prompt text leaks into cb. This test closes that gap — it would have
// caught the original bug.
func TestLangChainProvider_QueryStream_DoesNotEchoPrompt(t *testing.T) {
	const promptText = "[Current Room] SECRET PROMPT THAT MUST NOT BE ECHOED"
	const replyText = "here is the assistant reply"

	// Fake model returns a single AI text reply. The langchain Agent loop
	// will assemble the full trajectory [HumanMessage(prompt), AIMessage(reply)]
	// and return it — mirroring the real Invoke contract that caused the bug.
	model := &fakeChatModel{
		responses: []messages.Message{
			messages.AI(replyText),
		},
	}

	p := &LangChainProvider{
		chatModel: model,
		opts:      &QueryOptions{SystemPrompt: "you are helpful"},
	}

	var cbTokens []string
	result, err := p.QueryStream(context.Background(), promptText, nil, func(token string) {
		cbTokens = append(cbTokens, token)
	})
	require.NoError(t, err)

	cbJoined := strings.Join(cbTokens, "")

	// (a) The callback stream must not contain the prompt text.
	assert.NotContains(t, cbJoined, "SECRET PROMPT THAT MUST NOT BE ECHOED",
		"QueryStream cb must not echo the input prompt; got %q", cbJoined)

	// (b) No RoleUser in the returned messages.
	for i, pm := range result {
		assert.NotEqual(t, RoleUser, pm.Role,
			"result[%d] must not be RoleUser (input prompt leaked into result)", i)
	}

	// (c) The assistant reply IS delivered.
	assert.Contains(t, cbJoined, replyText,
		"QueryStream cb must deliver the assistant reply; got %q", cbJoined)

	// And the result contains exactly one Assistant message with the reply.
	var foundReply bool
	for _, pm := range result {
		if pm.Role == RoleAssistant {
			for _, b := range pm.Content {
				if b.Type == ContentText && b.Text == replyText {
					foundReply = true
				}
			}
		}
	}
	assert.True(t, foundReply, "assistant reply %q not found in result", replyText)
}

// TestLangChainProvider_AnthropicBaseURLEndToEnd is the end-to-end regression
// test for the base_url bug: when opts.BaseURL is set, the langchain provider
// MUST send its HTTP request to that URL (not the default api.anthropic.com).
// This closes the full fix chain: engine.resolveProviderCredentials extracts
// base_url -> opts.BaseURL -> buildModelOptions applies WithBaseURL -> the
// anthropic partner posts to the custom endpoint.
//
// We stand up an httptest server impersonating the Anthropic messages API and
// assert (a) the request arrives at our server (not the real endpoint) and
// (b) the Host header points at our test server. Ping is sufficient — it
// performs exactly one HTTP round-trip and exercises the full base_url wiring.
func TestLangChainProvider_AnthropicBaseURLEndToEnd(t *testing.T) {
	var gotRequest bool
	var gotHost string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRequest = true
		gotHost = r.Host
		// Echo a minimal valid Anthropic messages response so Ping's Invoke
		// succeeds and we don't error out on response parsing.
		resp := map[string]any{
			"id":   "msg_test",
			"type": "message",
			"role": "assistant",
			"model": "claude-test",
			"content": []map[string]any{
				{"type": "text", "text": "pong"},
			},
			"stop_reason": "end_turn",
			"usage": map[string]any{
				"input_tokens":  1,
				"output_tokens": 1,
			},
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	// Build the provider the same way the engine does: Partner + APIKey + BaseURL.
	prov, err := NewLangChainProvider(nil, &QueryOptions{
		Partner: PartnerAnthropic,
		APIKey:  "test-key",
		BaseURL: srv.URL,
		Model:   "claude-test",
	})
	require.NoError(t, err)

	// Ping triggers exactly one HTTP POST to <BaseURL>/messages.
	err = prov.Ping(context.Background())
	require.NoError(t, err, "Ping should succeed against the mock endpoint")

	// The decisive assertions: request reached our fake server, and the Host
	// header is our test server — proving the SDK did NOT fall back to
	// api.anthropic.com.
	require.True(t, gotRequest, "request must arrive at the custom BaseURL, not api.anthropic.com")
	assert.Contains(t, gotHost, "127.0.0.1", "Host header must point at the test server, got %q", gotHost)
}

// TestLangChainProvider_AnthropicBaseURLDefault verifies the inverse: when no
// BaseURL is configured, the provider still builds (the SDK falls back to its
// built-in default). We do not assert on the real endpoint here (no network),
// only that construction succeeds — a regression guard that the WithBaseURL
// branch is conditionally applied.
func TestLangChainProvider_AnthropicBaseURLDefault(t *testing.T) {
	prov, err := NewLangChainProvider(nil, &QueryOptions{
		Partner: PartnerAnthropic,
		APIKey:  "test-key",
		Model:   "claude-test",
	})
	require.NoError(t, err)
	require.NotNil(t, prov)
}

// --- Empty-response defense tests ---
//
// These tests guard against the silent-empty-response regression: when the
// partner endpoint returns 200 OK with no usable text (e.g. an unrecognized
// model id), Invoke succeeds but fromLangChainMessages yields nothing. The
// provider must surface a descriptive error, not a silent zero-length result.

// emptyResponseProviderOpts is the shared opts used by the empty-response
// defense tests. It carries partner/model/base_url so we can assert the error
// message embeds all three for debuggability.
func emptyResponseProviderOpts() *QueryOptions {
	return &QueryOptions{
		Partner: PartnerAnthropic,
		Model:   "glm-test",
		BaseURL: "https://example.test/v1",
	}
}

// TestLangChainProvider_QuerySync_EmptyResponse_ReturnsDescriptiveError
// verifies that when the agent returns a trajectory with no non-empty AI text
// (the endpoint accepted the request but produced no output), QuerySync fails
// with an error that (a) mentions "empty response", (b) includes the partner,
// model and base_url context, and (c) does NOT silently return an empty slice.
func TestLangChainProvider_QuerySync_EmptyResponse_ReturnsDescriptiveError(t *testing.T) {
	// Fake model returns a single AI message with empty content — the exact
	// shape of the production bug (Invoke succeeds, response_len=0).
	model := &fakeChatModel{
		responses: []messages.Message{
			{Role: messages.RoleAI, Content: ""},
		},
	}

	p := &LangChainProvider{
		chatModel: model,
		opts:      emptyResponseProviderOpts(),
	}

	out, err := p.QuerySync(context.Background(), "hi", nil)
	require.Error(t, err, "QuerySync must fail on empty response, not return silently")
	assert.Empty(t, out, "QuerySync must not return partial/empty result on empty response")

	errMsg := err.Error()
	assert.Contains(t, errMsg, "empty response", "error must describe the empty-response condition")
	assert.Contains(t, errMsg, "anthropic", "error must include the partner for debugging")
	assert.Contains(t, errMsg, "glm-test", "error must include the model for debugging")
	assert.Contains(t, errMsg, "example.test", "error must include the base_url for debugging")
}

// TestLangChainProvider_QueryStream_EmptyResponse_ReturnsDescriptiveError is
// the streaming-path counterpart. Same assertions, plus the callback must never
// be invoked (there is nothing to stream).
func TestLangChainProvider_QueryStream_EmptyResponse_ReturnsDescriptiveError(t *testing.T) {
	model := &fakeChatModel{
		responses: []messages.Message{
			{Role: messages.RoleAI, Content: ""},
		},
	}

	p := &LangChainProvider{
		chatModel: model,
		opts:      emptyResponseProviderOpts(),
	}

	cbCalled := false
	out, err := p.QueryStream(context.Background(), "hi", nil, func(token string) {
		cbCalled = true
	})
	require.Error(t, err, "QueryStream must fail on empty response")
	assert.Empty(t, out)
	assert.False(t, cbCalled, "StreamCallback must not fire when the response is empty")

	assert.Contains(t, err.Error(), "empty response")
	assert.Contains(t, err.Error(), "anthropic")
	assert.Contains(t, err.Error(), "glm-test")
	assert.Contains(t, err.Error(), "example.test")
}

// TestLangChainProvider_Ping_EmptyResponse_ReturnsDescriptiveError verifies
// that Ping — a connectivity check — also catches the "connected but returned
// nothing" failure mode. A green Ping that yields no text would mask a broken
// model id from the UI's health indicator.
func TestLangChainProvider_Ping_EmptyResponse_ReturnsDescriptiveError(t *testing.T) {
	model := &fakeChatModel{
		responses: []messages.Message{
			{Role: messages.RoleAI, Content: ""},
		},
	}

	p := &LangChainProvider{
		chatModel: model,
		opts:      emptyResponseProviderOpts(),
	}

	err := p.Ping(context.Background())
	require.Error(t, err, "Ping must fail on empty response")
	errMsg := err.Error()
	assert.Contains(t, errMsg, "langchain ping:", "Ping error must be prefixed with 'langchain ping:'")
	assert.Contains(t, errMsg, "empty response")
	assert.Contains(t, errMsg, "anthropic")
	assert.Contains(t, errMsg, "glm-test")
}

// TestLangChainProvider_QueryStream_EmptyResponse_BaseURLDefault verifies the
// "(default)" placeholder is used in the error when BaseURL is empty, so the
// error message is always well-formed regardless of config.
func TestLangChainProvider_QueryStream_EmptyResponse_BaseURLDefault(t *testing.T) {
	model := &fakeChatModel{
		responses: []messages.Message{
			{Role: messages.RoleAI, Content: ""},
		},
	}

	p := &LangChainProvider{
		chatModel: model,
		opts: &QueryOptions{
			Partner: PartnerOpenAI,
			Model:   "gpt-test",
			// BaseURL intentionally empty
		},
	}

	_, err := p.QueryStream(context.Background(), "hi", nil, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "(default)", "error must show (default) when BaseURL is empty")
	assert.Contains(t, err.Error(), "openai")
}

// TestLangChainProvider_Ping_RealError_StillPropagated ensures the empty-
// response check does not swallow genuine Invoke errors. If chatModel.Invoke
// returns an error, that error must be wrapped and returned as-is; the empty-
// response path must never run.
func TestLangChainProvider_Ping_RealError_StillPropagated(t *testing.T) {
	// fakeChatModel with no responses returns "no more responses" error.
	model := &fakeChatModel{responses: nil}

	p := &LangChainProvider{
		chatModel: model,
		opts:      emptyResponseProviderOpts(),
	}

	err := p.Ping(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "langchain ping:", "real error must keep the ping prefix")
	assert.NotContains(t, err.Error(), "empty response", "real Invoke errors must not be masked as empty-response errors")
	assert.Contains(t, err.Error(), "no more responses", "underlying error text must be preserved")
}

// TestLangChainProvider_QuerySync_RealError_StillPropagated is the QuerySync
// counterpart of the error-passthrough guard.
func TestLangChainProvider_QuerySync_RealError_StillPropagated(t *testing.T) {
	model := &fakeChatModel{responses: nil}

	p := &LangChainProvider{
		chatModel: model,
		opts:      emptyResponseProviderOpts(),
	}

	_, err := p.QuerySync(context.Background(), "hi", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "langchain query:", "real error must keep the query prefix")
	assert.NotContains(t, err.Error(), "empty response")
}

// TestLangChainProvider_QuerySync_NormalResponse_NoRegression ensures the
// empty-response defense does not fire on a healthy response that carries
// non-empty text. This is the non-regression guard for the happy path.
func TestLangChainProvider_QuerySync_NormalResponse_NoRegression(t *testing.T) {
	model := &fakeChatModel{
		responses: []messages.Message{
			messages.AI("hello there"),
		},
	}

	p := &LangChainProvider{
		chatModel: model,
		opts:      emptyResponseProviderOpts(),
	}

	out, err := p.QuerySync(context.Background(), "hi", nil)
	require.NoError(t, err, "normal non-empty response must not trigger the defense")
	require.NotEmpty(t, out)

	// Confirm the reply text survives the round-trip.
	var foundText bool
	for _, pm := range out {
		for _, b := range pm.Content {
			if b.Type == ContentText && b.Text == "hello there" {
				foundText = true
			}
		}
	}
	assert.True(t, foundText, "normal response text must be present in the result")
}
