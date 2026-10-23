package main

// Cobra command-level tests for cmd/corpit (init / status / start / stop /
// restart / root assembly). The package-level command objects are unexported,
// so these are internal tests executing the real RunE functions against an
// isolated CORPIT_HOME. Commands that would fork a real daemon or boot the
// full engine are exercised through their early-exit branches (parameter
// validation, "already running", "no corp found", unwritable home) instead of
// actually starting servers. All new top-level identifiers are "cm"-prefixed.

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// cmResetFlagVars restores the package-level flag targets to a neutral state
// so flag parsing in one test cannot leak into another. startAddr is emptied
// on purpose: an empty address makes findServerPID skip the lsof port probe
// entirely, which keeps PID-file-driven tests hermetic and fast.
func cmResetFlagVars() {
	initName, initMission, initProvider, initTemplate = "", "", "", ""
	startAddr, startForeground = "", false
	cfgFile = config.DefaultConfigPath()
}

// cmExec resets flag state, captures stdout, and executes c with args.
func cmExec(t *testing.T, c *cobra.Command, args ...string) (string, error) {
	t.Helper()
	return cmExecCfg(t, c, "", args...)
}

// cmExecCfg is cmExec with an explicit config file injected into the
// package-level cfgFile (the --config flag lives on rootCmd and cannot be
// parsed when a subcommand is executed standalone).
func cmExecCfg(t *testing.T, c *cobra.Command, cfg string, args ...string) (string, error) {
	t.Helper()
	cmResetFlagVars()
	if cfg != "" {
		cfgFile = cfg
	}
	var err error
	out := cmCaptureStdout(t, func() {
		c.SetArgs(args)
		err = c.Execute()
	})
	return out, err
}

// cmEnsureRootWired attaches the subcommands to rootCmd exactly like main()
// does (main itself is not executed inside the test binary). Idempotent so
// repeated invocations cannot double-register commands. Note: rootCmd.Find
// cannot be used to probe for "init" — with zero subcommands registered Find
// falls back to legacy-args mode and reports no error — so the command count
// is checked instead.
func cmEnsureRootWired() {
	if len(rootCmd.Commands()) == 0 {
		rootCmd.AddCommand(initCmd, statusCmd, startCmd, stopCmd, restartCmd, templatesCmd)
	}
}

// --- init -----------------------------------------------------------------

func TestCmInitCmd_NameRequired(t *testing.T) {
	cmTempHome(t)

	out, err := cmExec(t, initCmd, "init")
	require.Error(t, err, "init without --name must fail")
	assert.Contains(t, err.Error(), "--name is required")
	assert.NotContains(t, out, "initialized successfully")
}

func TestCmInitCmd_Full(t *testing.T) {
	home := cmTempHome(t)

	out, err := cmExec(t, initCmd, "init", "--name", "Acme", "--mission", "Ship great products")
	require.NoError(t, err)
	assert.Contains(t, out, "Corp 'Acme' initialized successfully")
	assert.Contains(t, out, "corpit start")

	// Side effects: global DB, per-corp DB, and the corp directory tree.
	assert.FileExists(t, filepath.Join(home, "corpit.db"), "global DB must be created")
	assert.FileExists(t, config.CorpDBPath("Acme"), "per-corp DB must be created")
	assert.DirExists(t, filepath.Join(config.CorpsDir(), "Acme"), "corp dir must be created")

	// Running init again must be idempotent: it reports the existing corp
	// instead of seeding a second one.
	out2, err2 := cmExec(t, initCmd, "init", "--name", "Other")
	require.NoError(t, err2, "second init must not error")
	assert.Contains(t, out2, "already exists")
	assert.Contains(t, out2, "Acme", "the existing corp is reported, not the new name")

	// status on the freshly seeded corp must show it with its agents.
	out3, err3 := cmExec(t, statusCmd, "status")
	require.NoError(t, err3)
	assert.Contains(t, out3, "Corp: Acme")
	assert.Contains(t, out3, "Mission: Ship great products")
	assert.Contains(t, out3, "Agents (4):")
	assert.Contains(t, out3, "Alice Chen")
}

func TestCmInitCmd_HomeUnwritable(t *testing.T) {
	cmUnwritableHome(t)

	_, err := cmExec(t, initCmd, "init", "--name", "Acme")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create home dir")
}

func TestCmInitCmd_CorpsDirBlocked(t *testing.T) {
	home := cmTempHome(t)
	// <home>/corps exists as a regular file: EnsureHomeDir succeeds, but
	// EnsureCorpsDir's MkdirAll fails.
	require.NoError(t, os.MkdirAll(home, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(home, "corps"), []byte("x"), 0o644))

	_, err := cmExec(t, initCmd, "init", "--name", "Acme")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create corps dir")
}

func TestCmInitCmd_GlobalDBUnopenable(t *testing.T) {
	home := cmTempHome(t)
	// A config file pointing storage.db_path at an impossible location makes
	// the global DB open fail while the home dir itself stays valid.
	cfgPath := filepath.Join(home, "corp-bad.yaml")
	cfgYaml := "storage:\n  db_path: /dev/null/no-such-dir/corpit.db\n"
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfgYaml), 0o644))

	_, err := cmExecCfg(t, initCmd, cfgPath, "init", "--name", "Acme")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "open global database")
}

func TestCmInitCmd_CorpDBUnopenable(t *testing.T) {
	home := cmTempHome(t)
	// The per-corp dir exists as a file, so opening <corps>/Acme/corp.db
	// fails only after the global DB was set up fine.
	require.NoError(t, os.MkdirAll(filepath.Join(home, "corps"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(home, "corps", "Acme"), []byte("x"), 0o644))

	_, err := cmExec(t, initCmd, "init", "--name", "Acme")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "open corp database")
}

func TestCmInitCmd_ProviderFlag_Invalid(t *testing.T) {
	cmTempHome(t)

	_, err := cmExec(t, initCmd, "init", "--name", "Acme", "--provider", "bogus")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "setup provider")
	assert.Contains(t, err.Error(), "unsupported provider")
}

func TestCmInitCmd_ProviderFlag_SkipEmptyKey(t *testing.T) {
	home := cmTempHome(t)
	// Piped stdin: partner line (default anthropic) followed by an empty
	// API key line — the interactive provider setup skips and the rest of
	// init completes normally.
	cmWithStdin(t, "anthropic\n\n")

	out, err := cmExec(t, initCmd, "init", "--name", "Acme", "--provider", "langchain")
	require.NoError(t, err)
	assert.Contains(t, out, "initialized successfully")
	assert.Contains(t, out, "Skipped (no API key provided)")
	// The init flow itself must still have generated the encryption keypair.
	assert.FileExists(t, filepath.Join(home, "corpit.db"))
}

func TestCmBadConfigFallsBackToDefaults(t *testing.T) {
	home := cmTempHome(t)
	// A config whose values cannot be unmarshalled into the Config struct
	// makes config.Load fail; every command must then fall back to defaults
	// (which keep pointing at CORPIT_HOME) instead of crashing.
	cfgPath := filepath.Join(home, "corp-invalid.yaml")
	require.NoError(t, os.WriteFile(cfgPath, []byte("storage: 123\n"), 0o644))

	out, err := cmExecCfg(t, initCmd, cfgPath, "init", "--name", "Acme")
	require.NoError(t, err, "init must fall back to default config on a broken file")
	assert.Contains(t, out, "initialized successfully")
	assert.FileExists(t, filepath.Join(home, "corpit.db"),
		"default storage path under CORPIT_HOME must be used")

	out, err = cmExecCfg(t, statusCmd, cfgPath, "status")
	require.NoError(t, err)
	assert.Contains(t, out, "Corp: Acme")

	// start also falls back: it must boot the engine off the default config
	// and only fail at the very last step (the invalid listen address).
	_, err = cmExecCfg(t, startCmd, cfgPath, "start", "--foreground", "--addr", "no-such-listen-address")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "listen")
}

// cmPrepConflictingDB prepares a valid SQLite database at path whose schema
// pretends migrations up to preVersion ran, but whose agents/role_templates
// table already contains the column that the *next* migration tries to ADD
// via ALTER TABLE (which has no IF NOT EXISTS guard) — so the next migration
// run fails with "duplicate column".
func cmPrepConflictingDB(t *testing.T, path, insertVersion, conflictDDL string) {
	t.Helper()
	db, err := storage.Open(path)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS schema_version (
		version INTEGER PRIMARY KEY,
		applied_at DATETIME DEFAULT CURRENT_TIMESTAMP)`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO schema_version (version) VALUES (` + insertVersion + `)`)
	require.NoError(t, err)
	_, err = db.Exec(conflictDDL)
	require.NoError(t, err)
}

// Global migration v2 does ALTER TABLE role_templates ADD COLUMN category —
// pre-create the table WITH that column and version=1 so v2 collides.
const cmConflictGlobalDDL = `CREATE TABLE IF NOT EXISTS role_templates (
	id TEXT PRIMARY KEY, corp_id TEXT, name TEXT, display_name TEXT,
	level TEXT, default_provider TEXT, default_model TEXT, personality TEXT,
	skills TEXT, system_prompt_template TEXT, category TEXT, max_count INTEGER,
	created_at DATETIME)`

// Corp migration v6 does ALTER TABLE agents ADD COLUMN participation_config —
// pre-create the table WITH that column and version=5 so v6 collides.
const cmConflictCorpDDL = `CREATE TABLE IF NOT EXISTS agents (
	id TEXT PRIMARY KEY, participation_config TEXT)`

func TestCmInitCmd_MigrateGlobalFails(t *testing.T) {
	home := cmTempHome(t)
	cmPrepConflictingDB(t, filepath.Join(home, "corpit.db"), "1", cmConflictGlobalDDL)

	_, err := cmExec(t, initCmd, "init", "--name", "Acme")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "migrate global db")
}

func TestCmInitCmd_MigrateCorpFails(t *testing.T) {
	home := cmTempHome(t)
	require.NoError(t, os.MkdirAll(filepath.Join(home, "corps", "Acme"), 0o755))
	cmPrepConflictingDB(t, config.CorpDBPath("Acme"), "5", cmConflictCorpDDL)

	_, err := cmExec(t, initCmd, "init", "--name", "Acme")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "migrate corp db")
}

// cmLockGlobalDB fully migrates the global DB, optionally seeds an encryption
// key, then holds an EXCLUSIVE write lock on it from a second connection for
// the duration of the test. Under WAL, readers still succeed, so a command
// gets all the way to its first write — which then blocks until the 5s
// busy_timeout expires and fails.
func cmLockGlobalDB(t *testing.T, seedEncKey bool) {
	t.Helper()
	db, err := storage.Open(filepath.Join(config.HomeDir(), "corpit.db"))
	require.NoError(t, err)
	require.NoError(t, storage.MigrateGlobal(db.DB))
	if seedEncKey {
		require.NoError(t, repository.NewEncryptionKeyRepo(db.DB).Create(
			context.Background(), &repository.EncryptionKey{
				PublicKey: "pub", PrivateKey: "priv",
			}))
	}
	_, err = db.Exec("BEGIN EXCLUSIVE")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = db.Exec("ROLLBACK")
		db.Close()
	})
}

func TestCmInitCmd_EncKeySaveFails(t *testing.T) {
	cmTempHome(t)
	cmLockGlobalDB(t, false) // no key yet: init must generate one and fail to save it

	_, err := cmExec(t, initCmd, "init", "--name", "Acme")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "save encryption keypair")
}

func TestCmInitCmd_SeedFails(t *testing.T) {
	cmTempHome(t)
	// Key already present (skips the keypair path), corp DB migrates fine —
	// the failure lands on the first global write inside SeedCorpFromWizard.
	cmLockGlobalDB(t, true)

	_, err := cmExec(t, initCmd, "init", "--name", "Acme")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "seed corp")
}

func TestCmStartCmd_Foreground_MigrateGlobalFails(t *testing.T) {
	home := cmTempHome(t)
	cmPrepConflictingDB(t, filepath.Join(home, "corpit.db"), "1", cmConflictGlobalDDL)

	_, err := cmExec(t, startCmd, "start", "--foreground", "--addr", ":0")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "migrate global db")
}

// cmSeedCorpRecordOnly inserts a corp row into the global DB (and migrates
// it) without running the full engine seed — used when the corp DB is meant
// to be in a broken state that the seed would never produce.
func cmSeedCorpRecordOnly(t *testing.T, name string) {
	t.Helper()
	db, err := storage.Open(filepath.Join(config.HomeDir(), "corpit.db"))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, storage.MigrateGlobal(db.DB))
	require.NoError(t, repository.NewCorpRepo(db.DB).Create(
		context.Background(), &repository.Corp{Name: name, Mission: "test"}))
}

func TestCmStartCmd_Foreground_MigrateCorpFails(t *testing.T) {
	cmTempHome(t)
	cmSeedCorpRecordOnly(t, "Acme")
	// The corp DB is in a conflicting state: global checks pass, the corp
	// migration collides on the pre-existing column.
	cmPrepConflictingDB(t, config.CorpDBPath("Acme"), "5", cmConflictCorpDDL)

	_, err := cmExec(t, startCmd, "start", "--foreground", "--addr", ":0")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "migrate corp db")
}

func TestCmInitCmd_DefaultMission(t *testing.T) {
	cmTempHome(t)

	out, err := cmExec(t, initCmd, "init", "--name", "Bare")
	require.NoError(t, err)
	assert.Contains(t, out, "initialized successfully")

	// No --mission given: the default Chinese mission statement is used.
	outStatus, err := cmExec(t, statusCmd, "status")
	require.NoError(t, err)
	assert.Contains(t, outStatus, "Mission: 以 AI 驱动的精英团队，高效交付卓越的软件产品")
}

// --- status ---------------------------------------------------------------

func TestCmStatusCmd_NoCorp(t *testing.T) {
	cmTempHome(t)

	out, err := cmExec(t, statusCmd, "status")
	require.NoError(t, err, "status without a corp is not an error")
	assert.Contains(t, out, "No corp found")
	assert.Contains(t, out, "corpit init")
}

func TestCmStatusCmd_GlobalDBUnopenable(t *testing.T) {
	cmUnwritableHome(t)

	_, err := cmExec(t, statusCmd, "status")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "open global database")
}

// cmSeedCorp runs a full init for the given name under the current home.
func cmSeedCorp(t *testing.T, name string) {
	t.Helper()
	out, err := cmExec(t, initCmd, "init", "--name", name)
	require.NoError(t, err, "seeding corp failed: %v; output: %s", err, out)
}

// cmBlockCorpDir replaces the corp's directory entry with a regular file so
// any attempt to open <corps>/<name>/corp.db fails.
func cmBlockCorpDir(t *testing.T, name string) {
	t.Helper()
	require.NoError(t, os.RemoveAll(config.CorpDir(name)))
	require.NoError(t, os.WriteFile(config.CorpDir(name), []byte("blocked"), 0o644))
}

func TestCmStatusCmd_CorpDBUnopenable(t *testing.T) {
	cmTempHome(t)
	cmSeedCorp(t, "Acme")
	cmBlockCorpDir(t, "Acme")

	_, err := cmExec(t, statusCmd, "status")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "open corp database")
}

func TestCmStatusCmd_CorpDBMissingTables(t *testing.T) {
	cmTempHome(t)
	cmSeedCorp(t, "Acme")
	// Replace the corp DB with an empty file: it opens fine but has no
	// tables, so the agent listing fails.
	require.NoError(t, os.WriteFile(config.CorpDBPath("Acme"), nil, 0o644))

	_, err := cmExec(t, statusCmd, "status")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "list agents")
}

// --- start ----------------------------------------------------------------

func TestCmStartCmd_Foreground_NoCorp(t *testing.T) {
	cmTempHome(t)

	// Foreground mode with no seeded corp must exit gracefully before any
	// engine or HTTP server is constructed.
	out, err := cmExec(t, startCmd, "start", "--foreground", "--addr", ":0")
	require.NoError(t, err)
	assert.Contains(t, out, "No corp found")
	assert.Contains(t, out, "corpit init")
}

func TestCmStartCmd_Foreground_UnopenableDB(t *testing.T) {
	cmUnwritableHome(t)

	// Foreground mode must abort with a clear error when the global database
	// cannot even be created under the (broken) home dir.
	_, err := cmExec(t, startCmd, "start", "--foreground")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "open global database")
}

func TestCmStartCmd_Foreground_ListenFailure(t *testing.T) {
	cmTempHome(t)

	// Seed a corp so the foreground path gets past the corp checks and boots
	// engine + MCP server + API server.
	out, err := cmExec(t, initCmd, "init", "--name", "Acme")
	require.NoError(t, err)
	require.Contains(t, out, "initialized successfully")

	// An unparseable listen address makes the fiber listener fail at once, so
	// the full RunE path (engine boot, MCP wiring, logger init) is exercised
	// and then unwound by the deferred Stop calls without serving traffic.
	_, err = cmExec(t, startCmd, "start", "--foreground", "--addr", "no-such-listen-address")
	require.Error(t, err, "an invalid listen address must fail server startup")
}

func TestCmStartCmd_Foreground_CorpDBUnopenable(t *testing.T) {
	cmTempHome(t)
	cmSeedCorp(t, "Acme")
	cmBlockCorpDir(t, "Acme")

	_, err := cmExec(t, startCmd, "start", "--foreground", "--addr", ":0")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "open corp database")
}

func TestCmStartCmd_Foreground_GracefulShutdown(t *testing.T) {
	cmTempHome(t)
	cmSeedCorp(t, "Acme")

	port := cmFreePort(t)
	// Deliver SIGTERM shortly after the server begins serving; the signal
	// handler installed by start --foreground must stop the HTTP server so
	// Execute returns cleanly. (Only one signal is sent — a second would
	// trigger the handler's forced os.Exit(1) path, which must never fire
	// in a test.)
	go func() {
		time.Sleep(1 * time.Second)
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
	}()

	out, err := cmExec(t, startCmd, "start", "--foreground", "--addr", "127.0.0.1:"+port)
	require.NoError(t, err, "graceful shutdown must let start exit cleanly; output: %s", out)

	// The deferred removePIDFile ran on the way out.
	_, statErr := os.Stat(config.PIDFilePath())
	assert.True(t, os.IsNotExist(statErr), "PID file must be cleaned up on shutdown")
}

func TestCmStartCmd_Foreground_BrokenMemoryDB(t *testing.T) {
	cmTempHome(t)
	cmSeedCorp(t, "Acme")
	// LadyM memory-engine construction is fail-fast by design (DSN_38): a
	// corrupted ladym.db must abort engine startup with an actionable error
	// instead of silently degrading.
	require.NoError(t, os.WriteFile(config.LadyMDBPath("Acme"), []byte("not a sqlite database"), 0o644))

	_, err := cmExec(t, startCmd, "start", "--foreground", "--addr", ":0")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "start engine")
}

func TestCmStartCmd_AlreadyRunning(t *testing.T) {
	cmTempHome(t)
	// The test process impersonates a running daemon via the PID file; the
	// non-foreground start path must then refuse to spawn another one.
	cmWritePIDFileAt(t, "", os.Getpid())

	out, err := cmExec(t, startCmd, "start")
	require.NoError(t, err)
	assert.Contains(t, out, "already running")
	assert.Contains(t, out, "corpit stop")
	// No serve.log may have been created: daemonize must have bailed out
	// before forking anything.
	_, statErr := os.Stat(filepath.Join(config.HomeDir(), "serve.log"))
	assert.True(t, os.IsNotExist(statErr), "no background process may be spawned")
}

// --- stop / restart --------------------------------------------------------

func TestCmStopCmd_NoServer(t *testing.T) {
	cmTempHome(t)

	out, err := cmExec(t, stopCmd, "stop")
	require.NoError(t, err)
	assert.Contains(t, out, "No running server found.")
}

func TestCmRestartCmd_HomeUnwritable(t *testing.T) {
	cmUnwritableHome(t)

	// stopServer succeeds (nothing to stop), then daemonize must fail while
	// ensuring the home dir — restart propagates that error instead of
	// silently forking a background process.
	_, err := cmExec(t, restartCmd, "restart")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ensure home dir")
}

// --- root assembly ---------------------------------------------------------

func TestCmRootCmd_HelpListsSubcommands(t *testing.T) {
	cmTempHome(t)
	cmEnsureRootWired()

	out, err := cmExec(t, rootCmd)
	require.NoError(t, err, "bare `corpit` prints help and exits cleanly")
	assert.Contains(t, out, "Create and run a virtual company powered by AI Agents.")
	for _, sub := range []string{"init", "status", "start", "stop", "restart"} {
		assert.Contains(t, out, sub, "help must list the %q subcommand", sub)
	}
}

func TestCmRootCmd_UnknownCommand(t *testing.T) {
	cmTempHome(t)
	cmEnsureRootWired()

	_, err := cmExec(t, rootCmd, "bogus")
	require.Error(t, err, "unknown subcommands must fail")
	assert.Contains(t, err.Error(), "unknown command")
}
