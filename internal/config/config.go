package config

import (
	"fmt"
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
const (
	// PermissionModeDefault auto-approves edits within CWD (maps to SDK acceptEdits).
	PermissionModeDefault = "default"
	// PermissionModeSupervised requires human approval for every tool-use request.
	PermissionModeSupervised = "supervised"
)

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
}

type PersonalityConfig struct {
	Persona     string `json:"persona"      yaml:"persona"`
	Temperament string `json:"temperament"  yaml:"temperament"`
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
