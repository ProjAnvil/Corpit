package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ProjAnvil/Corpit/internal/api"
	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

const defaultOllamaBaseURL = "http://localhost:11434"

// Component names one unit that joins startup or shutdown.
type Component interface {
	Name() string
}

// Checker probes a unit before the daemon forks.
type Checker interface {
	Check(ctx context.Context) error
}

// Stopper releases a unit after SIGTERM.
type Stopper interface {
	Stop(ctx context.Context) error
}

type fixHint interface {
	Hint() string
}

// Lifecycle runs checks in registration order. Shutdown runs in reverse.
type Lifecycle struct {
	mu    sync.Mutex
	units []Component
	once  sync.Once
	err   error
}

func NewLifecycle() *Lifecycle {
	return &Lifecycle{}
}

// Add registers a unit. Units join as their resources start.
func (l *Lifecycle) Add(c Component) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.units = append(l.units, c)
}

// RunChecks prints one "... ok" line per Checker. The first failure prints
// a reason and a fix hint, then stops the boot.
func (l *Lifecycle) RunChecks(ctx context.Context) error {
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer slog.SetDefault(prev)

	l.mu.Lock()
	units := append([]Component(nil), l.units...)
	l.mu.Unlock()

	for _, u := range units {
		checker, ok := u.(Checker)
		if !ok {
			continue
		}
		fmt.Printf("Checking %-24s ... ", u.Name())
		checkCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		err := checker.Check(checkCtx)
		cancel()
		if err != nil {
			fmt.Println("FAIL")
			fmt.Printf("  reason: %v\n", err)
			if h, ok := u.(fixHint); ok && h.Hint() != "" {
				fmt.Printf("  fix:    %s\n", h.Hint())
			}
			return fmt.Errorf("lifecycle check %q failed: %w", u.Name(), err)
		}
		fmt.Println("ok")
	}
	return nil
}

// Shutdown stops units in reverse registration order. sync.Once makes the
// signal path and the deferred cleanup path safe to call together.
func (l *Lifecycle) Shutdown(ctx context.Context) error {
	l.once.Do(func() { l.err = l.shutdown(ctx) })
	return l.err
}

func (l *Lifecycle) shutdown(ctx context.Context) error {
	l.mu.Lock()
	units := append([]Component(nil), l.units...)
	l.mu.Unlock()

	var errs []error
	for i := len(units) - 1; i >= 0; i-- {
		u := units[i]
		stopper, ok := u.(Stopper)
		if !ok {
			continue
		}
		stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := stopper.Stop(stopCtx)
		cancel()
		// Print the whole line after Stop returns. Component loggers capture
		// the default handler at construction time, so silencing slog here
		// would not stop them from splitting the "... ok" line.
		if err != nil {
			fmt.Printf("Stopping %-24s ... FAIL\n", u.Name())
			fmt.Printf("  reason: %v\n", err)
			errs = append(errs, fmt.Errorf("lifecycle stop %q failed: %w", u.Name(), err))
			continue
		}
		fmt.Printf("Stopping %-24s ... ok\n", u.Name())
	}
	return errors.Join(errs...)
}

// checkUnit adapts a boot probe to Component and Checker.
type checkUnit struct {
	name  string
	check func(context.Context) error
	hint  string
}

func (u checkUnit) Name() string { return u.name }

func (u checkUnit) Check(ctx context.Context) error {
	if u.check == nil {
		return nil
	}
	return u.check(ctx)
}

func (u checkUnit) Hint() string { return u.hint }

// stopUnit adapts a close function to Component and Stopper.
type stopUnit struct {
	name string
	stop func(context.Context) error
}

func (u stopUnit) Name() string { return u.name }

func (u stopUnit) Stop(ctx context.Context) error {
	if u.stop == nil {
		return nil
	}
	return u.stop(ctx)
}

// newBootLifecycle builds the parent-process checks and returns a cleanup
// function for the probe database handle. Every check probes the resource
// that engine.Start opens after the fork.
func newBootLifecycle(addr string) (*Lifecycle, func()) {
	lc := NewLifecycle()

	cfg, err := config.Load(cfgFile)
	if err != nil {
		cfg = config.DefaultConfig()
	}

	var globalDB *storage.DB
	var corpName, corpConfig string
	cleanup := func() {
		if globalDB != nil {
			globalDB.Close()
		}
	}

	lc.Add(checkUnit{name: "config"})
	lc.Add(checkUnit{
		name: "global database",
		hint: "check storage.db_path and its file permissions",
		check: func(ctx context.Context) error {
			db, err := storage.Open(cfg.Storage.DBPath)
			if err != nil {
				return fmt.Errorf("open global database: %w", err)
			}
			if err := storage.MigrateGlobal(db.DB); err != nil {
				db.Close()
				return fmt.Errorf("migrate global database: %w", err)
			}
			if err := db.DB.PingContext(ctx); err != nil {
				db.Close()
				return fmt.Errorf("ping global database: %w", err)
			}
			globalDB = db
			return nil
		},
	})
	lc.Add(checkUnit{
		name: "corp record",
		hint: "run 'corpit init' to create a corp",
		check: func(ctx context.Context) error {
			corps, err := repository.NewCorpRepo(globalDB.DB).List(ctx)
			if err != nil {
				return err
			}
			if len(corps) == 0 {
				return fmt.Errorf("no corp found")
			}
			corpName, corpConfig = corps[0].Name, corps[0].Config
			return nil
		},
	})
	lc.Add(checkUnit{
		name: "corp database",
		hint: "check ~/.corpit/corps/<corp>/corp.db and its file permissions",
		check: func(ctx context.Context) error {
			db, err := storage.Open(config.CorpDBPath(corpName))
			if err != nil {
				return fmt.Errorf("open corp database: %w", err)
			}
			defer db.Close()
			if err := storage.MigrateCorp(db.DB); err != nil {
				return fmt.Errorf("migrate corp database: %w", err)
			}
			return db.DB.PingContext(ctx)
		},
	})
	lc.Add(checkUnit{
		name: "LadyM embedding",
		hint: "start the embedding provider ('ollama serve' and 'ollama pull <model>') or set memory_engine.ladym_options.embedding to hashing",
		check: func(ctx context.Context) error {
			return checkLadyMEmbedding(ctx, corpConfig)
		},
	})
	lc.Add(checkUnit{
		name: "API listen address",
		hint: "free the port with 'corpit stop' or pass --addr",
		check: func(context.Context) error {
			ln, err := net.Listen("tcp", addr)
			if err != nil {
				return fmt.Errorf("cannot bind %s: %w", addr, err)
			}
			return ln.Close()
		},
	})
	return lc, cleanup
}

func normalizeListenAddr(addr string) string {
	if strings.HasPrefix(addr, ":") {
		return "127.0.0.1" + addr
	}
	if strings.HasPrefix(addr, "0.0.0.0:") {
		return "127.0.0.1:" + strings.TrimPrefix(addr, "0.0.0.0:")
	}
	return addr
}

func newProbeClient() *http.Client {
	return &http.Client{
		Timeout:   500 * time.Millisecond,
		Transport: &http.Transport{DisableKeepAlives: true},
	}
}

func livenessOK(client *http.Client, probeURL string) bool {
	resp, err := client.Get(probeURL)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// waitForServerReady polls the liveness endpoint until the forked daemon
// answers. A TCP handshake reports only a bound listener. The /livez route
// proves the Fiber app serves requests.
func waitForServerReady(addr string, timeout time.Duration) error {
	probeURL := "http://" + normalizeListenAddr(addr) + api.LivenessPath
	client := newProbeClient()
	defer client.CloseIdleConnections()

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if livenessOK(client, probeURL) {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("server did not serve %s within %s", probeURL, timeout)
}

// waitForServerStopped confirms the liveness endpoint no longer answers.
// If the endpoint never answered, the caller cannot observe the transition
// and the check passes at once.
func waitForServerStopped(addr string, timeout time.Duration) error {
	probeURL := "http://" + normalizeListenAddr(addr) + api.LivenessPath
	client := newProbeClient()
	defer client.CloseIdleConnections()

	if !livenessOK(client, probeURL) {
		return nil
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !livenessOK(client, probeURL) {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("server still serves %s after %s", probeURL, timeout)
}

// checkLadyMEmbedding probes the same embedding backend that
// NewMemoryEngineWithDeps builds during engine.Start. A failure here is the
// exact failure that would otherwise abort the forked daemon.
func checkLadyMEmbedding(ctx context.Context, corpConfigJSON string) error {
	if corpConfigJSON != "" {
		var seg struct {
			MemoryEngine struct {
				Type string `json:"type"`
			} `json:"memory_engine"`
		}
		if err := json.Unmarshal([]byte(corpConfigJSON), &seg); err != nil {
			return fmt.Errorf("parse memory_engine config: %w", err)
		}
		if t := seg.MemoryEngine.Type; t != "" && t != "ladym" {
			return fmt.Errorf("memory engine type %q is no longer supported; set type=ladym or clear memory_engine", t)
		}
	}

	opts := memory.ParseEmbeddingOptions(corpConfigJSON)
	switch opts.Embedding {
	case "", "hashing":
		return nil
	case "ollama":
		baseURL := opts.EmbeddingBaseURL
		if baseURL == "" {
			baseURL = defaultOllamaBaseURL
		}
		model := opts.EmbeddingModel
		if model == "" {
			model = "nomic-embed-text"
		}
		if err := memory.NewOllamaEmbedder(baseURL, model).ProbeDimensions(ctx); err != nil {
			return fmt.Errorf("ladym embedding provider %q unreachable at %s (model %s): %w",
				opts.Embedding, baseURL, model, err)
		}
	case "openai":
		// The API key lives in the encrypted provider_configs store and is
		// resolved inside NewMemoryEngineWithDeps. Only the configuration
		// shape is validated here; engine.Start still resolves the key.
	default:
		return fmt.Errorf("unknown ladym embedding provider %q (want hashing|openai|ollama)", opts.Embedding)
	}
	return nil
}
