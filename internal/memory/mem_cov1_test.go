package memory

// mem_cov1_test.go supplements the existing memory_test-package files with
// branch-focused coverage of decay / distill / embedding / probe / LadyM
// engine / factory / manager error paths. It lives in the internal test
// package so unexported helpers (parseDistillResponse, resolveLadyMID, ...)
// are reachable. New top-level identifiers carry the mc prefix.
//
// Per project convention every LadyM engine gets an explicit temp db_path so
// nothing ever writes to the real ~/.corpit.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// helpers (mc-prefixed; the existing *_test.go files live in package
// memory_test, so identifiers cannot collide)
// ---------------------------------------------------------------------------

// mcSetupDB opens a migrated in-memory Corpit database.
func mcSetupDB(t *testing.T) *storage.DB {
	t.Helper()
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { _ = sdb.Close() })
	return sdb
}

// mcNewEngine builds a LadyMEngine against a temp-dir db_path (hermetic).
func mcNewEngine(t *testing.T, sdb *storage.DB, corpID string) *LadyMEngine {
	t.Helper()
	eng, err := NewLadyMEngine(sdb.DB, corpID, corpID,
		LadyMOptions{DBPath: filepath.Join(t.TempDir(), "ladym.db")}, nil, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = eng.Close() })
	return eng
}

// mcMem builds a repository.Memory row.
func mcMem(owner, scope, category, content string) *repository.Memory {
	return &repository.Memory{
		OwnerID:    owner,
		Scope:      scope,
		Category:   category,
		Content:    content,
		Importance: 0.6,
	}
}

// mcCancelled returns an already-cancelled context (for driver-level error
// injection).
func mcCancelled() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx, cancel
}

// mcEmbedder is a deterministic offline EmbeddingProvider.
type mcEmbedder struct {
	vec []float32
	err error
}

func (e *mcEmbedder) Embed(context.Context, string) ([]float32, error) {
	if e.err != nil {
		return nil, e.err
	}
	return e.vec, nil
}

func (e *mcEmbedder) Dimensions() int { return len(e.vec) }

// mcProvider is a minimal provider.AIProvider returning canned responses.
type mcProvider struct {
	response string
	err      error
}

func (p *mcProvider) Name() string               { return "mc" }
func (p *mcProvider) Ping(context.Context) error { return nil }
func (p *mcProvider) SupportsTools() bool        { return false }
func (p *mcProvider) Close() error               { return nil }
func (p *mcProvider) QuerySync(_ context.Context, _ string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	if p.err != nil {
		return nil, p.err
	}
	return []provider.ProviderMessage{{
		Role: provider.RoleAssistant,
		Content: []provider.ContentBlock{{
			Type: provider.ContentText,
			Text: p.response,
		}},
	}}, nil
}

// mcEngine is a configurable MemoryEngine fake for Manager branch tests.
type mcEngine struct {
	storeErr      error
	searchErr     error
	hierErr       error
	deleteErr     error
	closeErr      error
	searchResults []SearchResult
	searchNil     bool
	gotLimit      int
	closed        bool
}

func (e *mcEngine) Store(context.Context, *repository.Memory) (string, error) {
	return "mc-id", e.storeErr
}

func (e *mcEngine) Search(_ context.Context, _, _, _ string, limit int) ([]SearchResult, error) {
	e.gotLimit = limit
	if e.searchErr != nil {
		return nil, e.searchErr
	}
	if e.searchNil {
		return nil, nil
	}
	return e.searchResults, nil
}

func (e *mcEngine) SearchHierarchical(context.Context, string, string, string, string, string, int) ([]SearchResult, error) {
	return nil, e.hierErr
}

func (e *mcEngine) Delete(context.Context, string) error { return e.deleteErr }

func (e *mcEngine) Close() error {
	e.closed = true
	return e.closeErr
}

// mcFakeOllamaServer answers POST /api/embeddings like a real Ollama would.
func mcFakeOllamaServer(t *testing.T, dims int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/embeddings" {
			http.NotFound(w, r)
			return
		}
		vec := make([]float64, dims)
		for i := range vec {
			vec[i] = float64(i) * 0.01
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"embedding": vec})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// ---------------------------------------------------------------------------
// decay.go
// ---------------------------------------------------------------------------

func TestMcDecayManager_Branches(t *testing.T) {
	sdb := mcSetupDB(t)
	ctx := context.Background()
	repo := repository.NewMemoryRepo(sdb.DB)

	t.Run("zero half life falls back to default hours", func(t *testing.T) {
		dm := NewDecayManager(sdb.DB, DecayConfig{HalfLife: 0, FloorImportance: 0.05})
		require.NoError(t, repo.Create(ctx, mcMem("mc-agent", ScopeAgent, "fact", "stale row")))
		n, err := dm.DecayAll(ctx)
		require.NoError(t, err)
		_ = n // empty table semantics: count not asserted, branch is the goal
	})

	t.Run("cancelled context fails DecayAll", func(t *testing.T) {
		dm := NewDecayManager(sdb.DB, DefaultDecayConfig())
		cctx, _ := mcCancelled()
		_, err := dm.DecayAll(cctx)
		require.Error(t, err)
	})

	t.Run("cancelled context fails CleanExpired", func(t *testing.T) {
		dm := NewDecayManager(sdb.DB, DefaultDecayConfig())
		cctx, _ := mcCancelled()
		_, err := dm.CleanExpired(cctx)
		require.Error(t, err)
	})

	t.Run("evict under capacity is a no-op", func(t *testing.T) {
		dm := NewDecayManager(sdb.DB, DecayConfig{MaxCapacity: 100})
		n, err := dm.Evict(ctx, "mc-agent", ScopeAgent)
		require.NoError(t, err)
		assert.Equal(t, 0, n)
	})

	t.Run("cancelled context fails evict count", func(t *testing.T) {
		dm := NewDecayManager(sdb.DB, DefaultDecayConfig())
		cctx, _ := mcCancelled()
		_, err := dm.Evict(cctx, "mc-agent", ScopeAgent)
		require.Error(t, err)
	})

	t.Run("evict delete failure surfaces", func(t *testing.T) {
		// A BEFORE DELETE trigger makes the DELETE fail after the COUNT
		// already succeeded — deterministic mid-function failure injection.
		_, err := sdb.DB.Exec(`CREATE TRIGGER mc_block_del BEFORE DELETE ON memories
			BEGIN SELECT RAISE(ABORT, 'mc delete blocked'); END`)
		require.NoError(t, err)
		require.NoError(t, repo.Create(ctx, mcMem("mc-evict", ScopeAgent, "fact", "row to evict")))
		dm := NewDecayManager(sdb.DB, DecayConfig{MaxCapacity: 0})
		_, err = dm.Evict(ctx, "mc-evict", ScopeAgent)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "mc delete blocked")
	})
}

func TestMcComputeDecayFactor_NonPositiveHalfLife(t *testing.T) {
	assert.Equal(t, 1.0, ComputeDecayFactor(time.Hour, 0))
	assert.Equal(t, 1.0, ComputeDecayFactor(time.Hour, -time.Hour))
}

// ---------------------------------------------------------------------------
// distill.go
// ---------------------------------------------------------------------------

func TestMcDistill_ListErrorPropagates(t *testing.T) {
	sdb := mcSetupDB(t)
	mgr := NewManager(sdb.DB) // ListByCategory reads SQLite directly, engine optional
	d := NewDistiller(mgr, &mcProvider{response: "[]"})

	cctx, _ := mcCancelled()
	_, err := d.Distill(cctx, "mc-agent", 10)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "list episodic")
}

func TestMcParseDistillResponse_EdgeCases(t *testing.T) {
	assert.Nil(t, parseDistillResponse("no brackets at all"))
	assert.Nil(t, parseDistillResponse("prefix [definitely not json] suffix"),
		"invalid JSON between brackets must yield nil")
	assert.Nil(t, parseDistillResponse(`[{"content":"","importance":0.5}]`),
		"empty-content facts must be filtered out")
	got := parseDistillResponse(`x [{"content":"ok","importance":9,"tags":["a"]}] y`)
	require.Len(t, got, 1)
	assert.Equal(t, 1.0, got[0].Importance, "importance must clamp to 1")
}

// ---------------------------------------------------------------------------
// embedding.go
// ---------------------------------------------------------------------------

func TestMcOpenAIEmbedder_Branches(t *testing.T) {
	t.Run("empty api key errors before any call", func(t *testing.T) {
		e := NewOpenAIEmbedder("", "text-embedding-3-small")
		_, err := e.Embed(context.Background(), "text")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "api key is empty")
	})

	t.Run("3-large maps to 3072 dims", func(t *testing.T) {
		assert.Equal(t, 3072, NewOpenAIEmbedder("k", "text-embedding-3-large").Dimensions())
	})

	t.Run("ada-002 maps to 1536 dims", func(t *testing.T) {
		assert.Equal(t, 1536, NewOpenAIEmbedder("k", "text-embedding-ada-002").Dimensions())
	})
}

func TestMcOllamaEmbedder_Branches(t *testing.T) {
	t.Run("nil wrapped probe is a no-op", func(t *testing.T) {
		e := &OllamaEmbedder{}
		require.NoError(t, e.ProbeDimensions(context.Background()))
	})

	t.Run("dead endpoint errors on embed", func(t *testing.T) {
		e := NewOllamaEmbedder("http://127.0.0.1:1", "mc-model")
		_, err := e.Embed(context.Background(), "text")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "ollama embed")
	})
}

// ---------------------------------------------------------------------------
// embedding_probe.go
// ---------------------------------------------------------------------------

func TestMcProbeEmbeddingModels_Errors(t *testing.T) {
	ctx := context.Background()

	t.Run("invalid url control character", func(t *testing.T) {
		_, err := ProbeEmbeddingModels(ctx, "ollama", "http://127.0.0.1:1/\x7f", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "parse base url")
	})

	t.Run("ollama non-json tags response", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("not-json"))
		}))
		t.Cleanup(srv.Close)
		_, err := ProbeEmbeddingModels(ctx, "ollama", srv.URL, "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "parse response")
	})

	t.Run("ollama skips empty model names", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = fmt.Fprintf(w, `{"models":[{"name":""},{"name":"nomic-embed-text"}]}`)
		}))
		t.Cleanup(srv.Close)
		models, err := ProbeEmbeddingModels(ctx, "ollama", srv.URL, "")
		require.NoError(t, err)
		require.Len(t, models, 1)
		assert.Equal(t, "nomic-embed-text", models[0].Name)
		assert.True(t, models[0].Recommended)
	})

	t.Run("openai http error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)
		_, err := ProbeEmbeddingModels(ctx, "openai", srv.URL, "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "openai probe")
	})

	t.Run("openai non-json models response", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("<html>"))
		}))
		t.Cleanup(srv.Close)
		_, err := ProbeEmbeddingModels(ctx, "openai", srv.URL, "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "parse response")
	})

	t.Run("openai skips empty ids and non-embedding models", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = fmt.Fprintf(w, `{"data":[{"id":""},{"id":"text-embedding-3-small"},{"id":"gpt-4o"}]}`)
		}))
		t.Cleanup(srv.Close)
		models, err := ProbeEmbeddingModels(ctx, "openai", srv.URL, "")
		require.NoError(t, err)
		require.Len(t, models, 1)
		assert.Equal(t, "text-embedding-3-small", models[0].Name)
	})

	t.Run("openai no embedding models errors", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = fmt.Fprintf(w, `{"data":[{"id":"gpt-4o"}]}`)
		}))
		t.Cleanup(srv.Close)
		_, err := ProbeEmbeddingModels(ctx, "openai", srv.URL, "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no embedding models found")
	})
}

// ---------------------------------------------------------------------------
// ladymEmbeddingAdapter (engine_ladym.go)
// ---------------------------------------------------------------------------

func TestMcLadymEmbeddingAdapter(t *testing.T) {
	inner := &mcEmbedder{vec: []float32{0.1, 0.2, 0.3}}
	a := &ladymEmbeddingAdapter{inner: inner}

	vec, err := a.Embed("text")
	require.NoError(t, err)
	assert.Len(t, vec, 3)

	batch, err := a.EmbedBatch([]string{"a", "b"})
	require.NoError(t, err)
	require.Len(t, batch, 2)
	assert.Equal(t, 3, a.Dim())

	ok, msg := a.HealthCheck()
	require.True(t, ok)
	assert.Equal(t, "dim=3", msg)

	failing := &ladymEmbeddingAdapter{inner: &mcEmbedder{err: errors.New("mc embed down")}}
	_, err = failing.EmbedBatch([]string{"a", "b"})
	require.Error(t, err)
	ok, msg = failing.HealthCheck()
	require.False(t, ok)
	assert.Contains(t, msg, "mc embed down")
}

// ---------------------------------------------------------------------------
// NewLadyMEngine branches
// ---------------------------------------------------------------------------

func TestMcNewLadyMEngine_Branches(t *testing.T) {
	sdb := mcSetupDB(t)

	t.Run("nil db fails fast", func(t *testing.T) {
		_, err := NewLadyMEngine(nil, "c", "c", LadyMOptions{DBPath: filepath.Join(t.TempDir(), "l.db")}, nil, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "db is nil")
	})

	t.Run("empty corpName and dbPath resolve under CORPIT_HOME", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("CORPIT_HOME", home)
		eng, err := NewLadyMEngine(sdb.DB, "mc-corp", "", LadyMOptions{}, nil, nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = eng.Close() })
		// identifier fell back to corpID; db lives under the temp CORPIT_HOME.
		assert.Contains(t, eng.dbPath, home)
		assert.Contains(t, eng.dbPath, "mc-corp")
	})

	t.Run("db dir creation failure", func(t *testing.T) {
		blocker := filepath.Join(t.TempDir(), "blocker")
		require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o644))
		_, err := NewLadyMEngine(sdb.DB, "c", "c",
			LadyMOptions{DBPath: filepath.Join(blocker, "ladym.db")}, nil, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "create db dir")
	})

	t.Run("openai embedding without embedder is a factory bug", func(t *testing.T) {
		_, err := NewLadyMEngine(sdb.DB, "c", "c",
			LadyMOptions{DBPath: filepath.Join(t.TempDir(), "l.db"), Embedding: "openai"}, nil, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "requires an embedder")
	})

	t.Run("ollama embedding without embedder is a factory bug", func(t *testing.T) {
		_, err := NewLadyMEngine(sdb.DB, "c", "c",
			LadyMOptions{DBPath: filepath.Join(t.TempDir(), "l.db"), Embedding: "ollama"}, nil, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "requires an embedder")
	})

	t.Run("openai llm without llm is a factory bug", func(t *testing.T) {
		_, err := NewLadyMEngine(sdb.DB, "c", "c",
			LadyMOptions{DBPath: filepath.Join(t.TempDir(), "l.db"), LLMProvider: "openai"}, nil, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "requires an LLM")
	})

	t.Run("unknown llm provider fails fast", func(t *testing.T) {
		_, err := NewLadyMEngine(sdb.DB, "c", "c",
			LadyMOptions{DBPath: filepath.Join(t.TempDir(), "l.db"), LLMProvider: "mc-bogus"}, nil, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unknown llm provider")
	})

	t.Run("ollama llm constructs offline", func(t *testing.T) {
		eng, err := NewLadyMEngine(sdb.DB, "c", "c", LadyMOptions{
			DBPath:      filepath.Join(t.TempDir(), "l.db"),
			LLMProvider: "ollama", LLMModel: "llama3", LLMBaseURL: "http://127.0.0.1:1",
		}, nil, nil)
		require.NoError(t, err)
		require.NoError(t, eng.Close())
	})

	t.Run("db path is a directory fails engine init", func(t *testing.T) {
		dirAsPath := t.TempDir() // a directory cannot be opened as sqlite file
		_, err := NewLadyMEngine(sdb.DB, "c", "c", LadyMOptions{DBPath: dirAsPath}, nil, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "init")
	})
}

// TestMcNewLadyMEngine_InjectedEmbedderRecalls exercises the ModelRouting
// injection path (NewEngineWithModels) end-to-end with a deterministic
// offline embedder: store + recall through the adapter.
func TestMcNewLadyMEngine_InjectedEmbedderRecalls(t *testing.T) {
	sdb := mcSetupDB(t)
	ctx := context.Background()

	eng, err := NewLadyMEngine(sdb.DB, "mc-inj", "mc-inj", LadyMOptions{
		DBPath: filepath.Join(t.TempDir(), "l.db"),
	}, &mcEmbedder{vec: []float32{1, 0, 0, 0}}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = eng.Close() })

	id, err := eng.Store(ctx, mcMem("mc-agent", ScopeAgent, "fact", "injected embedder recall target"))
	require.NoError(t, err)
	assert.NotEmpty(t, id)

	hits, err := eng.Search(ctx, "mc-agent", ScopeAgent, "recall target", 5)
	require.NoError(t, err)
	assert.NotEmpty(t, hits, "recall must run through the injected adapter")
}

// TestMcNewLadyMEngine_IndexWorkspaceExistingDir covers the stat-success
// branch of the workspace indexing hookup (async, best-effort).
func TestMcNewLadyMEngine_IndexWorkspaceExistingDir(t *testing.T) {
	sdb := mcSetupDB(t)
	home := t.TempDir()
	t.Setenv("CORPIT_HOME", home)

	ws := config.CorpWorkspaceDir("mc-idx")
	require.NoError(t, os.MkdirAll(ws, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(ws, "main.go"),
		[]byte("package main\n\nfunc main() {}\n"), 0o644))

	eng, err := NewLadyMEngine(sdb.DB, "mc-idx", "mc-idx", LadyMOptions{
		DBPath:         filepath.Join(t.TempDir(), "l.db"),
		IndexWorkspace: true,
	}, nil, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = eng.Close() })
}

// ---------------------------------------------------------------------------
// LadyMEngine Store / Search / SearchHierarchical / Delete / Reindex branches
// ---------------------------------------------------------------------------

func TestMcLadyMStore_Branches(t *testing.T) {
	sdb := mcSetupDB(t)
	eng := mcNewEngine(t, sdb, "mc-store")
	ctx := context.Background()

	t.Run("cancelled context fails at sqlite", func(t *testing.T) {
		cctx, _ := mcCancelled()
		_, err := eng.Store(cctx, mcMem("a", ScopeAgent, "fact", "row"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "sqlite")
	})

	t.Run("long episodic content truncates for L1 event", func(t *testing.T) {
		long := strings.Repeat("e", 150)
		_, err := eng.Store(ctx, mcMem("a", ScopeAgent, "episodic", long))
		require.NoError(t, err)
	})

	t.Run("duplicate store survives attention gate either way", func(t *testing.T) {
		_, err := eng.Store(ctx, mcMem("a", ScopeAgent, "fact", "duplicate prone content mc"))
		require.NoError(t, err)
		_, err = eng.Store(ctx, mcMem("a", ScopeAgent, "fact", "duplicate prone content mc"))
		require.NoError(t, err, "gate drop is not an error")
	})

	t.Run("remember failure after close returns partial store", func(t *testing.T) {
		eng2 := mcNewEngine(t, sdb, "mc-store2")
		id, err := eng2.Store(ctx, mcMem("a", ScopeAgent, "fact", "pre-close row"))
		require.NoError(t, err)
		require.NotEmpty(t, id)
		require.NoError(t, eng2.Close())
		// SQLite write still succeeds; the LadyM remember now fails.
		id2, err := eng2.Store(ctx, mcMem("a", ScopeAgent, "fact", "post-close row"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "ladym store")
		assert.NotEmpty(t, id2, "relational row is written; error only flags the index")
	})
}

func TestMcLadyMSearch_Branches(t *testing.T) {
	sdb := mcSetupDB(t)
	eng := mcNewEngine(t, sdb, "mc-search")
	ctx := context.Background()

	require.NoError(t, repository.NewMemoryRepo(sdb.DB).Create(
		ctx, mcMem("mc-a", ScopeAgent, "fact", "list row one")))

	t.Run("non-positive limit defaults to 10", func(t *testing.T) {
		hits, err := eng.Search(ctx, "mc-a", ScopeAgent, "", 0)
		require.NoError(t, err)
		require.Len(t, hits, 1)
	})

	t.Run("cancelled context fails empty-query listing", func(t *testing.T) {
		cctx, _ := mcCancelled()
		_, err := eng.Search(cctx, "mc-a", ScopeAgent, "", 10)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "ladym list")
	})

	t.Run("recall failure degrades to no hits without error", func(t *testing.T) {
		eng2 := mcNewEngine(t, sdb, "mc-search2")
		require.NoError(t, eng2.Close())
		hits, err := eng2.Search(ctx, "mc-a", ScopeAgent, "anything", 10)
		require.NoError(t, err)
		assert.Empty(t, hits)
	})
}

func TestMcLadyMSearchHierarchical_Branches(t *testing.T) {
	sdb := mcSetupDB(t)
	eng := mcNewEngine(t, sdb, "mc-hier")
	ctx := context.Background()

	t.Run("non-positive limit defaults to 10", func(t *testing.T) {
		hits, err := eng.SearchHierarchical(ctx, "a", "", "", "", "", 0)
		require.NoError(t, err)
		assert.Empty(t, hits)
	})

	t.Run("empty query tolerates listing failures", func(t *testing.T) {
		cctx, _ := mcCancelled()
		hits, err := eng.SearchHierarchical(cctx, "a", "", "", "", "", 10)
		require.NoError(t, err)
		assert.Empty(t, hits)
	})

	t.Run("empty query breaks at limit", func(t *testing.T) {
		require.NoError(t, repository.NewMemoryRepo(sdb.DB).Create(
			ctx, mcMem("mc-h-agent", ScopeAgent, "fact", "agent row")))
		hits, err := eng.SearchHierarchical(ctx, "mc-h-agent", "", "", "", "", 1)
		require.NoError(t, err)
		assert.Len(t, hits, 1)
	})

	t.Run("recall failure after close errors", func(t *testing.T) {
		eng2 := mcNewEngine(t, sdb, "mc-hier2")
		require.NoError(t, eng2.Close())
		_, err := eng2.SearchHierarchical(ctx, "a", "", "", "", "query", 10)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "hierarchical recall")
	})

	t.Run("query path fills per-scope quota then breaks", func(t *testing.T) {
		eng3 := mcNewEngine(t, sdb, "mc-hier3")
		for i := range 3 {
			_, err := eng3.Store(ctx, mcMem("mc-q-agent", ScopeAgent, "fact",
				fmt.Sprintf("quota agent row %d about kafka streams", i)))
			require.NoError(t, err)
		}
		// Two scopes, limit 6 → perScope 3: the agent scope alone fills its
		// quota, exercising the inner break; limit 1 exercises the outer one.
		hits, err := eng3.SearchHierarchical(ctx, "mc-q-agent", "mc-q-room", "", "", "kafka streams", 6)
		require.NoError(t, err)
		assert.NotEmpty(t, hits)

		one, err := eng3.SearchHierarchical(ctx, "mc-q-agent", "mc-q-room", "", "", "kafka streams", 1)
		require.NoError(t, err)
		assert.Len(t, one, 1)
	})
}

func TestMcLadyMDelete_Branches(t *testing.T) {
	sdb := mcSetupDB(t)
	eng := mcNewEngine(t, sdb, "mc-del")
	ctx := context.Background()
	repo := repository.NewMemoryRepo(sdb.DB)

	t.Run("cancelled context fails at sqlite", func(t *testing.T) {
		cctx, _ := mcCancelled()
		err := eng.Delete(cctx, "no-such-id")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "sqlite")
	})

	t.Run("unindexed row deletes without ladym id", func(t *testing.T) {
		mem := mcMem("mc-d", ScopeAgent, "fact", "unindexed row")
		require.NoError(t, repo.Create(ctx, mem))
		require.NoError(t, eng.Delete(ctx, mem.ID))
	})

	t.Run("id map rebuild failure after close is tolerated", func(t *testing.T) {
		eng2 := mcNewEngine(t, sdb, "mc-del2")
		require.NoError(t, eng2.Close())
		mem := mcMem("mc-d", ScopeAgent, "fact", "row after close")
		require.NoError(t, repo.Create(ctx, mem))
		require.NoError(t, eng2.Delete(ctx, mem.ID))
	})

	t.Run("forget failure after close is tolerated", func(t *testing.T) {
		eng3 := mcNewEngine(t, sdb, "mc-del3")
		mem := mcMem("mc-d", ScopeAgent, "fact", "row with ladym id")
		id, err := eng3.Store(ctx, mem)
		require.NoError(t, err)
		require.NoError(t, eng3.Close())
		// idMap is warm, so Forget is attempted and fails on the closed store.
		require.NoError(t, eng3.Delete(ctx, id))
	})
}

func TestMcLadyMReindex_Branches(t *testing.T) {
	sdb := mcSetupDB(t)
	eng := mcNewEngine(t, sdb, "mc-rx")
	ctx := context.Background()
	repo := repository.NewMemoryRepo(sdb.DB)

	t.Run("scan failure after close errors", func(t *testing.T) {
		eng2 := mcNewEngine(t, sdb, "mc-rx2")
		require.NoError(t, eng2.Close())
		_, err := eng2.Reindex(ctx, "", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "scan ladym store")
	})

	t.Run("scan-all listing failure errors", func(t *testing.T) {
		cctx, _ := mcCancelled()
		_, err := eng.Reindex(cctx, "", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "list sqlite")
	})

	t.Run("owner-scoped listing failure errors", func(t *testing.T) {
		cctx, _ := mcCancelled()
		_, err := eng.Reindex(cctx, "mc-owner", ScopeAgent)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "list sqlite")
	})

	t.Run("backfills orphans and stays idempotent per owner", func(t *testing.T) {
		mem := mcMem("mc-owner", ScopeAgent, "fact", "orphan row for reindex mc")
		require.NoError(t, repo.Create(ctx, mem))

		added, err := eng.Reindex(ctx, "mc-owner", ScopeAgent)
		require.NoError(t, err)
		assert.Equal(t, 1, added)

		added, err = eng.Reindex(ctx, "mc-owner", ScopeAgent)
		require.NoError(t, err)
		assert.Equal(t, 0, added)
	})
}

// ---------------------------------------------------------------------------
// factory.go
// ---------------------------------------------------------------------------

func TestMcFactory_Branches(t *testing.T) {
	mcDeps := func(t *testing.T, sdb *storage.DB, cfgJSON string, resolver APIKeyResolver) EngineDeps {
		t.Helper()
		return EngineDeps{
			DB:          sdb.DB,
			CorpID:      "mc-factory",
			CorpName:    "mc-factory",
			ConfigJSON:  cfgJSON,
			KeyResolver: resolver,
		}
	}
	mcOKCfg := func(t *testing.T, extra string) string {
		t.Helper()
		return `{"memory_engine":{"ladym_options":{"db_path":"` +
			filepath.Join(t.TempDir(), "ladym.db") + `"` + extra + `}}}`
	}

	t.Run("engine init failure is wrapped", func(t *testing.T) {
		sdb := mcSetupDB(t)
		blocker := filepath.Join(t.TempDir(), "blocker")
		require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o644))
		_, err := NewMemoryEngineWithDeps(mcDeps(t, sdb,
			`{"memory_engine":{"ladym_options":{"db_path":"`+filepath.Join(blocker, "l.db")+`"}}}`, nil))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "memory engine init failed")
	})

	t.Run("openai embedding resolver error", func(t *testing.T) {
		sdb := mcSetupDB(t)
		_, err := NewMemoryEngineWithDeps(mcDeps(t, sdb, mcOKCfg(t, `,"embedding":"openai"`),
			func(context.Context, string) (string, string, error) {
				return "", "", errors.New("mc resolver down")
			}))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "resolve openai api key")
	})

	t.Run("openai embedding with key constructs offline", func(t *testing.T) {
		sdb := mcSetupDB(t)
		eng, err := NewMemoryEngineWithDeps(mcDeps(t, sdb, mcOKCfg(t, `,"embedding":"openai"`),
			func(context.Context, string) (string, string, error) {
				return "mc-key", "", nil
			}))
		require.NoError(t, err)
		require.NoError(t, eng.Close())
	})

	t.Run("ollama embedding resolver error", func(t *testing.T) {
		sdb := mcSetupDB(t)
		_, err := NewMemoryEngineWithDeps(mcDeps(t, sdb, mcOKCfg(t, `,"embedding":"ollama"`),
			func(context.Context, string) (string, string, error) {
				return "", "", errors.New("mc resolver down")
			}))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "resolve ollama base url")
	})

	t.Run("ollama base url from resolver probes and constructs", func(t *testing.T) {
		sdb := mcSetupDB(t)
		srv := mcFakeOllamaServer(t, 8)
		eng, err := NewMemoryEngineWithDeps(mcDeps(t, sdb, mcOKCfg(t, `,"embedding":"ollama"`),
			func(context.Context, string) (string, string, error) {
				return "", srv.URL, nil // resolver supplies the base URL
			}))
		require.NoError(t, err)
		require.NoError(t, eng.Close())
	})

	t.Run("ollama embedding_base_url overrides resolver", func(t *testing.T) {
		sdb := mcSetupDB(t)
		srv := mcFakeOllamaServer(t, 4)
		cfg := mcOKCfg(t, fmt.Sprintf(`,"embedding":"ollama","embedding_base_url":%q`, srv.URL))
		eng, err := NewMemoryEngineWithDeps(mcDeps(t, sdb, cfg,
			func(context.Context, string) (string, string, error) {
				return "", "http://127.0.0.1:1", nil // dead resolver URL must be overridden
			}))
		require.NoError(t, err)
		require.NoError(t, eng.Close())
	})

	t.Run("ollama unreachable fails fast", func(t *testing.T) {
		sdb := mcSetupDB(t)
		_, err := NewMemoryEngineWithDeps(mcDeps(t, sdb,
			mcOKCfg(t, `,"embedding":"ollama","embedding_base_url":"http://127.0.0.1:1"`), nil))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unreachable")
	})

	t.Run("openai llm resolver error", func(t *testing.T) {
		sdb := mcSetupDB(t)
		_, err := NewMemoryEngineWithDeps(mcDeps(t, sdb, mcOKCfg(t, `,"llm_provider":"openai"`),
			func(context.Context, string) (string, string, error) {
				return "", "", errors.New("mc resolver down")
			}))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "resolve openai api key")
	})

	t.Run("openai llm default model and base url construct offline", func(t *testing.T) {
		sdb := mcSetupDB(t)
		cfg := mcOKCfg(t, `,"llm_provider":"openai","llm_base_url":"http://127.0.0.1:1/v1"`)
		eng, err := NewMemoryEngineWithDeps(mcDeps(t, sdb, cfg,
			func(context.Context, string) (string, string, error) {
				return "mc-key", "", nil
			}))
		require.NoError(t, err)
		require.NoError(t, eng.Close())
	})

	t.Run("parse engine config json shapes", func(t *testing.T) {
		wrapped, ok := ParseEngineConfigJSON(`{"memory_engine":{"type":"ladym","ladym_options":{"embedding":"hashing"}}}`)
		require.True(t, ok)
		require.NotNil(t, wrapped.LadyMOptions)
		assert.Equal(t, "hashing", wrapped.LadyMOptions.Embedding)

		bare, ok := ParseEngineConfigJSON(`{"unknown_field":1}`)
		require.True(t, ok, "bare EngineConfig JSON must parse via the fallback")
		assert.Nil(t, bare.LadyMOptions)

		_, ok = ParseEngineConfigJSON(`{"memory_engine": {broken`)
		assert.False(t, ok)
	})
}

// ---------------------------------------------------------------------------
// manager.go
// ---------------------------------------------------------------------------

func TestMcManager_Branches(t *testing.T) {
	ctx := context.Background()

	t.Run("store wraps engine error", func(t *testing.T) {
		sdb := mcSetupDB(t)
		mgr := NewManagerWithEngine(&mcEngine{storeErr: errors.New("mc store down")}, sdb.DB)
		_, err := mgr.Store(ctx, "o", ScopeAgent, "fact", "c", 0.5, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "store memory")
	})

	t.Run("engineless manager rejects engine-backed ops", func(t *testing.T) {
		sdb := mcSetupDB(t)
		mgr := NewManager(sdb.DB)

		_, err := mgr.Store(ctx, "o", ScopeAgent, "fact", "c", 0.5, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not initialized")

		_, err = mgr.Search(ctx, "o", ScopeAgent, "q", 5)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not initialized")

		err = mgr.Delete(ctx, "id")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not initialized")

		_, err = mgr.SearchHierarchical(ctx, "a", "", "", "", "q", 5)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not initialized")
	})

	t.Run("search defaults limit and wraps engine errors", func(t *testing.T) {
		sdb := mcSetupDB(t)
		fake := &mcEngine{searchResults: []SearchResult{{ID: "1", Content: "hit"}}}
		mgr := NewManagerWithEngine(fake, sdb.DB)

		res, err := mgr.Search(ctx, "o", ScopeAgent, "q", 0)
		require.NoError(t, err)
		assert.Equal(t, 10, fake.gotLimit, "non-positive limit must default to 10")
		require.Len(t, res, 1)

		mgr2 := NewManagerWithEngine(&mcEngine{searchErr: errors.New("mc search down")}, sdb.DB)
		_, err = mgr2.Search(ctx, "o", ScopeAgent, "q", 5)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "search memories")
	})

	t.Run("nil engine results become an empty slice", func(t *testing.T) {
		sdb := mcSetupDB(t)
		mgr := NewManagerWithEngine(&mcEngine{searchNil: true}, sdb.DB)
		res, err := mgr.Search(ctx, "o", ScopeAgent, "q", 5)
		require.NoError(t, err)
		require.NotNil(t, res)
		assert.Empty(t, res)
	})

	t.Run("delete wraps engine error", func(t *testing.T) {
		sdb := mcSetupDB(t)
		mgr := NewManagerWithEngine(&mcEngine{deleteErr: errors.New("mc delete down")}, sdb.DB)
		err := mgr.Delete(ctx, "id")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "delete memory")
	})

	t.Run("hierarchical search wraps engine error", func(t *testing.T) {
		sdb := mcSetupDB(t)
		mgr := NewManagerWithEngine(&mcEngine{hierErr: errors.New("mc hier down")}, sdb.DB)
		_, err := mgr.SearchHierarchical(ctx, "a", "", "", "", "q", 5)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "search hierarchical")
	})

	t.Run("list by owner and empty reflect", func(t *testing.T) {
		sdb := mcSetupDB(t)
		mgr := NewManager(sdb.DB)
		repo := repository.NewMemoryRepo(sdb.DB)
		require.NoError(t, repo.Create(ctx, mcMem("mc-lo", ScopeAgent, "fact", "listed row")))

		rows, err := mgr.ListByOwner(ctx, "mc-lo", ScopeAgent, 10)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		assert.Equal(t, "listed row", rows[0].Content)

		text, err := mgr.Reflect(ctx, "mc-empty", ScopeAgent, "")
		require.NoError(t, err)
		assert.Equal(t, "No memories found on this topic.", text)
	})

	t.Run("replace engine closes old and surfaces nothing, engine getter works", func(t *testing.T) {
		sdb := mcSetupDB(t)
		old := &mcEngine{closeErr: errors.New("mc close down")}
		mgr := NewManagerWithEngine(old, sdb.DB)

		fresh := &mcEngine{}
		require.NoError(t, mgr.ReplaceEngine(fresh))
		assert.True(t, old.closed, "old engine close must be attempted despite its error")

		assert.Same(t, fresh, mgr.EngineForTest())
	})

	t.Run("close returns engine close error", func(t *testing.T) {
		sdb := mcSetupDB(t)
		mgr := NewManagerWithEngine(&mcEngine{closeErr: errors.New("mc close down")}, sdb.DB)
		err := mgr.Close()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "mc close down")
	})
}
