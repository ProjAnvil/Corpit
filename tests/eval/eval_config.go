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
// 45s covers the slowest observed LLM generation time (DeepSeek ~22s) with a
// wide margin.  See EVAL_SETTLE_DELAY env var to override.
const defaultSettleDelay = 45 * time.Second

// EvalConfig holds all configuration read from the .env file.
type EvalConfig struct {
	// Global toggle — suite is SKIP'd unless this is "true".
	Enabled bool

	// Global default provider applied to all agents without per-agent override.
	Provider string
	Model    string
	APIKey   string
	BaseURL  string
	// Partner is the langchain partner backend (anthropic/openai/ollama).
	// Required when Provider is "langchain"; ignored by other providers.
	Partner string

	// Per-agent overrides keyed by uppercased agent name.
	AgentOverrides map[string]AgentOverride

	// Scenario parameters.
	Repeats       int
	PassThreshold float64
	TurnTimeout   time.Duration
	ReportDir     string

	// SettleDelay is the quiet period waitForAgentActivity waits after the
	// last DB activity before considering the agent turn finished.  It is a
	// safety net on top of the in-flight status check (see runner.go
	// anyAgentInFlight).  Default 45s covers the slowest observed LLM
	// generation (DeepSeek ~22s); override via EVAL_SETTLE_DELAY.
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
	// Partner is the langchain partner backend; only meaningful when
	// Provider is "langchain".
	Partner string
}

// claudeModelWhitelist lists the allowed model aliases for the claude /
// claude-api providers.  Using concrete model IDs (e.g.
// "claude-sonnet-4-20250514") causes silent endpoint mismatches against
// the GLM proxy (see MEMORY.md).
var claudeModelWhitelist = map[string]bool{
	"sonnet": true,
	"opus":   true,
	"haiku":  true,
}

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
		return cfg, nil
	}

	if err := cfg.loadFromFile(envPath); err != nil {
		return nil, err
	}
	cfg.resolveReportDir()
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
		idx := strings.Index(line, "=")
		if idx < 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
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
	if err := validateClaudeModel(c.Provider, c.Model); err != nil {
		return err
	}
	// langchain requires a partner backend (anthropic/openai/ollama).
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

// validateClaudeModel enforces the model alias whitelist for claude providers.
func validateClaudeModel(prov, model string) error {
	if prov != "claude" && prov != "claude-api" {
		return nil
	}
	if !claudeModelWhitelist[model] {
		return fmt.Errorf("claude provider model must be one of sonnet/opus/haiku (got %q) — see DSN_35 §5.3 / MEMORY.md", model)
	}
	return nil
}

// langchainPartners lists the valid partner backends for the langchain
// provider. Must stay in sync with internal/provider/langchain.go.
var langchainPartners = map[string]bool{
	"anthropic": true,
	"openai":    true,
	"ollama":    true,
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
		return fmt.Errorf("langchain provider requires EVAL_PARTNER (one of: anthropic, openai, ollama) — see DSN_35 Bug #3")
	}
	if !langchainPartners[partner] {
		return fmt.Errorf("langchain partner %q is invalid (must be one of: anthropic, openai, ollama)", partner)
	}
	return nil
}

// SetProviderEnvVars injects the API key (and optional base URL) into the
// process environment so that provider constructors pick them up via their
// env-var fallback chain (DSN_35 §5.3).  This bypasses the encrypted key
// repo used in production.
func SetProviderEnvVars(prov, apiKey, baseURL string) {
	if apiKey == "" {
		return
	}
	switch prov {
	case "claude", "claude-api":
		os.Setenv("ANTHROPIC_API_KEY", apiKey)
	case "openai":
		os.Setenv("OPENAI_API_KEY", apiKey)
		if baseURL != "" {
			os.Setenv("OPENAI_BASE_URL", baseURL)
		}
	case "gemini":
		os.Setenv("GOOGLE_API_KEY", apiKey)
	case "langchain":
		// LangChain's buildPartnerChatModel falls back to LANGCHAIN_API_KEY
		// (langchain.go:198). The factory already injects opts.APIKey
		// directly, so this env var is only a belt-and-suspenders fallback.
		os.Setenv("LANGCHAIN_API_KEY", apiKey)
	}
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
