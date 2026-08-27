package memory

import (
	"context"
	"io"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// MemoryEngine is the Strategy interface that decouples memory storage and
// retrieval mechanics from the Manager. LadyMEngine is the sole
// implementation (DSN_38) — LadyM is Corpit's de facto memory standard.
//
// The interface intentionally exposes only search-semantics methods. Methods
// that read directly from the authoritative SQLite layer (ListByOwner /
// Reflect / SyncToFile) stay on Manager because their behaviour is identical
// regardless of engine — SQLite keeps relational authority (decay, distill,
// MCP/API metadata views) while LadyM owns recall quality and cognitive
// evolution.
type MemoryEngine interface {
	// Store persists a memory. Implementations MUST write to the SQLite
	// memories table (the authoritative metadata layer) and SHOULD
	// additionally update the LadyM index. Returns the assigned memory ID.
	Store(ctx context.Context, mem *repository.Memory) (string, error)

	// Search retrieves memories for an owner within a scope.
	//
	// When query is non-empty the engine performs LadyM recall (vector
	// similarity + ACT-R activation, filtered by encoded owner/scope tags).
	// When query is empty the engine returns memories ordered by importance
	// (descending) up to limit — list semantics read from the authoritative
	// table, not recall.
	Search(ctx context.Context, ownerID, scope, query string, limit int) ([]SearchResult, error)

	// SearchHierarchical searches across scope levels (agent → room →
	// department → corp), merging and de-duplicating results by ID. Each scope
	// gets an equal share of the limit (perScope = limit / len(scopes)).
	// roomID is optional: when empty the room level is skipped.
	SearchHierarchical(ctx context.Context, agentID, roomID, deptID, corpID, query string, limit int) ([]SearchResult, error)

	// Delete removes a memory by ID. Implementations MUST delete from the
	// SQLite memories table and SHOULD additionally remove the LadyM index
	// entry to keep search results consistent.
	Delete(ctx context.Context, memoryID string) error

	// Close releases engine-held resources (the LadyM store). The shared
	// *sql.DB handle is owned by the Engine layer and must not be closed.
	io.Closer
}

// Reindexer is the capability implemented by engines that maintain an
// auxiliary search index alongside the authoritative SQLite layer.
// LadyMEngine implements it; Manager.Reindex delegates to it so the
// POST /corps/:id/memory/reindex endpoint can backfill the LadyM store.
//
// The Reindex method scans SQLite for memories missing from the LadyM store
// and adds them, returning the count of newly indexed memories.
type Reindexer interface {
	Reindex(ctx context.Context, ownerID, scope string) (int, error)
}
