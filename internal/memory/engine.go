package memory

import (
	"context"
	"io"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// MemoryEngine is the Strategy interface that decouples memory storage and
// retrieval mechanics from the Manager. Implementations may back onto SQLite
// FTS5 (default), a vector store (chromem-go), or a hybrid of both.
//
// The interface intentionally exposes only search-semantics methods. Methods
// that read directly from the authoritative SQLite layer (ListByOwner /
// Reflect / SyncToFile) stay on Manager because their behaviour is identical
// regardless of engine — see DSN_28 §6.1 (decay and authority continue to act
// on the SQLite memories table; engines are search-side indexes only).
type MemoryEngine interface {
	// Store persists a memory. Implementations MUST write to the SQLite
	// memories table (the authoritative metadata layer) and MAY additionally
	// update an auxiliary index. Returns the assigned memory ID.
	Store(ctx context.Context, mem *repository.Memory) (string, error)

	// Search retrieves memories for an owner within a scope.
	//
	// When query is non-empty the engine performs its native search
	// (FTS5 keywords for FTS5Engine, vector similarity for ChromemEngine).
	// When query is empty the engine returns memories ordered by
	// importance (descending) up to limit.
	Search(ctx context.Context, ownerID, scope, query string, limit int) ([]SearchResult, error)

	// SearchHierarchical searches across scope levels (agent → department →
	// corp), merging and de-duplicating results by ID. Each scope gets an
	// equal share of the limit (perScope = limit / len(scopes)).
	SearchHierarchical(ctx context.Context, agentID, deptID, corpID, query string, limit int) ([]SearchResult, error)

	// Delete removes a memory by ID. Implementations MUST delete from the
	// SQLite memories table and SHOULD additionally remove any auxiliary
	// index entries to keep search results consistent.
	Delete(ctx context.Context, memoryID string) error

	// Close releases engine-held resources. For engines without resources
	// (e.g. FTS5Engine) this is a no-op and never returns an error.
	io.Closer
}

// Reindexer is an optional capability implemented by engines that maintain an
// auxiliary search index alongside the authoritative SQLite layer (e.g.
// ChromemEngine). Engines without an auxiliary index (FTS5Engine) do not
// implement this interface; Manager.Reindex returns an error in that case.
//
// The Reindex method scans SQLite for memories missing from the auxiliary
// index and adds them, returning the count of newly indexed memories. Callers
// use it after switching a corp's engine from FTS5 to chromem, or to recover
// from a period of embedding-backend outage.
type Reindexer interface {
	Reindex(ctx context.Context, ownerID, scope string) (int, error)
}
