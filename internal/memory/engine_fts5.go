package memory

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// FTS5Engine is the MemoryEngine implementation backed by SQLite FTS5 full-text
// search. It is the default engine and preserves the exact pre-DSN_28 search
// behaviour, ensuring zero regression for corps that do not opt into a custom
// engine.
//
// All search operations route through repository.MemoryRepo, which performs the
// same FTS5 MATCH queries (with ListByOwner fallback) used by the legacy
// Manager implementation. Close is a no-op because FTS5 holds no auxiliary
// resources beyond the shared *sql.DB which is owned by the Engine.
type FTS5Engine struct {
	repo *repository.MemoryRepo
	db   *sql.DB
}

// NewFTS5Engine constructs an FTS5Engine bound to the given database handle.
// The handle is shared with the caller; Close does not close it.
func NewFTS5Engine(db *sql.DB) *FTS5Engine {
	return &FTS5Engine{
		repo: repository.NewMemoryRepo(db),
		db:   db,
	}
}

// Store writes a memory via the SQLite MemoryRepo and returns the assigned ID.
func (e *FTS5Engine) Store(ctx context.Context, mem *repository.Memory) (string, error) {
	if err := e.repo.Create(ctx, mem); err != nil {
		return "", fmt.Errorf("fts5 store: %w", err)
	}
	return mem.ID, nil
}

// Search performs FTS5 keyword search, falling back to importance-ordered
// listing when the query is empty or FTS5 returns an error. This mirrors the
// legacy Manager.Search behaviour exactly.
func (e *FTS5Engine) Search(ctx context.Context, ownerID, scope, query string, limit int) ([]SearchResult, error) {
	if limit <= 0 {
		limit = 10
	}

	if query != "" {
		memories, err := e.repo.Search(ctx, query, ownerID, scope, limit)
		if err != nil {
			// FTS5 failure (malformed query, schema glitch) falls back to
			// a plain importance-ordered listing — same as legacy Manager.
			memories, err = e.repo.ListByOwner(ctx, ownerID, scope, limit)
			if err != nil {
				return nil, fmt.Errorf("fts5 search fallback: %w", err)
			}
		}
		return toSearchResults(memories), nil
	}

	memories, err := e.repo.ListByOwner(ctx, ownerID, scope, limit)
	if err != nil {
		return nil, fmt.Errorf("fts5 list: %w", err)
	}
	return toSearchResults(memories), nil
}

// SearchHierarchical searches across agent → department → corp scopes with
// per-scope quota allocation and ID-based de-duplication, mirroring the legacy
// Manager.SearchHierarchical behaviour exactly.
func (e *FTS5Engine) SearchHierarchical(ctx context.Context, agentID, deptID, corpID, query string, limit int) ([]SearchResult, error) {
	if limit <= 0 {
		limit = 10
	}

	type scopeEntry struct {
		ownerID string
		scope   string
	}

	scopes := []scopeEntry{{ownerID: agentID, scope: ScopeAgent}}
	if deptID != "" {
		scopes = append(scopes, scopeEntry{ownerID: deptID, scope: ScopeDepartment})
	}
	if corpID != "" {
		scopes = append(scopes, scopeEntry{ownerID: corpID, scope: ScopeCorp})
	}

	// Go 1.21+ builtin max replaces the prior if-less-than-1 clamp. Each
	// scope must receive at least one slot so a relevant high-tier memory is
	// not starved by a small limit.
	perScope := max(limit/len(scopes), 1)

	seen := make(map[string]bool)
	var results []SearchResult

	for _, s := range scopes {
		hits, err := e.repo.Search(ctx, query, s.ownerID, s.scope, perScope)
		if err != nil {
			hits, _ = e.repo.ListByOwner(ctx, s.ownerID, s.scope, perScope)
		}
		for _, mem := range hits {
			if seen[mem.ID] {
				continue
			}
			seen[mem.ID] = true
			results = append(results, SearchResult{
				ID:         mem.ID,
				Category:   mem.Category,
				Content:    mem.Content,
				Importance: mem.Importance,
				Tags:       mem.Tags,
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

// Delete removes a memory by ID from the SQLite memories table.
func (e *FTS5Engine) Delete(ctx context.Context, memoryID string) error {
	if err := e.repo.Delete(ctx, memoryID); err != nil {
		return fmt.Errorf("fts5 delete: %w", err)
	}
	return nil
}

// Close is a no-op for FTS5Engine: the *sql.DB handle is owned by the Engine
// and shared with other components, so the engine must not close it.
func (e *FTS5Engine) Close() error { return nil }
