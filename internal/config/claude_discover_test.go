package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDiscoverClaudeConfig_ValidAPIKey(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")
	err := os.WriteFile(settingsPath, []byte(`{"env":{"ANTHROPIC_API_KEY":"sk-test-123"}}`), 0o644)
	require.NoError(t, err)

	cc := discoverClaudeConfigFrom(settingsPath)
	require.NotNil(t, cc)
	assert.Equal(t, "sk-test-123", cc.APIKey)
	assert.Equal(t, "", cc.BaseURL)
}

func TestDiscoverClaudeConfig_AuthToken(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")
	err := os.WriteFile(settingsPath, []byte(`{"env":{"ANTHROPIC_AUTH_TOKEN":"token-456","ANTHROPIC_BASE_URL":"https://proxy.example.com"}}`), 0o644)
	require.NoError(t, err)

	cc := discoverClaudeConfigFrom(settingsPath)
	require.NotNil(t, cc)
	assert.Equal(t, "token-456", cc.APIKey)
	assert.Equal(t, "https://proxy.example.com", cc.BaseURL)
}

func TestDiscoverClaudeConfig_APIKeyTakesPrecedence(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")
	err := os.WriteFile(settingsPath, []byte(`{"env":{"ANTHROPIC_API_KEY":"key-primary","ANTHROPIC_AUTH_TOKEN":"token-secondary"}}`), 0o644)
	require.NoError(t, err)

	cc := discoverClaudeConfigFrom(settingsPath)
	require.NotNil(t, cc)
	assert.Equal(t, "key-primary", cc.APIKey)
}

func TestDiscoverClaudeConfig_NoFile(t *testing.T) {
	cc := discoverClaudeConfigFrom("/nonexistent/path/settings.json")
	assert.Nil(t, cc)
}

func TestDiscoverClaudeConfig_InvalidJSON(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")
	err := os.WriteFile(settingsPath, []byte(`{invalid json}`), 0o644)
	require.NoError(t, err)

	cc := discoverClaudeConfigFrom(settingsPath)
	assert.Nil(t, cc)
}

func TestDiscoverClaudeConfig_NoEnvField(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")
	err := os.WriteFile(settingsPath, []byte(`{"model":"opus"}`), 0o644)
	require.NoError(t, err)

	cc := discoverClaudeConfigFrom(settingsPath)
	assert.Nil(t, cc)
}

func TestDiscoverClaudeConfig_EmptyEnv(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")
	err := os.WriteFile(settingsPath, []byte(`{"env":{}}`), 0o644)
	require.NoError(t, err)

	cc := discoverClaudeConfigFrom(settingsPath)
	assert.Nil(t, cc)
}

func TestDiscoverClaudeConfig_NoAPIKeys(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")
	err := os.WriteFile(settingsPath, []byte(`{"env":{"SOME_OTHER_VAR":"value"}}`), 0o644)
	require.NoError(t, err)

	cc := discoverClaudeConfigFrom(settingsPath)
	assert.Nil(t, cc)
}
