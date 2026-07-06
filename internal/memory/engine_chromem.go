package memory

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/philippgille/chromem-go"
)

// ChromemEngine is the MemoryEngine implementation backed by chromem-go
// (pure-Go vector database) for semantic search, with SQLite FTS5 retained as
// both the authoritative metadata store and the search fallback path.
//
// Design (DSN_28 §6.1): SQLite remains the source of truth. chromem-go acts
// as a search-side index. Store writes SQLite first, then attempts to add the
// document to the vector index. Search embeds the query and asks chromem-go
// for the nearest neighbours, then loads full Memory rows from SQLite by ID
// to get the authoritative importance / accessed_at values. If embedding or
// vector search fails, the engine falls back to FTS5 keyword search so the
// caller never sees a hard failure just because the embedding backend is down.
type ChromemEngine struct {
	repo       *repository.MemoryRepo
	db         *sql.DB
	fts5       *FTS5Engine // used for empty-query listing and fallback
	collection *chromem.Collection
	embedder   EmbeddingProvider
	corpID     string
}

// defaultCollectionName is the base name used when the caller does not
// explicitly set ChromemOptions.CollectionName.
const defaultCollectionName = "memories"

// NewChromemEngine constructs a ChromemEngine bound to the given SQLite DB
// and on-disk chromem-go persistence directory.
//
// Persistence directory: config.ChromemDir(corpName), i.e.
// ~/.corpit/corps/{corpName}/chromem/. corpName falls back to corpID when
// empty (e.g. when the engine is constructed without a corp record on hand).
//
// Collection naming (20260706 todo risk #3 — dimension locking):
//
//   - When CollectionName is EMPTY (the default), the effective name is
//     "{defaultCollectionName}_{dimensions}" (e.g. "memories_768" for
//     nomic-embed-text, "memories_1024" for mxbai-embed-large). This
//     automatically isolates models with different vector dimensions into
//     separate collections, so switching model = switching collection = no
//     dimension-mismatch rejection from chromem-go.
//   - When CollectionName is explicitly set, it is used verbatim. The caller
//     is responsible for ensuring it matches the model's dimension; a
//     dimension mismatch will cause chromem-go to reject writes with a
//     dimension error (which ChromemEngine logs as a warning and degrades to
//     FTS5). This path is for advanced users who want stable collection names
//     across restarts with the same model.
//
// embedder is required (nil returns an error). Use NewOpenAIEmbedder /
// NewOllamaEmbedder from the factory; tests can pass a fake.
func NewChromemEngine(db *sql.DB, corpID, corpName string, opts ChromemOptions, embedder EmbeddingProvider) (*ChromemEngine, error) {
	if db == nil {
		return nil, fmt.Errorf("chromem engine: db is nil")
	}
	if embedder == nil {
		return nil, fmt.Errorf("chromem engine: embedder is nil")
	}

	// Resolve persistence directory: prefer corpName for human-readable paths,
	// fall back to corpID (still unique and stable).
	identifier := corpName
	if identifier == "" {
		identifier = corpID
	}
	dir := config.ChromemDir(identifier)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("chromem engine: create dir %s: %w", dir, err)
	}

	chromemDB, err := chromem.NewPersistentDB(dir, true)
	if err != nil {
		return nil, fmt.Errorf("chromem engine: open persistent db: %w", err)
	}

	// Resolve collection name with dimension-based auto-suffixing.
	collectionName := effectiveCollectionName(opts, embedder.Dimensions())

	collection, err := chromemDB.GetOrCreateCollection(collectionName, nil, asChromemEmbeddingFunc(embedder))
	if err != nil {
		return nil, fmt.Errorf("chromem engine: get/create collection %q: %w", collectionName, err)
	}

	return &ChromemEngine{
		repo:       repository.NewMemoryRepo(db),
		db:         db,
		fts5:       NewFTS5Engine(db),
		collection: collection,
		embedder:   embedder,
		corpID:     corpID,
	}, nil
}

// effectiveCollectionName computes the chromem-go collection name from the
// options and the embedder's vector dimension count.
//
// When the caller explicitly set opts.CollectionName, it is returned as-is
// (with a logged warning about the dimension-locking caveat). Otherwise the
// name is "{defaultCollectionName}_{dims}" so different models land in
// different collections automatically.
func effectiveCollectionName(opts ChromemOptions, dims int) string {
	if opts.CollectionName != "" {
		// Explicit override: use the user's name. Log a breadcrumb so operators
		// who later switch models know they may need to change the collection
		// name too.
		slog.Info("chromem: using explicit collection name",
			"collection_name", opts.CollectionName, "dimensions", dims)
		return opts.CollectionName
	}
	return fmt.Sprintf("%s_%d", defaultCollectionName, dims)
}

// Store writes the memory to SQLite (authoritative) and then indexes it in
// chromem-go. Embedding or index failures do NOT roll back the SQLite write
// — the memory remains queryable via FTS5 fallback.
func (e *ChromemEngine) Store(ctx context.Context, mem *repository.Memory) (string, error) {
	// 1. Authoritative SQLite write.
	if err := e.repo.Create(ctx, mem); err != nil {
		return "", fmt.Errorf("chromem store: sqlite: %w", err)
	}

	// 2. Best-effort vector index update. Pre-compute the embedding so
	//    chromem-go does not invoke its internal embedding func (we want
	//    our own EmbeddingProvider to be the single embedding code path).
	embedding, err := e.embedder.Embed(ctx, mem.Content)
	if err != nil {
		// Embedding backend unavailable (no API key, network down, etc.).
		// Memory is already persisted in SQLite; FTS5 search will find it.
		slog.Warn("chromem store: embedding failed; memory stored but not in vector index",
			"corp_id", e.corpID, "memory_id", mem.ID, "error", err)
		return mem.ID, nil
	}

	doc := chromem.Document{
		ID:        mem.ID,
		Content:   mem.Content,
		Embedding: embedding,
		Metadata: map[string]string{
			"category":   mem.Category,
			"owner_id":   mem.OwnerID,
			"scope":      mem.Scope,
			"importance": fmt.Sprintf("%v", mem.Importance),
		},
	}
	if err := e.collection.AddDocument(ctx, doc); err != nil {
		slog.Warn("chromem store: vector index write failed; memory stored but not indexed",
			"corp_id", e.corpID, "memory_id", mem.ID, "error", err)
		// PersistentDB writes synchronously, so no flush needed.
	}
	return mem.ID, nil
}

// Search performs semantic vector search when a query is given, loading full
// memory rows from SQLite by ID. When the embedding backend or vector query
// fails, it falls back to FTS5 keyword search. Empty query delegates to
// FTS5Engine (importance-ordered listing) — semantic search has no useful
// "list all" mode.
func (e *ChromemEngine) Search(ctx context.Context, ownerID, scope, query string, limit int) ([]SearchResult, error) {
	if limit <= 0 {
		limit = 10
	}

	// Empty query → list by importance (no semantic meaning to embed).
	if query == "" {
		return e.fts5.Search(ctx, ownerID, scope, query, limit)
	}

	// Embed query via our provider (single embedding code path).
	queryVec, err := e.embedder.Embed(ctx, query)
	if err != nil {
		slog.Warn("chromem search: query embedding failed; falling back to FTS5",
			"corp_id", e.corpID, "error", err)
		return e.fts5.Search(ctx, ownerID, scope, query, limit)
	}

	// Vector search, filtered by owner_id + scope.
	where := map[string]string{
		"owner_id": ownerID,
		"scope":    scope,
	}
	// Over-fetch so SQLite-side filtering (none today, but reserved for
	// future category filters) has headroom. chromem-go rejects nResults
	// larger than the collection's total document count, so cap at Count().
	nResults := limit * 2
	if count := e.collection.Count(); count > 0 && nResults > count {
		nResults = count
	}
	results, err := e.collection.QueryEmbedding(ctx, queryVec, nResults, where, nil)
	if err != nil {
		slog.Warn("chromem search: vector query failed; falling back to FTS5",
			"corp_id", e.corpID, "error", err)
		return e.fts5.Search(ctx, ownerID, scope, query, limit)
	}

	// Load full Memory rows from SQLite (authoritative importance/accessed_at)
	// and project to SearchResult. Cap at the caller's limit.
	out := make([]SearchResult, 0, limit)
	for _, r := range results {
		mem, err := e.repo.GetByID(ctx, r.ID)
		if err != nil {
			// Index/SQLite drift; skip this ID but keep going.
			slog.Warn("chromem search: memory present in vector index but missing from sqlite",
				"corp_id", e.corpID, "memory_id", r.ID, "error", err)
			continue
		}
		// Defensive: chromem's filter is per-metadata, but the metadata we
		// stored was a snapshot at Store time. Re-check owner/scope from the
		// authoritative row in case it changed.
		if mem.OwnerID != ownerID || mem.Scope != scope {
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
	return out, nil
}

// SearchHierarchical delegates to the FTS5Engine implementation. Vector
// semantic search across heterogeneous scopes (agent/dept/corp) would require
// per-scope embedding queries and per-scope quota allocation; for now the
// FTS5 keyword path is good enough and preserves the legacy behaviour. A
// future Phase can swap in vector-aware hierarchical search if needed.
func (e *ChromemEngine) SearchHierarchical(ctx context.Context, agentID, deptID, corpID, query string, limit int) ([]SearchResult, error) {
	return e.fts5.SearchHierarchical(ctx, agentID, deptID, corpID, query, limit)
}

// Delete removes the memory from both SQLite and the chromem-go index. SQLite
// failure short-circuits (returning the error); chromem failure is logged but
// not returned, since the SQLite row is gone and future searches will not
// surface the ID anyway (the orphaned vector entry will fail the
// repo.GetByID lookup in Search and be skipped).
func (e *ChromemEngine) Delete(ctx context.Context, memoryID string) error {
	if err := e.repo.Delete(ctx, memoryID); err != nil {
		return fmt.Errorf("chromem delete: sqlite: %w", err)
	}
	if err := e.collection.Delete(ctx, nil, nil, memoryID); err != nil {
		slog.Warn("chromem delete: vector index cleanup failed",
			"corp_id", e.corpID, "memory_id", memoryID, "error", err)
	}
	return nil
}

// Close is a no-op. chromem-go's PersistentDB writes synchronously per
// operation, so there is no buffer to flush and no underlying resource to
// release. The shared *sql.DB is owned by the Engine layer.
func (e *ChromemEngine) Close() error { return nil }

// Reindex scans SQLite for memories missing from the chromem-go index and
// adds them. Use it after switching a corp's engine from FTS5 to chromem, or
// to recover from a period of embedding-backend outage.
//
// When ownerID and scope are BOTH empty, Reindex scans EVERY memory in the
// table (the "scan all" path, used by the UI reindex button and the default
// POST /corps/:id/memory/reindex with no body). Otherwise it scans only
// memories whose owner_id and scope columns exactly equal the arguments.
//
// Scanning is paginated (pageSize memories per SQL round-trip) so corps with
// more memories than a single batch are fully covered — the previous
// implementation issued one LIMIT 500 query and silently dropped everything
// past row 500.
//
// The returned count is the number of memories newly added to the vector
// index (already-indexed memories are skipped).
//
// Reindex does NOT delete vector entries whose SQLite row was removed —
// chromem-go's Delete is by ID, and the orphaned entries are already
// filtered out at Search time by the repo.GetByID lookup.
func (e *ChromemEngine) Reindex(ctx context.Context, ownerID, scope string) (int, error) {
	const pageSize = 500
	scanAll := ownerID == "" && scope == ""

	added := 0
	offset := 0
	for {
		// Load the next page of memories from SQLite. The "scan all" path
		// uses ListAllPaged (no owner/scope filter) so it visits every row;
		// the filtered path uses ListByOwnerPaged for a specific owner/scope.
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
			return added, fmt.Errorf("chromem reindex: list sqlite: %w", err)
		}

		for _, mem := range memories {
			// Skip if already indexed.
			if _, err := e.collection.GetByID(ctx, mem.ID); err == nil {
				continue
			}

			embedding, err := e.embedder.Embed(ctx, mem.Content)
			if err != nil {
				slog.Warn("chromem reindex: embedding failed; skipping memory",
					"corp_id", e.corpID, "memory_id", mem.ID, "error", err)
				continue
			}
			doc := chromem.Document{
				ID:        mem.ID,
				Content:   mem.Content,
				Embedding: embedding,
				Metadata: map[string]string{
					"category":   mem.Category,
					"owner_id":   mem.OwnerID,
					"scope":      mem.Scope,
					"importance": fmt.Sprintf("%v", mem.Importance),
				},
			}
			if err := e.collection.AddDocument(ctx, doc); err != nil {
				slog.Warn("chromem reindex: add document failed; skipping memory",
					"corp_id", e.corpID, "memory_id", mem.ID, "error", err)
				continue
			}
			added++
		}

		// Few than pageSize rows means we have exhausted the table.
		if len(memories) < pageSize {
			break
		}
		offset += pageSize
	}
	if added > 0 {
		slog.Info("chromem reindex: added memories to vector index",
			"corp_id", e.corpID, "owner_id", ownerID, "scope", scope, "added", added)
	}
	return added, nil
}
