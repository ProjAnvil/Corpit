package provider

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/projanvil/langchain-golang/core/schema"
	coretools "github.com/projanvil/langchain-golang/core/tools"
)

// convertToolDefinition wraps a Corpit ToolDefinition as a langchain-golang
// core/tools.Tool. The Handler signature
// (ctx, map[string]any) -> (map[string]any, error) is adapted to langchain's
// (ctx, map[string]any) -> (coretools.Result, error) by marshalling the result
// map to JSON and placing it in Result.Content.
func convertToolDefinition(td ToolDefinition) (coretools.Tool, error) {
	if td.Name == "" {
		return nil, fmt.Errorf("langchain convert: tool name is required")
	}
	if td.Handler == nil {
		return nil, fmt.Errorf("langchain convert: tool %q has no handler", td.Name)
	}

	// Corpit's InputSchema is already a JSON-schema-shaped map[string]any; the
	// langchain schema.Schema is an alias for map[string]any, so it can be
	// passed through directly. A nil schema is allowed by ValidateArgsSchema.
	var argsSchema schema.Schema
	if td.InputSchema != nil {
		// Copy to avoid the caller mutating the underlying map.
		argsSchema = schema.Schema(td.InputSchema)
	}

	tool, err := coretools.NewFunc(
		td.Name,
		td.Description,
		argsSchema,
		func(ctx context.Context, input map[string]any) (coretools.Result, error) {
			out, err := td.Handler(ctx, input)
			if err != nil {
				return coretools.Result{}, err
			}
			payload, err := json.Marshal(out)
			if err != nil {
				return coretools.Result{Content: fmt.Sprintf("%v", out)}, nil
			}
			return coretools.Result{Content: string(payload)}, nil
		},
	)
	if err != nil {
		return nil, fmt.Errorf("langchain convert tool %q: %w", td.Name, err)
	}
	return tool, nil
}

// convertTools converts Corpit ToolDefinitions to langchain tools.
func convertTools(tds []ToolDefinition) ([]coretools.Tool, error) {
	if len(tds) == 0 {
		return nil, nil
	}
	out := make([]coretools.Tool, 0, len(tds))
	for _, td := range tds {
		ct, err := convertToolDefinition(td)
		if err != nil {
			return nil, err
		}
		out = append(out, ct)
	}
	return out, nil
}

// toLangChainMessages converts the Corpit prompt into the langchain messages
// list expected by agents.CreateAgent. Corpit's API passes a flat user prompt
// string (history is managed by the engine layer above the provider), so this
// produces a single Human message. The SystemPrompt is supplied separately via
// WithAgentSystemPrompt, not as a message, per the langchain agent contract.
// withBoundaryReminder appends the per-call role/authority contract to the
// human turn. Appending to the last message (rather than the system prompt)
// keeps the reminder adjacent to the model's actual decision point, which is
// what restores adherence late in a long conversation.
func withBoundaryReminder(prompt string, opts *QueryOptions) string {
	if opts == nil || opts.BoundaryReminder == "" {
		return prompt
	}
	return prompt + "\n\n" + opts.BoundaryReminder
}

func toLangChainMessages(prompt string) []messages.Message {
	return []messages.Message{messages.Human(prompt)}
}

// fromLangChainMessages converts the agent's returned messages into Corpit's
// unified ProviderMessage format. Text, tool_use (ToolCalls) and tool_result
// (RoleTool) are all mapped onto ContentBlock.
//
// langchain-golang's Agent.Invoke returns the full final trajectory from the
// graph state (create_agent.go:488-495 returns state["messages"]), which
// includes the input HumanMessage(prompt) and any SystemMessage supplied via
// WithAgentSystemPrompt. Those inputs are already held by the caller, so
// emitting them back as ProviderMessage text causes the chat UI to echo the
// prompt verbatim. To prevent that, input roles are filtered out here:
//
//   - RoleHuman (the caller's prompt)  — dropped
//   - RoleSystem (WithAgentSystemPrompt) — dropped
//   - RoleAI (assistant text + tool_calls) and RoleTool (tool_result) — kept
//
// This single fix corrects both QuerySync's return value and QueryStream's cb
// stream, since cb iterates over the filtered result.
func fromLangChainMessages(msgs []messages.Message) []ProviderMessage {
	if len(msgs) == 0 {
		return nil
	}
	out := make([]ProviderMessage, 0, len(msgs))
	for _, m := range msgs {
		// Drop input messages: the caller already holds the prompt and the
		// system prompt. Surfacing them here would echo the input into the
		// chat reply bubble.
		if m.Role == messages.RoleHuman || m.Role == messages.RoleSystem {
			continue
		}
		out = append(out, fromLangChainMessage(m))
	}
	// Return nil (not an empty slice) when everything was filtered, matching
	// the "no results" convention used by the early-return above.
	if len(out) == 0 {
		return nil
	}
	return out
}

// fromLangChainMessage converts a single langchain Message to a ProviderMessage.
func fromLangChainMessage(m messages.Message) ProviderMessage {
	pm := ProviderMessage{Role: fromLangChainRole(m.Role)}

	// Tool result message: surface the result content as a single tool_result
	// block. Do not also emit it as a text block (the content IS the result).
	if m.Role == messages.RoleTool {
		if m.Content != "" {
			pm.Content = append(pm.Content, ContentBlock{
				Type:     ContentToolResult,
				ToolName: m.ToolCallID,
				Text:     m.Content,
			})
		}
		return pm
	}

	// Text content (system / human / AI messages).
	//
	// Dedup flat Content vs ContentBlocks: some partners (e.g. GLM) fill BOTH
	// fields with identical text — Content is the aggregated string and
	// ContentBlocks is [{type:text, text: <same string>}]. Emitting both would
	// duplicate the reply in the chat bubble (and in the stored response).
	//
	// Strategy: when ContentBlocks contains at least one text block, use it (or
	// them — multiple distinct text blocks are all preserved) and skip the flat
	// Content. Only fall back to flat Content when ContentBlocks has no text
	// block at all. Non-text blocks (tool_use etc.) are not involved here; they
	// are handled below.
	hasTextBlock := false
	for _, block := range m.ContentBlocks {
		// v0.5.x: ContentBlocks is a sealed typed union. Text-bearing blocks
		// feed the text path; reasoning blocks (v0.5.3+: anthropic
		// thinking_delta, openai reasoning_content) surface as thinking —
		// the same contract the Claude provider uses for ThinkingBlock.
		// Everything else (tool_call, media) is handled elsewhere or ignored.
		switch b := block.(type) {
		case messages.TextBlock:
			if b.Text != "" {
				hasTextBlock = true
				pm.Content = append(pm.Content, ContentBlock{Type: ContentText, Text: b.Text})
			}
		case messages.PlainTextBlock:
			if b.Text != "" {
				hasTextBlock = true
				pm.Content = append(pm.Content, ContentBlock{Type: ContentText, Text: b.Text})
			}
		case messages.ReasoningBlock:
			if b.Reasoning != "" {
				pm.Content = append(pm.Content, ContentBlock{Type: ContentThinking, Text: b.Reasoning})
			}
		}
	}
	if !hasTextBlock && m.Content != "" {
		pm.Content = append(pm.Content, ContentBlock{Type: ContentText, Text: m.Content})
	}

	// Tool calls requested by the assistant.
	for _, tc := range m.ToolCalls {
		pm.Content = append(pm.Content, ContentBlock{
			Type:     ContentToolUse,
			ToolName: tc.Name,
			ToolArgs: tc.Args,
		})
	}

	return pm
}

// fromLangChainRole maps a langchain Role onto a Corpit MessageRole.
func fromLangChainRole(r messages.Role) MessageRole {
	switch r {
	case messages.RoleSystem:
		return RoleSystem
	case messages.RoleHuman:
		return RoleUser
	case messages.RoleAI:
		return RoleAssistant
	case messages.RoleTool:
		return RoleTool
	default:
		return MessageRole(r)
	}
}
