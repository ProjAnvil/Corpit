package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

// Compile-time interface assertions.
var (
	_ AIProvider        = (*ClaudeAPIProvider)(nil)
	_ StreamingProvider = (*ClaudeAPIProvider)(nil)
)

// ClaudeAPIProvider implements AIProvider using the official Anthropic SDK.
// This is distinct from ClaudeProvider which uses the Claude Code CLI SDK.
type ClaudeAPIProvider struct {
	client *anthropic.Client
	model  string
	opts   *QueryOptions
	tools  []ToolDefinition
}

// NewClaudeAPIProvider creates a provider that talks to the Anthropic Messages API.
func NewClaudeAPIProvider(tools []ToolDefinition, opts *QueryOptions) (AIProvider, error) {
	apiKey := opts.APIKey
	if apiKey == "" {
		apiKey = os.Getenv("ANTHROPIC_API_KEY")
	}

	var clientOpts []option.RequestOption
	if apiKey != "" {
		clientOpts = append(clientOpts, option.WithAPIKey(apiKey))
	}
	if opts.BaseURL != "" {
		clientOpts = append(clientOpts, option.WithBaseURL(opts.BaseURL))
	}

	client := anthropic.NewClient(clientOpts...)

	model := opts.Model
	if model == "" {
		model = string(anthropic.ModelClaudeSonnet4_6)
	}

	return &ClaudeAPIProvider{
		client: &client,
		model:  model,
		opts:   opts,
		tools:  tools,
	}, nil
}

func (p *ClaudeAPIProvider) Name() string        { return "claude-api" }
func (p *ClaudeAPIProvider) SupportsTools() bool { return true }
func (p *ClaudeAPIProvider) Close() error        { return nil }

// Ping verifies connectivity by sending a minimal message.
func (p *ClaudeAPIProvider) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	_, err := p.client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     p.model,
		MaxTokens: 1,
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock("ping")),
		},
	})
	if err != nil {
		return fmt.Errorf("claude-api ping: %w", err)
	}
	return nil
}

// QuerySync sends a messages request and handles tool-call loops.
func (p *ClaudeAPIProvider) QuerySync(ctx context.Context, prompt string, opts *QueryOptions) ([]ProviderMessage, error) {
	model := p.model
	if opts != nil && opts.Model != "" {
		model = opts.Model
	}

	maxTokens := int64(4096)
	maxTurns := 10
	if p.opts.MaxTurns > 0 {
		maxTurns = p.opts.MaxTurns
	}

	messages := []anthropic.MessageParam{
		anthropic.NewUserMessage(anthropic.NewTextBlock(prompt)),
	}

	// Convert tools to Anthropic format
	var sdkTools []anthropic.ToolUnionParam
	for _, t := range p.tools {
		schemaJSON, _ := json.Marshal(t.InputSchema)
		sdkTools = append(sdkTools, anthropic.ToolUnionParam{
			OfTool: &anthropic.ToolParam{
				Name:        t.Name,
				Description: anthropic.String(t.Description),
				InputSchema: anthropic.ToolInputSchemaParam{
					Properties: json.RawMessage(schemaJSON),
				},
			},
		})
	}

	var result []ProviderMessage

	for turn := 0; turn < maxTurns; turn++ {
		params := anthropic.MessageNewParams{
			Model:     model,
			MaxTokens: maxTokens,
			Messages:  messages,
		}
		if p.opts.SystemPrompt != "" {
			params.System = []anthropic.TextBlockParam{
				{Text: p.opts.SystemPrompt},
			}
		}
		if len(sdkTools) > 0 {
			params.Tools = sdkTools
		}
		if p.opts.Temperature > 0 {
			params.Temperature = anthropic.Float(p.opts.Temperature)
		}

		msg, err := p.client.Messages.New(ctx, params)
		if err != nil {
			return result, fmt.Errorf("claude-api chat: %w", err)
		}

		pm := convertAnthropicMessage(msg)
		result = append(result, pm)

		// Check if we need to handle tool use
		hasToolUse := false
		var toolResults []anthropic.ContentBlockParamUnion
		for _, block := range msg.Content {
			if block.Type == "tool_use" {
				hasToolUse = true
				toolResult, execErr := p.executeTool(ctx, block.Name, block.ID, block.Input)
				if execErr != nil {
					toolResult = map[string]any{"error": execErr.Error()}
				}
				resultJSON, _ := json.Marshal(toolResult)
				toolResults = append(toolResults, anthropic.NewToolResultBlock(block.ID, string(resultJSON), false))
			}
		}

		if !hasToolUse {
			break
		}

		// Append assistant message and tool results
		var assistantBlocks []anthropic.ContentBlockParamUnion
		for _, block := range msg.Content {
			switch block.Type {
			case "text":
				assistantBlocks = append(assistantBlocks, anthropic.NewTextBlock(block.Text))
			case "tool_use":
				assistantBlocks = append(assistantBlocks, anthropic.ContentBlockParamUnion{
					OfToolUse: &anthropic.ToolUseBlockParam{
						ID:    block.ID,
						Name:  block.Name,
						Input: block.Input,
					},
				})
			}
		}
		messages = append(messages, anthropic.NewAssistantMessage(assistantBlocks...))
		messages = append(messages, anthropic.NewUserMessage(toolResults...))
	}

	return result, nil
}

func (p *ClaudeAPIProvider) executeTool(ctx context.Context, name, id string, input json.RawMessage) (map[string]any, error) {
	for _, t := range p.tools {
		if t.Name == name {
			if t.Handler == nil {
				return map[string]any{"error": "no handler"}, nil
			}
			var args map[string]any
			if err := json.Unmarshal(input, &args); err != nil {
				return nil, fmt.Errorf("parse tool args: %w", err)
			}
			return t.Handler(ctx, args)
		}
	}
	return map[string]any{"error": "unknown tool"}, nil
}

// QueryStream implements StreamingProvider using the Anthropic SDK's streaming API.
func (p *ClaudeAPIProvider) QueryStream(ctx context.Context, prompt string, opts *QueryOptions, cb StreamCallback) ([]ProviderMessage, error) {
	model := p.model
	if opts != nil && opts.Model != "" {
		model = opts.Model
	}

	maxTokens := int64(4096)
	maxTurns := 10
	if p.opts.MaxTurns > 0 {
		maxTurns = p.opts.MaxTurns
	}

	messages := []anthropic.MessageParam{
		anthropic.NewUserMessage(anthropic.NewTextBlock(prompt)),
	}

	var sdkTools []anthropic.ToolUnionParam
	for _, t := range p.tools {
		schemaJSON, _ := json.Marshal(t.InputSchema)
		sdkTools = append(sdkTools, anthropic.ToolUnionParam{
			OfTool: &anthropic.ToolParam{
				Name:        t.Name,
				Description: anthropic.String(t.Description),
				InputSchema: anthropic.ToolInputSchemaParam{
					Properties: json.RawMessage(schemaJSON),
				},
			},
		})
	}

	var result []ProviderMessage

	for turn := 0; turn < maxTurns; turn++ {
		params := anthropic.MessageNewParams{
			Model:     model,
			MaxTokens: maxTokens,
			Messages:  messages,
		}
		if p.opts.SystemPrompt != "" {
			params.System = []anthropic.TextBlockParam{
				{Text: p.opts.SystemPrompt},
			}
		}
		if len(sdkTools) > 0 {
			params.Tools = sdkTools
		}
		if p.opts.Temperature > 0 {
			params.Temperature = anthropic.Float(p.opts.Temperature)
		}

		stream := p.client.Messages.NewStreaming(ctx, params)

		// Accumulate the full message from stream events.
		var fullMsg *anthropic.Message
		for stream.Next() {
			evt := stream.Current()
			switch evt.Type {
			case "message_start":
				startEvt := evt.AsMessageStart()
				fullMsg = &startEvt.Message
			case "content_block_delta":
				deltaEvt := evt.AsContentBlockDelta()
				if deltaEvt.Delta.Type == "text_delta" && cb != nil {
					cb(deltaEvt.Delta.Text)
				}
			case "message_delta":
				if fullMsg != nil {
					deltaEvt := evt.AsMessageDelta()
					fullMsg.StopReason = anthropic.StopReason(deltaEvt.Delta.StopReason)
				}
			}
		}
		if err := stream.Err(); err != nil {
			return result, fmt.Errorf("claude-api stream: %w", err)
		}
		stream.Close()

		if fullMsg == nil {
			break
		}

		pm := convertAnthropicMessage(fullMsg)
		result = append(result, pm)

		// Check for tool use
		hasToolUse := false
		var toolResults []anthropic.ContentBlockParamUnion
		for _, block := range fullMsg.Content {
			if block.Type == "tool_use" {
				hasToolUse = true
				toolResult, execErr := p.executeTool(ctx, block.Name, block.ID, block.Input)
				if execErr != nil {
					toolResult = map[string]any{"error": execErr.Error()}
				}
				resultJSON, _ := json.Marshal(toolResult)
				toolResults = append(toolResults, anthropic.NewToolResultBlock(block.ID, string(resultJSON), false))
			}
		}

		if !hasToolUse {
			break
		}

		// Rebuild assistant message for conversation history
		var assistantBlocks []anthropic.ContentBlockParamUnion
		for _, block := range fullMsg.Content {
			switch block.Type {
			case "text":
				assistantBlocks = append(assistantBlocks, anthropic.NewTextBlock(block.Text))
			case "tool_use":
				assistantBlocks = append(assistantBlocks, anthropic.ContentBlockParamUnion{
					OfToolUse: &anthropic.ToolUseBlockParam{
						ID:    block.ID,
						Name:  block.Name,
						Input: block.Input,
					},
				})
			}
		}
		messages = append(messages, anthropic.NewAssistantMessage(assistantBlocks...))
		messages = append(messages, anthropic.NewUserMessage(toolResults...))
	}

	return result, nil
}

func convertAnthropicMessage(msg *anthropic.Message) ProviderMessage {
	pm := ProviderMessage{Role: RoleAssistant}
	for _, block := range msg.Content {
		switch block.Type {
		case "text":
			pm.Content = append(pm.Content, ContentBlock{Type: ContentText, Text: block.Text})
		case "tool_use":
			var args map[string]any
			json.Unmarshal(block.Input, &args)
			pm.Content = append(pm.Content, ContentBlock{
				Type:     ContentToolUse,
				ToolName: block.Name,
				ToolArgs: args,
			})
		case "thinking":
			pm.Content = append(pm.Content, ContentBlock{Type: ContentThinking, Text: block.Thinking})
		}
	}
	return pm
}
