package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// DSN_41: the social graph engine (Vectra) reads its knobs from the
// `social:` config section. These tests pin the defaults contract — an
// absent section must yield the documented defaults — and the override
// path via config file.

func TestSocialConfig_LoadDefaultsWhenSectionAbsent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "corpit.yaml")
	require.NoError(t, os.WriteFile(path, []byte("server:\n  port: 9999\n"), 0o644))

	cfg, err := Load(path)
	require.NoError(t, err)

	assert.InDelta(t, 0.02, cfg.Social.DecayRate, 1e-9)
	assert.Equal(t, "100ms", cfg.Social.PublishDebounce)
	assert.Equal(t, "3s", cfg.Social.PersistDebounce)
	assert.Equal(t, "60s", cfg.Social.PersistInterval)
}

func TestSocialConfig_LoadOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "corpit.yaml")
	yaml := `social:
  decay_rate: 0.05
  publish_debounce: 250ms
  persist_debounce: 10s
  persist_interval: 5m
`
	require.NoError(t, os.WriteFile(path, []byte(yaml), 0o644))

	cfg, err := Load(path)
	require.NoError(t, err)

	assert.InDelta(t, 0.05, cfg.Social.DecayRate, 1e-9)
	assert.Equal(t, "250ms", cfg.Social.PublishDebounce)
	assert.Equal(t, "10s", cfg.Social.PersistDebounce)
	assert.Equal(t, "5m", cfg.Social.PersistInterval)
}

func TestSocialConfig_ResolvedFillsZeroValues(t *testing.T) {
	// Manually constructed configs (tests, embedders) bypass viper
	// defaults; Resolved must substitute them so both construction
	// paths behave identically.
	got := SocialConfig{}.Resolved()
	assert.InDelta(t, 0.02, got.DecayRate, 1e-9)
	assert.Equal(t, "100ms", got.PublishDebounce)
	assert.Equal(t, "3s", got.PersistDebounce)
	assert.Equal(t, "60s", got.PersistInterval)

	// Non-zero fields pass through untouched.
	custom := SocialConfig{DecayRate: 0.1, PublishDebounce: "1s", PersistDebounce: "2s", PersistInterval: "3s"}.Resolved()
	assert.Equal(t, SocialConfig{DecayRate: 0.1, PublishDebounce: "1s", PersistDebounce: "2s", PersistInterval: "3s"}, custom)

	// Negative decay rates are treated as unset (guard against typos).
	assert.InDelta(t, 0.02, SocialConfig{DecayRate: -1}.Resolved().DecayRate, 1e-9)
}
