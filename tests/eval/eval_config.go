//go:build eval

package eval

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ProjAnvil/Corpit/internal/provider"
)

// defaultSettleDelay is the default quiet period waitForAgentActivity waits
// after the last DB activity before considering the agent turn finished.
// 20s suits modern fast models (sub-10s generation) and is backstopped by
// the in-flight status check, which keeps the runner waiting while any
// agent is Thinking/Speaking/Working regardless of the quiet window.
// Slow models (the old DeepSeek 12-22s generation window) need more:
// set EVAL_SETTLE_DELAY=45s there — the quiet period MUST exceed the
// model's max generation time or in-flight calls get cancelled (ctx
// canceled) producing false FAILs.
const defaultSettleDelay = 20 * time.Second

// EvalConfig holds all configuration read from the .env file.
type EvalConfig struct {
	// Global toggle — suite is SKIP'd unless this is "true".
	Enabled bool

	// Global default provider applied to all agents without per-agent override.
	// DSN_46: langchain is the only production provider; the old direct
	// names (openai/gemini/ollama) are auto-migrated to langchain at load
	// time — see migrateDirectProvider.
	Provider string
	Model    string
	APIKey   string
	BaseURL  string
	// Partner is the langchain partner backend
	// (anthropic/openai/ollama/gemini).  Required — langchain is the only
	// provider since DSN_46.
	Partner string

	// Per-agent overrides keyed by uppercased agent name.
	AgentOverrides map[string]AgentOverride

	// Scenario parameters.
	Repeats       int
	PassThreshold float64
	TurnTimeout   time.Duration
	ReportDir     string
	// TraceDir is where the deepeval-aligned per-repeat trace JSONs are
	// written (corpit.eval.trace/v1) for the python judge layer.  Defaults
	// to <ReportDir>/traces; override via EVAL_TRACE_DIR.
	TraceDir string

	// SettleDelay is the quiet period waitForAgentActivity waits after the
	// last DB activity before considering the agent turn finished.  It is a
	// safety net on top of the in-flight status check (see runner.go
	// anyAgentInFlight).  Default 20s (fast models); slow models need
	// EVAL_SETTLE_DELAY=45s.  See defaultSettleDelay for the full rule.
	SettleDelay time.Duration

	// .env file path (for diagnostics).
	envPath string
}

// AgentOverride holds per-agent provider configuration.
type AgentOverride struct {
	Provider string
	Model    string
	APIKey   string
	BaseURL  string
	// Partner is the langchain partner backend
	// (anthropic/openai/ollama/gemini).
	Partner string
}

// claudeModelWhitelist is retired. It listed the short model aliases
// (sonnet/opus/haiku) that only the Claude CLI resolved through
// ~/.claude/settings.json. DSN_45 removed that CLI engine, so no provider
// accepts aliases any more and validateClaudeModel is a no-op kept only so
// call sites stay unchanged.
//
//lint:ignore U1000 retained for call-site compatibility
var claudeModelWhitelist = map[string]bool{}

// LoadEvalConfig reads the .env file from the repository root and returns
// the parsed configuration.  If the file does not exist, Enabled is false
// and all other fields are zero — the caller should SKIP.
func LoadEvalConfig() (*EvalConfig, error) {
	cfg := &EvalConfig{
		AgentOverrides: make(map[string]AgentOverride),
		Repeats:        5,
		PassThreshold:  0.8,
		TurnTimeout:    180 * time.Second,
		SettleDelay:    defaultSettleDelay,
		ReportDir:      filepath.Join("tests", "eval", "report"),
	}

	envPath := findEnvFile()
	cfg.envPath = envPath
	if envPath == "" {
		// No .env file found — check environment variables as fallback.
		cfg.loadFromEnv()
		cfg.resolveReportDir()
		cfg.resolveTraceDir()
		return cfg, nil
	}

	if err := cfg.loadFromFile(envPath); err != nil {
		return nil, err
	}
	cfg.resolveReportDir()
	cfg.resolveTraceDir()
	return cfg, nil
}

// resolveReportDir converts ReportDir to an absolute path.  If ReportDir is
// already absolute (e.g. from EVAL_REPORT_DIR) it is used as-is.  If it is
// relative (e.g. the default "tests/eval/report") it is resolved relative to
// the repository root, not the test CWD.  This prevents the double-nesting
// bug where reports end up in tests/eval/tests/eval/report/ when go test
// runs from tests/eval/ (DSN_35 Bug #4).
func (c *EvalConfig) resolveReportDir() {
	if c.ReportDir == "" {
		return
	}
	if filepath.IsAbs(c.ReportDir) {
		return
	}
	root := findRepoRoot()
	if root == "" {
		return // can't determine repo root — leave as-is
	}
	c.ReportDir = filepath.Join(root, c.ReportDir)
}

// resolveTraceDir pins TraceDir to an absolute path the same way
// resolveReportDir does; when unset it defaults to <ReportDir>/traces.
func (c *EvalConfig) resolveTraceDir() {
	if c.TraceDir == "" {
		if c.ReportDir == "" {
			return
		}
		c.TraceDir = filepath.Join(c.ReportDir, "traces")
	}
	if filepath.IsAbs(c.TraceDir) {
		return
	}
	root := findRepoRoot()
	if root == "" {
		return
	}
	c.TraceDir = filepath.Join(root, c.TraceDir)
}

// findRepoRoot locates the repository root by walking up from the current
// working directory to the nearest directory containing go.mod.
func findRepoRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// findEnvFile locates the .env file by walking up from the current working
// directory to the repository root (identified by go.mod presence).
func findEnvFile() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		candidate := filepath.Join(dir, ".env")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		// Stop at the repo root (where go.mod lives).
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// loadFromFile parses a .env file into the config.
func (c *EvalConfig) loadFromFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open .env: %w", err)
	}
	defer f.Close()

	kv := make(map[string]string)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// Split on first '='.
		before, after, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key := strings.TrimSpace(before)
		val := strings.TrimSpace(after)
		// Strip surrounding quotes.
		val = strings.Trim(val, `"'`)
		kv[key] = val
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("scan .env: %w", err)
	}

	c.applyValues(kv)
	return nil
}

// loadFromEnv reads EVAL_* variables from the process environment.
func (c *EvalConfig) loadFromEnv() {
	kv := make(map[string]string)
	for _, env := range os.Environ() {
		if strings.HasPrefix(env, "EVAL_") {
			idx := strings.Index(env, "=")
			if idx > 0 {
				kv[env[:idx]] = env[idx+1:]
			}
		}
	}
	c.applyValues(kv)
}

// applyValues populates the config struct from a key-value map.
func (c *EvalConfig) applyValues(kv map[string]string) {
	c.Enabled = kv["EVAL_ENABLED"] == "true"
	c.Provider = kv["EVAL_PROVIDER"]
	c.Model = kv["EVAL_MODEL"]
	c.APIKey = kv["EVAL_API_KEY"]
	c.BaseURL = kv["EVAL_BASE_URL"]
	c.Partner = kv["EVAL_PARTNER"]

	if v := kv["EVAL_REPEATS"]; v != "" {
		if n, err := parseInt(v); err == nil && n > 0 {
			c.Repeats = n
		}
	}
	if v := kv["EVAL_PASS_THRESHOLD"]; v != "" {
		if f, err := parseFloat(v); err == nil && f > 0 && f <= 1 {
			c.PassThreshold = f
		}
	}
	if v := kv["EVAL_TURN_TIMEOUT"]; v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			c.TurnTimeout = d
		}
	}
	if v := kv["EVAL_SETTLE_DELAY"]; v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			c.SettleDelay = d
		}
	}
	if v := kv["EVAL_REPORT_DIR"]; v != "" {
		c.ReportDir = v
	}
	if v := kv["EVAL_TRACE_DIR"]; v != "" {
		c.TraceDir = v
	}

	// Parse per-agent overrides: EVAL_AGENT_{NAME}_{FIELD}
	for key, val := range kv {
		if !strings.HasPrefix(key, "EVAL_AGENT_") {
			continue
		}
		rest := strings.TrimPrefix(key, "EVAL_AGENT_") // e.g. "ALICE_PROVIDER"
		parts := strings.SplitN(rest, "_", 2)
		if len(parts) != 2 {
			continue
		}
		name := parts[0]
		field := parts[1]
		ov := c.AgentOverrides[name]
		switch strings.ToUpper(field) {
		case "PROVIDER":
			ov.Provider = val
		case "MODEL":
			ov.Model = val
		case "API_KEY":
			ov.APIKey = val
		case "BASE_URL":
			ov.BaseURL = val
		case "PARTNER":
			ov.Partner = val
		}
		c.AgentOverrides[name] = ov
	}

	// DSN_46 backward compatibility: the direct openai/gemini/ollama
	// providers were collapsed into langchain partners, so old .env files
	// carrying EVAL_PROVIDER=openai (or per-agent equivalents) are
	// auto-migrated to langchain + partner=<old name>.  The mapping is 1:1
	// and lossless (model/API key/base URL flow through the same opts), and
	// without it the checked-in .env.example default would break outright.
	// New configs should set EVAL_PROVIDER=langchain directly.
	c.Provider, c.Partner = migrateDirectProvider(c.Provider, c.Partner)
	for name, ov := range c.AgentOverrides {
		ov.Provider, ov.Partner = migrateDirectProvider(ov.Provider, ov.Partner)
		c.AgentOverrides[name] = ov
	}
}

// Validate checks the configuration for correctness.  Returns an error if
// the config is enabled but missing required fields or has invalid values.
func (c *EvalConfig) Validate() error {
	if !c.Enabled {
		return nil
	}
	if c.Provider == "" {
		return fmt.Errorf("EVAL_ENABLED=true but EVAL_PROVIDER is not set")
	}
	if c.Model == "" {
		return fmt.Errorf("EVAL_ENABLED=true but EVAL_MODEL is not set")
	}
	// DSN_46: langchain is the only production provider.  The old direct
	// names (openai/gemini/ollama) are auto-migrated at load time, so any
	// other value here is retired (e.g. "claude") or unknown.
	if c.Provider != "langchain" {
		return fmt.Errorf("EVAL_PROVIDER %q is invalid — DSN_46 collapsed the direct providers into langchain partners; use langchain with EVAL_PARTNER (old openai/gemini/ollama values are auto-migrated)", c.Provider)
	}
	if err := validateClaudeModel(c.Provider, c.Model); err != nil {
		return err
	}
	// langchain requires a partner backend (anthropic/openai/ollama/gemini).
	if err := validateLangChainPartner(c.Provider, c.Partner); err != nil {
		return err
	}
	// Validate per-agent overrides.
	for name, ov := range c.AgentOverrides {
		if ov.Provider == "" {
			continue // incomplete override — skip
		}
		if ov.Model != "" {
			if err := validateClaudeModel(ov.Provider, ov.Model); err != nil {
				return fmt.Errorf("agent %s: %w", name, err)
			}
		}
		if err := validateLangChainPartner(ov.Provider, ov.Partner); err != nil {
			return fmt.Errorf("agent %s: %w", name, err)
		}
	}
	return nil
}

// validateClaudeModel is a no-op (DSN_45). The alias whitelist it enforced
// belonged to the removed Claude CLI engine; every surviving provider takes
// a concrete model ID and sends it verbatim.
func validateClaudeModel(_, _ string) error {
	return nil
}

// langchainPartners lists the valid partner backends for the langchain
// provider. Must stay in sync with internal/provider/langchain.go
// (PartnerAnthropic/PartnerOpenAI/PartnerOllama/PartnerGemini).
var langchainPartners = map[string]bool{
	"anthropic": true,
	"openai":    true,
	"ollama":    true,
	"gemini":    true,
}

// validateLangChainPartner returns an error when the provider is langchain but
// no valid partner backend is configured.  This mirrors the footgun warning in
// engine.bootAgent (engine.go:712-721) and the hard error in
// NewLangChainProvider (langchain.go:173-176).
func validateLangChainPartner(prov, partner string) error {
	if prov != "langchain" {
		return nil
	}
	if partner == "" {
		return fmt.Errorf("langchain provider requires EVAL_PARTNER (one of: anthropic, openai, ollama, gemini) — see DSN_35 Bug #3")
	}
	if !langchainPartners[partner] {
		return fmt.Errorf("langchain partner %q is invalid (must be one of: anthropic, openai, ollama, gemini)", partner)
	}
	return nil
}

// SetProviderEnvVars injects the API key (and optional base URL) into the
// process environment so that provider constructors pick them up via their
// env-var fallback chain (DSN_35 §5.3).  This bypasses the encrypted key
// repo used in production.
//
// DSN_46: the direct openai/gemini providers are gone — langchain (with a
// partner backend) is the only registry provider, so only prov=="langchain"
// is served here.  Any other name (e.g. "scripted" in scenario_env.go) is a
// test-facility provider that owns its credentials and never reads these
// env vars — no-op.
func SetProviderEnvVars(prov, partner, apiKey, baseURL string) {
	if apiKey == "" {
		return
	}
	if prov != "langchain" {
		return
	}
	// LangChain's buildPartnerChatModel falls back to LANGCHAIN_API_KEY
	// (langchain.go:244). The factory already injects opts.APIKey
	// directly, so this env var is only a belt-and-suspenders fallback.
	os.Setenv("LANGCHAIN_API_KEY", apiKey)
	// The openai partner reads OPENAI_BASE_URL in its self-registered
	// chatmodels factory (partners/openai/init.go:43), mirroring the OpenAI
	// SDK convention; the other partners take their base URL only via
	// modelconfig options.  opts.BaseURL already flows through
	// makeProviderFactory, so this too is belt-and-suspenders.
	if partner == "openai" && baseURL != "" {
		os.Setenv("OPENAI_BASE_URL", baseURL)
	}
}

// directProviderPartners maps the pre-DSN_46 direct provider names onto the
// langchain partner that absorbed them (the registry now only registers
// langchain).
var directProviderPartners = map[string]string{
	"openai": "openai",
	"gemini": "gemini",
	"ollama": "ollama",
}

// migrateDirectProvider rewrites a pre-DSN_46 direct provider name
// (openai/gemini/ollama) to "langchain", filling the partner from the old
// provider name when unset.  An explicitly configured partner always wins;
// any other provider value passes through unchanged (Validate rejects
// retired/unknown names afterwards).
func migrateDirectProvider(prov, partner string) (string, string) {
	mapped, ok := directProviderPartners[prov]
	if !ok {
		return prov, partner
	}
	if partner == "" {
		partner = mapped
	}
	return "langchain", partner
}

// ResolveAgentProvider returns the effective provider/model/key/baseURL/partner
// for a given agent name, applying per-agent overrides on top of the global
// default.
func (c *EvalConfig) ResolveAgentProvider(agentName string) (prov, model, apiKey, baseURL, partner string) {
	upper := strings.ToUpper(agentName)
	prov = c.Provider
	model = c.Model
	apiKey = c.APIKey
	baseURL = c.BaseURL
	partner = c.Partner

	if ov, ok := c.AgentOverrides[upper]; ok {
		if ov.Provider != "" {
			prov = ov.Provider
		}
		if ov.Model != "" {
			model = ov.Model
		}
		if ov.APIKey != "" {
			apiKey = ov.APIKey
		}
		if ov.BaseURL != "" {
			baseURL = ov.BaseURL
		}
		if ov.Partner != "" {
			partner = ov.Partner
		}
	}
	return
}

// makeProviderFactory returns a ProviderFactory that wraps the built-in
// provider registry's Create method with the given opts.  The factory is
// suitable for passing to share.SetupEngineEnv via BootstrapOptions.
func makeProviderFactory(registry *provider.Registry, prov, model, apiKey, baseURL string) provider.ProviderFactory {
	return func(tools []provider.ToolDefinition, opts *provider.QueryOptions) (provider.AIProvider, error) {
		if opts == nil {
			opts = &provider.QueryOptions{}
		}
		if model != "" {
			opts.Model = model
		}
		if apiKey != "" {
			opts.APIKey = apiKey
		}
		if baseURL != "" {
			opts.BaseURL = baseURL
		}
		opts.Tools = tools
		return registry.Create(prov, tools, opts)
	}
}

// MaskAPIKey returns a masked version of the key for safe logging.
func MaskAPIKey(key string) string {
	if len(key) <= 8 {
		return strings.Repeat("*", len(key))
	}
	return key[:4] + "..." + key[len(key)-4:]
}

// --- minimal parsers (avoid strconv to keep imports lean) ---

func parseInt(s string) (int, error) {
	var n int
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("not a digit: %c", c)
		}
		n = n*10 + int(c-'0')
	}
	return n, nil
}

func parseFloat(s string) (float64, error) {
	var f float64
	var decimal bool
	var div float64 = 1
	for _, c := range s {
		if c == '.' {
			if decimal {
				return 0, fmt.Errorf("multiple decimal points")
			}
			decimal = true
			continue
		}
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("not a digit: %c", c)
		}
		if decimal {
			div *= 10
			f += float64(c-'0') / div
		} else {
			f = f*10 + float64(c-'0')
		}
	}
	return f, nil
}
