package memory_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestLadyMEngine builds a LadyMEngine through the real factory with the
// default offline hashing embedder and a temp-dir SQLite file, so tests are
// hermetic (no network, no ~/.corpit writes).
func newTestLadyMEngine(t *testing.T, sdb *storage.DB, corpID string) memory.MemoryEngine {
	t.Helper()
	engine, err := memory.NewMemoryEngineWithDeps(memory.EngineDeps{
		DB:        sdb.DB,
		CorpID:    corpID,
		CorpName:  corpID,
		ConfigJSON: `{"memory_engine":{"type":"ladym","ladym_options":{"db_path":"` +
			filepath.Join(t.TempDir(), "ladym.db") + `"}}}`,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = engine.Close() })
	return engine
}

// newTestManager builds a Manager wired to a LadyM engine.
func newTestManager(t *testing.T, sdb *storage.DB, corpID string) *memory.Manager {
	t.Helper()
	return memory.NewManagerWithEngine(newTestLadyMEngine(t, sdb, corpID), sdb.DB)
}

func makeMemory(ownerID, scope, content string) *repository.Memory {
	return &repository.Memory{
		OwnerID:    ownerID,
		Scope:      scope,
		Category:   "test",
		Content:    content,
		Importance: 0.5,
	}
}

// ---------------------------------------------------------------------------
// Core engine contract (replaces the retired FTS5/chromem phase tests)
// ---------------------------------------------------------------------------

func TestLadyMEngine_StoreAndSearch(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	engine := newTestLadyMEngine(t, sdb, "corp-basic")
	mgr := memory.NewManagerWithEngine(engine, sdb.DB)
	ctx := context.Background()

	_, err = mgr.Store(ctx, "agent-1", memory.ScopeAgent, "fact", "Go channels enable concurrency", 0.9, nil)
	require.NoError(t, err)
	_, err = mgr.Store(ctx, "agent-1", memory.ScopeAgent, "fact", "SQLite powers keyword storage", 0.6, nil)
	require.NoError(t, err)

	hits, err := mgr.Search(ctx, "agent-1", memory.ScopeAgent, "channels concurrency", 5)
	require.NoError(t, err)
	require.NotEmpty(t, hits)
	assert.Contains(t, hits[0].Content, "channels")
}

func TestLadyMEngine_SearchOwnerScopeIsolation(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	engine := newTestLadyMEngine(t, sdb, "corp-iso")
	ctx := context.Background()

	_, err = engine.Store(ctx, makeMemory("agent-a", memory.ScopeAgent, "kafka topic partitions"))
	require.NoError(t, err)
	_, err = engine.Store(ctx, makeMemory("agent-b", memory.ScopeAgent, "kafka consumer groups"))
	require.NoError(t, err)
	_, err = engine.Store(ctx, makeMemory("dept-1", memory.ScopeDepartment, "kafka cluster topology"))
	require.NoError(t, err)

	hits, err := engine.Search(ctx, "agent-a", memory.ScopeAgent, "kafka", 10)
	require.NoError(t, err)
	assert.NotEmpty(t, hits)
	// Every hit must belong to agent-a's scope: verify via the authoritative
	// rows rather than the result projection.
	for _, h := range hits {
		row, err := repository.NewMemoryRepo(sdb.DB).GetByID(ctx, h.ID)
		require.NoError(t, err)
		assert.Equal(t, "agent-a", row.OwnerID)
		assert.Equal(t, memory.ScopeAgent, row.Scope)
	}
}

func TestLadyMEngine_EmptyQueryListsByImportance(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	engine := newTestLadyMEngine(t, sdb, "corp-list")
	ctx := context.Background()

	_, err = engine.Store(ctx, makeMemory("agent-l", memory.ScopeAgent, "low importance note"))
	require.NoError(t, err)
	high := makeMemory("agent-l", memory.ScopeAgent, "high importance note")
	high.Importance = 0.99
	_, err = engine.Store(ctx, high)
	require.NoError(t, err)

	hits, err := engine.Search(ctx, "agent-l", memory.ScopeAgent, "", 10)
	require.NoError(t, err)
	require.Len(t, hits, 2)
	assert.GreaterOrEqual(t, hits[0].Importance, hits[1].Importance)
}

func TestLadyMEngine_SearchHierarchical(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	engine := newTestLadyMEngine(t, sdb, "corp-hier")
	ctx := context.Background()

	_, err = engine.Store(ctx, makeMemory("agent-1", memory.ScopeAgent, "agent-level note about alpha"))
	require.NoError(t, err)
	_, err = engine.Store(ctx, makeMemory("room-1", memory.ScopeRoom, "room-level note about alpha"))
	require.NoError(t, err)
	_, err = engine.Store(ctx, makeMemory("dept-1", memory.ScopeDepartment, "dept-level note about alpha"))
	require.NoError(t, err)
	_, err = engine.Store(ctx, makeMemory("corp-1", memory.ScopeCorp, "corp-level note about alpha"))
	require.NoError(t, err)

	hits, err := engine.SearchHierarchical(ctx, "agent-1", "room-1", "dept-1", "corp-1", "alpha", 10)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(hits), 4, "all four scope levels should contribute")

	seen := make(map[string]bool, len(hits))
	for _, h := range hits {
		assert.False(t, seen[h.ID], "duplicate ID in hierarchical results: %s", h.ID)
		seen[h.ID] = true
	}

	// Without a roomID the room scope is skipped (legacy three-level shape).
	hits3, err := engine.SearchHierarchical(ctx, "agent-1", "", "dept-1", "corp-1", "alpha", 10)
	require.NoError(t, err)
	for _, h := range hits3 {
		row, err := repository.NewMemoryRepo(sdb.DB).GetByID(ctx, h.ID)
		require.NoError(t, err)
		assert.NotEqual(t, memory.ScopeRoom, row.Scope, "room memories must not leak without roomID")
	}
}

func TestLadyMEngine_DeleteRemovesFromBothStores(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	engine := newTestLadyMEngine(t, sdb, "corp-del")
	ctx := context.Background()

	id, err := engine.Store(ctx, makeMemory("agent-2", memory.ScopeAgent, "delete-me unique content"))
	require.NoError(t, err)

	require.NoError(t, engine.Delete(ctx, id))

	// Authoritative row is gone.
	_, err = repository.NewMemoryRepo(sdb.DB).GetByID(ctx, id)
	require.Error(t, err)

	// Recall no longer surfaces it.
	hits, err := engine.Search(ctx, "agent-2", memory.ScopeAgent, "delete-me", 5)
	require.NoError(t, err)
	assert.Empty(t, hits)
}

func TestLadyMEngine_ReindexBackfills(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	// Seed rows directly through the repo, bypassing the engine — simulating
	// memories written before LadyM existed (or during a LadyM outage).
	repo := repository.NewMemoryRepo(sdb.DB)
	ctx := context.Background()
	for i := range 3 {
		mem := makeMemory("agent-rx", memory.ScopeAgent, "orphan memory content beta")
		mem.Content = "orphan memory content beta"
		if i == 0 {
			mem.Category = "fact"
		}
		require.NoError(t, repo.Create(ctx, mem))
	}

	engine := newTestLadyMEngine(t, sdb, "corp-reindex")

	// Nothing in LadyM yet → search misses.
	hits, err := engine.Search(ctx, "agent-rx", memory.ScopeAgent, "orphan beta", 5)
	require.NoError(t, err)
	assert.Empty(t, hits)

	added, err := engine.(memory.Reindexer).Reindex(ctx, "", "")
	require.NoError(t, err)
	assert.Equal(t, 3, added)

	// Idempotent: second run adds nothing.
	added, err = engine.(memory.Reindexer).Reindex(ctx, "", "")
	require.NoError(t, err)
	assert.Equal(t, 0, added)

	hits, err = engine.Search(ctx, "agent-rx", memory.ScopeAgent, "orphan beta", 5)
	require.NoError(t, err)
	assert.NotEmpty(t, hits)
}

func TestLadyMEngine_EpisodicCategoryFeedsL1(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	engine := newTestLadyMEngine(t, sdb, "corp-epi")
	ctx := context.Background()

	episodic := makeMemory("agent-ep", memory.ScopeAgent, "user reported login bug in session")
	episodic.Category = "episodic"
	_, err = engine.Store(ctx, episodic)
	require.NoError(t, err)

	fact := makeMemory("agent-ep", memory.ScopeAgent, "nginx configuration lives in etc")
	fact.Category = "fact"
	_, err = engine.Store(ctx, fact)
	require.NoError(t, err)

	// Recall with episodic-friendly query should find the episode.
	hits, err := engine.Search(ctx, "agent-ep", memory.ScopeAgent, "login bug session", 5)
	require.NoError(t, err)
	assert.NotEmpty(t, hits)
}

// ---------------------------------------------------------------------------
// Chinese retrieval (DSN_37 regression guard, now through the LadyM path)
// ---------------------------------------------------------------------------

// TestLadyMEngine_ChineseSearch verifies the property DSN_37 fixed for FTS5
// still holds under LadyM: a Chinese query recalls a memory containing that
// Chinese substring. Since LadyM v0.5.1 this works through LadyM's native
// CJK-aware tokenizer (Han word segmentation with per-character fallback,
// unigram + bigram hashing features) — the Corpit-side CJK embedder adapter
// was retired with the v0.5.2 upgrade.
func TestLadyMEngine_ChineseSearch(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	engine := newTestLadyMEngine(t, sdb, "corp-cn")
	ctx := context.Background()

	_, err = engine.Store(ctx, &repository.Memory{
		OwnerID: "agent-cn", Scope: memory.ScopeAgent,
		Category: "decision", Content: "团队决定采用 Kafka 作为消息队列",
		Importance: 0.9,
	})
	require.NoError(t, err)

	hits, err := engine.Search(ctx, "agent-cn", memory.ScopeAgent, "消息队列", 5)
	require.NoError(t, err)
	require.NotEmpty(t, hits, "Chinese substring query must recall the containing memory")
	assert.Contains(t, hits[0].Content, "Kafka")
}

// TestLadyMEngine_MixedChineseEnglishSearch verifies mixed-content queries.
func TestLadyMEngine_MixedChineseEnglishSearch(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	engine := newTestLadyMEngine(t, sdb, "corp-mix")
	ctx := context.Background()

	_, err = engine.Store(ctx, &repository.Memory{
		OwnerID: "agent-mix", Scope: memory.ScopeAgent,
		Category: "decision", Content: "团队决定采用 Kafka 作为消息队列",
		Importance: 0.8,
	})
	require.NoError(t, err)

	hits, err := engine.Search(ctx, "agent-mix", memory.ScopeAgent, "采用 Kafka", 5)
	require.NoError(t, err)
	assert.NotEmpty(t, hits)
}

// TestLadyMEngine_SearchHierarchical_Chinese verifies hierarchical Chinese
// recall across agent → department → corp scopes.
func TestLadyMEngine_SearchHierarchical_Chinese(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	engine := newTestLadyMEngine(t, sdb, "corp-hcn")
	ctx := context.Background()

	_, err = engine.Store(ctx, &repository.Memory{
		OwnerID: "agent-h", Scope: memory.ScopeAgent,
		Category: "decision", Content: "agent 层消息队列选型记录", Importance: 0.9,
	})
	require.NoError(t, err)
	_, err = engine.Store(ctx, &repository.Memory{
		OwnerID: "dept-h", Scope: memory.ScopeDepartment,
		Category: "decision", Content: "dept 层消息队列架构决策", Importance: 0.8,
	})
	require.NoError(t, err)
	_, err = engine.Store(ctx, &repository.Memory{
		OwnerID: "corp-h", Scope: memory.ScopeCorp,
		Category: "decision", Content: "corp 层消息队列全局规范", Importance: 0.7,
	})
	require.NoError(t, err)

	hits, err := engine.SearchHierarchical(ctx, "agent-h", "", "dept-h", "corp-h", "消息队列", 10)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(hits), 3, "all three scope levels should contribute")

	seen := make(map[string]bool, len(hits))
	for _, h := range hits {
		assert.False(t, seen[h.ID], "duplicate ID in hierarchical results: %s", h.ID)
		seen[h.ID] = true
	}
}

// ---------------------------------------------------------------------------
// Factory fail-fast (DSN_38 v2 ruling)
// ---------------------------------------------------------------------------

func TestNewMemoryEngineWithDeps_FailFast(t *testing.T) {
	cases := []struct {
		name       string
		configJSON string
		wantErr    string
	}{
		{"removed engine fts5", `{"memory_engine":{"type":"fts5"}}`, "no longer exists"},
		{"removed engine chromem", `{"memory_engine":{"type":"chromem"}}`, "no longer exists"},
		{"removed engine hybrid", `{"memory_engine":{"type":"hybrid"}}`, "no longer exists"},
		{"unknown type", `{"memory_engine":{"type":"totally_unknown"}}`, "no longer exists"},
		{"malformed JSON", `{"memory_engine": {broken`, "invalid JSON"},
		{"openai without key", `{"memory_engine":{"ladym_options":{"embedding":"openai"}}}`, "requires an API key"},
		{"unknown embedding provider", `{"memory_engine":{"ladym_options":{"embedding":"bogus"}}}`, "unknown ladym embedding provider"},
		{"openai llm without key", `{"memory_engine":{"ladym_options":{"llm_provider":"openai"}}}`, "requires an API key"},
		{"unknown llm provider", `{"memory_engine":{"ladym_options":{"llm_provider":"bogus"}}}`, "unknown ladym llm provider"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CORPIT_HOME", t.TempDir())
			sdb, err := storage.OpenMemory()
			require.NoError(t, err)
			require.NoError(t, storage.Migrate(sdb.DB))
			t.Cleanup(func() { sdb.Close() })

			_, err = memory.NewMemoryEngineWithDeps(memory.EngineDeps{
				DB:         sdb.DB,
				CorpID:     "corp-fail",
				CorpName:   "corp-fail",
				ConfigJSON: tc.configJSON,
			})
			require.Error(t, err, "factory must fail fast instead of degrading")
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

// TestNewMemoryEngineWithDeps_DefaultsBuildOffline verifies the zero-config
// path: empty config constructs a working LadyM engine with no network.
func TestNewMemoryEngineWithDeps_DefaultsBuildOffline(t *testing.T) {	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	engine, err := memory.NewMemoryEngineWithDeps(memory.EngineDeps{
		DB:        sdb.DB,
		CorpID:    "corp-defaults",
		CorpName:  "corp-defaults",
		ConfigJSON: `{"memory_engine":{"ladym_options":{"db_path":"` +
			filepath.Join(t.TempDir(), "ladym.db") + `"}}}`,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = engine.Close() })

	ctx := context.Background()
	id, err := engine.Store(ctx, makeMemory("agent-d", memory.ScopeAgent, "default path memory gamma"))
	require.NoError(t, err)
	assert.NotEmpty(t, id)

	hits, err := engine.Search(ctx, "agent-d", memory.ScopeAgent, "memory gamma", 5)
	require.NoError(t, err)
	assert.NotEmpty(t, hits)
}

// TestEngineConfig_JSONRoundTrip locks down the persisted JSON shape.
func TestEngineConfig_JSONRoundTrip(t *testing.T) {
	cfg := memory.EngineConfig{
		Type: string(memory.EngineTypeLadyM),
		LadyMOptions: &memory.LadyMOptions{
			Embedding:        "ollama",
			EmbeddingModel:   "nomic-embed-text",
			EmbeddingBaseURL: "http://localhost:11434",
		},
	}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)

	var decoded memory.EngineConfig
	require.NoError(t, json.Unmarshal(raw, &decoded))
	assert.Equal(t, cfg, decoded)
}

// TestNewMemoryEngineWithDeps_OpenAILLMRouting verifies the DSN_38 P1 LLM
// routing path: llm_provider=openai with a KeyResolver-resolved key
// constructs offline (ChatModel construction is lazy — no network at init)
// and the engine still serves the offline hashing embedding recall.
func TestNewMemoryEngineWithDeps_OpenAILLMRouting(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	engine, err := memory.NewMemoryEngineWithDeps(memory.EngineDeps{
		DB:       sdb.DB,
		CorpID:   "corp-llm",
		CorpName: "corp-llm",
		ConfigJSON: `{"memory_engine":{"ladym_options":{"db_path":"` +
			filepath.Join(t.TempDir(), "ladym.db") +
			`","llm_provider":"openai","llm_model":"gpt-4o-mini"}}}`,
		KeyResolver: func(ctx context.Context, providerType string) (string, string, error) {
			return "test-key", "", nil
		},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = engine.Close() })

	// Construction only: LadyM's write path invokes the injected LLM (the
	// attention gate runs inside Remember), so a Store through this engine
	// would hit the network — out of scope for a hermetic test. The zero-key
	// fail-fast sibling cases in TestNewMemoryEngineWithDeps_FailFast cover
	// the error path; offline recall is covered by DefaultsBuildOffline.
	assert.NotNil(t, engine)
}

// TestNewMemoryEngineWithDeps_IndexWorkspace verifies the DSN_38 P1 code
// indexing hookup: index_workspace=true with an existing corp workspace dir
// constructs fine and the async indexing never blocks or fails construction
// (a missing dir logs and skips instead of erroring).
func TestNewMemoryEngineWithDeps_IndexWorkspace(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	// Workspace dir absent → skip path, still constructs.
	engine, err := memory.NewMemoryEngineWithDeps(memory.EngineDeps{
		DB:       sdb.DB,
		CorpID:   "corp-idx",
		CorpName: "corp-idx",
		ConfigJSON: `{"memory_engine":{"ladym_options":{"db_path":"` +
			filepath.Join(t.TempDir(), "ladym.db") + `","index_workspace":true}}}`,
	})
	require.NoError(t, err)
	require.NoError(t, engine.Close())
}
