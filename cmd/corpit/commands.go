package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ProjAnvil/Corpit/internal/api"
	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/crypto"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/mcp"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/ProjAnvil/Corpit/internal/templates"
	"github.com/rs/zerolog"
	slogzerolog "github.com/samber/slog-zerolog/v2"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var (
	initName     string
	initMission  string
	initProvider string
	initTemplate string
)

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Initialize a new corp",
	Long: "Create a new AI company. Examples:\n" +
		"  corpit init --name \"Acme AI\" --mission \"Build great products\"\n" +
		"  corpit init --name \"Pixel Forge\" --template game-studio\n\n" +
		"Run 'corpit templates' to see which templates are available.",
	RunE: func(cmd *cobra.Command, args []string) error {
		setupLogger("info", "text")

		if initName == "" {
			return fmt.Errorf("--name is required")
		}

		// Resolve the template before any directory or database is created, so
		// a typo fails cleanly instead of leaving an orphaned corp db behind.
		templateID := strings.TrimSpace(initTemplate)
		if templateID == "" {
			templateID = templates.DefaultID
		}
		tmpl, err := templates.Get(templateID)
		if err != nil {
			return err
		}

		if err := config.EnsureHomeDir(); err != nil {
			return fmt.Errorf("create home dir: %w", err)
		}

		if err := config.EnsureCorpsDir(); err != nil {
			return fmt.Errorf("create corps dir: %w", err)
		}

		cfg, err := config.Load(cfgFile)
		if err != nil {
			cfg = config.DefaultConfig()
		}

		// Open global DB
		globalDB, err := storage.Open(cfg.Storage.DBPath)
		if err != nil {
			return fmt.Errorf("open global database: %w", err)
		}
		defer globalDB.Close()

		if err := storage.MigrateGlobal(globalDB.DB); err != nil {
			return fmt.Errorf("migrate global db: %w", err)
		}

		// Check if corp already exists
		corpRepo := repository.NewCorpRepo(globalDB.DB)
		ctx := context.Background()
		corps, _ := corpRepo.List(ctx)
		if len(corps) > 0 {
			fmt.Printf("⚠️  Corp '%s' already exists (ID: %s)\n", corps[0].Name, corps[0].ID)
			return nil
		}

		mission := initMission
		if mission == "" {
			// Each template carries a mission written for its own line of
			// work, which beats reusing the IT studio's for a game studio.
			mission = tmpl.Mission
		}

		// Auto-discover the Anthropic credential from the local Claude
		// settings file. DSN_45: the CLI is no longer used for inference, but
		// ~/.claude/settings.json remains the most common place users already
		// have an ANTHROPIC_API_KEY, so it is seeded as langchain/anthropic.
		var claudeCfg *config.ClaudeConfig
		if discovered := config.DiscoverClaudeConfig(); discovered != nil {
			claudeCfg = discovered
			fmt.Printf("🔍 Auto-discovered Anthropic credential (API key: %s…)\n", discovered.APIKey[:8])
		}

		// Generate encryption keypair for API key storage
		encKeyRepo := repository.NewEncryptionKeyRepo(globalDB.DB)
		if _, err := encKeyRepo.Get(ctx); err != nil {
			kp, err := crypto.GenerateKeyPair()
			if err != nil {
				return fmt.Errorf("generate encryption keypair: %w", err)
			}
			if err := encKeyRepo.Create(ctx, &repository.EncryptionKey{
				PublicKey:  kp.PublicKeyPEM,
				PrivateKey: kp.PrivateKeyPEM,
			}); err != nil {
				return fmt.Errorf("save encryption keypair: %w", err)
			}
			fmt.Println("🔑 Encryption keypair generated for API key storage")
		}

		// Interactive provider setup (if --provider specified or interactive)
		if initProvider != "" {
			if err := setupProvider(ctx, globalDB.DB, encKeyRepo, initProvider); err != nil {
				return fmt.Errorf("setup provider: %w", err)
			}
		}

		// Open per-corp DB
		corpDBPath := config.CorpDBPath(initName)
		corpDB, err := storage.Open(corpDBPath)
		if err != nil {
			return fmt.Errorf("open corp database: %w", err)
		}
		defer corpDB.Close()

		if err := storage.MigrateCorp(corpDB.DB); err != nil {
			return fmt.Errorf("migrate corp db: %w", err)
		}

		eng := engine.NewEngine(cfg, globalDB.DB, corpDB.DB)
		if err := eng.SeedCorpFromTemplate(ctx, templateID, initName, mission, claudeCfg); err != nil {
			return fmt.Errorf("seed corp: %w", err)
		}

		fmt.Printf("\n✅ Corp '%s' initialized successfully!\n", initName)
		fmt.Printf("   Template: %s · %d departments · %d initial employees\n",
			tmpl.Name, len(tmpl.Departments), len(tmpl.Team))
		fmt.Printf("   Run 'corpit start' to start the web server.\n")
		return nil
	},
}

var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show corp and agent status",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load(cfgFile)
		if err != nil {
			cfg = config.DefaultConfig()
		}

		globalDB, err := storage.Open(cfg.Storage.DBPath)
		if err != nil {
			return fmt.Errorf("open global database: %w", err)
		}
		defer globalDB.Close()

		ctx := context.Background()

		// Load corp info
		corpRepo := repository.NewCorpRepo(globalDB.DB)
		corps, err := corpRepo.List(ctx)
		if err != nil || len(corps) == 0 {
			fmt.Println("No corp found. Run 'corpit init' first.")
			return nil
		}
		corp := corps[0]

		// Open per-corp DB for agent info
		corpDB, err := storage.Open(config.CorpDBPath(corp.Name))
		if err != nil {
			return fmt.Errorf("open corp database: %w", err)
		}
		defer corpDB.Close()

		fmt.Printf("🏢 Corp: %s\n", corp.Name)
		fmt.Printf("   Mission: %s\n", corp.Mission)
		fmt.Printf("   Created: %s\n\n", corp.CreatedAt.Format("2006-01-02 15:04:05"))

		// List agents
		agentRepo := repository.NewAgentRepo(corpDB.DB)
		agents, err := agentRepo.ListByCorpID(ctx, corp.ID)
		if err != nil {
			return fmt.Errorf("list agents: %w", err)
		}

		fmt.Printf("👥 Agents (%d):\n", len(agents))
		for _, a := range agents {
			statusIcon := statusEmoji(a.Status)
			fmt.Printf("   %s %s — %s [%s] (%s)\n", statusIcon, a.Name, a.Role, a.Level, a.Status)
		}

		return nil
	},
}

func statusEmoji(status string) string {
	switch status {
	case "idle":
		return "🟢"
	case "thinking":
		return "🟡"
	case "speaking":
		return "🔵"
	case "offline":
		return "⚫"
	default:
		return "⚪"
	}
}

var (
	startAddr       string
	startForeground bool
)

var startCmd = &cobra.Command{
	Use:   "start",
	Short: "Start the corp engine with the HTTP/WebSocket API server (background daemon)",
	RunE: func(cmd *cobra.Command, args []string) error {
		// If not --foreground, daemonize: re-exec ourselves with --foreground in the background.
		if !startForeground {
			return daemonize()
		}

		// --- foreground mode: actually run the server ---
		cfg, err := config.Load(cfgFile)
		if err != nil {
			cfg = config.DefaultConfig()
		}

		setupLogger(cfg.Logging.Level, cfg.Logging.Format)

		// Write PID file
		if err := writePIDFile(); err != nil {
			slog.Warn("failed to write PID file", "error", err)
		}
		defer removePIDFile()

		// Units join the lifecycle as their resources start. Shutdown walks
		// the same list in reverse, so the HTTP server drains before the
		// engine and the databases close.
		lc := NewLifecycle()
		shutdown := func() {
			if err := lc.Shutdown(context.Background()); err != nil {
				slog.Error("lifecycle shutdown error", "error", err)
			}
		}
		defer shutdown()

		// Open global DB
		globalDB, err := storage.Open(cfg.Storage.DBPath)
		if err != nil {
			return fmt.Errorf("open global database: %w", err)
		}
		lc.Add(stopUnit{name: "global database", stop: func(context.Context) error {
			return globalDB.Close()
		}})

		if err := storage.MigrateGlobal(globalDB.DB); err != nil {
			return fmt.Errorf("migrate global db: %w", err)
		}

		// Get corp name for per-corp DB
		corpRepo := repository.NewCorpRepo(globalDB.DB)
		ctx := context.Background()
		corps, err := corpRepo.List(ctx)
		if err != nil || len(corps) == 0 {
			fmt.Println("No corp found. Run 'corpit init' first.")
			return nil
		}

		corpDBPath := config.CorpDBPath(corps[0].Name)
		corpDB, err := storage.Open(corpDBPath)
		if err != nil {
			return fmt.Errorf("open corp database: %w", err)
		}
		lc.Add(stopUnit{name: "corp database", stop: func(context.Context) error {
			return corpDB.Close()
		}})

		if err := storage.MigrateCorp(corpDB.DB); err != nil {
			return fmt.Errorf("migrate corp db: %w", err)
		}

		eng := engine.NewEngine(cfg, globalDB.DB, corpDB.DB)

		// Create MCP server early so agents get MCP tools during boot
		mcpSrv := mcp.NewServer(eng)
		eng.SetMCPBridge(mcpSrv)

		if err := eng.Start(ctx); err != nil {
			return fmt.Errorf("start engine: %w", err)
		}
		lc.Add(stopUnit{name: "corp engine", stop: func(context.Context) error {
			return eng.Stop()
		}})

		srv := api.NewServer(eng, startAddr, mcpSrv)

		// Initialize MCP logging under corp log dir
		srv.MCPServer().InitLogging(eng.CorpName())

		// Server.Stop drains Fiber and also closes the MCP server.
		lc.Add(stopUnit{name: "HTTP and MCP server", stop: func(context.Context) error {
			return srv.Stop()
		}})

		// Graceful shutdown on SIGINT / SIGTERM
		quit := make(chan os.Signal, 1)
		signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
		go func() {
			sig := <-quit
			slog.Info("received signal, shutting down gracefully…", "signal", sig)
			shutdown()
			// Second signal forces immediate exit
			go func() {
				<-quit
				slog.Warn("forced shutdown")
				os.Exit(1)
			}()
		}()

		slog.Info("corp engine running", "agents", eng.AgentRegistry.Count(), "addr", startAddr)
		return srv.Start()
	},
}

// pruneStats reports what pruneGhostSkills did (DSN_47 §9.3).
type pruneStats struct {
	Scanned    int
	Deleted    int
	GrantsGone int
	DryRun     bool
	// Ghosts lists the skill names whose file_path was missing (identical
	// content in dry-run and real runs) so the CLI can show the operator
	// exactly what was — or would be — removed.
	Ghosts []GhostSkill
}

// GhostSkill identifies one pruned skill row.
type GhostSkill struct {
	Name     string
	FilePath string
}

// pruneGhostSkills hard-deletes source='claude' skill rows whose file_path no
// longer exists on disk, cascading their agent_skills grants, and writes one
// audit_logs row per deleted skill (DSN_47 §5.3.5, decision 9.3). It is
// decoupled from the engine and works on a plain *sql.DB so it is unit-testable
// and reusable from the CLI.
func pruneGhostSkills(db *sql.DB, corpID string, dryRun bool) (pruneStats, error) {
	stats := pruneStats{DryRun: dryRun}

	rows, err := db.Query(`SELECT id, name, COALESCE(file_path, '') FROM skills WHERE source = 'claude'`)
	if err != nil {
		return stats, fmt.Errorf("list claude skills: %w", err)
	}
	defer rows.Close()

	type ghostRow struct {
		ID   string
		Name string
		Path string
	}
	var ghosts []ghostRow
	for rows.Next() {
		var g ghostRow
		if err := rows.Scan(&g.ID, &g.Name, &g.Path); err != nil {
			return stats, fmt.Errorf("scan claude skill: %w", err)
		}
		stats.Scanned++
		// An empty file_path counts as missing too (os.Stat("") fails).
		if _, err := os.Stat(g.Path); err != nil {
			ghosts = append(ghosts, g)
		}
	}
	if err := rows.Err(); err != nil {
		return stats, fmt.Errorf("iterate claude skills: %w", err)
	}

	for _, g := range ghosts {
		if !dryRun {
			res, err := db.Exec(`DELETE FROM agent_skills WHERE skill_id = ?`, g.ID)
			if err != nil {
				return stats, fmt.Errorf("delete grants for skill %s: %w", g.Name, err)
			}
			if n, err := res.RowsAffected(); err == nil {
				stats.GrantsGone += int(n)
			}

			if _, err := db.Exec(`DELETE FROM skills WHERE id = ?`, g.ID); err != nil {
				return stats, fmt.Errorf("delete skill %s: %w", g.Name, err)
			}

			// Column list matches AuditLogRepo.Create
			// (internal/storage/repository/audit_log_repo.go:31-42): no
			// created_at (DEFAULT CURRENT_TIMESTAMP), id via repository.NewID,
			// agent_id NULL (operator action, not an agent action).
			detail, _ := json.Marshal(map[string]string{
				"skill":     g.Name,
				"file_path": g.Path,
				"reason":    "file_missing",
			})
			if _, err := db.Exec(
				`INSERT INTO audit_logs (id, corp_id, agent_id, action, detail) VALUES (?, ?, NULL, 'skill.pruned', ?)`,
				repository.NewID(), corpID, string(detail),
			); err != nil {
				return stats, fmt.Errorf("insert audit log for skill %s: %w", g.Name, err)
			}
		}
		stats.Deleted++
		stats.Ghosts = append(stats.Ghosts, GhostSkill{Name: g.Name, FilePath: g.Path})
	}

	return stats, nil
}

var (
	pruneCorpName string
	pruneDryRun   bool
)

var pruneSkillsCmd = &cobra.Command{
	Use:   "prune-skills",
	Short: "Hard-delete ghost claude-source skill rows whose files vanished (DSN_47)",
	Long: "One-shot cleanup of source='claude' skill rows whose file_path no longer exists on disk " +
		"(DSN_47 §9.3). Deletes the skills row, cascades its agent_skills grants, and writes one " +
		"audit_logs entry per deleted skill. Use --dry-run to preview.",
	RunE: func(cmd *cobra.Command, args []string) error {
		if pruneCorpName == "" {
			return fmt.Errorf("--corp is required")
		}

		cfg, err := config.Load(cfgFile)
		if err != nil {
			cfg = config.DefaultConfig()
		}

		// Open global DB (same sequence as startCmd).
		globalDB, err := storage.Open(cfg.Storage.DBPath)
		if err != nil {
			return fmt.Errorf("open global database: %w", err)
		}
		defer globalDB.Close()

		if err := storage.MigrateGlobal(globalDB.DB); err != nil {
			return fmt.Errorf("migrate global db: %w", err)
		}

		ctx := context.Background()
		corpRepo := repository.NewCorpRepo(globalDB.DB)
		corps, err := corpRepo.List(ctx)
		if err != nil {
			return fmt.Errorf("list corps: %w", err)
		}

		// Unlike startCmd (which takes corps[0]), prune-skills must match the
		// corp by exact name — it is a destructive maintenance operation.
		var corp *repository.Corp
		for i := range corps {
			if corps[i].Name == pruneCorpName {
				corp = corps[i]
				break
			}
		}
		if corp == nil {
			return fmt.Errorf("corp %q not found", pruneCorpName)
		}

		// The corp DB must already exist — storage.Open would silently create
		// an empty one and MigrateCorp would then seed a fresh schema.
		corpDBPath := config.CorpDBPath(corp.Name)
		if _, err := os.Stat(corpDBPath); err != nil {
			return fmt.Errorf("corp database not found: %s", corpDBPath)
		}

		corpDB, err := storage.Open(corpDBPath)
		if err != nil {
			return fmt.Errorf("open corp database: %w", err)
		}
		defer corpDB.Close()

		if err := storage.MigrateCorp(corpDB.DB); err != nil {
			return fmt.Errorf("migrate corp db: %w", err)
		}

		stats, err := pruneGhostSkills(corpDB.DB, corp.ID, pruneDryRun)
		if err != nil {
			return fmt.Errorf("prune ghost skills: %w", err)
		}

		verb := "pruned"
		if pruneDryRun {
			verb = "would prune"
		}
		for _, g := range stats.Ghosts {
			fmt.Printf("🧹 %s: %s (missing path: %s)\n", verb, g.Name, g.FilePath)
		}
		fmt.Printf("\nScanned %d claude-source skills, %s %d (grants removed: %d)",
			stats.Scanned, verb, stats.Deleted, stats.GrantsGone)
		if pruneDryRun {
			fmt.Print(" — dry-run, nothing deleted")
		}
		fmt.Println()
		return nil
	},
}

var stopCmd = &cobra.Command{
	Use:   "stop",
	Short: "Stop the running background server",
	RunE: func(cmd *cobra.Command, args []string) error {
		return stopServer()
	},
}

var restartCmd = &cobra.Command{
	Use:   "restart",
	Short: "Restart the background server (stop then start)",
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := stopServer(); err != nil {
			return err
		}
		return daemonize()
	},
}

// shutdownGracePeriod bounds the wait for a clean SIGTERM exit. In-flight
// task attempts need time to record their interruption before SIGKILL.
var shutdownGracePeriod = 30 * time.Second

// stopServer sends SIGTERM and confirms the daemon released its HTTP
// surface and exited. It prints the same "... ok" interaction as the boot
// checks. The parent cannot observe the child's component teardown, so it
// uses the liveness endpoint and process exit as the observable signals.
func stopServer() error {
	pid, err := findServerPID()
	if err != nil {
		fmt.Println("No running server found.")
		return nil
	}

	proc, err := os.FindProcess(pid)
	if err != nil {
		return fmt.Errorf("find process %d: %w", pid, err)
	}

	// Verify the process is alive
	if err := proc.Signal(syscall.Signal(0)); err != nil {
		removePIDFile()
		fmt.Printf("Process %d already exited (cleaned up).\n", pid)
		return nil
	}

	logPath := filepath.Join(config.HomeDir(), "serve.log")
	fmt.Printf("Stopping server (PID %d)…\n", pid)

	fmt.Printf("Stopping %-24s ... ", "signal")
	if err := proc.Signal(syscall.SIGTERM); err != nil {
		removePIDFile()
		fmt.Println("FAIL")
		fmt.Printf("  reason: %v\n", err)
		fmt.Printf("Failed to signal process %d: %v\n", pid, err)
		return nil
	}
	fmt.Println("ok")

	fmt.Printf("Stopping %-24s ... ", "HTTP server")
	if err := waitForServerStopped(startAddr, shutdownGracePeriod); err != nil {
		fmt.Println("FAIL")
		fmt.Printf("  reason: %v\n", err)
		fmt.Printf("  fix:    inspect %s\n", logPath)
	} else {
		fmt.Println("ok")
	}

	// Poll for exit — proc.Wait() only works for child processes
	fmt.Printf("Stopping %-24s ... ", "process")
	if !waitForExit(proc, shutdownGracePeriod) {
		fmt.Println("FAIL")
		fmt.Printf("  reason: process %d did not exit within %s\n", pid, shutdownGracePeriod)
		fmt.Printf("  fix:    inspect %s before forcing a kill\n", logPath)
		fmt.Println("Process did not exit in time, sending SIGKILL…")
		_ = proc.Signal(syscall.SIGKILL)
		waitForExit(proc, 3*time.Second)
		removePIDFile()
		fmt.Printf("✅ Server (PID %d) killed.\n", pid)
		return nil
	}

	removePIDFile()
	fmt.Println("ok")
	fmt.Printf("✅ Server (PID %d) stopped.\n", pid)
	return nil
}

// waitForExit polls until the process exits or the timeout expires.
func waitForExit(proc *os.Process, timeout time.Duration) bool {
	deadline := time.After(timeout)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if proc.Signal(syscall.Signal(0)) != nil {
				return true
			}
		case <-deadline:
			return false
		}
	}
}

// findServerPID tries PID file first, then falls back to port-based detection.
func findServerPID() (int, error) {
	// 1) PID file
	pidPath := config.PIDFilePath()
	if data, err := os.ReadFile(pidPath); err == nil {
		var pid int
		if _, err := fmt.Sscanf(strings.TrimSpace(string(data)), "%d", &pid); err == nil {
			if p, _ := os.FindProcess(pid); p != nil {
				if p.Signal(syscall.Signal(0)) == nil {
					return pid, nil
				}
			}
		}
		os.Remove(pidPath) // stale PID file
	}

	// 2) Fallback: find process listening on the port via lsof
	port := extractPort(startAddr)
	if port != "" {
		if pid, err := findPIDByPort(port); err == nil {
			return pid, nil
		}
	}

	return 0, fmt.Errorf("no running server")
}

// extractPort extracts the port number from an address like ":8080" or "0.0.0.0:8080".
func extractPort(addr string) string {
	if idx := strings.LastIndex(addr, ":"); idx >= 0 {
		return addr[idx+1:]
	}
	return addr
}

// findPIDByPort uses lsof to find a process listening on the given port.
func findPIDByPort(port string) (int, error) {
	out, err := exec.Command("lsof", "-ti", ":"+port, "-sTCP:LISTEN").Output()
	if err != nil {
		return 0, err
	}
	lines := strings.Fields(strings.TrimSpace(string(out)))
	if len(lines) == 0 {
		return 0, fmt.Errorf("no process on port %s", port)
	}
	var pid int
	if _, err := fmt.Sscanf(lines[0], "%d", &pid); err != nil {
		return 0, err
	}
	return pid, nil
}

// daemonize re-execs the current binary with --foreground in the background.
func daemonize() error {
	// Check if already running (PID file + port fallback)
	if pid, err := findServerPID(); err == nil {
		fmt.Printf("Server already running (PID %d). Use 'corpit stop' first.\n", pid)
		return nil
	}

	if err := config.EnsureHomeDir(); err != nil {
		return fmt.Errorf("ensure home dir: %w", err)
	}

	// Probe dependencies in the parent process before forking. daemonize
	// redirects the child's stdout/stderr into serve.log, so any failure
	// after the fork would be invisible on the terminal that ran 'start'.
	checks, cleanup := newBootLifecycle(startAddr)
	defer cleanup()
	if err := checks.RunChecks(context.Background()); err != nil {
		return err
	}

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable: %w", err)
	}

	// Build args: include --foreground and forward relevant flags
	childArgs := []string{exe, "start", "--foreground", "--addr", startAddr}
	if cfgFile != config.DefaultConfigPath() {
		childArgs = append(childArgs, "--config", cfgFile)
	}

	// Redirect stdout/stderr to log file
	logPath := filepath.Join(config.HomeDir(), "serve.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("open log file: %w", err)
	}

	attr := &os.ProcAttr{
		Dir:   "",
		Env:   os.Environ(),
		Files: []*os.File{os.Stdin, logFile, logFile},
		Sys:   procSysAttr(),
	}

	proc, err := os.StartProcess(exe, childArgs, attr)
	if err != nil {
		logFile.Close()
		return fmt.Errorf("start background process: %w", err)
	}
	logFile.Close()

	// Detach from child
	proc.Release()

	// Resolve display address
	displayAddr := startAddr
	if strings.HasPrefix(displayAddr, ":") {
		displayAddr = "127.0.0.1" + displayAddr
	}

	// The fork returns immediately, but engine boot takes several seconds.
	// Confirm the liveness endpoint answers before the parent reports ready.
	fmt.Printf("Checking %-24s ... ", "server ready")
	if err := waitForServerReady(startAddr, 30*time.Second); err != nil {
		fmt.Println("FAIL")
		fmt.Printf("  reason: %v\n", err)
		fmt.Printf("  fix:    inspect %s\n", logPath)
		return fmt.Errorf("lifecycle check %q failed: %w", "server ready", err)
	}
	fmt.Println("ok")

	fmt.Printf("🚀 Corpit server starting in background…\n")
	fmt.Printf("🌐 Open http://%s in your browser\n", displayAddr)
	fmt.Printf("📋 Logs: %s\n", logPath)
	fmt.Printf("🛑 Stop with: corpit stop\n")
	return nil
}

func writePIDFile() error {
	if err := config.EnsureHomeDir(); err != nil {
		return err
	}
	return os.WriteFile(config.PIDFilePath(), []byte(strconv.Itoa(os.Getpid())), 0o600)
}

func removePIDFile() {
	os.Remove(config.PIDFilePath())
}

// partnerDisplayNames maps langchain partner ids to their prompt display
// names. DSN_46: langchain is the sole agent provider; the upstream LLM is
// chosen via the partner key in the provider config JSON.
var partnerDisplayNames = map[string]string{
	"anthropic": "Anthropic",
	"openai":    "OpenAI",
	"ollama":    "Ollama",
	"gemini":    "Google Gemini",
}

// setupProvider interactively configures the langchain provider: the user
// selects an upstream partner (anthropic/openai/ollama/gemini), supplies an
// API key (encrypted; optional for keyless partners) and an optional model
// name.
func setupProvider(ctx context.Context, db *sql.DB, encKeyRepo *repository.EncryptionKeyRepo, providerType string) error {
	if providerType != "langchain" {
		return fmt.Errorf("unsupported provider: %s (supported: langchain)", providerType)
	}

	fmt.Println("\n🔧 Configuring LangChain provider...")

	// All prompts share one reader so piped multi-line stdin is consumed in
	// prompt order (separate bufio.Readers would each race ahead on their own
	// Read call and swallow later lines into discarded buffers).
	reader := bufio.NewReader(os.Stdin)

	partner := readPartnerSelection(reader)

	// ollama runs locally and gemini keys are optional in the langchain
	// partner config — an empty key is accepted for both.
	keyOptional := partner == "ollama" || partner == "gemini"
	keyHint := ""
	if keyOptional {
		keyHint = " (press Enter to run keyless)"
	}
	apiKey, err := readMaskedInput(reader, fmt.Sprintf("   Enter %s API key%s: ", partnerDisplayNames[partner], keyHint))
	if err != nil {
		return fmt.Errorf("read API key: %w", err)
	}
	if apiKey == "" && !keyOptional {
		fmt.Println("   ⏭  Skipped (no API key provided)")
		return nil
	}

	// Build config JSON. The partner key selects the upstream inside the
	// langchain engine; api_key_encrypted is omitted for keyless configs.
	// DSN_47 §9.2: provider profiles carry credentials only — no model key.
	configData := map[string]string{
		"partner": partner,
	}
	if apiKey != "" {
		encKey, err := encKeyRepo.Get(ctx)
		if err != nil {
			return fmt.Errorf("get encryption key: %w", err)
		}

		encryptedKey, err := crypto.Encrypt(encKey.PublicKey, apiKey)
		if err != nil {
			return fmt.Errorf("encrypt API key: %w", err)
		}
		configData["api_key_encrypted"] = encryptedKey
	}
	configJSON, _ := json.Marshal(configData)

	// Save to DB. The row name is langchain-<partner> (matching the seed
	// naming convention) so configuring a second partner does not collide
	// with the UNIQUE name constraint.
	pcRepo := repository.NewProviderConfigRepo(db)
	pc := &repository.ProviderConfig{
		Name:    "langchain-" + partner,
		Type:    providerType,
		Config:  string(configJSON),
		Enabled: true,
	}
	if err := pcRepo.Create(ctx, pc); err != nil {
		return fmt.Errorf("save provider config: %w", err)
	}

	keyNote := "keyless"
	if apiKey != "" {
		keyNote = "key: " + crypto.MaskAPIKey(apiKey)
	}
	fmt.Printf("   ✅ langchain/%s provider configured (%s)\n", partner, keyNote)
	return nil
}

// readPartnerSelection prompts for the langchain upstream partner until a
// valid choice is entered. An empty line (or EOF on piped stdin) keeps the
// anthropic default.
func readPartnerSelection(reader *bufio.Reader) string {
	for {
		fmt.Println("   Select the upstream LLM partner:")
		fmt.Println("     anthropic  — Anthropic Claude")
		fmt.Println("     openai     — OpenAI GPT")
		fmt.Println("     ollama     — local Ollama (no API key needed)")
		fmt.Println("     gemini     — Google Gemini (API key optional)")
		fmt.Print("   Partner [anthropic]: ")
		line, _ := reader.ReadString('\n')
		choice := strings.TrimSpace(line)
		if choice == "" {
			return "anthropic"
		}
		if _, ok := partnerDisplayNames[choice]; ok {
			return choice
		}
		fmt.Printf("   ⚠️  Unknown partner %q (one of: anthropic, openai, ollama, gemini)\n", choice)
	}
}

// readMaskedInput reads a line of input from the terminal with masking (no
// echo). Non-terminal stdin (e.g. piped input) falls back to the shared
// reader so prompts consume the lines in order.
func readMaskedInput(reader *bufio.Reader, prompt string) (string, error) {
	fmt.Print(prompt)
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		password, err := term.ReadPassword(fd)
		fmt.Println() // newline after masked input
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(password)), nil
	}
	// Fallback for non-terminal (e.g. piped input)
	line, err := reader.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

// templatesCmd lists the company templates shipped with this binary, so a user
// can see which kind of one-person company they can open before running init.
var templatesCmd = &cobra.Command{
	Use:   "templates",
	Short: "List available corp templates",
	Long:  "Show every company template shipped with this binary. Pass an id to 'corpit init --template'.",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		all, err := templates.All()
		if err != nil {
			return fmt.Errorf("load corp templates: %w", err)
		}

		fmt.Println()
		fmt.Println("Available corp templates:")
		for _, t := range all {
			marker := "  "
			if t.ID == templates.DefaultID {
				marker = "* "
			}
			fmt.Printf("%s%-15s %s\n", marker, t.ID, t.Name)
			fmt.Printf("     %s\n", t.Summary)
			fmt.Printf("     %d departments · %d roles · %d team members pre-seeded\n\n",
				len(t.Departments), len(t.Roles), len(t.Team))
		}
		fmt.Println("Usage: corpit init --name \"My Company\" --template game-studio")
		fmt.Println("(* marks the default template)")
		return nil
	},
}

func init() {
	initCmd.Flags().StringVar(&initName, "name", "", "corp name (required)")
	initCmd.Flags().StringVar(&initMission, "mission", "", "corp mission statement")
	initCmd.Flags().StringVar(&initProvider, "provider", "", "AI provider to configure (langchain)")
	initCmd.Flags().StringVar(&initTemplate, "template", "", "corp template id (see: corpit templates; default: it-studio)")

	startCmd.Flags().StringVar(&startAddr, "addr", ":8080", "listen address for the API server")
	startCmd.Flags().BoolVar(&startForeground, "foreground", false, "run in foreground (used internally)")
	startCmd.Flags().MarkHidden("foreground") //nolint:errcheck

	restartCmd.Flags().StringVar(&startAddr, "addr", ":8080", "listen address for the API server")

	pruneSkillsCmd.Flags().StringVar(&pruneCorpName, "corp", "", "corp name (required, exact match)")
	pruneSkillsCmd.Flags().BoolVar(&pruneDryRun, "dry-run", false, "report what would be deleted without deleting")
}

func setupLogger(level, format string) {
	var lvl slog.Level
	switch level {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}

	var zl zerolog.Logger
	if format == "json" {
		zl = zerolog.New(os.Stderr).With().Timestamp().Logger()
	} else {
		zl = zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr, TimeFormat: time.RFC3339}).
			With().Timestamp().Logger()
	}

	handler := slogzerolog.Option{
		Level:  lvl,
		Logger: &zl,
	}.NewZerologHandler()
	slog.SetDefault(slog.New(handler))
}
