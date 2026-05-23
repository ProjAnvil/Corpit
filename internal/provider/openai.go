package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
)

// Compile-time interface assertions.
var (
	_ AIProvider        = (*OpenAIProvider)(nil)
	_ StreamingProvider = (*OpenAIProvider)(nil)
)

// OpenAIProvider implements AIProvider and StreamingProvider using the official OpenAI Go SDK.
type OpenAIProvider struct {
	client *openai.Client
	model  string
	opts   *QueryOptions
	tools  []ToolDefinition
}

// NewOpenAIProvider creates a provider that talks to the OpenAI-compatible API.
func NewOpenAIProvider(tools []ToolDefinition, opts *QueryOptions) (AIProvider, error) {
	apiKey := opts.APIKey
	if apiKey == "" {
		apiKey = os.Getenv("OPENAI_API_KEY")
	}
	baseURL := opts.BaseURL
	if baseURL == "" {
		baseURL = os.Getenv("OPENAI_BASE_URL")
	}

	var clientOpts []option.RequestOption
	if apiKey != "" {
		clientOpts = append(clientOpts, option.WithAPIKey(apiKey))
	}
	if baseURL != "" {
		clientOpts = append(clientOpts, option.WithBaseURL(baseURL))
	}

	client := openai.NewClient(clientOpts...)

	model := opts.Model
	if model == "" {
		model = "gpt-4o"
	}

	return &OpenAIProvider{
		client: &client,
		model:  model,
		opts:   opts,
		tools:  tools,
	}, nil
}

func (p *OpenAIProvider) Name() string        { return "openai" }
func (p *OpenAIProvider) SupportsTools() bool { return true }
func (p *OpenAIProvider) Close() error        { return nil }

// Ping verifies connectivity and credentials by listing models.
func (p *OpenAIProvider) Ping(ctx context.Context) error {
	_, err := p.client.Models.List(ctx)
	if err != nil {
		return fmt.Errorf("openai ping: %w", err)
	}
	return nil
}

// buildTools converts internal ToolDefinitions to OpenAI SDK format.
func (p *OpenAIProvider) buildTools() []openai.ChatCompletionToolUnionParam {
	if len(p.tools) == 0 {
		return nil
	}
	var sdkTools []openai.ChatCompletionToolUnionParam
	for _, t := range p.tools {
		sdkTools = append(sdkTools, openai.ChatCompletionFunctionTool(openai.FunctionDefinitionParam{
			Name:        t.Name,
			Description: openai.String(t.Description),
			Parameters:  openai.FunctionParameters(t.InputSchema),
		}))
	}
	return sdkTools
}

// QuerySync sends a chat completion request and handles tool-call loops.
func (p *OpenAIProvider) QuerySync(ctx context.Context, prompt string, opts *QueryOptions) ([]ProviderMessage, error) {
	model := p.model
	if opts != nil && opts.Model != "" {
		model = opts.Model
	}

	maxTurns := 10
	if p.opts.MaxTurns > 0 {
		maxTurns = p.opts.MaxTurns
	}

	messages := []openai.ChatCompletionMessageParamUnion{
		openai.SystemMessage(p.opts.SystemPrompt),
		openai.UserMessage(prompt),
	}

	sdkTools := p.buildTools()
	var result []ProviderMessage

	for turn := 0; turn < maxTurns; turn++ {
		params := openai.ChatCompletionNewParams{
			Model:    model,
			Messages: messages,
		}
		if len(sdkTools) > 0 {
			params.Tools = sdkTools
		}
		if p.opts.Temperature > 0 {
			params.Temperature = openai.Float(p.opts.Temperature)
		}

		completion, err := p.client.Chat.Completions.New(ctx, params)
		if err != nil {
			return result, fmt.Errorf("openai chat: %w", err)
		}
		if len(completion.Choices) == 0 {
			break
		}

		choice := completion.Choices[0]
		pm := convertOpenAIMessage(choice.Message)
		result = append(result, pm)

		// If no tool calls, done.
		if len(choice.Message.ToolCalls) == 0 {
			break
		}

		// Append assistant message (with tool calls) back to conversation.
		messages = append(messages, choice.Message.ToParam())

		// Execute each tool call and append results.
		for _, tc := range choice.Message.ToolCalls {
			toolResult, execErr := p.executeTool(ctx, tc.ID, tc.Function.Name, tc.Function.Arguments)
			if execErr != nil {
				toolResult = map[string]any{"error": execErr.Error()}
			}
			resultJSON, _ := json.Marshal(toolResult)
			messages = append(messages, openai.ToolMessage(string(resultJSON), tc.ID))
		}
	}

	return result, nil
}

// QueryStream implements StreamingProvider using the SDK's streaming API.
func (p *OpenAIProvider) QueryStream(ctx context.Context, prompt string, opts *QueryOptions, cb StreamCallback) ([]ProviderMessage, error) {
	model := p.model
	if opts != nil && opts.Model != "" {
		model = opts.Model
	}

	maxTurns := 10
	if p.opts.MaxTurns > 0 {
		maxTurns = p.opts.MaxTurns
	}

	messages := []openai.ChatCompletionMessageParamUnion{
		openai.SystemMessage(p.opts.SystemPrompt),
		openai.UserMessage(prompt),
	}

	sdkTools := p.buildTools()
	var result []ProviderMessage

	for turn := 0; turn < maxTurns; turn++ {
		params := openai.ChatCompletionNewParams{
			Model:    model,
			Messages: messages,
		}
		if len(sdkTools) > 0 {
			params.Tools = sdkTools
		}
		if p.opts.Temperature > 0 {
			params.Temperature = openai.Float(p.opts.Temperature)
		}

		stream := p.client.Chat.Completions.NewStreaming(ctx, params)
		acc := openai.ChatCompletionAccumulator{}

		for stream.Next() {
			chunk := stream.Current()
			acc.AddChunk(chunk)

			// Stream text content deltas.
			if len(chunk.Choices) > 0 {
				delta := chunk.Choices[0].Delta
				if delta.Content != "" && cb != nil {
					cb(delta.Content)
				}
			}
		}
		if err := stream.Err(); err != nil {
			return result, fmt.Errorf("openai stream: %w", err)
		}

		if len(acc.Choices) == 0 {
			break
		}

		msg := acc.Choices[0].Message
		pm := convertOpenAIMessage(msg)
		result = append(result, pm)

		// If no tool calls, done.
		if len(msg.ToolCalls) == 0 {
			break
		}

		// Append assistant message and handle tool calls.
		messages = append(messages, msg.ToParam())
		for _, tc := range msg.ToolCalls {
			toolResult, execErr := p.executeTool(ctx, tc.ID, tc.Function.Name, tc.Function.Arguments)
			if execErr != nil {
				toolResult = map[string]any{"error": execErr.Error()}
			}
			resultJSON, _ := json.Marshal(toolResult)
			messages = append(messages, openai.ToolMessage(string(resultJSON), tc.ID))
		}
	}

	return result, nil
}

func (p *OpenAIProvider) executeTool(ctx context.Context, id, name, argsJSON string) (map[string]any, error) {
	for _, t := range p.tools {
		if t.Name == name {
			if t.Handler == nil {
				return map[string]any{"error": "no handler"}, nil
			}
			var args map[string]any
			if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
				return nil, fmt.Errorf("parse tool args: %w", err)
			}
			return t.Handler(ctx, args)
		}
	}
	return map[string]any{"error": "unknown tool"}, nil
}

func convertOpenAIMessage(msg openai.ChatCompletionMessage) ProviderMessage {
	pm := ProviderMessage{Role: RoleAssistant}
	if msg.Content != "" {
		pm.Content = append(pm.Content, ContentBlock{Type: ContentText, Text: msg.Content})
	}
	for _, tc := range msg.ToolCalls {
		var args map[string]any
		json.Unmarshal([]byte(tc.Function.Arguments), &args)
		pm.Content = append(pm.Content, ContentBlock{
			Type:     ContentToolUse,
			ToolName: tc.Function.Name,
			ToolArgs: args,
		})
	}
	return pm
}
