package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultConfig(t *testing.T) {
	cfg := DefaultConfig()
	require.NotNil(t, cfg)

	assert.Equal(t, "0.0.0.0", cfg.Server.Host)
	assert.Equal(t, 8080, cfg.Server.Port)
	assert.Equal(t, "info", cfg.Logging.Level)
	assert.Equal(t, "json", cfg.Logging.Format)
	assert.Equal(t, "http://localhost:5173", cfg.Frontend.APIURL)
	assert.Contains(t, cfg.Storage.DBPath, "corpit.db")
	assert.Contains(t, cfg.Storage.WorkspaceDir, "workspaces")
}

func TestLoad_EmptyPath(t *testing.T) {
	cfg, err := Load("")
	require.NoError(t, err)
	require.NotNil(t, cfg)

	assert.Equal(t, "0.0.0.0", cfg.Server.Host)
	assert.Equal(t, 8080, cfg.Server.Port)
	assert.Equal(t, "info", cfg.Logging.Level)
	assert.Equal(t, "json", cfg.Logging.Format)
	assert.Equal(t, "http://localhost:5173", cfg.Frontend.APIURL)
}

func TestLoad_NonExistentFile(t *testing.T) {
	cfg, err := Load("/tmp/nonexistent-corpit-config-12345.yaml")
	require.NoError(t, err)
	require.NotNil(t, cfg)

	assert.Equal(t, "0.0.0.0", cfg.Server.Host)
	assert.Equal(t, 8080, cfg.Server.Port)
}

func TestLoad_ValidFile(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "test.yaml")
	content := `
server:
  host: "127.0.0.1"
  port: 9090
storage:
  db_path: "/tmp/test.db"
  workspace_dir: "/tmp/ws"
logging:
  level: "debug"
  format: "text"
frontend:
  api_url: "http://localhost:3000"
`
	require.NoError(t, os.WriteFile(cfgPath, []byte(content), 0o644))

	cfg, err := Load(cfgPath)
	require.NoError(t, err)
	require.NotNil(t, cfg)

	assert.Equal(t, "127.0.0.1", cfg.Server.Host)
	assert.Equal(t, 9090, cfg.Server.Port)
	assert.Equal(t, "/tmp/test.db", cfg.Storage.DBPath)
	assert.Equal(t, "/tmp/ws", cfg.Storage.WorkspaceDir)
	assert.Equal(t, "debug", cfg.Logging.Level)
	assert.Equal(t, "text", cfg.Logging.Format)
	assert.Equal(t, "http://localhost:3000", cfg.Frontend.APIURL)
}

func TestLoad_PartialFile(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "partial.yaml")
	content := `
server:
  port: 3000
`
	require.NoError(t, os.WriteFile(cfgPath, []byte(content), 0o644))

	cfg, err := Load(cfgPath)
	require.NoError(t, err)
	require.NotNil(t, cfg)

	assert.Equal(t, 3000, cfg.Server.Port)
	assert.Equal(t, "0.0.0.0", cfg.Server.Host)
	assert.Equal(t, "info", cfg.Logging.Level)
	assert.Equal(t, "http://localhost:5173", cfg.Frontend.APIURL)
}

func TestLoad_EnvOverride(t *testing.T) {
	t.Setenv("CORPIT_SERVER_PORT", "7777")

	cfg, err := Load("")
	require.NoError(t, err)
	require.NotNil(t, cfg)

	assert.Equal(t, 7777, cfg.Server.Port)
}

func TestConfigStruct_NoFunctionalFields(t *testing.T) {
	cfg := Config{}
	_ = cfg.Server
	_ = cfg.Storage
	_ = cfg.Logging
	_ = cfg.Frontend
}

func TestHomeDir(t *testing.T) {
	t.Setenv("CORPIT_HOME", "")
	home := HomeDir()
	assert.NotEmpty(t, home)
	assert.Contains(t, home, ".corpit")
}

func TestHomeDir_EnvOverride(t *testing.T) {
	want := t.TempDir()
	t.Setenv("CORPIT_HOME", want)
	assert.Equal(t, want, HomeDir())
	assert.True(t, strings.HasSuffix(DefaultConfigPath(), "corp.yaml"))
}

func TestDefaultDBPath(t *testing.T) {
	dbPath := DefaultDBPath()
	assert.Contains(t, dbPath, "corpit.db")
}

func TestDefaultWorkspaceDir(t *testing.T) {
	wsDir := DefaultWorkspaceDir()
	assert.Contains(t, wsDir, "workspaces")
}

func TestEnsureHomeDir(t *testing.T) {
	err := EnsureHomeDir()
	assert.NoError(t, err)
}

// ---------------------------------------------------------------------------
// DSN_26 I1: ResolvePermissionMode — three-tier constants + alias
// ---------------------------------------------------------------------------

func TestResolvePermissionMode_CanonicalTiersReturnedAsIs(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"restricted", "restricted", "restricted"},
		{"open", "open", "open"},
		{"supervised", "supervised", "supervised"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolvePermissionMode(tc.in)
			assert.Equal(t, tc.want, got, "canonical tier must be returned as-is")
		})
	}
}

func TestResolvePermissionMode_DeprecatedDefaultAliasesToRestricted(t *testing.T) {
	cases := []string{"default", ""}
	for _, in := range cases {
		t.Run("value="+in, func(t *testing.T) {
			got := ResolvePermissionMode(in)
			assert.Equal(t, "restricted", got, "default/empty must alias to restricted")
		})
	}
}

func TestResolvePermissionMode_UnknownDefaultsToRestricted(t *testing.T) {
	got := ResolvePermissionMode("yolo")
	assert.Equal(t, "restricted", got, "unknown value must default to restricted")
}

// Deprecation / unknown-value warnings must be observable. We capture slog
// output via a text handler into a buffer.
func TestResolvePermissionMode_EmitsDeprecationWarning(t *testing.T) {
	var buf strings.Builder
	prev := slog.Default()
	defer slog.SetDefault(prev)
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))

	_ = ResolvePermissionMode("default")

	out := buf.String()
	assert.Contains(t, out, "level=WARN", "deprecation must be a warning")
	assert.Contains(t, out, "deprecated_value=default")
	assert.Contains(t, out, "resolved_value=restricted")
}
