package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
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
//
// Streaming support (DSN_29 P0-A): when streamChunks is populated, Stream
// returns the per-response chunk slice via a SliceStream so StreamEvents can
// emit model_delta events. Each entry in streamChunks corresponds to the
// same-indexed entry in responses (the assembled message for that turn).
// When streamChunks is nil, Stream returns the legacy "streaming not supported"
// error — preserving the pre-P0-A behavior for tests that don't opt in.
type fakeChatModel struct {
	mu           sync.Mutex
	responses    []messages.Message
	streamChunks [][]messages.Message // per-response chunks; len should equal len(responses) when set
	idx          int
	invocations  int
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
	m.mu.Lock()
	defer m.mu.Unlock()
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
	// chunk (mirrors streamSequenceModel in langchain's own tests).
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
	// Streaming capability is informational; invokeModelStreaming drives
	// model.Stream regardless. Report Streaming: true when streamChunks is
	// configured so tests opting into the streaming path are self-documenting.
	caps := language.ChatModelCapabilities{ToolCalling: true}
	if m.streamChunks != nil {
		caps.Streaming = true
	}
	return caps
}

// Compile-time check that fakeChatModel satisfies language.ChatModel.
var _ language.ChatModel = (*fakeChatModel)(nil)

func TestNewLangChainProvider_MissingPartner_ReturnsError(t *testing.T) {
	_, err := NewLangChainProvider(nil, &QueryOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "partner field required")
}

func TestNewLangChainProvider_InvalidPartner_ReturnsError(t *testing.T) {
	_, err := NewLangChainProvider(nil, &QueryOptions{Partner: "pv_invalid_partner"})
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
//	(a) the tokens delivered to the StreamCallback, concatenated, do NOT
//	    contain the input prompt text (the bug symptom: chat bubble echoing
//	    the prompt verbatim);
//	(b) the returned []ProviderMessage does not contain any RoleUser message;
//	(c) the assistant's actual reply text IS delivered to cb and present in
//	    the result.
//
// langchain-golang's Agent.Invoke returns the full trajectory
// (state["messages"], create_agent.go:488-495), which includes the input
// HumanMessage(prompt). If fromLangChainMessages fails to filter input roles,
// the prompt text leaks into cb. This test closes that gap — it would have
// caught the original bug.
//
// Under DSN_29 P0-A, QueryStream drives Agent.StreamEvents instead of Invoke;
// the test now configures streamChunks so the streaming path runs end-to-end.
// The trajectory returned via StreamEnd.State["messages"] is the same shape
// Invoke returns, so the prompt-echo regression guard remains meaningful.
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
		streamChunks: [][]messages.Message{
			{messages.AI(replyText)},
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
			"id":    "msg_test",
			"type":  "message",
			"role":  "assistant",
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

// fastLangChainRetryBackoff speeds up the langchain retry backoff for the
// duration of a test (DSN_30). Tests that trigger retry-exhaustion paths use
// this so the full 1+2+4=7s backoff doesn't slow the suite. The original scale
// is restored via t.Cleanup. Mirrors the test-injection pattern of
// claudeQuerySyncFn.
func fastLangChainRetryBackoff(t *testing.T) {
	t.Helper()
	original := langchainRetryBackoffScale
	langchainRetryBackoffScale = 0.001 // 1+2+4=7ms instead of 7s
	t.Cleanup(func() { langchainRetryBackoffScale = original })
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
// be invoked (there is nothing to stream). Configures streamChunks so the
// StreamEvents path runs end-to-end (P0-A).
func TestLangChainProvider_QueryStream_EmptyResponse_ReturnsDescriptiveError(t *testing.T) {
	model := &fakeChatModel{
		responses: []messages.Message{
			{Role: messages.RoleAI, Content: ""},
		},
		streamChunks: [][]messages.Message{
			{{Role: messages.RoleAI, Content: ""}},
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
// error message is always well-formed regardless of config. Configures
// streamChunks so the StreamEvents path runs end-to-end (P0-A).
func TestLangChainProvider_QueryStream_EmptyResponse_BaseURLDefault(t *testing.T) {
	model := &fakeChatModel{
		responses: []messages.Message{
			{Role: messages.RoleAI, Content: ""},
		},
		streamChunks: [][]messages.Message{
			{{Role: messages.RoleAI, Content: ""}},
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
//
// DSN_30 §4.4: real errors now flow through withLangChainRetry. The
// "no more responses" test artifact is retryable, so the error is wrapped with
// a "retried 3 times" prefix on exhaustion; the original error text survives
// via %w and the assertions still hold.
func TestLangChainProvider_QuerySync_RealError_StillPropagated(t *testing.T) {
	fastLangChainRetryBackoff(t)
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

// --- StreamEvents (DSN_29 P0-A) tests ---
//
// These verify the true streaming path introduced by P0-A. The fakeChatModel
// is configured with streamChunks so model.Stream returns per-turn chunks; the
// langchain Agent.StreamEvents machinery surfaces them as model_delta events
// that QueryStream routes to cb. The terminal StreamEnd event supplies the
// final trajectory via State["messages"].

// TestLangChainProvider_QueryStream_StreamEvents_DeltasDeliveredAndResultNotDuplicated
// is the headline P0-A test. It verifies that:
//
//	(a) cb is invoked once per non-empty text chunk, in order;
//	(b) the concatenated cb tokens equal the assembled reply text;
//	(c) the returned []ProviderMessage contains exactly one Assistant message
//	    with the full reply text — i.e. the dedup contract holds (no delta
//	    leaked into result, no duplicated text from model_end events).
//	(d) no RoleUser message leaks into the result (the prompt is held by the
//	    caller).
func TestLangChainProvider_QueryStream_StreamEvents_DeltasDeliveredAndResultNotDuplicated(t *testing.T) {
	const promptText = "[Current Room] SECRET PROMPT THAT MUST NOT BE ECHOED"
	// Chunked reply — the streaming path should surface each chunk via cb.
	model := &fakeChatModel{
		responses: []messages.Message{
			messages.AI("Hello there"),
		},
		streamChunks: [][]messages.Message{
			{
				messages.AI("Hello"),
				messages.AI(" there"),
			},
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

	// (a) cb was called once per non-empty chunk.
	assert.Equal(t, []string{"Hello", " there"}, cbTokens,
		"cb must receive each non-empty text chunk in order")

	// (b) Concatenated tokens reconstruct the reply.
	assert.Equal(t, "Hello there", strings.Join(cbTokens, ""))

	// (c) Result has exactly one Assistant message carrying the full reply.
	require.Len(t, result, 1, "result must contain exactly one ProviderMessage (no duplication)")
	assert.Equal(t, RoleAssistant, result[0].Role)
	require.Len(t, result[0].Content, 1, "assistant message must have exactly one text block")
	assert.Equal(t, ContentText, result[0].Content[0].Type)
	assert.Equal(t, "Hello there", result[0].Content[0].Text,
		"result text must be the assembled reply, not a delta fragment")

	// (d) No RoleUser leakage.
	for i, pm := range result {
		assert.NotEqual(t, RoleUser, pm.Role,
			"result[%d] must not be RoleUser (input prompt leaked into result)", i)
	}
}

// TestLangChainProvider_QueryStream_StreamEvents_ToolCallRoundTrip verifies the
// multi-turn path: a model that first requests a tool call then produces a
// final text answer. The terminal StreamEnd event must carry the full
// trajectory (AI tool_call + Tool result + AI text) in State["messages"], so
// fromLangChainMessages can extract every assistant/tool contribution without
// duplication.
func TestLangChainProvider_QueryStream_StreamEvents_ToolCallRoundTrip(t *testing.T) {
	model := &fakeChatModel{
		responses: []messages.Message{
			{
				Role: messages.RoleAI,
				ToolCalls: []messages.ToolCall{
					{ID: "call_1", Name: "echo", Args: map[string]any{"tool_input": "hi"}},
				},
			},
			messages.AI("echo: hi"),
		},
		streamChunks: [][]messages.Message{
			// First turn: tool-call request — emit a single chunk carrying the
			// tool call (the bridge surfaces it via a content-block-finish
			// event, no text delta).
			{
				{
					Role: messages.RoleAI,
					ToolCalls: []messages.ToolCall{
						{ID: "call_1", Name: "echo", Args: map[string]any{"tool_input": "hi"}},
					},
				},
			},
			// Second turn: final text answer, chunked.
			{
				messages.AI("echo:"),
				messages.AI(" hi"),
			},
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

	var cbTokens []string
	result, err := p.QueryStream(context.Background(), "hi", nil, func(token string) {
		cbTokens = append(cbTokens, token)
	})
	require.NoError(t, err)
	require.True(t, echoCalled, "echo tool handler should have been called by the agent loop")

	// The concatenated deltas equal the final reply text.
	assert.Equal(t, "echo: hi", strings.Join(cbTokens, ""),
		"cb deltas must reconstruct the final reply text")

	// Result must contain the final assistant text (no duplication — exactly
	// one ProviderMessage carrying the reply text). The intermediate
	// tool-call AI message and the Tool result also appear in the trajectory
	// but we don't assert on their shape: the contract is that the consumer
	// (runtime.go ChatStream) iterates Content and only reads ContentText, so
	// only the final text reaches the user.
	var assistantTextBlocks []string
	for _, pm := range result {
		assert.NotEqual(t, RoleUser, pm.Role, "no RoleUser leakage")
		if pm.Role == RoleAssistant {
			for _, b := range pm.Content {
				if b.Type == ContentText {
					assistantTextBlocks = append(assistantTextBlocks, b.Text)
				}
			}
		}
	}
	assert.Contains(t, strings.Join(assistantTextBlocks, "\n"), "echo: hi",
		"final assistant text must be present in result exactly once")
}

// TestLangChainProvider_QueryStream_StreamEvents_EmptyResponse_ReturnsDescriptiveError
// is the streaming counterpart of the QuerySync empty-response test. A model
// that streams an empty reply must trigger the same emptyResponseError,
// preserving the "connected but yielded nothing" failure-mode detection.
func TestLangChainProvider_QueryStream_StreamEvents_EmptyResponse_ReturnsDescriptiveError(t *testing.T) {
	model := &fakeChatModel{
		responses: []messages.Message{
			{Role: messages.RoleAI, Content: ""},
		},
		streamChunks: [][]messages.Message{
			// Single empty chunk — the bridge emits no text-delta.
			{{Role: messages.RoleAI, Content: ""}},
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
	assert.False(t, cbCalled, "cb must not fire when the response is empty")

	errMsg := err.Error()
	assert.Contains(t, errMsg, "empty response")
	assert.Contains(t, errMsg, "anthropic")
	assert.Contains(t, errMsg, "glm-test")
	assert.Contains(t, errMsg, "example.test")
}

// TestLangChainProvider_QueryStream_StreamEvents_NilCallbackDoesNotPanic ensures
// a nil cb is tolerated (the caller may not care about deltas and only want
// the final result). This guards the `cb != nil` short-circuit in the delta
// branch.
func TestLangChainProvider_QueryStream_StreamEvents_NilCallbackDoesNotPanic(t *testing.T) {
	model := &fakeChatModel{
		responses: []messages.Message{
			messages.AI("reply"),
		},
		streamChunks: [][]messages.Message{
			{messages.AI("reply")},
		},
	}

	p := &LangChainProvider{
		chatModel: model,
		opts:      &QueryOptions{SystemPrompt: "you are helpful"},
	}

	out, err := p.QueryStream(context.Background(), "hi", nil, nil)
	require.NoError(t, err)
	require.NotEmpty(t, out)
}

// TestLangChainProvider_QueryStream_StreamEvents_ModelError_Propagated ensures a
// genuine model error (not an empty response) is wrapped and returned, and
// the empty-response defense does NOT fire.
//
// DSN_30 §4.4: real errors flow through withLangChainRetry; assertions still
// hold because the original error text survives via %w.
func TestLangChainProvider_QueryStream_StreamEvents_ModelError_Propagated(t *testing.T) {
	fastLangChainRetryBackoff(t)
	// fakeChatModel with streamChunks set but no responses: Stream returns
	// "no more responses" error, which surfaces through the terminal StreamEnd
	// event's Err field.
	model := &fakeChatModel{
		responses:    nil,
		streamChunks: [][]messages.Message{{}},
	}

	p := &LangChainProvider{
		chatModel: model,
		opts:      emptyResponseProviderOpts(),
	}

	_, err := p.QueryStream(context.Background(), "hi", nil, func(token string) {})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "langchain stream:")
	assert.NotContains(t, err.Error(), "empty response", "real error must not be masked as empty-response")
}

// TestLangChainProvider_QueryStream_LegacyFakeChatModel_FallsBackToInvoke ensures
// the legacy fakeChatModel (no streamChunks) — which returns "streaming not
// supported" from Stream — surfaces the Stream-level error through QueryStream.
// This documents the pre-P0-A behavior: a non-streaming model fails the
// StreamEvents path rather than silently degrading to one-shot output, because
// langchain-golang 0.3.x invokes model.Stream unconditionally when a sink is
// active (see invokeModelStreaming, create_agent.go:1411).
//
// DSN_30 §4.4: errors flow through withLangChainRetry; use fast-backoff so the
// 3-attempt retry-exhaustion (~7s) doesn't slow the suite.
func TestLangChainProvider_QueryStream_LegacyFakeChatModel_FallsBackToInvoke(t *testing.T) {
	fastLangChainRetryBackoff(t)
	model := &fakeChatModel{
		responses: []messages.Message{
			messages.AI("hi"),
		},
		// streamChunks intentionally nil → Stream returns error.
	}

	p := &LangChainProvider{
		chatModel: model,
		opts:      &QueryOptions{SystemPrompt: "you are helpful"},
	}

	_, err := p.QueryStream(context.Background(), "hi", nil, func(token string) {})
	require.Error(t, err, "non-streaming model must surface StreamEvents error")
	assert.Contains(t, err.Error(), "streaming not supported",
		"underlying Stream error must be preserved")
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
// fully implement /chat/completions but commonly reject the Responses API —
// observed in the wild: DeepSeek returns 422 "unknown variant `tool`,
// expected one of `user`, `assistant`, `system`, `developer`" because the
// Responses builder serializes tool results as role="tool" message items.
// Only the first-party OpenAI endpoint (no BaseURL override) keeps the
// Responses API.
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
// responses. Cases 3/4 pin the pre-DSN_47 automatic behavior (design §7
// acceptance #2/#3); case 5 pins that an empty APIStyle means "automatic".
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
// the BaseURL⇒chat-completions heuristic so custom gateways that DO implement
// the Responses API (newer vLLM, OpenAI proxies) can use it. The mock returns
// a minimal valid Responses payload; the assertion is the request path.
//
// Deliberately NO "explicit chat_completions without BaseURL" path test: the
// request cannot be pointed at a mock without a BaseURL and would hit the
// real OpenAI endpoint (design audit MAJOR-1).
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

// TestNewLangChainProvider_InvalidAPIStyle_ReturnsError pins the DSN_47 T1
// construction-time validation: a non-empty api_style that is neither
// "responses" nor "chat_completions" fails fast instead of silently degrading
// to the automatic heuristic.
func TestNewLangChainProvider_InvalidAPIStyle_ReturnsError(t *testing.T) {
	_, err := NewLangChainProvider(nil, &QueryOptions{Partner: PartnerOpenAI, APIStyle: "bogus"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "api_style")
}

// TestNewLangChainProvider_NonOpenAIPartnerIgnoresAPIStyle pins the other
// half of the DSN_47 §3.1 validation scope: api_style is only consumed (and
// validated) by the openai partner — other partners ignore the field, so
// construction with a bogus value must succeed.
func TestNewLangChainProvider_NonOpenAIPartnerIgnoresAPIStyle(t *testing.T) {
	p, err := NewLangChainProvider(nil, &QueryOptions{Partner: PartnerAnthropic, APIStyle: "bogus"})
	require.NoError(t, err, "non-openai partners must ignore api_style entirely")
	require.NotNil(t, p)
}

// TestBuildPartnerChatModel_TemperatureForwarded pins the DSN_47 T2 wiring:
// QueryOptions.Temperature must reach the partner request body via
// modelconfig.WithTemperature. The >0-only semantics mirror the legacy direct
// providers — Temperature 0 means "unset" and no temperature key is sent, so
// the upstream default applies.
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

// TestLangChainProvider_QueryStreamWithBlocks_ThinkingDeltas verifies the
// v0.12 stream bridge surfaces thinking/reasoning chunks as BlockTypeThinking
// deltas alongside text deltas. Real partners emit thinking chunks as
// ReasoningBlock (anthropic thinking_delta) or NonStandard reasoning-delta
// blocks (openai reasoning_content); the agent's chunk bridge turns each into
// a content-block-finish model_delta whose content carries the reasoning text,
// so both shapes must be delivered live with block_type=thinking.
func TestLangChainProvider_QueryStreamWithBlocks_ThinkingDeltas(t *testing.T) {
	model := &fakeChatModel{
		responses: []messages.Message{
			{Role: messages.RoleAI, ContentBlocks: []messages.ContentBlock{
				messages.ReasoningBlock{Reasoning: "hmm let me think"},
				messages.TextBlock{Text: "The answer"},
			}},
		},
		streamChunks: [][]messages.Message{
			{
				// Real partners emit one ReasoningBlock chunk per reasoning
				// delta (anthropic thinking_delta, openai/DeepSeek
				// reasoning_content) — the chunk bridge surfaces each as a
				// live content-block-finish model_delta.
				{Role: messages.RoleAI, ContentBlocks: []messages.ContentBlock{
					messages.ReasoningBlock{Reasoning: "hmm "},
				}},
				{Role: messages.RoleAI, ContentBlocks: []messages.ContentBlock{
					messages.ReasoningBlock{Reasoning: "let me think"},
				}},
				messages.AI("The answer"),
			},
		},
	}

	p := &LangChainProvider{
		chatModel: model,
		opts:      &QueryOptions{SystemPrompt: "you are helpful"},
	}

	type blockDelta struct {
		text  string
		btype string
	}
	var got []blockDelta
	result, err := p.QueryStreamWithBlocks(context.Background(), "hi", nil, func(delta string, blockType string) {
		got = append(got, blockDelta{delta, blockType})
	})
	require.NoError(t, err)

	assert.Equal(t, []blockDelta{
		{"hmm ", BlockTypeThinking},
		{"let me think", BlockTypeThinking},
		{"The answer", BlockTypeText},
	}, got, "thinking chunks must arrive as thinking deltas before the text delta")

	// The returned trajectory keeps the assembled thinking + text blocks so
	// non-streaming consumers (ChatResult.Thinking) are unaffected. Block
	// order and split are bridge-dependent (each reasoning chunk indexes as
	// its own finish), and consumers scan-join by block type — assert the
	// joined payload, not block layout.
	require.Len(t, result, 1)
	var thinkingText, answerText string
	for _, block := range result[0].Content {
		switch block.Type {
		case ContentThinking:
			thinkingText += block.Text
		case ContentText:
			answerText += block.Text
		}
	}
	assert.Equal(t, "hmm let me think", thinkingText)
	assert.Equal(t, "The answer", answerText)
}

// TestLangChainProvider_QueryStream_LegacyCallbackSkipsThinking pins the
// backward-compatible contract: the plain QueryStream callback receives only
// text deltas. Thinking deltas are new capability, surfaced exclusively via
// QueryStreamWithBlocks — existing callers must not suddenly see reasoning
// text mixed into their chat bubbles.
func TestLangChainProvider_QueryStream_LegacyCallbackSkipsThinking(t *testing.T) {
	model := &fakeChatModel{
		responses: []messages.Message{
			{Role: messages.RoleAI, ContentBlocks: []messages.ContentBlock{
				messages.ReasoningBlock{Reasoning: "pondering"},
				messages.TextBlock{Text: "final"},
			}},
		},
		streamChunks: [][]messages.Message{
			{
				{Role: messages.RoleAI, ContentBlocks: []messages.ContentBlock{
					messages.ReasoningBlock{Reasoning: "pondering"},
				}},
				messages.AI("final"),
			},
		},
	}

	p := &LangChainProvider{
		chatModel: model,
		opts:      &QueryOptions{SystemPrompt: "you are helpful"},
	}

	var textTokens []string
	_, err := p.QueryStream(context.Background(), "hi", nil, func(token string) {
		textTokens = append(textTokens, token)
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"final"}, textTokens,
		"legacy QueryStream callback must receive text deltas only")
}
