package engine

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// This file is the TDD regression guard for a DSN_26 wiring bug that silently
// broke the open+sandbox production path:
//
//   - Bug A: bootAgent constructed *provider.QueryOptions without setting
//     PermissionMode, so the value arrived at the Claude provider as "" and
//     fell through to the AcceptEdits default even when the DB said "open".
//
// The test captures the *QueryOptions that bootAgent hands to
// ProviderRegistry.Create by overriding the factory for the provider under
// test. This avoids needing a real provider binary / API key and asserts on
// the exact wiring bug.

// capturedOpts records the last QueryOptions handed to a capturing factory.
type capturedOpts struct {
	opts *provider.QueryOptions
}

// newCapturingRegistry installs a provider factory that records the opts it
// receives and returns a no-op AIProvider. The factory is registered under the
// given name, overriding any built-in factory. The registry retains the
// provided configRepo so resolveProviderCredentials (which calls
// ProviderRegistry.ListConfigs) still works against the seeded DB.
func newCapturingRegistry(t *testing.T, name string, configRepo *repository.ProviderConfigRepo) (*provider.Registry, *capturedOpts) {
	t.Helper()
	cap := &capturedOpts{}
	reg := provider.NewRegistry(configRepo)
	reg.Register(name, func(tools []provider.ToolDefinition, opts *provider.QueryOptions) (provider.AIProvider, error) {
		cap.opts = opts
		return &noopAIProvider{}, nil
	})
	return reg, cap
}

// noopAIProvider satisfies provider.AIProvider with empty implementations so
// bootAgent's tail (agent.NewRuntime + AgentRegistry.Register) can complete
// without a real LLM backend.
type noopAIProvider struct{}

func (n *noopAIProvider) Name() string                   { return "noop" }
func (n *noopAIProvider) Ping(ctx context.Context) error { return nil }
func (n *noopAIProvider) QuerySync(ctx context.Context, prompt string, opts *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	return nil, nil
}
func (n *noopAIProvider) SupportsTools() bool { return false }
func (n *noopAIProvider) Close() error        { return nil }

// newClaudeBootAgentRecord builds a minimal *repository.Agent whose Config JSON
// carries the given permission_mode, with Provider=claude. bootAgent parses
// agentCfg.PermissionMode out of this JSON (engine.go:381), and only the
// ID/Name/Provider/Config fields matter for the opts-construction path under
// test.
func newClaudeBootAgentRecord(permissionMode string) *repository.Agent {
	cfg := map[string]any{}
	if permissionMode != "" {
		cfg["permission_mode"] = permissionMode
	}
	raw, _ := json.Marshal(cfg)
	return &repository.Agent{
		ID:       "agent-claude-test",
		CorpID:   "corp-test",
		Name:     "ClaudeAgent",
		Provider: "langchain",
		Model:    "claude-sonnet-4-5",
		Config:   string(raw),
	}
}

// --- Bug A: PermissionMode wiring ------------------------------------------

// TestBootAgent_PassesResolvedPermissionModeToProvider is the Bug A regression
// guard: bootAgent MUST resolve agentCfg.PermissionMode via
// config.ResolvePermissionMode and write it into opts.PermissionMode, so the
// three canonical DB tiers reach the Claude provider's tier switch correctly.
//
// Before the fix, opts.PermissionMode was left as the zero value "" regardless
// of the DB config, causing the Claude provider to fall through its switch and
// silently use AcceptEdits instead of BypassPermissions for "open" agents.
func TestBootAgent_PassesResolvedPermissionModeToProvider(t *testing.T) {
	cases := []struct {
		name        string
		dbMode      string // value stored in agent_cfg.permission_mode
		wantOptMode string // expected opts.PermissionMode reaching the provider
	}{
		{"open maps to open", config.PermissionModeOpen, config.PermissionModeOpen},
		{"restricted maps to restricted", config.PermissionModeRestricted, config.PermissionModeRestricted},
		{"supervised maps to supervised", config.PermissionModeSupervised, config.PermissionModeSupervised},
		{"empty string defaults to restricted", "", config.PermissionModeRestricted},
		{"legacy default aliases to restricted", config.PermissionModeDefault, config.PermissionModeRestricted},
		{"unknown value defaults to restricted", "yolo", config.PermissionModeRestricted},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := newPartnerTestEngine(t)
			ctx := context.Background()

			// Override the claude provider factory with a capturing one so we
			// can inspect the exact opts bootAgent constructs. The registry
			// keeps a real configRepo so resolveProviderCredentials can read
			// the (empty) provider_configs table without erroring.
			reg, cap := newCapturingRegistry(t, "langchain", repository.NewProviderConfigRepo(eng.GlobalDB))
			eng.ProviderRegistry = reg

			rec := newClaudeBootAgentRecord(tc.dbMode)
			err := eng.bootAgent(ctx, rec)
			require.NoError(t, err, "boot should succeed with the noop capturing provider")

			require.NotNil(t, cap.opts, "capturing factory must have received opts")
			assert.Equal(t, tc.wantOptMode, cap.opts.PermissionMode,
				"opts.PermissionMode must be the resolved tier (Bug A: was zero value \"\")")
		})
	}
}

// --- DSN_47 T4: agent-level model_params.temperature merge -----------------

// TestBootAgent_ModelParamsTemperatureMerge is the DSN_47 T4 guard: an
// explicit agent-level model_params.temperature (including an explicit 0)
// overrides the temperament-derived default at boot; absent model_params keeps
// the temperament value (status-quo regression guard).
func TestBootAgent_ModelParamsTemperatureMerge(t *testing.T) {
	cases := []struct {
		name    string
		cfgJSON string
		want    float64
	}{
		{"explicit temperature overrides temperament default", `{"model_params":{"temperature":0.85}}`, 0.85},
		{"no model_params falls back to temperament lively 0.9", `{"personality":{"temperament":"lively"}}`, 0.9},
		{"explicit zero temperature is preserved", `{"model_params":{"temperature":0}}`, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := newPartnerTestEngine(t)
			reg, cap := newCapturingRegistry(t, "langchain", repository.NewProviderConfigRepo(eng.GlobalDB))
			eng.ProviderRegistry = reg

			rec := &repository.Agent{
				ID:       "agent-t4-test",
				CorpID:   "corp-test",
				Name:     "T4Agent",
				Provider: "langchain",
				Model:    "claude-sonnet-4-5",
				Config:   tc.cfgJSON,
			}
			err := eng.bootAgent(context.Background(), rec)
			require.NoError(t, err, "boot should succeed with the noop capturing provider")

			require.NotNil(t, cap.opts, "capturing factory must have received opts")
			assert.Equal(t, tc.want, cap.opts.Temperature)
		})
	}
}
