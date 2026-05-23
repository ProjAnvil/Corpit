//go:build e2e

package e2e

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/ProjAnvil/Corpit/internal/provider"
)

// MockCall records a single call to the mock provider.
type MockCall struct {
	Prompt   string
	Response string
	At       time.Time
}

// E2EMockProvider returns deterministic responses for E2E tests.
// It implements the provider.AIProvider interface.
type E2EMockProvider struct {
	responses map[string]string // pattern -> response template
	callLog   []MockCall
	mu        sync.Mutex
}

// NewE2EMockProvider creates a mock provider with default response patterns.
func NewE2EMockProvider() *E2EMockProvider {
	return &E2EMockProvider{
		responses: map[string]string{
			"introduce yourself": "Hello, I'm {agent_name}. I'm the {role} here.",
			"who are you":        "Hello, I'm {agent_name}. I'm the {role} here.",
			"break down":         "I'll create two subtasks for this.",
			"decompose":          "I'll create two subtasks for this.",
			"subtask":            "I'll create two subtasks for this.",
			"what do you think":  "I think this is a good approach.",
			"opinion":            "I think this is a good approach.",
			"agree":              "I agree. Let's proceed with the plan.",
			"ready":              "I'm ready. PLAN_READY.",
			"execute":            "Understood. Starting execution now.",
		},
		callLog: make([]MockCall, 0),
	}
}

// Name returns the provider name.
func (m *E2EMockProvider) Name() string {
	return "e2e-mock"
}

// Ping returns nil to indicate the provider is reachable.
func (m *E2EMockProvider) Ping(_ context.Context) error {
	return nil
}

// QuerySync returns a deterministic response based on pattern matching.
func (m *E2EMockProvider) QuerySync(_ context.Context, prompt string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	text := matchResponse(prompt, m.responses)
	m.callLog = append(m.callLog, MockCall{
		Prompt:   prompt,
		Response: text,
		At:       time.Now(),
	})

	return []provider.ProviderMessage{
		{
			Role: provider.RoleAssistant,
			Content: []provider.ContentBlock{
				{Type: provider.ContentText, Text: text},
			},
		},
	}, nil
}

// SupportsTools returns false to simplify testing.
func (m *E2EMockProvider) SupportsTools() bool {
	return false
}

// Close is a no-op for the mock provider.
func (m *E2EMockProvider) Close() error {
	return nil
}

// CallCount returns the total number of calls made to the provider.
func (m *E2EMockProvider) CallCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.callLog)
}

// CallLog returns a copy of the call log.
func (m *E2EMockProvider) CallLog() []MockCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]MockCall, len(m.callLog))
	copy(out, m.callLog)
	return out
}

// matchResponse finds the first matching pattern in the prompt and returns
// the associated response. Falls back to a default response if no match.
func matchResponse(prompt string, responses map[string]string) string {
	lower := strings.ToLower(prompt)
	for pattern, response := range responses {
		if strings.Contains(lower, pattern) {
			return response
		}
	}
	return "Understood. I'll work on this."
}

// mockProviderFactory creates a factory function that always returns the
// given mock instance, regardless of the tools or opts arguments.
func mockProviderFactory(mock *E2EMockProvider) provider.ProviderFactory {
	return func(tools []provider.ToolDefinition, opts *provider.QueryOptions) (provider.AIProvider, error) {
		return mock, nil
	}
}
