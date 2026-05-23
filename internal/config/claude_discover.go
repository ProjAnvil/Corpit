package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// ClaudeConfig holds the discovered Claude API configuration from ~/.claude/settings.json.
type ClaudeConfig struct {
	APIKey  string // ANTHROPIC_API_KEY or ANTHROPIC_AUTH_TOKEN
	BaseURL string // ANTHROPIC_BASE_URL (optional)
}

// claudeSettingsJSON mirrors the relevant fields of ~/.claude/settings.json.
type claudeSettingsJSON struct {
	Env map[string]string `json:"env"`
}

// DiscoverClaudeConfig attempts to read Claude configuration from ~/.claude/settings.json.
// Returns nil if the file does not exist or contains no usable API key.
func DiscoverClaudeConfig() *ClaudeConfig {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	return discoverClaudeConfigFrom(filepath.Join(home, ".claude", "settings.json"))
}

// discoverClaudeConfigFrom reads Claude config from a specific file path.
// Exported-for-test via lowercase + internal usage.
func discoverClaudeConfigFrom(path string) *ClaudeConfig {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}

	var settings claudeSettingsJSON
	if err := json.Unmarshal(data, &settings); err != nil {
		return nil
	}

	if settings.Env == nil {
		return nil
	}

	apiKey := settings.Env["ANTHROPIC_API_KEY"]
	if apiKey == "" {
		apiKey = settings.Env["ANTHROPIC_AUTH_TOKEN"]
	}
	if apiKey == "" {
		return nil
	}

	return &ClaudeConfig{
		APIKey:  apiKey,
		BaseURL: settings.Env["ANTHROPIC_BASE_URL"],
	}
}
