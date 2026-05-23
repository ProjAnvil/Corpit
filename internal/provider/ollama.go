package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// Compile-time interface assertions.
var (
	_ AIProvider        = (*OllamaProvider)(nil)
	_ StreamingProvider = (*OllamaProvider)(nil)
)

// OllamaProvider implements AIProvider for locally running Ollama models.
type OllamaProvider struct {
	baseURL string
	client  *http.Client
	model   string
	opts    *QueryOptions
	tools   []ToolDefinition
}

// NewOllamaProvider creates a provider that talks to a local or remote Ollama instance.
// BaseURL priority: QueryOptions.BaseURL > OLLAMA_HOST env > http://localhost:11434
func NewOllamaProvider(tools []ToolDefinition, opts *QueryOptions) (AIProvider, error) {
	baseURL := opts.BaseURL
	if baseURL == "" {
		baseURL = os.Getenv("OLLAMA_HOST")
	}
	if baseURL == "" {
		baseURL = "http://localhost:11434"
	}
	return &OllamaProvider{
		baseURL: baseURL,
		client:  &http.Client{Timeout: 300 * time.Second},
		model:   opts.Model,
		opts:    opts,
		tools:   tools,
	}, nil
}

func (p *OllamaProvider) Name() string { return "ollama" }
func (p *OllamaProvider) Close() error { return nil }

// SupportsTools returns true; models that don't support tools will simply
// ignore the tools field and the provider gracefully handles the absence.
func (p *OllamaProvider) SupportsTools() bool { return true }

// Ping verifies connectivity by calling GET /api/tags on the local Ollama instance.
func (p *OllamaProvider) Ping(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+"/api/tags", nil)
	if err != nil {
		return fmt.Errorf("ollama ping: %w", err)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("ollama ping: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ollama ping: status %d", resp.StatusCode)
	}
	return nil
}

// QuerySync sends a chat request to the Ollama /api/chat endpoint.
func (p *OllamaProvider) QuerySync(ctx context.Context, prompt string, opts *QueryOptions) ([]ProviderMessage, error) {
	model := p.model
	if opts != nil && opts.Model != "" {
		model = opts.Model
	}

	messages := []ollamaMsg{
		{Role: "system", Content: p.opts.SystemPrompt},
		{Role: "user", Content: prompt},
	}

	maxTurns := 10
	if p.opts.MaxTurns > 0 {
		maxTurns = p.opts.MaxTurns
	}

	var result []ProviderMessage

	for turn := 0; turn < maxTurns; turn++ {
		resp, err := p.chat(ctx, model, messages)
		if err != nil {
			return result, fmt.Errorf("ollama chat: %w", err)
		}

		pm := convertOllamaMessage(resp.Message)
		result = append(result, pm)

		if len(resp.Message.ToolCalls) == 0 {
			break
		}

		messages = append(messages, resp.Message)

		for _, tc := range resp.Message.ToolCalls {
			toolResult, execErr := p.executeTool(ctx, tc)
			if execErr != nil {
				toolResult = map[string]any{"error": execErr.Error()}
			}
			resultJSON, _ := json.Marshal(toolResult)
			messages = append(messages, ollamaMsg{
				Role:    "tool",
				Content: string(resultJSON),
			})
		}
	}

	return result, nil
}

func (p *OllamaProvider) executeTool(ctx context.Context, tc ollamaToolCall) (map[string]any, error) {
	for _, t := range p.tools {
		if t.Name == tc.Function.Name {
			if t.Handler == nil {
				return map[string]any{"error": "no handler"}, nil
			}
			return t.Handler(ctx, tc.Function.Arguments)
		}
	}
	return map[string]any{"error": "unknown tool"}, nil
}

// --- Ollama API types ---

type ollamaMsg struct {
	Role      string           `json:"role"`
	Content   string           `json:"content,omitempty"`
	ToolCalls []ollamaToolCall `json:"tool_calls,omitempty"`
}

type ollamaToolCall struct {
	Function ollamaToolFunc `json:"function"`
}

type ollamaToolFunc struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

type ollamaTool struct {
	Type     string        `json:"type"`
	Function ollamaFuncDef `json:"function"`
}

type ollamaFuncDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type ollamaRequest struct {
	Model    string       `json:"model"`
	Messages []ollamaMsg  `json:"messages"`
	Tools    []ollamaTool `json:"tools,omitempty"`
	Stream   bool         `json:"stream"`
	Options  *ollamaOpts  `json:"options,omitempty"`
}

type ollamaOpts struct {
	Temperature float64 `json:"temperature,omitempty"`
}

type ollamaResponse struct {
	Message ollamaMsg `json:"message"`
	Done    bool      `json:"done"`
	Error   string    `json:"error,omitempty"`
}

func (p *OllamaProvider) chat(ctx context.Context, model string, messages []ollamaMsg) (*ollamaResponse, error) {
	reqBody := ollamaRequest{
		Model:    model,
		Messages: messages,
		Stream:   false,
	}
	if p.opts.Temperature > 0 {
		reqBody.Options = &ollamaOpts{Temperature: p.opts.Temperature}
	}

	for _, t := range p.tools {
		reqBody.Tools = append(reqBody.Tools, ollamaTool{
			Type: "function",
			Function: ollamaFuncDef{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  t.InputSchema,
			},
		})
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ollama api error (status %d): %s", resp.StatusCode, string(respBody))
	}

	var ollamaResp ollamaResponse
	if err := json.Unmarshal(respBody, &ollamaResp); err != nil {
		return nil, fmt.Errorf("unmarshal response: %w", err)
	}

	if ollamaResp.Error != "" {
		return nil, fmt.Errorf("ollama error: %s", ollamaResp.Error)
	}

	return &ollamaResp, nil
}

func convertOllamaMessage(msg ollamaMsg) ProviderMessage {
	pm := ProviderMessage{Role: RoleAssistant}
	if msg.Content != "" {
		pm.Content = append(pm.Content, ContentBlock{Type: ContentText, Text: msg.Content})
	}
	for _, tc := range msg.ToolCalls {
		pm.Content = append(pm.Content, ContentBlock{
			Type:     ContentToolUse,
			ToolName: tc.Function.Name,
			ToolArgs: tc.Function.Arguments,
		})
	}
	return pm
}

// QueryStream implements StreamingProvider for Ollama using NDJSON streaming.
func (p *OllamaProvider) QueryStream(ctx context.Context, prompt string, opts *QueryOptions, cb StreamCallback) ([]ProviderMessage, error) {
	model := p.model
	if opts != nil && opts.Model != "" {
		model = opts.Model
	}

	messages := []ollamaMsg{
		{Role: "system", Content: p.opts.SystemPrompt},
		{Role: "user", Content: prompt},
	}

	reqBody := ollamaRequest{
		Model:    model,
		Messages: messages,
		Stream:   true, // enable streaming
	}
	for _, t := range p.tools {
		reqBody.Tools = append(reqBody.Tools, ollamaTool{
			Type: "function",
			Function: ollamaFuncDef{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  t.InputSchema,
			},
		})
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("ollama api error (status %d): %s", resp.StatusCode, string(respBody))
	}

	// Read NDJSON stream
	var fullContent strings.Builder
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			continue
		}

		var chunk ollamaResponse
		if err := json.Unmarshal([]byte(line), &chunk); err != nil {
			continue
		}
		if chunk.Error != "" {
			return nil, fmt.Errorf("ollama error: %s", chunk.Error)
		}

		token := chunk.Message.Content
		if token != "" {
			fullContent.WriteString(token)
			if cb != nil {
				cb(token)
			}
		}

		if chunk.Done {
			break
		}
	}

	pm := ProviderMessage{
		Role:    RoleAssistant,
		Content: []ContentBlock{{Type: ContentText, Text: fullContent.String()}},
	}
	return []ProviderMessage{pm}, nil
}
