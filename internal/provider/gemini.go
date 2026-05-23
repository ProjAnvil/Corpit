package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"google.golang.org/genai"
)

// Compile-time interface assertions.
var (
	_ AIProvider        = (*GeminiProvider)(nil)
	_ StreamingProvider = (*GeminiProvider)(nil)
)

// GeminiProvider implements AIProvider using the official Google Gen AI SDK.
type GeminiProvider struct {
	client *genai.Client
	model  string
	opts   *QueryOptions
	tools  []ToolDefinition
}

// NewGeminiProvider creates a provider that talks to the Google Gemini API.
func NewGeminiProvider(tools []ToolDefinition, opts *QueryOptions) (AIProvider, error) {
	apiKey := opts.APIKey
	if apiKey == "" {
		apiKey = os.Getenv("GOOGLE_API_KEY")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:  apiKey,
		Backend: genai.BackendGeminiAPI,
	})
	if err != nil {
		return nil, fmt.Errorf("create gemini client: %w", err)
	}

	model := opts.Model
	if model == "" {
		model = "gemini-2.5-flash"
	}

	return &GeminiProvider{
		client: client,
		model:  model,
		opts:   opts,
		tools:  tools,
	}, nil
}

func (p *GeminiProvider) Name() string        { return "gemini" }
func (p *GeminiProvider) SupportsTools() bool { return true }
func (p *GeminiProvider) Close() error        { return nil }

// Ping verifies connectivity by sending a minimal request.
func (p *GeminiProvider) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	_, err := p.client.Models.GenerateContent(ctx, p.model, []*genai.Content{
		genai.NewContentFromText("ping", "user"),
	}, &genai.GenerateContentConfig{
		MaxOutputTokens: 1,
	})
	if err != nil {
		return fmt.Errorf("gemini ping: %w", err)
	}
	return nil
}

// QuerySync sends a generate content request and handles tool-call loops.
func (p *GeminiProvider) QuerySync(ctx context.Context, prompt string, opts *QueryOptions) ([]ProviderMessage, error) {
	model := p.model
	if opts != nil && opts.Model != "" {
		model = opts.Model
	}

	maxTurns := 10
	if p.opts.MaxTurns > 0 {
		maxTurns = p.opts.MaxTurns
	}

	contents := []*genai.Content{
		genai.NewContentFromText(prompt, "user"),
	}

	config := &genai.GenerateContentConfig{}
	if p.opts.SystemPrompt != "" {
		config.SystemInstruction = genai.NewContentFromText(p.opts.SystemPrompt, "system")
	}
	if p.opts.Temperature > 0 {
		temp := float32(p.opts.Temperature)
		config.Temperature = &temp
	}

	// Convert tools to Gemini format
	if len(p.tools) > 0 {
		var funcDecls []*genai.FunctionDeclaration
		for _, t := range p.tools {
			funcDecls = append(funcDecls, &genai.FunctionDeclaration{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  convertToGeminiSchema(t.InputSchema),
			})
		}
		config.Tools = []*genai.Tool{{FunctionDeclarations: funcDecls}}
	}

	var result []ProviderMessage

	for turn := 0; turn < maxTurns; turn++ {
		resp, err := p.client.Models.GenerateContent(ctx, model, contents, config)
		if err != nil {
			return result, fmt.Errorf("gemini chat: %w", err)
		}

		if len(resp.Candidates) == 0 {
			break
		}

		candidate := resp.Candidates[0]
		pm := convertGeminiMessage(candidate)
		result = append(result, pm)

		// Check for function calls
		var functionCalls []*genai.FunctionCall
		if candidate.Content != nil {
			for _, part := range candidate.Content.Parts {
				if part.FunctionCall != nil {
					functionCalls = append(functionCalls, part.FunctionCall)
				}
			}
		}

		if len(functionCalls) == 0 {
			break
		}

		// Add assistant response to contents
		contents = append(contents, candidate.Content)

		// Execute tool calls and build response parts
		var responseParts []*genai.Part
		for _, fc := range functionCalls {
			toolResult, execErr := p.executeTool(ctx, fc)
			if execErr != nil {
				toolResult = map[string]any{"error": execErr.Error()}
			}
			responseParts = append(responseParts, &genai.Part{
				FunctionResponse: &genai.FunctionResponse{
					Name:     fc.Name,
					Response: toolResult,
				},
			})
		}

		contents = append(contents, &genai.Content{
			Role:  "user",
			Parts: responseParts,
		})
	}

	return result, nil
}

// QueryStream implements StreamingProvider using the Gemini SDK's streaming API.
func (p *GeminiProvider) QueryStream(ctx context.Context, prompt string, opts *QueryOptions, cb StreamCallback) ([]ProviderMessage, error) {
	model := p.model
	if opts != nil && opts.Model != "" {
		model = opts.Model
	}

	maxTurns := 10
	if p.opts.MaxTurns > 0 {
		maxTurns = p.opts.MaxTurns
	}

	contents := []*genai.Content{
		genai.NewContentFromText(prompt, "user"),
	}

	config := &genai.GenerateContentConfig{}
	if p.opts.SystemPrompt != "" {
		config.SystemInstruction = genai.NewContentFromText(p.opts.SystemPrompt, "system")
	}
	if p.opts.Temperature > 0 {
		temp := float32(p.opts.Temperature)
		config.Temperature = &temp
	}

	if len(p.tools) > 0 {
		var funcDecls []*genai.FunctionDeclaration
		for _, t := range p.tools {
			funcDecls = append(funcDecls, &genai.FunctionDeclaration{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  convertToGeminiSchema(t.InputSchema),
			})
		}
		config.Tools = []*genai.Tool{{FunctionDeclarations: funcDecls}}
	}

	var result []ProviderMessage

	for turn := 0; turn < maxTurns; turn++ {
		// Accumulate full response from stream chunks.
		var textBuf string
		var functionCalls []*genai.FunctionCall

		for resp, err := range p.client.Models.GenerateContentStream(ctx, model, contents, config) {
			if err != nil {
				return result, fmt.Errorf("gemini stream: %w", err)
			}
			if len(resp.Candidates) > 0 && resp.Candidates[0].Content != nil {
				for _, part := range resp.Candidates[0].Content.Parts {
					if part.Text != "" {
						textBuf += part.Text
						if cb != nil {
							cb(part.Text)
						}
					}
					if part.FunctionCall != nil {
						functionCalls = append(functionCalls, part.FunctionCall)
					}
				}
			}
		}

		// Build ProviderMessage from accumulated response.
		pm := ProviderMessage{Role: RoleAssistant}
		if textBuf != "" {
			pm.Content = append(pm.Content, ContentBlock{Type: ContentText, Text: textBuf})
		}
		for _, fc := range functionCalls {
			pm.Content = append(pm.Content, ContentBlock{
				Type:     ContentToolUse,
				ToolName: fc.Name,
				ToolArgs: fc.Args,
			})
		}
		result = append(result, pm)

		if len(functionCalls) == 0 {
			break
		}

		// Build assistant content for conversation history.
		assistantParts := make([]*genai.Part, 0)
		if textBuf != "" {
			assistantParts = append(assistantParts, &genai.Part{Text: textBuf})
		}
		for _, fc := range functionCalls {
			assistantParts = append(assistantParts, &genai.Part{FunctionCall: fc})
		}
		contents = append(contents, &genai.Content{Role: "model", Parts: assistantParts})

		// Execute tool calls.
		var responseParts []*genai.Part
		for _, fc := range functionCalls {
			toolResult, execErr := p.executeTool(ctx, fc)
			if execErr != nil {
				toolResult = map[string]any{"error": execErr.Error()}
			}
			responseParts = append(responseParts, &genai.Part{
				FunctionResponse: &genai.FunctionResponse{
					Name:     fc.Name,
					Response: toolResult,
				},
			})
		}
		contents = append(contents, &genai.Content{Role: "user", Parts: responseParts})
	}

	return result, nil
}

func (p *GeminiProvider) executeTool(ctx context.Context, fc *genai.FunctionCall) (map[string]any, error) {
	for _, t := range p.tools {
		if t.Name == fc.Name {
			if t.Handler == nil {
				return map[string]any{"error": "no handler"}, nil
			}
			return t.Handler(ctx, fc.Args)
		}
	}
	return map[string]any{"error": "unknown tool"}, nil
}

func convertGeminiMessage(candidate *genai.Candidate) ProviderMessage {
	pm := ProviderMessage{Role: RoleAssistant}
	if candidate.Content == nil {
		return pm
	}
	for _, part := range candidate.Content.Parts {
		if part.Text != "" {
			pm.Content = append(pm.Content, ContentBlock{Type: ContentText, Text: part.Text})
		}
		if part.FunctionCall != nil {
			pm.Content = append(pm.Content, ContentBlock{
				Type:     ContentToolUse,
				ToolName: part.FunctionCall.Name,
				ToolArgs: part.FunctionCall.Args,
			})
		}
	}
	return pm
}

// convertToGeminiSchema converts a JSON Schema map to a genai.Schema.
func convertToGeminiSchema(schema map[string]any) *genai.Schema {
	if schema == nil {
		return nil
	}
	// Marshal back and let genai parse it — simplest approach
	data, _ := json.Marshal(schema)
	var s genai.Schema
	json.Unmarshal(data, &s)
	return &s
}
