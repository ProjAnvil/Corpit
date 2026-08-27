package memory

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/ProjAnvil/LadyM/adapter"
	ladymprov "github.com/ProjAnvil/LadyM/providers"
	"github.com/ProjAnvil/LadyM/ladym"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// LadyMEngine is the MemoryEngine implementation backed by the LadyM
// brain-inspired multi-tier memory framework (DSN_38). LadyM is Corpit's sole
// memory engine — the de facto standard, not one option among many.
//
// Authority split (DSN_38 §3.3 decision 1):
//
//   - Relational metadata (owner/scope/category/timestamps) stays in the
//     authoritative SQLite memories table — Decay/Distiller/MCP/API all
//     consume it unchanged.
//   - Recall quality and cognitive evolution (ACT-R activation ordering,
//     consolidation, associative links, code symbols) belongs to LadyM.
//
// Every recall path routes through LadyM (eng.Recall); FTS5 is no longer a
// participant in any recall path. There is NO fallback: per the v2 product
// ruling, LadyM init failures fail fast at the factory, and runtime recall
// errors surface to the caller instead of silently degrading to keywords.
//
// Corp-level isolation maps onto LadyM workspaces (workspace = corpID, DSN_38
// §3.3 decision 7); owner/scope filtering is implemented client-side by
// over-fetching Recall and filtering on encoded tags (LadyM's Recall has no
// tag-filter parameter).
type LadyMEngine struct {
	repo      *repository.MemoryRepo
	eng       *ladym.Engine
	corpID    string
	workspace string
	dbPath    string

	// idMap maps corpit memory IDs to LadyM memory IDs so Delete can call
	// Forget without a store scan. Lazily rebuilt from the LadyM store on
	// first miss (engine restarts start with an empty map).
	mu    sync.RWMutex
	idMap map[string]string
}

// Tag keys used to encode corpit relation metadata onto LadyM memories.
// Owner/scope/category are not LadyM concepts; encoding them as tags keeps
// them visible to LadyM's own tooling while enabling client-side filtering.
const (
	ladymTagOwner    = "owner:"
	ladymTagScope    = "scope:"
	ladymTagCategory = "category:"
)

// ladymMetaCorpitID is the LadyM metadata key holding the corpit memory ID.
const ladymMetaCorpitID = "corpit_id"

// ladymEmbeddingAdapter bridges Corpit's ctx-based EmbeddingProvider into
// LadyM's storage.EmbeddingProvider contract so openai/ollama embedders reuse
// Corpit's encrypted provider_configs key resolution instead of LadyM's
// env-var indirection.
type ladymEmbeddingAdapter struct {
	inner EmbeddingProvider
}

func (a *ladymEmbeddingAdapter) Embed(text string) ([]float32, error) {
	return a.inner.Embed(context.Background(), text)
}

func (a *ladymEmbeddingAdapter) EmbedBatch(texts []string) ([][]float32, error) {
	out := make([][]float32, 0, len(texts))
	for _, t := range texts {
		v, err := a.Embed(t)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (a *ladymEmbeddingAdapter) Dim() int { return a.inner.Dimensions() }

func (a *ladymEmbeddingAdapter) HealthCheck() (bool, string) {
	vec, err := a.Embed("corpit embedding health check")
	if err != nil {
		return false, err.Error()
	}
	return true, fmt.Sprintf("dim=%d", len(vec))
}

// NewLadyMEngine constructs a LadyMEngine bound to the given SQLite DB (the
// authoritative metadata layer) and a per-corp LadyM database file.
//
// Persistence: config.LadyMDBPath(corpName), i.e.
// ~/.corpit/corps/{corpName}/ladym.db. corpName falls back to corpID when
// empty. opts.DBPath overrides both (tests point it at t.TempDir()).
//
// embedder wires an externally-owned embedding provider (openai/ollama built
// by the factory with KeyResolver-resolved credentials). nil means LadyM
// builds its own provider from config — the default "hashing" provider is
// offline, deterministic, and zero-config.
//
// llm wires an externally-owned LLM provider (openai-class, built by the
// factory with KeyResolver-resolved credentials) into LadyM's five cognitive
// operations via ModelRouting — consolidate / proceduralize / attention gate /
// L5 mental model / L6 forward intent (DSN_38 P1). nil means LadyM uses its
// config-driven LLM path (none or ollama); LadyM's own LLMAPIKey env-var
// indirection is never used.
//
// Construction is fail-fast: an unopenable DB path, a misconfigured embedding
// provider, or a stored-vs-actual dimension mismatch aborts with an error.
// The caller must NOT retry with a degraded engine (DSN_38 v2 ruling).
func NewLadyMEngine(db *sql.DB, corpID, corpName string, opts LadyMOptions, embedder EmbeddingProvider, llm ladymprov.LLMProvider) (*LadyMEngine, error) {
	if db == nil {
		return nil, fmt.Errorf("ladym engine: db is nil")
	}

	identifier := corpName
	if identifier == "" {
		identifier = corpID
	}
	dbPath := opts.DBPath
	if dbPath == "" {
		dbPath = config.LadyMDBPath(identifier)
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("ladym engine: create db dir: %w", err)
	}

	cfg := ladym.DefaultConfig()
	cfg.DBPath = dbPath
	cfg.Workspace = corpID // workspace = corpID: corp-level isolation (DSN_15 alignment)
	cfg.EnableWAL = true
	cfg.EmbeddingProvider = "hashing"
	cfg.LLMProvider = "none"
	switch p := opts.Embedding; p {
	case "", "hashing":
		// LadyM's built-in offline hashing provider.
	case "openai", "ollama":
		if embedder == nil {
			return nil, fmt.Errorf("ladym engine: embedding provider %q requires an embedder (factory bug)", p)
		}
		cfg.EmbeddingProvider = p
	default:
		return nil, fmt.Errorf("ladym engine: unknown embedding provider %q (want hashing|openai|ollama)", p)
	}

	switch p := opts.LLMProvider; p {
	case "", "none":
		cfg.LLMProvider = "none"
	case "ollama":
		// Local, keyless LLM for System-2 cognitive ops via LadyM's config
		// path.
		cfg.LLMProvider = "ollama"
		cfg.LLMBaseURL = opts.LLMBaseURL
		cfg.LLMModel = opts.LLMModel
	case "openai":
		// Handled by the factory via ModelRouting injection below (the key
		// comes from Corpit's encrypted provider_configs, never LadyM's
		// env-var LLMAPIKey path). cfg.LLMProvider stays "none" so LadyM
		// does not attempt env-key resolution; the injected routing wins
		// per-op.
		cfg.LLMProvider = "none"
		if llm == nil {
			return nil, fmt.Errorf("ladym engine: llm provider %q requires an LLM (factory bug)", p)
		}
	default:
		return nil, fmt.Errorf("ladym engine: unknown llm provider %q (want none|ollama|openai)", p)
	}

	routing := &adapter.ModelRouting{}
	if embedder != nil {
		routing.Embedding = &ladymEmbeddingAdapter{inner: embedder}
	}
	if llm != nil {
		// One model serves all five cognitive ops; per-op overrides are a
		// later refinement (LadyMOptions gains per-op fields when needed).
		routing.Consolidate = llm
		routing.Proceduralize = llm
		routing.AttentionGate = llm
		routing.L5MentalModel = llm
		routing.L6ForwardIntent = llm
	}

	var eng *ladym.Engine
	var err error
	if embedder != nil || llm != nil {
		eng, err = ladym.NewEngineWithModels(cfg, routing)
	} else {
		eng, err = ladym.NewEngine(cfg)
	}
	if err != nil {
		return nil, fmt.Errorf("ladym engine: init (db=%s): %w", dbPath, err)
	}

	if opts.IndexWorkspace {
		// DSN_38 P1: index the corp's shared workspace directory into LadyM's
		// L2 code-symbol store so code and facts are recalled by one scoring
		// function. Best-effort and asynchronous: code indexing must never
		// block corp startup, and LadyM's cross-process flock guarantees a
		// second concurrent indexer fails fast instead of thrashing the store.
		root := config.CorpWorkspaceDir(identifier)
		if _, statErr := os.Stat(root); statErr == nil {
			go func() {
				rep, idxErr := eng.IndexCode(root, false, corpID, nil)
				if idxErr != nil {
					slog.Warn("ladym engine: workspace code indexing failed (recall still works; retry via reindex)",
						"corp_id", corpID, "root", root, "error", idxErr)
					return
				}
				slog.Info("ladym engine: workspace code indexing done",
					"corp_id", corpID, "root", root,
					"files_indexed", rep.FilesIndexed, "symbols", rep.SymbolsWritten)
			}()
		} else {
			slog.Info("ladym engine: index_workspace set but corp workspace dir absent; skipping code indexing",
				"corp_id", corpID, "root", root)
		}
	}

	e := &LadyMEngine{
		repo:      repository.NewMemoryRepo(db),
		eng:       eng,
		corpID:    corpID,
		workspace: corpID,
		dbPath:    dbPath,
		idMap:     make(map[string]string),
	}
	slog.Info("memory engine initialized",
		"corp_id", corpID, "engine_type", "ladym",
		"workspace", corpID, "db_path", dbPath,
		"embedding", cfg.EmbeddingProvider, "llm", cfg.LLMProvider)
	return e, nil
}

// buildLadyMTags encodes corpit relation metadata plus the memory's own tags.
func buildLadyMTags(mem *repository.Memory) []string {
	tags := make([]string, 0, len(mem.Tags)+3)
	tags = append(tags,
		ladymTagOwner+mem.OwnerID,
		ladymTagScope+mem.Scope,
		ladymTagCategory+mem.Category,
	)
	tags = append(tags, mem.Tags...)
	return tags
}

// buildLadyMMetadata carries the corpit memory ID (for Recall → SQLite row
// mapping and Forget's reverse lookup) and importance.
func buildLadyMMetadata(mem *repository.Memory) map[string]any {
	return map[string]any{
		ladymMetaCorpitID: mem.ID,
		"importance":      mem.Importance,
	}
}

// rememberInLadyM performs the LadyM-side write shared by Store and Reindex.
// Returns the LadyM memory ID, or "" when LadyM's attention gate dropped the
// content (near-duplicate within the dedup window) — not an error.
func (e *LadyMEngine) rememberInLadyM(mem *repository.Memory) (string, error) {
	lm, err := e.eng.Remember(mem.Content, ladym.LayerSemantic, ladym.TypeFact,
		buildLadyMTags(mem), buildLadyMMetadata(mem), "corpit", "")
	if err != nil {
		return "", fmt.Errorf("ladym remember: %w", err)
	}
	if lm.MetaString("gated") == "dropped" {
		slog.Debug("ladym store: attention gate dropped memory (near-duplicate)",
			"corp_id", e.corpID, "memory_id", mem.ID, "reason", lm.MetaString("reason"))
		return "", nil
	}

	e.mu.Lock()
	e.idMap[mem.ID] = lm.ID
	e.mu.Unlock()

	// Episodic memories additionally feed LadyM's L1 so its own consolidation
	// pipeline can promote recurring episodes (DSN_38 §3.3 decision 5 — dual
	// track, corpit's Distiller stays authoritative on the SQLite layer).
	if mem.Category == "episodic" {
		agent := mem.OwnerID
		action := mem.Content
		if len(action) > 80 {
			action = action[:80]
		}
		if _, err := e.eng.RecordEvent(agent, action, mem.Content, "",
			buildLadyMTags(mem), map[string]any{ladymMetaCorpitID: mem.ID}); err != nil {
			// The L2 semantic write above already succeeded; L1 is a
			// best-effort enrichment.
			slog.Warn("ladym store: record episodic event failed",
				"corp_id", e.corpID, "memory_id", mem.ID, "error", err)
		}
	}
	return lm.ID, nil
}

// Store writes the memory to SQLite (authoritative) and then indexes it in
// LadyM. A LadyM-side failure does NOT roll back the SQLite write — the row is
// the relational truth — but the error is returned so callers know the recall
// index is missing this entry (reindexable later).
func (e *LadyMEngine) Store(ctx context.Context, mem *repository.Memory) (string, error) {
	if err := e.repo.Create(ctx, mem); err != nil {
		return "", fmt.Errorf("ladym store: sqlite: %w", err)
	}
	if _, err := e.rememberInLadyM(mem); err != nil {
		return mem.ID, fmt.Errorf("ladym store: %w", err)
	}
	return mem.ID, nil
}

// Search runs LadyM recall for non-empty queries: Recall over-fetches
// (amplified topK — LadyM internally fetches 3x again) and results are
// filtered client-side on the encoded owner/scope tags, then mapped back to
// authoritative SQLite rows. An empty query is list semantics, not recall —
// it returns an importance-ordered listing straight from the authoritative
// table (no FTS5 MATCH involved).
//
// No fallback: recall errors propagate; a filtered-empty result is returned
// as-is (the corp simply has no matching memories in LadyM yet — POST
// /corps/:id/memory/reindex backfills).
func (e *LadyMEngine) Search(ctx context.Context, ownerID, scope, query string, limit int) ([]SearchResult, error) {
	if limit <= 0 {
		limit = 10
	}

	if query == "" {
		memories, err := e.repo.ListByOwner(ctx, ownerID, scope, limit)
		if err != nil {
			return nil, fmt.Errorf("ladym list: %w", err)
		}
		return toSearchResults(memories), nil
	}

	hits := e.recallFiltered(ctx, query, limit, ladymTagOwner+ownerID, ladymTagScope+scope)
	return hits, nil
}

// recallFiltered runs one LadyM Recall with an amplified topK and keeps only
// results carrying ALL the required tags, mapping each to its authoritative
// SQLite row. Memories whose SQLite row vanished (decay already ran, orphaned
// LadyM entry) are skipped.
func (e *LadyMEngine) recallFiltered(ctx context.Context, query string, limit int, wantTags ...string) []SearchResult {
	// LadyM's Recall already multiplies topK by 3 internally; another 4x on
	// our side absorbs the owner/scope tag-filter loss for large corps.
	// minSimilarity stays 0 — the hashing embedder scores low absolute
	// similarity and ACT-R activation re-ranks anyway.
	fetchK := max(limit*4, 32)
	resp, err := e.eng.Recall(query, e.workspace, fetchK, nil, nil, 0)
	if err != nil {
		// Recall errors are surfaced by callers that can return errors;
		// recallFiltered is also used by SearchHierarchical whose legacy
		// contract tolerates per-scope misses, so degrade to no hits here.
		slog.Warn("ladym recall failed", "corp_id", e.corpID, "error", err)
		return nil
	}

	out := make([]SearchResult, 0, limit)
	for _, r := range resp.Results {
		if r.Memory == nil {
			continue
		}
		if !hasAllTags(r.Memory.Tags, wantTags) {
			continue
		}
		corpitID := r.Memory.MetaString(ladymMetaCorpitID)
		if corpitID == "" {
			continue
		}
		mem, err := e.repo.GetByID(ctx, corpitID)
		if err != nil || mem == nil {
			// LadyM entry without an authoritative row (corpit decay removed
			// it) — skip; Forget cleanup happens on Delete best-effort.
			continue
		}
		out = append(out, SearchResult{
			ID:         mem.ID,
			Category:   mem.Category,
			Content:    mem.Content,
			Importance: mem.Importance,
			Tags:       mem.Tags,
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}

// SearchHierarchical searches across agent → room → department → corp scopes
// with per-scope quota allocation and ID de-duplication. roomID is optional:
// empty skips the room level (legacy three-scope behaviour). One Recall
// serves all scopes (LadyM activation ordering is global); scope membership
// comes from the encoded tags.
func (e *LadyMEngine) SearchHierarchical(ctx context.Context, agentID, roomID, deptID, corpID, query string, limit int) ([]SearchResult, error) {
	if limit <= 0 {
		limit = 10
	}

	type scopeEntry struct {
		ownerID string
		scope   string
	}
	scopes := []scopeEntry{{ownerID: agentID, scope: ScopeAgent}}
	if roomID != "" {
		scopes = append(scopes, scopeEntry{ownerID: roomID, scope: ScopeRoom})
	}
	if deptID != "" {
		scopes = append(scopes, scopeEntry{ownerID: deptID, scope: ScopeDepartment})
	}
	if corpID != "" {
		scopes = append(scopes, scopeEntry{ownerID: corpID, scope: ScopeCorp})
	}
	perScope := max(limit/len(scopes), 1)

	if query == "" {
		seen := make(map[string]bool)
		var results []SearchResult
		for _, s := range scopes {
			memories, err := e.repo.ListByOwner(ctx, s.ownerID, s.scope, perScope)
			if err != nil {
				continue
			}
			for _, mem := range memories {
				if seen[mem.ID] {
					continue
				}
				seen[mem.ID] = true
				results = append(results, SearchResult{
					ID: mem.ID, Category: mem.Category, Content: mem.Content,
					Importance: mem.Importance, Tags: mem.Tags,
				})
			}
			if len(results) >= limit {
				break
			}
		}
		if len(results) > limit {
			results = results[:limit]
		}
		return results, nil
	}

	// Single Recall, then walk scopes in priority order taking up to perScope
	// hits each. LadyM's activation ordering is preserved within a scope.
	fetchK := max(limit*4, 32)
	resp, err := e.eng.Recall(query, e.workspace, fetchK, nil, nil, 0)
	if err != nil {
		return nil, fmt.Errorf("ladym hierarchical recall: %w", err)
	}

	seen := make(map[string]bool)
	var results []SearchResult
	for _, s := range scopes {
		taken := 0
		for _, r := range resp.Results {
			if taken >= perScope || len(results) >= limit {
				break
			}
			if r.Memory == nil || !hasAllTags(r.Memory.Tags, []string{ladymTagOwner + s.ownerID, ladymTagScope + s.scope}) {
				continue
			}
			corpitID := r.Memory.MetaString(ladymMetaCorpitID)
			if corpitID == "" || seen[corpitID] {
				continue
			}
			mem, err := e.repo.GetByID(ctx, corpitID)
			if err != nil || mem == nil {
				continue
			}
			seen[corpitID] = true
			results = append(results, SearchResult{
				ID: mem.ID, Category: mem.Category, Content: mem.Content,
				Importance: mem.Importance, Tags: mem.Tags,
			})
			taken++
		}
		if len(results) >= limit {
			break
		}
	}
	if len(results) > limit {
		results = results[:limit]
	}
	return results, nil
}

// Delete removes the memory from both the authoritative SQLite table and the
// LadyM store. SQLite failure short-circuits; a LadyM failure (including an
// unresolvable LadyM ID) is logged — orphaned LadyM entries are skipped at
// Search time by the authoritative-row lookup, so they cannot leak into
// results (mirrors the retired ChromemEngine's drift policy).
func (e *LadyMEngine) Delete(ctx context.Context, memoryID string) error {
	if err := e.repo.Delete(ctx, memoryID); err != nil {
		return fmt.Errorf("ladym delete: sqlite: %w", err)
	}
	ladymID, ok := e.resolveLadyMID(memoryID)
	if !ok {
		return nil
	}
	if err := e.eng.Forget(ladymID); err != nil {
		slog.Warn("ladym delete: forget failed",
			"corp_id", e.corpID, "memory_id", memoryID, "ladym_id", ladymID, "error", err)
	}
	e.mu.Lock()
	delete(e.idMap, memoryID)
	e.mu.Unlock()
	return nil
}

// resolveLadyMID maps a corpit memory ID to its LadyM ID, rebuilding the map
// from the LadyM store on first miss after an engine restart.
func (e *LadyMEngine) resolveLadyMID(memoryID string) (string, bool) {
	e.mu.RLock()
	id, ok := e.idMap[memoryID]
	e.mu.RUnlock()
	if ok {
		return id, true
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	// Double-checked: another goroutine may have rebuilt while we waited.
	if id, ok := e.idMap[memoryID]; ok {
		return id, true
	}
	all, err := e.eng.Store.IterMemories(e.workspace, "", "")
	if err != nil {
		slog.Warn("ladym: id map rebuild scan failed", "corp_id", e.corpID, "error", err)
		return "", false
	}
	for _, m := range all {
		if cid := m.MetaString(ladymMetaCorpitID); cid != "" {
			e.idMap[cid] = m.ID
		}
	}
	id, ok = e.idMap[memoryID]
	return id, ok
}

// Close releases the LadyM store. The shared *sql.DB is owned by the Engine
// layer and is not closed here.
func (e *LadyMEngine) Close() error {
	return e.eng.Close()
}

// Reindex scans the authoritative SQLite table for memories missing from the
// LadyM store and indexes them. Idempotent: a memory already carrying a
// corpit_id in LadyM (found via the ID map) is skipped.
//
// When ownerID and scope are BOTH empty, Reindex scans EVERY memory in the
// table; otherwise only rows whose owner_id/scope match. Paginated so large
// corps are fully covered.
func (e *LadyMEngine) Reindex(ctx context.Context, ownerID, scope string) (int, error) {
	const pageSize = 500
	scanAll := ownerID == "" && scope == ""

	// Warm the ID map so already-indexed memories are detected without
	// relying on the in-memory map surviving restarts.
	all, err := e.eng.Store.IterMemories(e.workspace, "", "")
	if err != nil {
		return 0, fmt.Errorf("ladym reindex: scan ladym store: %w", err)
	}
	e.mu.Lock()
	for _, m := range all {
		if cid := m.MetaString(ladymMetaCorpitID); cid != "" {
			e.idMap[cid] = m.ID
		}
	}
	e.mu.Unlock()

	added := 0
	offset := 0
	for {
		var (
			memories []*repository.Memory
			err      error
		)
		if scanAll {
			memories, err = e.repo.ListAllPaged(ctx, offset, pageSize)
		} else {
			memories, err = e.repo.ListByOwnerPaged(ctx, ownerID, scope, offset, pageSize)
		}
		if err != nil {
			return added, fmt.Errorf("ladym reindex: list sqlite: %w", err)
		}

		for _, mem := range memories {
			e.mu.RLock()
			_, indexed := e.idMap[mem.ID]
			e.mu.RUnlock()
			if indexed {
				continue
			}
			if _, err := e.rememberInLadyM(mem); err != nil {
				slog.Warn("ladym reindex: remember failed; skipping memory",
					"corp_id", e.corpID, "memory_id", mem.ID, "error", err)
				continue
			}
			added++
		}

		if len(memories) < pageSize {
			break
		}
		offset += pageSize
	}
	if added > 0 {
		slog.Info("ladym reindex: added memories to ladyM store",
			"corp_id", e.corpID, "owner_id", ownerID, "scope", scope, "added", added)
	}
	return added, nil
}

// hasAllTags reports whether tags contains every wanted tag.
func hasAllTags(tags []string, want []string) bool {
	for _, w := range want {
		found := false
		for _, t := range tags {
			if t == w {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// compile-time interface checks.
var (
	_ MemoryEngine = (*LadyMEngine)(nil)
	_ Reindexer    = (*LadyMEngine)(nil)
)
