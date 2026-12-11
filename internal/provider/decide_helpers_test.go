package provider

import (
	"context"
	"testing"

	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The decide stage is now a bare model call (decide_helpers.go), shared by
// the woca runtime and the legacy langchain rollback provider. These tests
// reuse fakeChatModel from langchain_test.go: responses are consumed in
// order and Invoke on an exhausted model returns an error, which doubles as
// the LLM-error injection.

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

func TestRunDecide_Reply(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{responses: []messages.Message{
		messages.AI(`{"thinking":"与我的专业相关","action":"REPLY","reason":"架构问题"}`),
	}}

	dec := runDecide(context.Background(), model, testDecideContext())
	assert.True(t, dec.Reply)
	assert.Equal(t, "架构问题", dec.Reason)
	assert.Equal(t, "与我的专业相关", dec.Thinking)
}

func TestRunDecide_Silence(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{responses: []messages.Message{
		messages.AI(`{"thinking":"话题已讨论完","action":"SILENCE","reason":"没有新内容可补充"}`),
	}}

	dec := runDecide(context.Background(), model, testDecideContext())
	assert.False(t, dec.Reply)
	assert.Equal(t, "没有新内容可补充", dec.Reason)
}

func TestRunDecide_MarkdownWrapped(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{responses: []messages.Message{
		messages.AI("好的，我的判断是：\n```json\n" + `{"thinking":"t","action":"REPLY","reason":"r"}` + "\n```"),
	}}

	dec := runDecide(context.Background(), model, testDecideContext())
	assert.True(t, dec.Reply)
	assert.Equal(t, "r", dec.Reason)
}

func TestRunDecide_GarbageDegradesToSilence(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{responses: []messages.Message{
		messages.AI("I have no idea how to format JSON, sorry {broken"),
	}}

	dec := runDecide(context.Background(), model, testDecideContext())
	assert.False(t, dec.Reply)
	assert.Equal(t, "JSON parse failure", dec.Reason)
	assert.Contains(t, dec.Thinking, "no idea")
}

func TestRunDecide_LLMErrorDegradesToSilence(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{}

	dec := runDecide(context.Background(), model, testDecideContext())
	assert.False(t, dec.Reply)
	assert.Contains(t, dec.Reason, "LLM error")
}

func TestRunDecide_NilContext(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{responses: []messages.Message{
		messages.AI(`{"thinking":"t","action":"SILENCE","reason":"r"}`),
	}}

	dec := runDecide(context.Background(), model, nil)
	assert.False(t, dec.Reply)
}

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

func TestParseReplyDecision_TolerantExtraction(t *testing.T) {
	t.Parallel()

	t.Run("block failing struct unmarshal is skipped", func(t *testing.T) {
		t.Parallel()
		dec, err := parseReplyDecision(`{"action":123}` + "\n" + `{"action":"REPLY","reason":"ok"}`)
		require.NoError(t, err)
		assert.True(t, dec.Reply)
		assert.Equal(t, "ok", dec.Reason)
	})

	t.Run("decision-less object used as fallback", func(t *testing.T) {
		t.Parallel()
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
		assert.Contains(t, prompt, "=== 当前话题 ===")
		assert.Contains(t, prompt, "人设: 系统架构师")
	})
}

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

func TestWoCAProvider_DecideReply(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{responses: []messages.Message{
		messages.AI(`{"thinking":"t","action":"REPLY","reason":"via woca"}`),
	}}
	p := &WoCAProvider{chatModel: model, opts: &QueryOptions{}}

	dec, err := p.DecideReply(context.Background(), testDecideContext())
	require.NoError(t, err)
	assert.True(t, dec.Reply)
	assert.Equal(t, "via woca", dec.Reason)
}

// --- group-chat decide stage on the woca runtime ----------------------------

// TestWoCAProvider_DecideReply_GroupChatPrompt pins the production group-chat
// decide path after the woca engine integration. The decide stage must stay
// one bare model call on the host-owned ChatModel, with the full group
// context in the prompt, and must not open an engine Session.
func TestWoCAProvider_DecideReply_GroupChatPrompt(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{responses: []messages.Message{
		messages.AI(`{"thinking":"I own this topic","action":"REPLY","reason":"architecture question"}`),
	}}
	p := &WoCAProvider{chatModel: model, opts: &QueryOptions{}}

	dc := &DecideContext{
		AgentName:       "Alice",
		AgentRole:       "architect",
		Persona:         "系统架构师",
		TriggerMessage:  "我们应该怎么拆分这个服务？",
		SenderName:      "Bob",
		SenderRole:      "engineer",
		ContextMessages: []string{"[Bob] 我们先看边界", "[Carol] 数据库要不要拆？"},
		TopicSummary:    "微服务拆分",
		Memories:        []string{"上次决定先拆分读模型"},
		GraphScore:      0.62,
	}

	dec, err := p.DecideReply(context.Background(), dc)
	require.NoError(t, err)
	assert.True(t, dec.Reply)
	assert.Equal(t, "architecture question", dec.Reason)

	inputs := model.Inputs()
	require.Len(t, inputs, 1, "the decide stage must be exactly one bare model call")
	require.Len(t, inputs[0], 1, "the decide stage must send one human message")
	prompt := inputs[0][0].Content
	assert.Contains(t, prompt, "最近群聊上下文")
	assert.Contains(t, prompt, "[Bob] 我们先看边界")
	assert.Contains(t, prompt, "[Carol] 数据库要不要拆？")
	assert.Contains(t, prompt, "微服务拆分")
	assert.Contains(t, prompt, "上次决定先拆分读模型")
	assert.Contains(t, prompt, "Bob")
	assert.Contains(t, prompt, "我们应该怎么拆分这个服务？")
	assert.Contains(t, prompt, "Alice")
	assert.Contains(t, prompt, "系统架构师")
}

// TestWoCAProvider_DecideReply_GroupChatDegradation covers the group-chat
// decide fallbacks: SILENCE, unparseable output and an LLM error all keep the
// scheduler on the pass path instead of failing the pipeline.
func TestWoCAProvider_DecideReply_GroupChatDegradation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		responses []messages.Message
	}{
		{
			name: "explicit SILENCE",
			responses: []messages.Message{
				messages.AI(`{"thinking":"covered","action":"SILENCE","reason":"no new input"}`),
			},
		},
		{
			name:      "unparseable output degrades to SILENCE",
			responses: []messages.Message{messages.AI("not json at all")},
		},
		{
			name:      "LLM error degrades to SILENCE",
			responses: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			model := &fakeChatModel{responses: tt.responses}
			p := &WoCAProvider{chatModel: model, opts: &QueryOptions{}}
			dec, err := p.DecideReply(context.Background(), testDecideContext())
			require.NoError(t, err)
			assert.False(t, dec.Reply)
			require.Len(t, model.Inputs(), 1, "each decide must be one model call")
		})
	}
}
