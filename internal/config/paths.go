package config

import (
	"os"
	"path/filepath"
	"runtime"
)

const appDirName = ".corpit"

// HomeDir returns the Corpit home directory.
// Priority: CORPIT_HOME env var > ~/.corpit/ > ".corpit" in CWD.
func HomeDir() string {
	if env := os.Getenv("CORPIT_HOME"); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return appDirName
	}
	return filepath.Join(home, appDirName)
}

// DefaultConfigPath returns the default config file path (~/.corpit/corp.yaml).
func DefaultConfigPath() string {
	return filepath.Join(HomeDir(), "corp.yaml")
}

// DefaultDBPath returns the default database path (~/.corpit/corpit.db).
func DefaultDBPath() string {
	return filepath.Join(HomeDir(), "corpit.db")
}

// DefaultWorkspaceDir returns the default workspace directory (~/.corpit/workspaces).
// Deprecated: Use CorpsDir() for the new per-corp layout.
func DefaultWorkspaceDir() string {
	return filepath.Join(HomeDir(), "workspaces")
}

// CorpsDir returns the root directory for all corp folders (~/.corpit/corps).
func CorpsDir() string {
	return filepath.Join(HomeDir(), "corps")
}

// CorpDir returns the directory for a specific corp (~/.corpit/corps/{corpName}).
func CorpDir(corpName string) string {
	return filepath.Join(CorpsDir(), corpName)
}

// AgentsDir returns the agents directory for a specific corp
// (~/.corpit/corps/{corpName}/agents/).
func AgentsDir(corpName string) string {
	return filepath.Join(CorpDir(corpName), "agents")
}

// AgentDir returns the directory for a specific agent within a corp
// (~/.corpit/corps/{corpName}/agents/{agentName}).
func AgentDir(corpName, agentName string) string {
	return filepath.Join(AgentsDir(corpName), agentName)
}

// CorpWorkspaceDir returns the shared workspace directory for a corp
// (~/.corpit/corps/{corpName}/workspace/).
// This is the sandbox environment where agents create projects and files.
func CorpWorkspaceDir(corpName string) string {
	return filepath.Join(CorpDir(corpName), "workspace")
}

// EnsureHomeDir creates the ~/.corpit/ directory if it does not exist.
func EnsureHomeDir() error {
	return os.MkdirAll(HomeDir(), 0o755)
}

// CorpLogDir returns the logs directory for a specific corp (~/.corpit/corps/{corpName}/logs).
func CorpLogDir(corpName string) string {
	return filepath.Join(CorpDir(corpName), "logs")
}

// CorpDBPath returns the database path for a specific corp (~/.corpit/corps/{corpName}/corp.db).
func CorpDBPath(corpName string) string {
	return filepath.Join(CorpDir(corpName), "corp.db")
}

// ChromemDir returns the chromem-go vector index directory for a corp
// (~/.corpit/corps/{corpName}/chromem). Used by ChromemEngine for persistent
// vector storage. The directory is created lazily by the engine.
//
// Accepts corpName OR corpID — Engine.StartWithCorpID prefers corpName to keep
// the on-disk layout human-readable, but either stable identifier works
// because the directory is opaque to anyone but ChromemEngine.
func ChromemDir(corpName string) string {
	return filepath.Join(CorpDir(corpName), "chromem")
}

// AgentMemoryDir returns the memory directory for an agent (~/.corpit/corps/{corpName}/agents/{agentName}/memory).
func AgentMemoryDir(corpName, agentName string) string {
	return filepath.Join(AgentDir(corpName, agentName), "memory")
}

// EnsureCorpsDir creates the ~/.corpit/corps/ directory if it does not exist.
func EnsureCorpsDir() error {
	return os.MkdirAll(CorpsDir(), 0o755)
}

// EnsureCorpLogDir creates the logs directory for a specific corp if it does not exist.
func EnsureCorpLogDir(corpName string) error {
	return os.MkdirAll(CorpLogDir(corpName), 0o755)
}

// EnsureCorpDirs creates the standard subdirectories (agents/, workspace/, logs/) for a corp.
func EnsureCorpDirs(corpName string) error {
	for _, dir := range []string{AgentsDir(corpName), CorpWorkspaceDir(corpName), CorpLogDir(corpName)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// PIDFilePath returns the path to the server PID file (~/.corpit/corpit.pid).
func PIDFilePath() string {
	return filepath.Join(HomeDir(), "corpit.pid")
}

// BinDir returns the directory for Corpit-managed binaries (~/.corpit/bin).
// Used for runtime-downloaded tools like uv (DSN_32 §4.3).
func BinDir() string {
	return filepath.Join(HomeDir(), "bin")
}

// uvBinaryName is the uv executable file name on the current OS.
func uvBinaryName() string {
	if runtime.GOOS == "windows" {
		return "uv.exe"
	}
	return "uv"
}

// UvPath returns the full path to the Corpit-managed uv binary
// (~/.corpit/bin/uv on Unix, ~/.corpit/bin/uv.exe on Windows). Used as the
// third-tier fallback when neither an explicit user-configured path nor a
// PATH-discovered uv is available (DSN_32 §4.4.1).
func UvPath() string {
	return filepath.Join(BinDir(), uvBinaryName())
}

// PyscriptsDir returns the directory holding pre-registered Python scripts
// consumed by the corpit_run_python_script MCP tool (DSN_32 §4.2.3).
//
// During development this is a path relative to the process working directory
// (internal/mcp/pyscripts); production deployments may switch to go:embed in a
// future iteration without changing call sites.
func PyscriptsDir() string {
	return filepath.Join("internal", "mcp", "pyscripts")
}

// CorpUvEnvDir returns the uv-managed persistent Python environment directory
// for a specific corp (~/.corpit/corps/{corpName}/uv-env/).
//
// This directory hosts a uv-created virtual environment that the Corp operator
// can manage (install/uninstall packages) via the management API. It follows
// the DSN_15 per-corp isolation principle: each corp gets its own isolated
// package set, and deleting a corp cleans up its environment.
func CorpUvEnvDir(corpName string) string {
	return filepath.Join(CorpDir(corpName), "uv-env")
}

// CorpUvEnvPython returns the path to the Python interpreter inside the corp's
// persistent uv environment. Used as the --python argument for uv pip commands
// (DSN_32 §4.4.3).
//
// Layout differs by OS:
//
//	Unix-like:  {env}/bin/python
//	Windows:    {env}\Scripts\python.exe
func CorpUvEnvPython(corpName string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(CorpUvEnvDir(corpName), "Scripts", "python.exe")
	}
	return filepath.Join(CorpUvEnvDir(corpName), "bin", "python")
}
