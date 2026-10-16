package config

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/spf13/viper"
)

// Config is the top-level configuration parsed from corpit.yaml.
// Only infrastructure settings live here; all business configuration
// (corp, departments, agents, providers, permissions, scheduler)
// is stored in the database.
type Config struct {
	Server   ServerConfig   `mapstructure:"server"`
	Storage  StorageConfig  `mapstructure:"storage"`
	Logging  LoggingConfig  `mapstructure:"logging"`
	Frontend FrontendConfig `mapstructure:"frontend"`
	Sandbox  SandboxConfig  `mapstructure:"sandbox"`
	Features FeaturesConfig `mapstructure:"features"`
	Social   SocialConfig   `mapstructure:"social"`
}

// FeaturesConfig carries runtime feature flags that gate progressive
// rollouts (DSN_36 §6.1). All flags default to false (zero value) so an
// absent `features:` section leaves existing behaviour unchanged. Flags
// are intentionally temporary — they are removed once the migration is
// complete (DSN_36 §6.2 step 2.5).
type FeaturesConfig struct {
	// ContextAssemblerEnabled gates the ContextAssembler rollout in the
	// scheduler layer (DSN_36 §6.2 step 1.3). When true, RoomScheduler
	// delegates buildContextPrompt to ctxasm.ContextAssembler.Assemble;
	// when false (default), the legacy inlined prompt builder runs
	// unchanged. The flag is corp-wide because it lives in the top-level
	// configuration file, not in the per-corp database — it is a binary
	// operator toggle, not a user-facing setting.
	ContextAssemblerEnabled bool `mapstructure:"context_assembler_enabled"`

	// ContextBudgetTotal is the total per-turn token budget (in tokens)
	// allocated to the ContextAssembler for History + Memory + Scene +
	// Response segments. When > 0, the assembler builds a real
	// TokenBudget via BuildBudget(total, DefaultBudgetRatio()) and
	// compaction may trigger when history exceeds the History slice.
	// When 0 (default), the budget is set to MaxInt32 which disables
	// compaction — preserving byte-equal output with the legacy prompt
	// builder (DSN_36 §1.5, step 1.5).
	ContextBudgetTotal int `mapstructure:"context_budget_total"`

	// HybridMemorySearch enables RRF hybrid memory retrieval (DSN_42 W3):
	// the LadyM vector leg fused with the SQLite FTS5 keyword leg. Defaults
	// to false — the legacy vector-only Search behaviour is preserved unless
	// explicitly opted in.
	HybridMemorySearch bool `mapstructure:"hybrid_memory_search"`

	// ContextMemoryEnabled gates the per-turn MemorySelector injection
	// (DSN_36 §6.2 step 2.4). When true, getOrCreateContextAssembler
	// wires a memorySelectorImpl into the ContextAssembler so that
	// query-relevant memories are retrieved and injected each turn.
	// When false (default), nilMemorySelector is used and no memory
	// block is injected — preserving byte-equality with Batch 3.
	// Requires ContextAssemblerEnabled to have any effect (the assembler
	// path itself must be active for the selector to be reached).
	ContextMemoryEnabled bool `mapstructure:"context_memory_enabled"`
}

// SandboxConfig holds runtime toggles for the DSN_23/26 sandbox enforcement
// layer. Today the only knob is the emergency-disable escape hatch; the
// sandbox is ON by default so that production wirings (which construct the
// Engine via cmd/corpit) get the PreToolUse hook attached without further
// configuration.
type SandboxConfig struct {
	// EnforcementDisabled is the emergency kill-switch for the sandbox
	// PreToolUse hook. When true, bootAgent skips wiring NewSandboxEnforcer
	// into provider.QueryOptions even when SandboxManager is present. This is
	// intended only for incident response (e.g. a sandbox bug blocking all
	// tool use); the default false keeps the sandbox active in production.
	EnforcementDisabled bool `mapstructure:"enforcement_disabled"`
}

type ServerConfig struct {
	Host string `mapstructure:"host"`
	Port int    `mapstructure:"port"`
}

type StorageConfig struct {
	DBPath       string `mapstructure:"db_path"`       // Global DB path (corps index, templates, provider configs)
	WorkspaceDir string `mapstructure:"workspace_dir"` // Deprecated: use CorpsDir()
}

type LoggingConfig struct {
	Level  string `mapstructure:"level"`
	Format string `mapstructure:"format"`
}

type FrontendConfig struct {
	APIURL string `mapstructure:"api_url"`
}

// SocialConfig configures the DSN_41 Vectra-backed social graph engine.
// Durations are strings (viper/yaml convention); consumers parse them once
// via Resolved(). All fields have defaults so an absent `social:` section
// keeps the engine fully functional with zero configuration.
type SocialConfig struct {
	// DecayRate is the daily decay λ applied to edge weights (DSN_41 B1).
	// Edges with no interactions drift toward the 0.05 baseline.
	DecayRate float64 `mapstructure:"decay_rate"`
	// PublishDebounce coalesces snapshot publications after writes.
	PublishDebounce string `mapstructure:"publish_debounce"`
	// PersistDebounce bounds the crash-loss window for snapshot flushes.
	PersistDebounce string `mapstructure:"persist_debounce"`
	// PersistInterval is the safety-net flush period for dirty graphs.
	PersistInterval string `mapstructure:"persist_interval"`
}

// Resolved returns cfg with defaults substituted for zero values, so that
// manually-constructed Config structs (tests, embedders) behave like
// file-loaded ones without repeating the defaults.
func (c SocialConfig) Resolved() SocialConfig {
	out := c
	if out.DecayRate <= 0 {
		out.DecayRate = 0.02
	}
	if out.PublishDebounce == "" {
		out.PublishDebounce = "100ms"
	}
	if out.PersistDebounce == "" {
		out.PersistDebounce = "3s"
	}
	if out.PersistInterval == "" {
		out.PersistInterval = "60s"
	}
	return out
}

// --- Legacy types retained for JSON serialization in database records ---

type DepartmentConfig struct {
	Name        string        `json:"name"        yaml:"name"`
	Description string        `json:"description" yaml:"description"`
	Agents      []AgentConfig `json:"agents"      yaml:"agents"`
}

// ToolMode controls how Claude CLI built-in tools are exposed.
const (
	// ToolModeRestricted allows only explicitly listed built-in tools (default).
	ToolModeRestricted = "restricted"
	// ToolModeOpen passes no AllowedTools filter, granting access to all provider tools.
	ToolModeOpen = "open"
)

// Agent permission modes control how tool-use requests are authorized.
//
// DSN_26 introduces the three-tier boundary-driven model:
//   - PermissionModeRestricted (default): sandbox in-zone by command risk; out-of-zone asks.
//   - PermissionModeOpen (main): sandbox in-zone fully open; out-of-zone read audit, write asks.
//   - PermissionModeSupervised (niche): CLI per-tool human review + sandbox hook backstop.
//
// The legacy PermissionModeDefault ("default") is retained only as an alias for
// backward compatibility; ResolvePermissionMode maps it (and the empty string)
// to PermissionModeRestricted with a deprecation warning.
const (
	// PermissionModeRestricted is the safe default: sandbox commands classified
	// by risk (rm still blocked in-zone); out-of-zone goes to the ask loop.
	// This is the renamed successor to the legacy "default" value (DSN_26 §4).
	PermissionModeRestricted = "restricted"

	// PermissionModeOpen is the main recommended tier: sandbox in-zone fully
	// open (bypassPermissions); out-of-zone read is audit-only, write/execute
	// goes through the ask loop. Absolute blacklist and work-product-dangerous
	// commands still Ask in every tier (DSN_26 §3.2, §5.2).
	PermissionModeOpen = "open"

	// PermissionModeSupervised keeps the high-security niche tier: CLI
	// per-tool human review (Default mode + CanUseTool) plus the sandbox hook
	// as a boundary backstop (DSN_26 §4).
	PermissionModeSupervised = "supervised"

	// PermissionModeDefault is the legacy alias retained for backward
	// compatibility. ResolvePermissionMode maps it (and the empty string) to
	// PermissionModeRestricted with a deprecation warning. New code should
	// use PermissionModeRestricted directly.
	PermissionModeDefault = "default"
)

// ResolvePermissionMode normalizes an agent's configured permission mode to one
// of the three DSN_26 tiers ("restricted" / "open" / "supervised").
//
// The legacy "default" value and the empty string are aliased to "restricted"
// (behavior-preserving rename of the old "default" tier) and a deprecation
// warning is logged via slog so operators can migrate their configs.
//
// The three canonical tiers are returned as-is. An unknown value is treated as
// "restricted" (safe default) with a warning.
func ResolvePermissionMode(mode string) string {
	switch mode {
	case PermissionModeRestricted, PermissionModeOpen, PermissionModeSupervised:
		return mode
	case PermissionModeDefault, "":
		slog.Warn("permission_mode uses deprecated value; aliasing to restricted",
			"deprecated_value", mode,
			"resolved_value", PermissionModeRestricted,
			"hint", "update config to \"restricted\" (DSN_26)",
		)
		return PermissionModeRestricted
	default:
		slog.Warn("permission_mode has unknown value; defaulting to restricted",
			"unknown_value", mode,
			"resolved_value", PermissionModeRestricted,
			"valid_values", []string{PermissionModeRestricted, PermissionModeOpen, PermissionModeSupervised},
		)
		return PermissionModeRestricted
	}
}

// DefaultBuiltinTools are the Claude CLI built-in tools enabled by default in restricted mode.
var DefaultBuiltinTools = []string{"Read", "Write", "Edit", "Bash"}

type AgentConfig struct {
	Name                 string            `json:"name"                  yaml:"name"`
	Role                 string            `json:"role"                  yaml:"role"`
	Level                string            `json:"level"                 yaml:"level"`
	ReportsTo            string            `json:"reports_to"            yaml:"reports_to"`
	Provider             string            `json:"provider"              yaml:"provider"`
	Model                string            `json:"model"                 yaml:"model"`
	Personality          PersonalityConfig `json:"personality"           yaml:"personality"`
	AllowedTools         []string          `json:"allowed_tools"         yaml:"allowed_tools"`
	MaxTurns             int               `json:"max_turns"             yaml:"max_turns"`
	ExternalSkills       []string          `json:"external_skills"       yaml:"external_skills"`
	ToolMode             string            `json:"tool_mode"             yaml:"tool_mode"`
	DisabledBuiltinTools []string          `json:"disabled_builtin_tools" yaml:"disabled_builtin_tools"`
	PermissionMode       string            `json:"permission_mode"        yaml:"permission_mode"`
	// WorkspaceScope narrows this agent's working directory (CWD) to a
	// subpath of the corp workspace, e.g. "src" pins the agent to
	// <corp>/workspace/src. The empty string and "corp" keep the default
	// corp-wide shared workspace. An agent-level value overrides the
	// corp-level default (CorpWorkspaceConfig.Scope). Resolution rejects
	// absolute paths, ".." elements and symlink escapes (see
	// WorkspaceManager.ResolveWorkingDir) — an invalid value fails agent
	// boot rather than silently widening access.
	WorkspaceScope string `json:"workspace_scope"     yaml:"workspace_scope"`
	// Aliases are optional @mention aliases for this agent (DSN_31 §3.5.2).
	// Each entry is matched case-insensitively and must be unique across the
	// corp to fire. Omit for the default (no aliases).
	Aliases []string `json:"aliases" yaml:"aliases"`

	// MCPServices is the agent's explicit MCP service whitelist (service
	// names from the corp mcp_services registry). Only consulted when
	// AllowAllMCP is explicitly false (DSN_40 §4.2).
	MCPServices []string `json:"mcp_services,omitempty" yaml:"mcp_services,omitempty"`
	// AllowAllMCP gates the MCP assembly mode: nil or true → the agent may
	// use every enabled MCP service (the default, per DSN_40's "MCP 默认全员
	// 可用"); explicit false → only MCPServices entries. Pointer so the
	// absent field keeps the default-on semantics.
	AllowAllMCP *bool `json:"allow_all_mcp,omitempty" yaml:"allow_all_mcp,omitempty"`
	// ModelParams carries agent-level model sampling overrides (DSN_47 §3.2).
	// Absent → all params fall back to their engine-derived defaults
	// (temperature comes from the temperament mapping).
	ModelParams *ModelParamsConfig `json:"model_params,omitempty" yaml:"model_params,omitempty"`
}

// ModelParamsConfig wraps per-agent model sampling overrides. Pointer fields
// distinguish "explicitly set" from "absent"; clearing the UI field removes
// the key, restoring the temperament-derived default. The struct itself is
// a pointer so omitempty works (encoding/json omitempty never fires on a
// bare struct value).
type ModelParamsConfig struct {
	Temperature *float64 `json:"temperature,omitempty" yaml:"temperature,omitempty"`
}

type PersonalityConfig struct {
	Persona     string `json:"persona"      yaml:"persona"`
	Temperament string `json:"temperament"  yaml:"temperament"`
}

// WorkspaceScopeCorp is the workspace_scope value meaning "the whole corp
// shared workspace" — the behaviour every Corpit version before
// workspace_scope existed. Together with "" it forms the default.
const WorkspaceScopeCorp = "corp"

// CorpWorkspaceConfig is the corp-level workspace configuration persisted
// in repository.Corp.Config under the "workspace" JSON key:
//
//	{
//	  "memory_engine": { ... },
//	  "workspace": { "scope": "src" }
//	}
//
// Scope is the default working-directory scope for every agent in the corp;
// an agent's own workspace_scope overrides it per agent.
type CorpWorkspaceConfig struct {
	Scope string `json:"scope,omitempty"`
}

// ParseCorpWorkspaceConfig extracts the corp-level workspace configuration
// from a Corp.Config JSON blob. An absent, malformed or empty "workspace"
// section yields the zero value (scope ""), which ResolveWorkingDir treats
// as the corp-wide default.
func ParseCorpWorkspaceConfig(corpConfigJSON string) CorpWorkspaceConfig {
	var wrapper struct {
		Workspace CorpWorkspaceConfig `json:"workspace"`
	}
	_ = json.Unmarshal([]byte(corpConfigJSON), &wrapper)
	return wrapper.Workspace
}

// DefaultConfig returns a Config populated with sensible defaults.
func DefaultConfig() *Config {
	return &Config{
		Server: ServerConfig{
			Host: "0.0.0.0",
			Port: 8080,
		},
		Storage: StorageConfig{
			DBPath:       DefaultDBPath(),
			WorkspaceDir: DefaultWorkspaceDir(),
		},
		Logging: LoggingConfig{
			Level:  "info",
			Format: "json",
		},
		Frontend: FrontendConfig{
			APIURL: "http://localhost:5173",
		},
	}
}

// Load reads configuration from the given file path.
// If path is empty or the file does not exist, defaults are used.
func Load(path string) (*Config, error) {
	v := viper.New()

	// Defaults
	v.SetDefault("server.host", "0.0.0.0")
	v.SetDefault("server.port", 8080)
	v.SetDefault("storage.db_path", DefaultDBPath())
	v.SetDefault("storage.workspace_dir", DefaultWorkspaceDir())
	v.SetDefault("logging.level", "info")
	v.SetDefault("logging.format", "json")
	v.SetDefault("frontend.api_url", "http://localhost:5173")
	v.SetDefault("social.decay_rate", 0.02)
	v.SetDefault("social.publish_debounce", "100ms")
	v.SetDefault("social.persist_debounce", "3s")
	v.SetDefault("social.persist_interval", "60s")

	// Environment variable binding
	v.SetEnvPrefix("CORPIT")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	// Try to read config file, but don't fail if absent
	if path != "" {
		v.SetConfigFile(path)
		_ = v.ReadInConfig() // ignore error — defaults suffice
	}

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("unmarshal config: %w", err)
	}

	return &cfg, nil
}
