//go:build eval

package eval

import (
	"testing"

	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/tests/share"
)

// EvalEnv wraps a full engine environment for eval testing.  It embeds
// share.EngineEnv for the common bootstrap and adds eval-specific
// dependencies (EvalDeps) that metrics use for assertions.
//
// HC1 Compliance: this environment does NOT inject or override the system
// prompt.  share.SetupEngineEnv calls eng.StartWithCorpID which boots each
// agent through the production engine.bootAgent -> PromptBuilder.Build()
// five-layer path.  The eval harness only controls initial context (rooms,
// members) and trigger messages — the prompt is identical to production.
type EvalEnv struct {
	*share.EngineEnv
	Deps *EvalDeps
}

// SetupEvalEnv creates a fully-initialized eval test environment with real
// provider injection.  The provider factory is built from the .env config
// and registered via share.SetupEngineEnv.
//
// HC1: no system prompt injection occurs — the BootstrapOptions struct has
// no SystemPrompt field, and share.SetupEngineEnv boots agents through the
// production path.
//
// DSN_35 refactor: EvalDeps no longer carries repo handles.  Tool-calling
// metrics read trace.RoomsCreated / trace.MembersJoined (captured via the
// EventBus), and the runner accesses any DB it needs directly through
// env.DB (control-flow only, never exposed to metrics).
func SetupEvalEnv(t *testing.T, cfg *EvalConfig) *EvalEnv {
	t.Helper()

	// Resolve the global provider config.  Per-agent overrides are handled
	// by the agent config in seedData (via ProviderName/ProviderModel in
	// BootstrapOptions).  v1 uses a single global provider — per-agent
	// overrides require multi-provider registration which is phase 2 (Q4).
	prov, model, apiKey, baseURL, partner := cfg.ResolveAgentProvider("")

	// Inject API key into process env so provider constructors pick it up
	// via their env-var fallback chain (DSN_35 §5.3).  DSN_46: keyed off
	// langchain + partner (see SetProviderEnvVars).
	SetProviderEnvVars(prov, partner, apiKey, baseURL)

	// Build a standalone provider registry with all built-in providers.
	// This is independent of the engine's registry but contains the same
	// factory (NewLangChainProvider; DSN_46 collapsed the direct providers).
	registry := provider.NewRegistry(nil)

	factory := makeProviderFactory(registry, prov, model, apiKey, baseURL)

	// The tool-result recorder is fed by the mcp bridge aspect, exactly as
	// in scripted mode — real-LLM tool calls flow through the same
	// bridgeHandler, so output-based metrics now observe them too.
	recorder := NewToolResultRecorder()

	env := &EvalEnv{
		EngineEnv: share.SetupEngineEnv(t, share.BootstrapOptions{
			ProviderFactory:    factory,
			ProviderName:       prov,
			ProviderConfigJSON: "{}",
			ProviderModel:      model,
			Partner:            partner,
			EnableMCP:          true,
			ToolObserver:       recorder,
		}),
	}

	// Build EvalDeps for metric evaluation.  Only in-memory lookups are
	// exposed — no DB repos (DSN_35 refactor §4).
	nameToID := make(map[string]string, len(env.Agents))
	for name, agent := range env.Agents {
		nameToID[name] = agent.ID
	}

	env.Deps = &EvalDeps{
		AgentNameToID: nameToID,
		Registry:      env.Engine.AgentRegistry,
		ToolResults:   recorder,
	}

	return env
}
