package main

// Unit tests for the non-cobra helpers in commands.go (PID-file management,
// process discovery/termination, daemonize guards, interactive provider
// setup, logging). All new top-level identifiers are prefixed with "cm".
//
// Isolation: every test pins CORPIT_HOME to a temp dir via t.Setenv so the
// tests never touch the developer's real ~/.corpit state, never signal real
// Corpit daemons, and never fork background servers (the daemonize tests only
// exercise branches that return before os.StartProcess).

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/crypto"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// cmTempHome pins CORPIT_HOME to a fresh temp dir and returns it.
func cmTempHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("CORPIT_HOME", home)
	return home
}

// cmUnwritableHome pins CORPIT_HOME to a path whose parent is a regular
// file, so any MkdirAll(HomeDir()...) fails. Returns the poisoned path.
func cmUnwritableHome(t *testing.T) string {
	t.Helper()
	blocker := filepath.Join(t.TempDir(), "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("file"), 0o644))
	bad := filepath.Join(blocker, "sub")
	t.Setenv("CORPIT_HOME", bad)
	return bad
}

// cmCaptureStdout captures everything fn writes to os.Stdout.
func cmCaptureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	require.NoError(t, err)
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	defer func() { os.Stdout = old }()
	fn()
	require.NoError(t, w.Close())
	return <-done
}

// cmWithStdin replaces os.Stdin with a file containing the given content and
// restores it when the test finishes.
func cmWithStdin(t *testing.T, content string) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "stdin")
	require.NoError(t, os.WriteFile(f, []byte(content), 0o644))
	file, err := os.Open(f)
	require.NoError(t, err)
	old := os.Stdin
	os.Stdin = file
	t.Cleanup(func() {
		os.Stdin = old
		file.Close()
	})
}

// cmFreePort grabs an ephemeral listening port, releases it, and returns it
// as a string. Used to point --addr at a port nobody listens on.
func cmFreePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	require.NoError(t, l.Close())
	return port
}

// cmSetStartAddr overrides the package-level --addr target for the duration
// of the test.
func cmSetStartAddr(t *testing.T, addr string) {
	t.Helper()
	old := startAddr
	startAddr = addr
	t.Cleanup(func() { startAddr = old })
}

// cmWritePIDFileAt writes pid into the PID file inside the given home dir.
func cmWritePIDFileAt(t *testing.T, home string, pid int) {
	t.Helper()
	require.NoError(t, os.WriteFile(config.PIDFilePath(), []byte(strconv.Itoa(pid)), 0o600))
}

// cmStartSupervisedSleep starts `sleep <seconds>` under a live /bin/sh that
// waits for it, and returns the *sleep* PID. The supervisor matters because a
// process started directly by the test binary turns into an un-reaped zombie
// after death, and zombies still answer Signal(0) — waitForExit would never
// notice the "exit". Here sh's wait() reaps the corpse the moment SIGTERM
// lands, exactly like the real daemon's parent process does after corpit stop.
func cmStartSupervisedSleep(t *testing.T, seconds string) int {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", "sleep "+seconds+" & echo $!; wait")
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	line, err := bufio.NewReader(stdout).ReadString('\n')
	require.NoError(t, err, "supervisor must print the sleep PID")
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	require.NoError(t, err, "supervisor output must be a PID, got %q", line)
	t.Cleanup(func() {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill() // no-op if already dead
		}
	})
	return pid
}

// --- pure helpers ---------------------------------------------------------

func TestCmStatusEmoji(t *testing.T) {
	cases := map[string]string{
		"idle":     "🟢",
		"thinking": "🟡",
		"speaking": "🔵",
		"offline":  "⚫",
		"running":  "⚪", // unknown status falls back to the grey dot
	}
	for status, want := range cases {
		assert.Equal(t, want, statusEmoji(status), "statusEmoji(%q)", status)
	}
}

func TestCmExtractPort(t *testing.T) {
	assert.Equal(t, "8080", extractPort(":8080"))
	assert.Equal(t, "9000", extractPort("0.0.0.0:9000"))
	assert.Equal(t, "8443", extractPort("127.0.0.1:8443"))
	// No colon at all: the address itself is returned (e.g. a bare port).
	assert.Equal(t, "8080", extractPort("8080"))
}

func TestCmSetupLogger(t *testing.T) {
	cases := []struct {
		level   string
		format  string
		debugOn bool
		warnOn  bool
	}{
		{level: "debug", format: "text", debugOn: true, warnOn: true},
		{level: "info", format: "json", debugOn: false, warnOn: true},
		{level: "warn", format: "text", debugOn: false, warnOn: true},
		{level: "error", format: "json", debugOn: false, warnOn: false},
		// Unknown level falls back to info.
		{level: "bogus", format: "text", debugOn: false, warnOn: true},
	}
	for _, tc := range cases {
		setupLogger(tc.level, tc.format)
		logger := slog.Default()
		assert.Equal(t, tc.debugOn, logger.Enabled(context.Background(), slog.LevelDebug),
			"level=%q: debug enablement", tc.level)
		assert.Equal(t, tc.warnOn, logger.Enabled(context.Background(), slog.LevelWarn),
			"level=%q: warn enablement", tc.level)
	}
}

// --- PID file management --------------------------------------------------

func TestCmWriteRemovePIDFile(t *testing.T) {
	home := cmTempHome(t)

	require.NoError(t, writePIDFile())

	data, err := os.ReadFile(config.PIDFilePath())
	require.NoError(t, err)
	assert.Equal(t, strconv.Itoa(os.Getpid()), strings.TrimSpace(string(data)),
		"PID file must contain the current process PID")
	assert.True(t, len(data) < 32, "PID file should be a bare number, not a full line dump")

	removePIDFile()
	_, err = os.Stat(filepath.Join(home, "corpit.pid"))
	assert.True(t, os.IsNotExist(err), "PID file must be gone after removePIDFile")

	// Removing a missing PID file is a no-op, not an error.
	assert.NotPanics(t, removePIDFile)
}

func TestCmWritePIDFile_UnwritableHome(t *testing.T) {
	cmUnwritableHome(t)

	err := writePIDFile()
	require.Error(t, err, "writePIDFile must fail when the home dir cannot be created")
}

// --- process helpers ------------------------------------------------------

func TestCmReadMaskedInput_NonTerminal(t *testing.T) {
	// os.Stdin is a plain file, so the non-terminal fallback path runs.
	cmWithStdin(t, "  sk-ant-secret-key  \n")

	got, err := readMaskedInput(bufio.NewReader(os.Stdin), "Enter key: ")
	require.NoError(t, err)
	assert.Equal(t, "sk-ant-secret-key", got, "masked input must be whitespace-trimmed")
}

func TestCmReadMaskedInput_EOF(t *testing.T) {
	cmWithStdin(t, "")

	_, err := readMaskedInput(bufio.NewReader(os.Stdin), "Enter key: ")
	assert.Error(t, err, "empty stdin (immediate EOF) must surface as an error")
}

func TestCmWaitForExit_Exits(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	require.NoError(t, cmd.Start())
	proc, err := os.FindProcess(cmd.Process.Pid)
	require.NoError(t, err)
	require.NoError(t, proc.Signal(syscall.SIGKILL))
	_ = cmd.Wait() // reap the zombie so Signal(0) starts failing

	assert.True(t, waitForExit(proc, 5*time.Second),
		"waitForExit must report true once the process is gone")
}

func TestCmWaitForExit_Timeout(t *testing.T) {
	// The test process itself is guaranteed alive: Signal(0) keeps succeeding
	// so the deadline branch is what must fire.
	proc, err := os.FindProcess(os.Getpid())
	require.NoError(t, err)

	start := time.Now()
	assert.False(t, waitForExit(proc, 250*time.Millisecond),
		"waitForExit must give up after the timeout for a live process")
	assert.True(t, time.Since(start) < 3*time.Second, "must return at the deadline, not hang")
}

func TestCmFindPIDByPort_None(t *testing.T) {
	port := cmFreePort(t)
	pid, err := findPIDByPort(port)
	assert.Error(t, err, "no listener on an ephemeral free port")
	assert.Zero(t, pid)
}

func TestCmFindPIDByPort_Self(t *testing.T) {
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skip("lsof not available on this machine")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()
	port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)

	pid, err := findPIDByPort(port)
	require.NoError(t, err)
	assert.Equal(t, os.Getpid(), pid, "lsof must resolve our own listener back to this process")
}

func TestCmFindServerPID_LivePIDFile(t *testing.T) {
	cmTempHome(t)
	cmSetStartAddr(t, ":"+cmFreePort(t))

	// The test process is a legitimate "alive" PID from Signal(0)'s viewpoint.
	cmWritePIDFileAt(t, "", os.Getpid())

	pid, err := findServerPID()
	require.NoError(t, err)
	assert.Equal(t, os.Getpid(), pid)
}

func TestCmFindServerPID_GarbagePIDFile(t *testing.T) {
	cmTempHome(t)
	cmSetStartAddr(t, ":"+cmFreePort(t))

	require.NoError(t, os.WriteFile(config.PIDFilePath(), []byte("not-a-pid"), 0o600))

	pid, err := findServerPID()
	assert.Error(t, err, "garbage PID file + no listener must yield an error")
	assert.Zero(t, pid)
	_, statErr := os.Stat(config.PIDFilePath())
	assert.True(t, os.IsNotExist(statErr),
		"unparseable PID file is stale and must be cleaned up")
}

func TestCmFindServerPID_DeadPIDFile(t *testing.T) {
	cmTempHome(t)
	cmSetStartAddr(t, ":"+cmFreePort(t))

	// A PID far outside any plausible allocation: FindProcess succeeds on
	// Unix but Signal(0) fails, marking the file stale.
	cmWritePIDFileAt(t, "", 99999999)

	pid, err := findServerPID()
	assert.Error(t, err)
	assert.Zero(t, pid)
	_, statErr := os.Stat(config.PIDFilePath())
	assert.True(t, os.IsNotExist(statErr), "stale PID file must be removed")
}

func TestCmFindServerPID_NoPIDFile(t *testing.T) {
	cmTempHome(t)
	cmSetStartAddr(t, ":"+cmFreePort(t))

	pid, err := findServerPID()
	assert.Error(t, err, "no PID file and nothing on the port means no server")
	assert.Zero(t, pid)
}

func TestCmFindServerPID_ByPortFallback(t *testing.T) {
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skip("lsof not available on this machine")
	}
	cmTempHome(t) // no PID file -> forces the lsof fallback
	// This test process listens on the port itself, so the port probe must
	// resolve back to our own PID.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()
	cmSetStartAddr(t, ":"+strconv.Itoa(l.Addr().(*net.TCPAddr).Port))

	pid, err := findServerPID()
	require.NoError(t, err)
	assert.Equal(t, os.Getpid(), pid)
}

// --- stopServer -----------------------------------------------------------

func TestCmStopServer_NoServer(t *testing.T) {
	cmTempHome(t)
	cmSetStartAddr(t, ":"+cmFreePort(t))

	var out string
	var err error
	out = cmCaptureStdout(t, func() { err = stopServer() })

	require.NoError(t, err)
	assert.Contains(t, out, "No running server found.")
}

func TestCmStopServer_StalePID(t *testing.T) {
	cmTempHome(t)
	cmSetStartAddr(t, ":"+cmFreePort(t))
	// A PID nobody owns: findServerPID detects it as stale, deletes the file
	// and falls through to the (empty) port lookup, so stopServer reports no
	// running server instead of signalling a phantom PID.
	cmWritePIDFileAt(t, "", 99999999)

	out := cmCaptureStdout(t, func() {
		require.NoError(t, stopServer())
	})

	assert.Contains(t, out, "No running server found.")
	_, statErr := os.Stat(config.PIDFilePath())
	assert.True(t, os.IsNotExist(statErr), "stale PID file must be cleaned up")
}

func TestCmStopServer_TerminatesChild(t *testing.T) {
	cmTempHome(t)
	cmSetStartAddr(t, ":"+cmFreePort(t))
	pid := cmStartSupervisedSleep(t, "60")
	cmWritePIDFileAt(t, "", pid)

	out := cmCaptureStdout(t, func() {
		require.NoError(t, stopServer())
	})

	assert.Contains(t, out, strconv.Itoa(pid))
	assert.Contains(t, out, "stopped.")
	_, statErr := os.Stat(config.PIDFilePath())
	assert.True(t, os.IsNotExist(statErr), "PID file must be removed after a clean stop")
}

func TestCmStopServer_KillsStubbornChild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX signal semantics required")
	}
	cmTempHome(t)
	cmSetStartAddr(t, ":"+cmFreePort(t))
	// Keep the SIGKILL fallback fast in this test. Production uses the
	// full grace period so in-flight task attempts can be recorded.
	oldGrace := shutdownGracePeriod
	shutdownGracePeriod = 500 * time.Millisecond
	t.Cleanup(func() { shutdownGracePeriod = oldGrace })

	// sh sets SIGTERM to SIG_IGN and execs sleep — SIG_IGN survives exec, so
	// the child ignores the graceful SIGTERM and must be SIGKILLed. Started as
	// a released orphan so its corpse is reaped by init (waitForExit relies on
	// Signal(0) failing once it is dead).
	proc, err := os.StartProcess("/bin/sh",
		[]string{"/bin/sh", "-c", `trap "" TERM; exec sleep 60`}, &os.ProcAttr{})
	require.NoError(t, err)
	pid := proc.Pid
	_ = proc.Release()
	t.Cleanup(func() {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
		}
	})
	cmWritePIDFileAt(t, "", pid)

	out := cmCaptureStdout(t, func() {
		require.NoError(t, stopServer())
	})

	assert.Contains(t, out, "SIGKILL")
	assert.Contains(t, out, "killed.")
	_, statErr := os.Stat(config.PIDFilePath())
	assert.True(t, os.IsNotExist(statErr), "PID file must be removed after SIGKILL too")
}

// --- daemonize ------------------------------------------------------------

func TestCmDaemonize_AlreadyRunning(t *testing.T) {
	cmTempHome(t)
	cmSetStartAddr(t, ":"+cmFreePort(t))
	// The test process counts as a running server: daemonize must refuse to
	// fork a second one and return nil.
	cmWritePIDFileAt(t, "", os.Getpid())

	var out string
	var err error
	out = cmCaptureStdout(t, func() { err = daemonize() })

	require.NoError(t, err)
	assert.Contains(t, out, "already running")
	assert.Contains(t, out, strconv.Itoa(os.Getpid()))
	// No serve.log may be created: daemonize must have bailed out early.
	_, statErr := os.Stat(filepath.Join(config.HomeDir(), "serve.log"))
	assert.True(t, os.IsNotExist(statErr), "daemonize must not touch logs when a server runs")
}

func TestCmDaemonize_HomeUnwritable(t *testing.T) {
	cmUnwritableHome(t)
	cmSetStartAddr(t, ":"+cmFreePort(t))

	err := daemonize()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ensure home dir",
		"daemonize must abort before forking when the home dir cannot exist")
}

// --- setupProvider --------------------------------------------------------

// cmProviderDB opens an in-memory global DB with migrations applied.
func cmProviderDB(t *testing.T) (*storage.DB, *repository.EncryptionKeyRepo) {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	require.NoError(t, storage.MigrateGlobal(db.DB))
	return db, repository.NewEncryptionKeyRepo(db.DB)
}

func TestCmSetupProvider_Unsupported(t *testing.T) {
	db, encRepo := cmProviderDB(t)

	err := setupProvider(context.Background(), db.DB, encRepo, "azure")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported provider")
	assert.Contains(t, err.Error(), "supported: langchain",
		"error must list the supported provider")
}

func TestCmSetupProvider_EmptyKeySkips(t *testing.T) {
	db, encRepo := cmProviderDB(t)
	// First line picks the (default) anthropic partner, second line is an
	// empty API key: for keyed partners the setup must skip.
	cmWithStdin(t, "anthropic\n\n") // empty API key line

	out := cmCaptureStdout(t, func() {
		require.NoError(t, setupProvider(context.Background(), db.DB, encRepo, "langchain"))
	})

	assert.Contains(t, out, "Skipped (no API key provided)")

	// Nothing must have been persisted.
	pcRepo := repository.NewProviderConfigRepo(db.DB)
	list, err := pcRepo.List(context.Background())
	require.NoError(t, err)
	assert.Empty(t, list, "skipping the key must not create a provider config")
}

func TestCmSetupProvider_ReadKeyFails(t *testing.T) {
	db, encRepo := cmProviderDB(t)
	cmWithStdin(t, "") // immediate EOF: partner defaults, then the key read fails

	err := setupProvider(context.Background(), db.DB, encRepo, "langchain")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "read API key")
}

func TestCmSetupProvider_GetKeyFails(t *testing.T) {
	db, encRepo := cmProviderDB(t)
	// No encryption key seeded: encKeyRepo.Get must fail.
	cmWithStdin(t, "anthropic\nsk-live-1234567890\n")

	err := setupProvider(context.Background(), db.DB, encRepo, "langchain")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "get encryption key")
}

func TestCmSetupProvider_EncryptFails(t *testing.T) {
	db, encRepo := cmProviderDB(t)
	ctx := context.Background()
	// A keypair whose public key is not a PEM block: encryption must fail.
	require.NoError(t, encRepo.Create(ctx, &repository.EncryptionKey{
		PublicKey:  "not-a-valid-pem",
		PrivateKey: "not-a-valid-pem",
	}))
	cmWithStdin(t, "anthropic\nsk-live-1234567890\n")

	err := setupProvider(ctx, db.DB, encRepo, "langchain")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "encrypt API key")
}

func TestCmSetupProvider_SaveFails(t *testing.T) {
	// A file-backed DB held under BEGIN EXCLUSIVE from a SEPARATE pool:
	// reads (Get key) still work in WAL mode, but the final provider-config
	// INSERT blocks past the 5s busy_timeout and must surface as
	// "save provider config". Note the lock and the command must use distinct
	// *sql.DB pools — database/sql would otherwise run both statements on the
	// same pooled connection, i.e. inside the very transaction that locks.
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "corpit.db")
	lockDB, err := storage.Open(dbPath)
	require.NoError(t, err)
	defer lockDB.Close()
	require.NoError(t, storage.MigrateGlobal(lockDB.DB))
	kp, err := crypto.GenerateKeyPair()
	require.NoError(t, err)
	require.NoError(t, repository.NewEncryptionKeyRepo(lockDB.DB).Create(
		context.Background(), &repository.EncryptionKey{
			PublicKey: kp.PublicKeyPEM, PrivateKey: kp.PrivateKeyPEM,
		}))

	_, err = lockDB.Exec("BEGIN EXCLUSIVE")
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = lockDB.Exec("ROLLBACK") })

	cmdDB, err := storage.Open(dbPath)
	require.NoError(t, err)
	defer cmdDB.Close()

	cmWithStdin(t, "anthropic\nsk-live-1234567890\n")
	err = setupProvider(context.Background(), cmdDB.DB, repository.NewEncryptionKeyRepo(cmdDB.DB), "langchain")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "save provider config")
}

func TestCmSetupProvider_Success(t *testing.T) {
	db, encRepo := cmProviderDB(t)
	ctx := context.Background()
	kp, err := crypto.GenerateKeyPair()
	require.NoError(t, err)
	require.NoError(t, encRepo.Create(ctx, &repository.EncryptionKey{
		PublicKey:  kp.PublicKeyPEM,
		PrivateKey: kp.PrivateKeyPEM,
	}))

	// All prompts share one bufio.Reader, so plain multi-line piped stdin is
	// consumed in prompt order: partner, API key. (DSN_47 §9.2 retired the
	// model prompt — provider profiles carry credentials only.)
	const apiKey = "sk-live-abcdefgh1234"
	cmWithStdin(t, "anthropic\n"+apiKey+"\n")

	out := cmCaptureStdout(t, func() {
		require.NoError(t, setupProvider(ctx, db.DB, encRepo, "langchain"))
	})

	assert.Contains(t, out, "langchain/anthropic provider configured")

	pcRepo := repository.NewProviderConfigRepo(db.DB)
	pc, err := pcRepo.GetByName(ctx, "langchain-anthropic")
	require.NoError(t, err, "provider config must be persisted")
	require.NotNil(t, pc)
	assert.Equal(t, "langchain", pc.Type)
	assert.True(t, pc.Enabled)

	var stored map[string]string
	require.NoError(t, json.Unmarshal([]byte(pc.Config), &stored))
	assert.Equal(t, "anthropic", stored["partner"], "partner must be stored in the config JSON")
	assert.NotContains(t, stored, "model", "the retired model key must not be stored")
	assert.NotContains(t, pc.Config, apiKey,
		"the raw API key must never hit the database in cleartext")
	assert.NotEmpty(t, stored["api_key_encrypted"], "encrypted key material must be present")
}

func TestCmSetupProvider_KeylessPartner(t *testing.T) {
	db, encRepo := cmProviderDB(t)
	ctx := context.Background()
	// Deliberately NOT seeding an encryption keypair: the keyless path
	// (ollama with an empty API key) must not touch encKeyRepo at all.
	// partner, empty key (DSN_47 §9.2: no model prompt anymore).
	cmWithStdin(t, "ollama\n\n")

	out := cmCaptureStdout(t, func() {
		require.NoError(t, setupProvider(ctx, db.DB, encRepo, "langchain"))
	})

	assert.Contains(t, out, "langchain/ollama provider configured (keyless)")
	assert.Contains(t, out, "press Enter to run keyless",
		"keyless partners must advertise the optional key")

	pcRepo := repository.NewProviderConfigRepo(db.DB)
	pc, err := pcRepo.GetByName(ctx, "langchain-ollama")
	require.NoError(t, err, "keyless provider config must still be persisted")

	var stored map[string]string
	require.NoError(t, json.Unmarshal([]byte(pc.Config), &stored))
	assert.Equal(t, "ollama", stored["partner"])
	assert.NotContains(t, stored, "model", "the retired model key must not be stored")
	_, hasKey := stored["api_key_encrypted"]
	assert.False(t, hasKey, "keyless config must not carry an api_key_encrypted field")
}

func TestCmSetupProvider_UnknownPartnerReprompts(t *testing.T) {
	db, encRepo := cmProviderDB(t)
	ctx := context.Background()
	kp, err := crypto.GenerateKeyPair()
	require.NoError(t, err)
	require.NoError(t, encRepo.Create(ctx, &repository.EncryptionKey{
		PublicKey:  kp.PublicKeyPEM,
		PrivateKey: kp.PrivateKeyPEM,
	}))

	// First partner line is garbage: the prompt must warn and re-ask instead
	// of failing; the second line (openai) is then accepted.
	cmWithStdin(t, "bogus\nopenai\nsk-live-1234567890\n\n") // partner, partner, key, model

	out := cmCaptureStdout(t, func() {
		require.NoError(t, setupProvider(ctx, db.DB, encRepo, "langchain"))
	})

	assert.Contains(t, out, `Unknown partner "bogus"`)
	assert.Contains(t, out, "langchain/openai provider configured")

	pcRepo := repository.NewProviderConfigRepo(db.DB)
	pc, err := pcRepo.GetByName(ctx, "langchain-openai")
	require.NoError(t, err, "provider config must be persisted after a re-prompt")

	var stored map[string]string
	require.NoError(t, json.Unmarshal([]byte(pc.Config), &stored))
	assert.Equal(t, "openai", stored["partner"])
	assert.NotEmpty(t, stored["api_key_encrypted"])
}
