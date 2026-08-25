package provider

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertToolDefinition_RoundTrip(t *testing.T) {
	called := false
	td := ToolDefinition{
		Name:        "echo",
		Description: "echoes the input",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"msg": map[string]any{"type": "string"},
			},
			"required": []string{"msg"},
		},
		Handler: func(ctx context.Context, args map[string]any) (map[string]any, error) {
			called = true
			return map[string]any{"reply": args["msg"]}, nil
		},
	}

	tool, err := convertToolDefinition(td)
	require.NoError(t, err)
	require.NotNil(t, tool)
	assert.Equal(t, "echo", tool.Name())
	assert.Equal(t, "echoes the input", tool.Description())

	res, err := tool.Invoke(context.Background(), map[string]any{"msg": "hi"})
	require.NoError(t, err)
	require.True(t, called, "handler should have been invoked")

	var payload map[string]any
	require.NoError(t, json.Unmarshal([]byte(res.Content), &payload))
	assert.Equal(t, "hi", payload["reply"])
}

func TestConvertToolDefinition_HandlerError_Propagates(t *testing.T) {
	sentinel := errors.New("boom")
	td := ToolDefinition{
		Name:        "failing",
		Description: "always fails",
		Handler: func(ctx context.Context, args map[string]any) (map[string]any, error) {
			return nil, sentinel
		},
	}
	tool, err := convertToolDefinition(td)
	require.NoError(t, err)

	_, err = tool.Invoke(context.Background(), map[string]any{})
	assert.ErrorIs(t, err, sentinel)
}

func TestConvertToolDefinition_EmptyName_Rejected(t *testing.T) {
	_, err := convertToolDefinition(ToolDefinition{Description: "x", Handler: func(context.Context, map[string]any) (map[string]any, error) { return nil, nil }})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "name")
}

func TestConvertToolDefinition_NilHandler_Rejected(t *testing.T) {
	_, err := convertToolDefinition(ToolDefinition{Name: "x", Description: "x"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "handler")
}

func TestConvertTools_EmptyReturnsNil(t *testing.T) {
	out, err := convertTools(nil)
	require.NoError(t, err)
	assert.Nil(t, out)
}

// TestFromLangChainMessages_TextOnly verifies that a pure AI text reply is
// converted faithfully. Note: HumanMessage inputs are filtered out by
// fromLangChainMessages (see TestFromLangChainMessages_FiltersInputRoles), so
// this test only feeds AI messages.
func TestFromLangChainMessages_TextOnly(t *testing.T) {
	msgs := []messages.Message{
		messages.AI("world"),
	}
	out := fromLangChainMessages(msgs)
	require.Len(t, out, 1)
	assert.Equal(t, RoleAssistant, out[0].Role)
	require.Len(t, out[0].Content, 1)
	assert.Equal(t, ContentText, out[0].Content[0].Type)
	assert.Equal(t, "world", out[0].Content[0].Text)
}

// TestFromLangChainMessages_FiltersInputRoles is the regression test for the
// prompt-echo bug: langchain-golang's Agent.Invoke returns the full trajectory
// (state["messages"]), which includes the input HumanMessage(prompt) and any
// SystemMessage. fromLangChainMessages MUST drop both, otherwise the prompt
// text is emitted back into the chat reply bubble.
//
// This constructs a realistic post-Invoke trajectory — SystemMessage +
// HumanMessage(prompt) + AI(tool_call) + ToolMessage(result) + AI(reply) —
// and asserts:
//   - no RoleUser / RoleSystem in the output
//   - the prompt text does not appear anywhere in the output
//   - AI text, tool_use and tool_result are all preserved
func TestFromLangChainMessages_FiltersInputRoles(t *testing.T) {
	const promptText = "[Current Room: \"\"] [Direct Conversation] user: hi — SECRET PROMPT TEXT"
	const systemText = "you are helpful — SECRET SYSTEM TEXT"

	msgs := []messages.Message{
		messages.System(systemText),
		messages.Human(promptText),
		{
			Role:    messages.RoleAI,
			Content: "let me check",
			ToolCalls: []messages.ToolCall{
				{ID: "call_1", Name: "search", Args: map[string]any{"q": "go"}},
			},
		},
		{
			Role:       messages.RoleTool,
			ToolCallID: "call_1",
			Content:    `{"hits": 3}`,
		},
		messages.AI("final answer"),
	}

	out := fromLangChainMessages(msgs)

	// (a) No input roles survive.
	for i, pm := range out {
		assert.NotEqual(t, RoleUser, pm.Role, "output[%d] must not be RoleUser (input prompt leaked)", i)
		assert.NotEqual(t, RoleSystem, pm.Role, "output[%d] must not be RoleSystem (system prompt leaked)", i)
	}

	// (b) The prompt/system text does not appear in any content block.
	for i, pm := range out {
		for j, b := range pm.Content {
			assert.NotContains(t, b.Text, "SECRET PROMPT TEXT",
				"output[%d].Content[%d] text must not contain prompt", i, j)
			assert.NotContains(t, b.Text, "SECRET SYSTEM TEXT",
				"output[%d].Content[%d] text must not contain system prompt", i, j)
		}
	}

	// (c) AI text + tool_use + tool_result are preserved.
	require.Len(t, out, 3, "expected AI(tool_call) + Tool(result) + AI(reply); input msgs dropped")

	// First AI: text + tool_use.
	assert.Equal(t, RoleAssistant, out[0].Role)
	require.Len(t, out[0].Content, 2)
	assert.Equal(t, ContentText, out[0].Content[0].Type)
	assert.Equal(t, "let me check", out[0].Content[0].Text)
	assert.Equal(t, ContentToolUse, out[0].Content[1].Type)
	assert.Equal(t, "search", out[0].Content[1].ToolName)

	// Tool result.
	assert.Equal(t, RoleTool, out[1].Role)
	require.Len(t, out[1].Content, 1)
	assert.Equal(t, ContentToolResult, out[1].Content[0].Type)
	assert.Equal(t, "call_1", out[1].Content[0].ToolName)
	assert.Equal(t, `{"hits": 3}`, out[1].Content[0].Text)

	// Final AI reply.
	assert.Equal(t, RoleAssistant, out[2].Role)
	require.Len(t, out[2].Content, 1)
	assert.Equal(t, "final answer", out[2].Content[0].Text)
}

// TestFromLangChainMessages_DropsAllInputReturnsNil covers the edge case where
// the trajectory contains only input messages (e.g. an agent that produced no
// output): the result should be nil, not a slice of empty ProviderMessages.
func TestFromLangChainMessages_DropsAllInputReturnsNil(t *testing.T) {
	msgs := []messages.Message{
		messages.System("sys"),
		messages.Human("prompt"),
	}
	out := fromLangChainMessages(msgs)
	assert.Nil(t, out)
}

func TestFromLangChainMessages_ToolUseAndResult(t *testing.T) {
	msgs := []messages.Message{
		{
			Role:    messages.RoleAI,
			Content: "thinking",
			ToolCalls: []messages.ToolCall{
				{ID: "c1", Name: "search", Args: map[string]any{"q": "go"}},
			},
		},
		{
			Role:       messages.RoleTool,
			ToolCallID: "c1",
			Content:    `{"hits": 3}`,
		},
	}
	out := fromLangChainMessages(msgs)
	require.Len(t, out, 2)

	// AI message: text + tool_use block.
	assert.Equal(t, RoleAssistant, out[0].Role)
	require.Len(t, out[0].Content, 2)
	assert.Equal(t, ContentText, out[0].Content[0].Type)
	assert.Equal(t, ContentToolUse, out[0].Content[1].Type)
	assert.Equal(t, "search", out[0].Content[1].ToolName)
	assert.Equal(t, "go", out[0].Content[1].ToolArgs["q"])

	// Tool result message.
	assert.Equal(t, RoleTool, out[1].Role)
	require.Len(t, out[1].Content, 1)
	assert.Equal(t, ContentToolResult, out[1].Content[0].Type)
	assert.Equal(t, "c1", out[1].Content[0].ToolName)
	assert.Equal(t, `{"hits": 3}`, out[1].Content[0].Text)
}

func TestFromLangChainRole_MapsAllRoles(t *testing.T) {
	cases := map[messages.Role]MessageRole{
		messages.RoleSystem: RoleSystem,
		messages.RoleHuman:  RoleUser,
		messages.RoleAI:     RoleAssistant,
		messages.RoleTool:   RoleTool,
	}
	for in, want := range cases {
		assert.Equal(t, want, fromLangChainRole(in))
	}
}

func TestToLangChainMessages_ProducesHumanMessage(t *testing.T) {
	out := toLangChainMessages("hello")
	require.Len(t, out, 1)
	assert.Equal(t, messages.RoleHuman, out[0].Role)
	assert.Equal(t, "hello", out[0].Content)
}

// TestFromLangChainMessage_DedupesContentAndContentBlocks is the regression
// test for the reply-duplication bug: GLM (and any partner that fills BOTH
// Message.Content and Message.ContentBlocks with the same text) used to produce
// 2 identical ContentText blocks, which QueryStream then sent as 2 deltas and
// ChatStream concatenated into a duplicated stored reply.
//
// Fix (direction A in the TODO): when ContentBlocks contains any text block,
// use ContentBlocks only; fall back to flat Content only when ContentBlocks
// has no text block at all.
func TestFromLangChainMessage_DedupesContentAndContentBlocks(t *testing.T) {
	// Scenario 1: Content AND ContentBlocks carry the same text (the GLM bug).
	// Expect 1 ContentText from ContentBlocks; flat Content dropped.
	t.Run("content_equals_contentblock_text", func(t *testing.T) {
		m := messages.Message{
			Role:          messages.RoleAI,
			Content:       "X",
			ContentBlocks: []messages.ContentBlock{messages.TextBlock{Text: "X"}},
		}
		pm := fromLangChainMessage(m)
		require.Len(t, pm.Content, 1)
		assert.Equal(t, ContentText, pm.Content[0].Type)
		assert.Equal(t, "X", pm.Content[0].Text)
	})

	// Scenario 2: only flat Content, ContentBlocks empty — fallback path.
	t.Run("flat_content_only", func(t *testing.T) {
		m := messages.Message{
			Role:    messages.RoleAI,
			Content: "X",
		}
		pm := fromLangChainMessage(m)
		require.Len(t, pm.Content, 1)
		assert.Equal(t, ContentText, pm.Content[0].Type)
		assert.Equal(t, "X", pm.Content[0].Text)
	})

	// Scenario 3: only ContentBlocks with two distinct text blocks, Content
	// empty — both preserved, no dedup between different blocks.
	t.Run("two_distinct_contentblocks", func(t *testing.T) {
		m := messages.Message{
			Role:    messages.RoleAI,
			Content: "",
			ContentBlocks: []messages.ContentBlock{
				messages.TextBlock{Text: "A"},
				messages.TextBlock{Text: "B"},
			},
		}
		pm := fromLangChainMessage(m)
		require.Len(t, pm.Content, 2)
		assert.Equal(t, ContentText, pm.Content[0].Type)
		assert.Equal(t, "A", pm.Content[0].Text)
		assert.Equal(t, ContentText, pm.Content[1].Type)
		assert.Equal(t, "B", pm.Content[1].Text)
	})

	// Scenario 4: ContentBlocks has 2 distinct text blocks; flat Content
	// duplicates only ONE of them. All distinct text blocks are preserved; flat
	// Content does not add an extra block.
	t.Run("content_duplicates_one_of_contentblocks", func(t *testing.T) {
		m := messages.Message{
			Role:    messages.RoleAI,
			Content: "A",
			ContentBlocks: []messages.ContentBlock{
				messages.TextBlock{Text: "A"},
				messages.TextBlock{Text: "B"},
			},
		}
		pm := fromLangChainMessage(m)
		require.Len(t, pm.Content, 2)
		assert.Equal(t, "A", pm.Content[0].Text)
		assert.Equal(t, "B", pm.Content[1].Text)
	})
}

// TestFromLangChainMessage_PlainTextBlockTreatedAsText covers the v0.5.x typed
// ContentBlock union's non-"text" text carrier (PlainTextBlock, type
// "text-plain"). The dedup fix must still apply: flat Content is dropped when
// any text-shaped ContentBlock (TextBlock or PlainTextBlock) is present.
func TestFromLangChainMessage_PlainTextBlockTreatedAsText(t *testing.T) {
	m := messages.Message{
		Role:    messages.RoleAI,
		Content: "X",
		ContentBlocks: []messages.ContentBlock{
			messages.PlainTextBlock{Text: "X"},
		},
	}
	pm := fromLangChainMessage(m)
	require.Len(t, pm.Content, 1)
	assert.Equal(t, ContentText, pm.Content[0].Type)
	assert.Equal(t, "X", pm.Content[0].Text)
}

// TestFromLangChainMessage_NonTextBlocksIgnoredByDedup covers the case where
// ContentBlocks contains only non-text, non-reasoning entries (e.g. media
// blocks) — the code must still fall back to flat Content for the actual text,
// and not treat non-text blocks as triggering the ContentBlocks-preferred path.
func TestFromLangChainMessage_NonTextBlocksIgnoredByDedup(t *testing.T) {
	m := messages.Message{
		Role:    messages.RoleAI,
		Content: "real text",
		ContentBlocks: []messages.ContentBlock{
			messages.ImageBlock{URL: "http://example.com/x.png"},
		},
	}
	pm := fromLangChainMessage(m)
	// Non-text block does not set hasTextBlock, so flat Content is used.
	// (media blocks are not handled by fromLangChainMessage and are
	// intentionally dropped here.)
	require.Len(t, pm.Content, 1)
	assert.Equal(t, ContentText, pm.Content[0].Type)
	assert.Equal(t, "real text", pm.Content[0].Text)
}

// TestFromLangChainMessage_ReasoningBlockSurfacesAsThinking covers the v0.5.3+
// reasoning content blocks (anthropic thinking_delta, openai
// reasoning_content): they map onto ContentThinking — the same contract the
// Claude provider uses for ThinkingBlock — without disturbing the text path.
func TestFromLangChainMessage_ReasoningBlockSurfacesAsThinking(t *testing.T) {
	m := messages.Message{
		Role: messages.RoleAI,
		ContentBlocks: []messages.ContentBlock{
			messages.ReasoningBlock{Reasoning: "let me think..."},
			messages.TextBlock{Text: "the answer"},
		},
	}
	pm := fromLangChainMessage(m)
	require.Len(t, pm.Content, 2)
	assert.Equal(t, ContentThinking, pm.Content[0].Type)
	assert.Equal(t, "let me think...", pm.Content[0].Text)
	assert.Equal(t, ContentText, pm.Content[1].Type)
	assert.Equal(t, "the answer", pm.Content[1].Text)
}

// TestFromLangChainMessage_EmptyReasoningBlockDropped pins that a reasoning
// block with empty Reasoning text produces no content block (no empty
// thinking bubbles).
func TestFromLangChainMessage_EmptyReasoningBlockDropped(t *testing.T) {
	m := messages.Message{
		Role:    messages.RoleAI,
		Content: "text",
		ContentBlocks: []messages.ContentBlock{
			messages.ReasoningBlock{Reasoning: ""},
		},
	}
	pm := fromLangChainMessage(m)
	require.Len(t, pm.Content, 1)
	assert.Equal(t, ContentText, pm.Content[0].Type)
}
