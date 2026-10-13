package provider

import (
	"context"
	"errors"
	"testing"

	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/projanvil/langchain-golang/langgraph/graph"
	"github.com/projanvil/langchain-golang/langgraph/runtime"
	"github.com/projanvil/langchain-golang/langgraph/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Tests for the LangChain backend's fixed decide→answer graph
// (langchain_graph.go). They reuse the fakeChatModel from langchain_test.go:
// responses are consumed in order (first = decide call, second = answer call)
// and Invoke on an exhausted model returns an error, which doubles as the
// LLM-error injection.

func testDecideContext() *DecideContext {
	return &DecideContext{
		AgentName:       "Alice",
		AgentRole:       "architect",
		Persona:         "系统架构师",
		TriggerMessage:  "我们应该怎么拆分这个服务？",
		SenderName:      "Bob",
		SenderRole:      "engineer",
		ContextMessages: []string{"[Bob] 我们应该怎么拆分这个服务？"},
		TopicSummary:    "微服务拆分",
		GraphScore:      0.5,
	}
}

// TestLangChainReplyGraph_DecideReply_Reply covers the happy path: a
// well-formed REPLY decision JSON is parsed into Reply=true.
func TestLangChainReplyGraph_DecideReply_Reply(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{responses: []messages.Message{
		messages.AI(`{"thinking":"与我的专业相关","action":"REPLY","reason":"架构问题"}`),
	}}
	g := NewLangChainReplyGraph(model, nil, &QueryOptions{}, nil)

	dec, err := g.DecideReply(context.Background(), testDecideContext())
	require.NoError(t, err)
	assert.True(t, dec.Reply)
	assert.Equal(t, "架构问题", dec.Reason)
	assert.Equal(t, "与我的专业相关", dec.Thinking)
}

// TestLangChainReplyGraph_DecideReply_Silence covers a well-formed SILENCE
// decision.
func TestLangChainReplyGraph_DecideReply_Silence(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{responses: []messages.Message{
		messages.AI(`{"thinking":"话题已讨论完","action":"SILENCE","reason":"没有新内容可补充"}`),
	}}
	g := NewLangChainReplyGraph(model, nil, &QueryOptions{}, nil)

	dec, err := g.DecideReply(context.Background(), testDecideContext())
	require.NoError(t, err)
	assert.False(t, dec.Reply)
	assert.Equal(t, "没有新内容可补充", dec.Reason)
}

// TestLangChainReplyGraph_DecideReply_MarkdownWrapped ensures the decide stage
// uses the same tolerant extraction as the legacy monologue (markdown fences
// and surrounding prose must not silence a real decision).
func TestLangChainReplyGraph_DecideReply_MarkdownWrapped(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{responses: []messages.Message{
		messages.AI("好的，我的判断是：\n```json\n" + `{"thinking":"t","action":"REPLY","reason":"r"}` + "\n```"),
	}}
	g := NewLangChainReplyGraph(model, nil, &QueryOptions{}, nil)

	dec, err := g.DecideReply(context.Background(), testDecideContext())
	require.NoError(t, err)
	assert.True(t, dec.Reply)
	assert.Equal(t, "r", dec.Reason)
}

// TestLangChainReplyGraph_DecideReply_GarbageDegradesToSilence verifies the
// degradation contract: unparseable output yields a SILENCE decision (never an
// error), with the raw text preserved in Thinking for observability.
func TestLangChainReplyGraph_DecideReply_GarbageDegradesToSilence(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{responses: []messages.Message{
		messages.AI("I have no idea how to format JSON, sorry {broken"),
	}}
	g := NewLangChainReplyGraph(model, nil, &QueryOptions{}, nil)

	dec, err := g.DecideReply(context.Background(), testDecideContext())
	require.NoError(t, err)
	assert.False(t, dec.Reply)
	assert.Equal(t, "JSON parse failure", dec.Reason)
	assert.Contains(t, dec.Thinking, "no idea")
}

// TestLangChainReplyGraph_DecideReply_LLMWErrorDegradesToSilence verifies the
// other half of the degradation contract: an LLM error also yields SILENCE,
// never an error.
func TestLangChainReplyGraph_DecideReply_LLMWErrorDegradesToSilence(t *testing.T) {
	t.Parallel()
	// No responses configured → fakeChatModel.Invoke returns an error.
	model := &fakeChatModel{}
	g := NewLangChainReplyGraph(model, nil, &QueryOptions{}, nil)

	dec, err := g.DecideReply(context.Background(), testDecideContext())
	require.NoError(t, err)
	assert.False(t, dec.Reply)
	assert.Contains(t, dec.Reason, "LLM error")
}

// TestLangChainReplyGraph_Run_SilenceSkipsAnswer verifies full-graph routing:
// a SILENCE decision routes to END, so the answer node never runs (model
// invoked exactly once — the decide call) and no answer messages come back.
func TestLangChainReplyGraph_Run_SilenceSkipsAnswer(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{responses: []messages.Message{
		messages.AI(`{"thinking":"t","action":"SILENCE","reason":"r"}`),
	}}
	g := NewLangChainReplyGraph(model, nil, &QueryOptions{}, nil)

	dec, answer, err := g.Run(context.Background(), testDecideContext(), "answer prompt")
	require.NoError(t, err)
	assert.False(t, dec.Reply)
	assert.Nil(t, answer)
	assert.Equal(t, 1, model.invocations, "SILENCE must not invoke the answer node")
}

// TestLangChainReplyGraph_Run_ReplyProducesAnswer verifies the REPLY route:
// decide routes to the answer node, which runs the tools-enabled agent (second
// model invocation) and surfaces its converted messages.
func TestLangChainReplyGraph_Run_ReplyProducesAnswer(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{responses: []messages.Message{
		messages.AI(`{"thinking":"t","action":"REPLY","reason":"r"}`),
		messages.AI("建议按业务边界拆分服务"),
	}}
	g := NewLangChainReplyGraph(model, nil, &QueryOptions{}, nil)

	dec, answer, err := g.Run(context.Background(), testDecideContext(), "answer prompt")
	require.NoError(t, err)
	assert.True(t, dec.Reply)
	assert.Equal(t, 2, model.invocations, "REPLY must run the answer node")
	require.NotEmpty(t, answer)
	assert.Equal(t, "建议按业务边界拆分服务", answer[0].Content[0].Text)
}

// TestParseReplyDecision covers the decision parser's normalization edge cases
// directly (case-insensitive action, unknown action ⇒ not-reply, no JSON ⇒
// ErrNoJSON).
func TestParseReplyDecision(t *testing.T) {
	t.Parallel()

	t.Run("lowercase action normalized", func(t *testing.T) {
		t.Parallel()
		dec, err := parseReplyDecision(`{"action":"reply","reason":"r"}`)
		require.NoError(t, err)
		assert.True(t, dec.Reply)
	})

	t.Run("unknown action is not a reply", func(t *testing.T) {
		t.Parallel()
		dec, err := parseReplyDecision(`{"action":"MAYBE","reason":"r"}`)
		require.NoError(t, err)
		assert.False(t, dec.Reply)
	})

	t.Run("no JSON returns ErrNoJSON", func(t *testing.T) {
		t.Parallel()
		_, err := parseReplyDecision("plain prose, no json")
		require.ErrorIs(t, err, ErrNoJSON)
	})

	t.Run("last decision block wins", func(t *testing.T) {
		t.Parallel()
		dec, err := parseReplyDecision(
			`{"action":"SILENCE","reason":"first"}` + "\n" + `{"action":"REPLY","reason":"corrected"}`)
		require.NoError(t, err)
		assert.True(t, dec.Reply)
		assert.Equal(t, "corrected", dec.Reason)
	})
}

// TestLangChainReplyGraph_DecideReply_NilContext covers the nil-DecideContext
// guard: a nil context must be replaced by an empty one, not panic.
func TestLangChainReplyGraph_DecideReply_NilContext(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{responses: []messages.Message{
		messages.AI(`{"thinking":"t","action":"SILENCE","reason":"r"}`),
	}}
	g := NewLangChainReplyGraph(model, nil, &QueryOptions{}, nil)

	dec, err := g.DecideReply(context.Background(), nil)
	require.NoError(t, err)
	assert.False(t, dec.Reply)
}

// TestLangChainReplyGraph_Run_NilDecideContext covers the decideNode guard for
// a missing/typed-nil decide context in graph state: the node substitutes an
// empty DecideContext and still produces a decision.
func TestLangChainReplyGraph_Run_NilDecideContext(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{responses: []messages.Message{
		messages.AI(`{"thinking":"t","action":"SILENCE","reason":"r"}`),
	}}
	g := NewLangChainReplyGraph(model, nil, &QueryOptions{}, nil)

	dec, answer, err := g.Run(context.Background(), nil, "answer prompt")
	require.NoError(t, err)
	assert.False(t, dec.Reply)
	assert.Nil(t, answer)
}

// TestLangChainReplyGraph_Run_AnswerInvokeError verifies that an answer-stage
// LLM failure IS surfaced (unlike decide-stage failures): the REPLY decision
// routes to the answer node, whose agent Invoke error propagates out of Run.
func TestLangChainReplyGraph_Run_AnswerInvokeError(t *testing.T) {
	t.Parallel()
	// Only one response: the decide call succeeds with REPLY, then the answer
	// node's agent Invoke hits the exhausted fake model and errors.
	model := &fakeChatModel{responses: []messages.Message{
		messages.AI(`{"thinking":"t","action":"REPLY","reason":"r"}`),
	}}
	g := NewLangChainReplyGraph(model, nil, &QueryOptions{}, nil)

	dec, answer, err := g.Run(context.Background(), testDecideContext(), "answer prompt")
	require.Error(t, err)
	assert.Nil(t, dec)
	assert.Nil(t, answer)
	assert.Contains(t, err.Error(), "langchain reply graph invoke")
	assert.Contains(t, err.Error(), "no more responses")
}

// TestLangChainReplyGraph_Run_AnswerAgentBuildError covers the answer node's
// agent-construction failure branch: an invalid tool definition makes
// newLangChainAgent fail before any model call, and the error propagates.
func TestLangChainReplyGraph_Run_AnswerAgentBuildError(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{responses: []messages.Message{
		messages.AI(`{"thinking":"t","action":"REPLY","reason":"r"}`),
	}}
	// A tool with an empty name fails convertTools inside newLangChainAgent.
	tools := []ToolDefinition{{Name: "", Handler: nil}}
	g := NewLangChainReplyGraph(model, tools, &QueryOptions{}, nil)

	dec, answer, err := g.Run(context.Background(), testDecideContext(), "answer prompt")
	require.Error(t, err)
	assert.Nil(t, dec)
	assert.Nil(t, answer)
	assert.Contains(t, err.Error(), "tool name is required")
}

// TestLangChainReplyGraph_Run_CompileError covers the cached compile-failure
// branch. The fixed graph shape compiles cleanly in practice, so the failure
// is injected by pre-resolving the sync.Once with a compile error — the same
// state the graph would be in had Compile() failed on first use.
func TestLangChainReplyGraph_Run_CompileError(t *testing.T) {
	t.Parallel()
	g := NewLangChainReplyGraph(&fakeChatModel{}, nil, &QueryOptions{}, nil)
	g.compileOnce.Do(func() {
		g.compileErr = errors.New("injected compile failure")
	})

	dec, answer, err := g.Run(context.Background(), testDecideContext(), "answer prompt")
	require.Error(t, err)
	assert.Nil(t, dec)
	assert.Nil(t, answer)
	assert.Contains(t, err.Error(), "langchain reply graph compile")
	assert.Contains(t, err.Error(), "injected compile failure")

	// The error is cached: a second Run returns it without recompiling.
	_, _, err = g.Run(context.Background(), testDecideContext(), "answer prompt")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "injected compile failure")
}

// TestLangChainReplyGraph_Run_MissingDecisionDegradesToSilence covers the
// defensive branch where the graph ends without a decision in state (the
// fixed graph's decideNode always writes one, so this injects a compiled
// no-op graph to exercise Run's missing-decision fallback).
func TestLangChainReplyGraph_Run_MissingDecisionDegradesToSilence(t *testing.T) {
	t.Parallel()
	sg := graph.NewStateGraph()
	sg.AddNode("noop", func(_ runtime.Runtime, _ map[string]any) (any, error) {
		return map[string]any{}, nil
	})
	sg.AddEdge("noop", types.END)
	sg.SetEntryPoint("noop")
	compiled, err := sg.Compile()
	require.NoError(t, err)

	g := NewLangChainReplyGraph(&fakeChatModel{}, nil, &QueryOptions{}, nil)
	g.compileOnce.Do(func() {
		g.compiled = compiled
	})

	dec, answer, err := g.Run(context.Background(), testDecideContext(), "answer prompt")
	require.NoError(t, err)
	assert.False(t, dec.Reply)
	assert.Contains(t, dec.Reason, "graph ended before decide completed")
	assert.Nil(t, answer)
}

// TestParseReplyDecision_TolerantExtraction covers the remaining normalization
// branches of the tolerant (multi-block) path: blocks that fail decideJSON
// unmarshalling are skipped, decision-less objects serve as fallback, and
// whitespace/case variants of a known action are normalized.
func TestParseReplyDecision_TolerantExtraction(t *testing.T) {
	t.Parallel()

	t.Run("block failing struct unmarshal is skipped", func(t *testing.T) {
		t.Parallel()
		// Both blocks are valid JSON (so both are extracted), but the first
		// has a numeric action which cannot unmarshal into decideJSON.
		dec, err := parseReplyDecision(`{"action":123}` + "\n" + `{"action":"REPLY","reason":"ok"}`)
		require.NoError(t, err)
		assert.True(t, dec.Reply)
		assert.Equal(t, "ok", dec.Reason)
	})

	t.Run("decision-less object used as fallback", func(t *testing.T) {
		t.Parallel()
		// Not a whole-document JSON parse, and the only extracted object
		// carries no action field — the fallback branch returns it as a
		// non-reply decision rather than ErrNoJSON.
		dec, err := parseReplyDecision(`some prose {"reason":"no action field","thinking":"t"} trailing`)
		require.NoError(t, err)
		assert.False(t, dec.Reply)
		assert.Equal(t, "no action field", dec.Reason)
		assert.Equal(t, "t", dec.Thinking)
	})

	t.Run("action with whitespace and mixed case normalized", func(t *testing.T) {
		t.Parallel()
		dec, err := parseReplyDecision(`{"action":"  Silence  ","reason":"r"}`)
		require.NoError(t, err)
		assert.False(t, dec.Reply)
		assert.Equal(t, "r", dec.Reason)
	})

	t.Run("minimal decision object missing optional fields", func(t *testing.T) {
		t.Parallel()
		dec, err := parseReplyDecision(`{"action":"REPLY"}`)
		require.NoError(t, err)
		assert.True(t, dec.Reply)
		assert.Empty(t, dec.Reason)
		assert.Empty(t, dec.Thinking)
	})
}

// TestBuildDecidePrompt_OptionalFields covers the optional-field branches:
// empty topic/persona/memories omit their sections, while a populated
// Memories slice emits the memory section.
func TestBuildDecidePrompt_OptionalFields(t *testing.T) {
	t.Parallel()

	t.Run("minimal context omits optional sections", func(t *testing.T) {
		t.Parallel()
		prompt := buildDecidePrompt(&DecideContext{})
		assert.Contains(t, prompt, "最近群聊上下文")
		assert.Contains(t, prompt, "发送者画像")
		assert.Contains(t, prompt, "关系强度: 0.00")
		assert.NotContains(t, prompt, "当前话题")
		assert.NotContains(t, prompt, "相关记忆")
		assert.NotContains(t, prompt, "人设")
	})

	t.Run("memories section emitted when populated", func(t *testing.T) {
		t.Parallel()
		dc := testDecideContext()
		dc.Memories = []string{"上次讨论过分库分表", "Bob 偏好最终一致性"}
		prompt := buildDecidePrompt(dc)
		assert.Contains(t, prompt, "=== 相关记忆 ===")
		assert.Contains(t, prompt, "- 上次讨论过分库分表")
		assert.Contains(t, prompt, "- Bob 偏好最终一致性")
		// Populated topic/persona still render alongside memories.
		assert.Contains(t, prompt, "=== 当前话题 ===")
		assert.Contains(t, prompt, "人设: 系统架构师")
	})
}

// TestLangChainMessageText covers every extraction shape: flat Content wins,
// then text/plain-text content blocks are concatenated, non-text blocks are
// ignored, and an empty message yields an empty string.
func TestLangChainMessageText(t *testing.T) {
	t.Parallel()

	t.Run("flat content wins over blocks", func(t *testing.T) {
		t.Parallel()
		m := messages.Message{
			Content: "flat",
			ContentBlocks: []messages.ContentBlock{
				messages.TextBlock{Text: "block"},
			},
		}
		assert.Equal(t, "flat", langChainMessageText(m))
	})

	t.Run("text and plain-text blocks concatenated", func(t *testing.T) {
		t.Parallel()
		m := messages.Message{ContentBlocks: []messages.ContentBlock{
			messages.TextBlock{Text: "hello "},
			messages.PlainTextBlock{Text: "world"},
		}}
		assert.Equal(t, "hello world", langChainMessageText(m))
	})

	t.Run("non-text blocks ignored", func(t *testing.T) {
		t.Parallel()
		m := messages.Message{ContentBlocks: []messages.ContentBlock{
			messages.ImageBlock{URL: "https://example.test/x.png"},
			messages.TextBlock{Text: "kept"},
		}}
		assert.Equal(t, "kept", langChainMessageText(m))
	})

	t.Run("empty message yields empty string", func(t *testing.T) {
		t.Parallel()
		assert.Empty(t, langChainMessageText(messages.Message{}))
	})
}

// TestLangChainProvider_DecideReply covers LangChainProvider's ReplyDecider
// implementation: the provider lazily builds its reply graph on first call
// (sync.Once) and delegates the decision to it. Constructed directly with a
// fake chat model — the same injection seam the other LangChainProvider tests
// use — so no partner endpoint is involved.
func TestLangChainProvider_DecideReply(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{responses: []messages.Message{
		messages.AI(`{"thinking":"t","action":"REPLY","reason":"via provider"}`),
	}}
	p := &LangChainProvider{
		chatModel: model,
		opts:      &QueryOptions{},
	}

	dec, err := p.DecideReply(context.Background(), testDecideContext())
	require.NoError(t, err)
	assert.True(t, dec.Reply)
	assert.Equal(t, "via provider", dec.Reason)

	// Second call reuses the once-built graph (no re-construction); the fake
	// model is exhausted, so the decide stage degrades to SILENCE per its
	// contract — proving the same graph instance served both calls.
	dec, err = p.DecideReply(context.Background(), nil)
	require.NoError(t, err)
	assert.False(t, dec.Reply)
	assert.Contains(t, dec.Reason, "LLM error")
}

// TestNewLangChainAgent_OptionsAndErrors covers the remaining agent-build
// branches: SystemPrompt/MaxTurns options, tool-conversion failure, and the
// CreateAgent failure path (nil model).
func TestNewLangChainAgent_OptionsAndErrors(t *testing.T) {
	t.Parallel()

	t.Run("system prompt and max turns options", func(t *testing.T) {
		t.Parallel()
		agent, err := newLangChainAgent(&fakeChatModel{}, nil, &QueryOptions{
			SystemPrompt: "you are terse",
			MaxTurns:     3,
		}, nil)
		require.NoError(t, err)
		require.NotNil(t, agent)
	})

	t.Run("nil options tolerated", func(t *testing.T) {
		t.Parallel()
		agent, err := newLangChainAgent(&fakeChatModel{}, nil, nil, nil)
		require.NoError(t, err)
		require.NotNil(t, agent)
	})

	t.Run("invalid tool definition fails conversion", func(t *testing.T) {
		t.Parallel()
		_, err := newLangChainAgent(&fakeChatModel{}, []ToolDefinition{{Name: ""}}, nil, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "langchain build agent")
		assert.Contains(t, err.Error(), "tool name is required")
	})

	t.Run("nil model fails CreateAgent", func(t *testing.T) {
		t.Parallel()
		_, err := newLangChainAgent(nil, nil, nil, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "langchain create agent")
	})
}
