package provider

import (
	"context"
	"os"
	"testing"

	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBuildPartnerChatModel_OllamaPartner covers the ollama partner branch,
// which the other langchain tests (anthropic/openai) leave untouched.
func TestBuildPartnerChatModel_OllamaPartner(t *testing.T) {
	old, had := os.LookupEnv("LANGCHAIN_API_KEY")
	os.Unsetenv("LANGCHAIN_API_KEY")
	t.Cleanup(func() {
		if had {
			os.Setenv("LANGCHAIN_API_KEY", old)
		} else {
			os.Unsetenv("LANGCHAIN_API_KEY")
		}
	})

	cm, err := buildPartnerChatModel(PartnerOllama, &QueryOptions{Model: "pv-model"})
	require.NoError(t, err)
	require.NotNil(t, cm, "ollama partner must construct a chat model without an API key")
}

func TestBuildPartnerChatModel_EnvAPIKeyFallback(t *testing.T) {
	os.Setenv("LANGCHAIN_API_KEY", "pv-env-key")
	t.Cleanup(func() { os.Unsetenv("LANGCHAIN_API_KEY") })

	_, err := buildPartnerChatModel(PartnerOpenAI, &QueryOptions{})
	require.NoError(t, err)
}

func TestIsEmptyProviderMessages(t *testing.T) {
	tests := []struct {
		name string
		msgs []ProviderMessage
		want bool
	}{
		{"nil slice", nil, true},
		{"empty slice", []ProviderMessage{}, true},
		{"no content blocks", []ProviderMessage{{Role: RoleAssistant}}, true},
		{"only tool_use blocks", []ProviderMessage{{Role: RoleAssistant, Content: []ContentBlock{
			{Type: ContentToolUse, ToolName: "pv_tool"},
		}}}, true},
		{"only empty text", []ProviderMessage{{Role: RoleAssistant, Content: []ContentBlock{
			{Type: ContentText, Text: ""},
		}}}, true},
		{"has text", []ProviderMessage{{Role: RoleAssistant, Content: []ContentBlock{
			{Type: ContentToolUse}, {Type: ContentText, Text: "hi"},
		}}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isEmptyProviderMessages(tt.msgs))
		})
	}
}

func TestFromLangChainRole(t *testing.T) {
	assert.Equal(t, RoleSystem, fromLangChainRole(messages.RoleSystem))
	assert.Equal(t, RoleUser, fromLangChainRole(messages.RoleHuman))
	assert.Equal(t, RoleAssistant, fromLangChainRole(messages.RoleAI))
	assert.Equal(t, RoleTool, fromLangChainRole(messages.RoleTool))
	assert.Equal(t, MessageRole("pv_custom"), fromLangChainRole(messages.Role("pv_custom")))
}

func TestConvertToolDefinition_Validation(t *testing.T) {
	_, err := convertToolDefinition(ToolDefinition{Name: "", Handler: func(_ context.Context, _ map[string]any) (map[string]any, error) {
		return nil, nil
	}})
	assert.ErrorContains(t, err, "tool name is required")

	_, err = convertToolDefinition(ToolDefinition{Name: "pv_no_handler"})
	assert.ErrorContains(t, err, "has no handler")
}

// TestClaudeProvider_Ping_CLINotFound covers the LookPath failure branch with
// a PATH that contains no claude binary.
func TestClaudeProvider_Ping_CLINotFound(t *testing.T) {
	emptyDir := t.TempDir()
	old := os.Getenv("PATH")
	require.NoError(t, os.Setenv("PATH", emptyDir))
	t.Cleanup(func() { os.Setenv("PATH", old) })

	p := &ClaudeProvider{}
	err := p.Ping(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "claude CLI not found in PATH")
}
