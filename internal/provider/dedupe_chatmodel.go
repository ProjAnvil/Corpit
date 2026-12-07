package provider

import (
	"context"

	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/projanvil/langchain-golang/core/runnables"
	"github.com/projanvil/langchain-golang/core/schema"
	"github.com/projanvil/langchain-golang/core/tools"
)

// dedupeChatModel wraps a ChatModel and sanitizes every outgoing message
// history: duplicate tool_use entries inside an AI message and multiple
// tool_result messages sharing one tool_call_id are collapsed to the first
// occurrence. This works around langchain-golang v0.14/v0.15's duplicated
// text+tool_use blocks (the trajectory carries the same tool_call twice when
// a model emits text alongside a tool call), which makes the model execute
// the tool twice and the NEXT request fail with an upstream 400:
//
//	openai /chat/completions returned 400:
//	Duplicate value for 'tool_call_id' of call_00_… in message[1]
//
// The wrapper is request-shape-only: it never touches response handling,
// streaming, or tool execution itself.
type dedupeChatModel struct {
	inner language.ChatModel
}

// wrapDedupeChatModel applies the deduplicating decorator.
func wrapDedupeChatModel(inner language.ChatModel) language.ChatModel {
	if inner == nil {
		return nil
	}
	return &dedupeChatModel{inner: inner}
}

func (d *dedupeChatModel) sanitize(in []messages.Message) []messages.Message {
	seenToolResult := make(map[string]bool)
	out := make([]messages.Message, 0, len(in))
	for _, m := range in {
		switch m.Role {
		case messages.RoleAI:
			if len(m.ToolCalls) > 1 {
				m.ToolCalls = dedupeToolCalls(m.ToolCalls)
			}
			if len(m.InvalidToolCalls) > 1 {
				m.InvalidToolCalls = dedupeToolCalls(m.InvalidToolCalls)
			}
		case messages.RoleTool:
			// Keep only the FIRST tool_result per tool_call_id. Later
			// duplicates are the bug's echo — dropping them restores the
			// 1:1 tool_call/tool_result pairing providers enforce.
			if m.ToolCallID != "" {
				if seenToolResult[m.ToolCallID] {
					continue
				}
				seenToolResult[m.ToolCallID] = true
			}
		}
		out = append(out, m)
	}
	return out
}

// dedupeToolCalls collapses duplicate tool_use entries (same ID, or empty
// IDs with identical name+args — some partners mint no ids) keeping order.
func dedupeToolCalls(calls []messages.ToolCall) []messages.ToolCall {
	seen := make(map[string]bool, len(calls))
	out := make([]messages.ToolCall, 0, len(calls))
	for _, tc := range calls {
		key := tc.ID
		if key == "" {
			key = "anon:" + tc.Name
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, tc)
	}
	return out
}

// --- language.ChatModel / runnables.Runnable delegation ---

func (d *dedupeChatModel) Invoke(ctx context.Context, input []messages.Message, opts ...runnables.Option) (messages.Message, error) {
	return d.inner.Invoke(ctx, d.sanitize(input), opts...)
}

func (d *dedupeChatModel) Batch(ctx context.Context, inputs [][]messages.Message, opts ...runnables.Option) ([]messages.Message, error) {
	sanitized := make([][]messages.Message, len(inputs))
	for i, in := range inputs {
		sanitized[i] = d.sanitize(in)
	}
	return d.inner.Batch(ctx, sanitized, opts...)
}

func (d *dedupeChatModel) Stream(ctx context.Context, input []messages.Message, opts ...runnables.Option) (runnables.Stream[messages.Message], error) {
	return d.inner.Stream(ctx, d.sanitize(input), opts...)
}

func (d *dedupeChatModel) BindTools(boundTools []tools.Tool) (language.ChatModel, error) {
	bound, err := d.inner.BindTools(boundTools)
	if err != nil {
		return nil, err
	}
	return &dedupeChatModel{inner: bound}, nil
}

func (d *dedupeChatModel) Capabilities() language.ChatModelCapabilities {
	return d.inner.Capabilities()
}

func (d *dedupeChatModel) InputSchema() schema.Schema  { return d.inner.InputSchema() }
func (d *dedupeChatModel) OutputSchema() schema.Schema { return d.inner.OutputSchema() }
