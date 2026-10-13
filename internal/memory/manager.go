package memory

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

const (
	ScopeAgent      = "agent"
	ScopeRoom       = "room"
	ScopeDepartment = "department"
	ScopeCorp       = "corp"
)

// Attribution tag prefixes for cross-chat memory (PROD memory roadmap task A).
// They ride the existing Memory.Tags channel — no DDL change — and are encoded
// into LadyM tags by buildLadyMTags automatically, so recall can filter or
// weight on them client-side.
const (
	// TagPrefixChat marks which chat room an episodic memory was formed in:
	// TagPrefixChat + roomID. Lets an agent distinguish "learned this in room
	// A" from "learned this in room B" while both live in its agent-scoped
	// memory pool.
	TagPrefixChat = "chat:"
	// TagPrefixSpeaker marks who said the triggering message:
	// TagPrefixSpeaker + senderID. Humans carry the "human" placeholder until
	// a real user-identity model lands (P2); the tag is a free string so the
	// upgrade needs no migration.
	TagPrefixSpeaker = "speaker:"
)

// Manager manages all memory operations across scopes.
//
// It holds two collaborators:
//
//   - engine: a MemoryEngine Strategy (LadyM — the sole engine, DSN_38;
//     swappable per corp via NewManagerWithEngine / ReplaceEngine). The
//     engine handles the search-semantics methods Store / Search /
//     SearchHierarchical / Delete.
//   - repo: a *repository.MemoryRepo bound to the authoritative SQLite layer.
//     It serves the auxiliary, engine-agnostic methods ListByOwner / Reflect /
//     SyncToFile, which always read directly from SQLite (SQLite is the
//     authoritative metadata layer; LadyM owns recall quality).
//
// Both collaborators share the same *sql.DB handle. This split keeps the
// MemoryEngine interface narrow (search semantics only) while preserving the
// exact behaviour of every legacy Manager method.
type Manager struct {
	engine MemoryEngine
	repo   *repository.MemoryRepo
	db     *sql.DB
	mu     sync.RWMutex
	// hybridSearch, when enabled (features.hybrid_memory_search, DSN_42 W3),
	// routes query-bearing Search calls through the RRF ensemble of the
	// LadyM vector leg and the SQLite FTS5 keyword leg.
	hybridSearch bool
}

// NewManager creates a memory manager whose engine is not yet initialized.
//
// The returned Manager REJECTS Store/Search/Delete/SearchHierarchical with an
// error until an engine is attached via NewManagerWithEngine or
// ReplaceEngine. This is intentional (DSN_38 fail-fast): with LadyM as the
// sole engine there is no safe built-in default — Engine.StartWithCorpID
// builds the corp's LadyMEngine and swaps it in immediately after boot.
//
// Engine-agnostic methods (ListByOwner / Reflect / SyncToFile) work without
// an engine because they read the authoritative SQLite layer directly.
func NewManager(db *sql.DB, opts ...ManagerOption) *Manager {
	m := &Manager{
		engine: nil,
		repo:   repository.NewMemoryRepo(db),
		db:     db,
	}
	for _, o := range opts {
		o(m)
	}
	return m
}

// ManagerOption customizes Manager construction.
type ManagerOption func(*Manager)

// WithHybridSearch enables the RRF hybrid retrieval path (DSN_42 W3).
func WithHybridSearch(enabled bool) ManagerOption {
	return func(m *Manager) { m.hybridSearch = enabled }
}

// NewManagerWithEngine creates a memory manager backed by the given engine.
// The engine is typically obtained from NewMemoryEngineWithDeps. The Manager
// takes ownership of the engine for the purposes of Close (the caller should
// not close it independently), but does NOT take ownership of db (the db
// handle is shared with the Engine layer and closed separately).
func NewManagerWithEngine(engine MemoryEngine, db *sql.DB, opts ...ManagerOption) *Manager {
	m := &Manager{
		engine: engine,
		repo:   repository.NewMemoryRepo(db),
		db:     db,
	}
	for _, o := range opts {
		o(m)
	}
	return m
}

// StoreResult is the return value of a Store operation.
type StoreResult struct {
	ID string `json:"id"`
}

// errEngineNotReady is returned by engine-backed methods when no engine has
// been attached yet (see NewManager).
var errEngineNotReady = fmt.Errorf("memory engine not initialized: corp has not started (DSN_38 — LadyM is attached by Engine.StartWithCorpID)")

// Store persists a new memory entry via the configured engine.
func (m *Manager) Store(ctx context.Context, ownerID, scope, category, content string, importance float64, tags []string) (*StoreResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.engine == nil {
		return nil, fmt.Errorf("store memory: %w", errEngineNotReady)
	}

	mem := &repository.Memory{
		Scope:      scope,
		OwnerID:    ownerID,
		Category:   category,
		Content:    content,
		Importance: importance,
		Tags:       tags,
	}
	id, err := m.engine.Store(ctx, mem)
	if err != nil {
		return nil, fmt.Errorf("store memory: %w", err)
	}
	return &StoreResult{ID: id}, nil
}

// SearchResult holds a single search hit.
type SearchResult struct {
	ID         string   `json:"id"`
	Category   string   `json:"category"`
	Content    string   `json:"content"`
	Importance float64  `json:"importance"`
	Tags       []string `json:"tags"`
}

// Search performs recall within a given scope via the configured engine.
func (m *Manager) Search(ctx context.Context, ownerID, scope, query string, limit int) ([]SearchResult, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.engine == nil {
		return nil, fmt.Errorf("search memories: %w", errEngineNotReady)
	}

	if limit <= 0 {
		limit = 10
	}

	var results []SearchResult
	if m.hybridSearch && query != "" {
		// DSN_42 W3: RRF fusion of the vector leg and the FTS5 keyword leg.
		// The legs read m.engine / m.repo directly (not this method), so no
		// re-entrant locking is involved.
		var err error
		results, err = m.runHybridSearch(ctx, ownerID, scope, query, limit)
		if err != nil {
			return nil, fmt.Errorf("search memories: %w", err)
		}
	} else {
		var err error
		results, err = m.engine.Search(ctx, ownerID, scope, query, limit)
		if err != nil {
			return nil, fmt.Errorf("search memories: %w", err)
		}
	}

	if results == nil {
		results = []SearchResult{}
	}

	// Update accessed_at for returned memories (non-blocking best-effort).
	// NOTE: This pre-existing goroutine uses a bare `go` rather than errgroup.
	// DSN_28 Phase 1 explicitly scopes out touching this line (avoiding
	// scope creep); the engine layer and any new concurrent code follow the
	// errgroup rule.
	if len(results) > 0 {
		go func() {
			for _, r := range results {
				m.db.ExecContext(context.Background(),
					"UPDATE memories SET accessed_at = CURRENT_TIMESTAMP WHERE id = ?", r.ID)
			}
		}()
	}

	return results, nil
}

// Delete removes a memory entry by ID via the configured engine.
func (m *Manager) Delete(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.engine == nil {
		return fmt.Errorf("delete memory: %w", errEngineNotReady)
	}
	if err := m.engine.Delete(ctx, id); err != nil {
		return fmt.Errorf("delete memory: %w", err)
	}
	return nil
}

// ListByOwner returns memories for an owner/scope, ordered by importance.
//
// This method reads directly from the authoritative SQLite layer rather than
// going through the engine: the result ordering (importance DESC, created_at
// DESC) is identical for every engine and is not affected by the search
// strategy. Keeping it on repo preserves the legacy behaviour byte-for-byte.
func (m *Manager) ListByOwner(ctx context.Context, ownerID, scope string, limit int) ([]*repository.Memory, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.repo.ListByOwner(ctx, ownerID, scope, limit)
}

// ListByCategory returns the most recent memories for an owner/scope filtered
// to one category (created_at DESC). Like ListByOwner it reads the
// authoritative SQLite layer: category membership is relational metadata the
// recall engine cannot filter on.
func (m *Manager) ListByCategory(ctx context.Context, ownerID, scope, category string, limit int) ([]*repository.Memory, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.repo.ListByCategory(ctx, ownerID, scope, category, limit)
}

// Reflect summarizes memories for a given owner on a topic.
//
// Per DSN_38 §3.3 decision 1 every recall path routes through the engine
// (LadyM) — reflection is semantic recall over a topic, so a non-empty topic
// goes through engine.Search; only an empty topic (list semantics) or an
// engine failure falls back to the authoritative SQLite layer via
// repo.ListByOwner.
func (m *Manager) Reflect(ctx context.Context, ownerID, scope, topic string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var results []SearchResult
	if topic != "" && m.engine != nil {
		hits, err := m.engine.Search(ctx, ownerID, scope, topic, 20)
		if err == nil {
			results = hits
		}
	}
	if len(results) == 0 {
		memories, _ := m.repo.ListByOwner(ctx, ownerID, scope, 20)
		results = make([]SearchResult, 0, len(memories))
		for _, mem := range memories {
			results = append(results, SearchResult{
				ID: mem.ID, Category: mem.Category, Content: mem.Content,
				Importance: mem.Importance, Tags: mem.Tags,
			})
		}
	}

	if len(results) == 0 {
		return "No memories found on this topic.", nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Reflection on '%s' (%d memories):\n\n", topic, len(results)))
	for i, mem := range results {
		sb.WriteString(fmt.Sprintf("%d. [%s] (importance: %.1f) %s\n", i+1, mem.Category, mem.Importance, mem.Content))
	}
	return sb.String(), nil
}

// SearchHierarchical searches memories across multiple scope levels
// (agent → room → department → corp), merging results and deduplicating by
// ID. roomID is optional: when empty the room level is skipped.
func (m *Manager) SearchHierarchical(ctx context.Context, agentID, roomID, deptID, corpID, query string, limit int) ([]SearchResult, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.engine == nil {
		return nil, fmt.Errorf("search hierarchical: %w", errEngineNotReady)
	}

	if limit <= 0 {
		limit = 10
	}

	results, err := m.engine.SearchHierarchical(ctx, agentID, roomID, deptID, corpID, query, limit)
	if err != nil {
		return nil, fmt.Errorf("search hierarchical: %w", err)
	}
	if results == nil {
		results = []SearchResult{}
	}
	return results, nil
}

// SyncToFile writes all memories for an agent to a human-readable markdown file
// at the given directory (typically the agent's memory/ workspace directory).
//
// Sync operates on the authoritative SQLite row set (all memories for an
// owner/scope ordered by importance), not on search results, so it uses repo
// directly and is independent of the configured engine.
func (m *Manager) SyncToFile(ctx context.Context, ownerID, scope, memDir string) error {
	m.mu.RLock()
	defer m.mu.RUnlock()

	memories, err := m.repo.ListByOwner(ctx, ownerID, scope, 500)
	if err != nil {
		return fmt.Errorf("list memories for sync: %w", err)
	}

	var sb strings.Builder
	sb.WriteString("# Agent Memories\n\n")
	sb.WriteString(fmt.Sprintf("> Auto-synced from database. Owner: %s, Scope: %s\n\n", ownerID, scope))

	if len(memories) == 0 {
		sb.WriteString("_No memories stored yet._\n")
	} else {
		for _, mem := range memories {
			sb.WriteString(fmt.Sprintf("## [%s] importance=%.2f\n\n", mem.Category, mem.Importance))
			sb.WriteString(mem.Content)
			sb.WriteString("\n\n---\n\n")
		}
	}

	if err := os.MkdirAll(memDir, 0o755); err != nil {
		return fmt.Errorf("create memory dir: %w", err)
	}
	return os.WriteFile(filepath.Join(memDir, "memories.md"), []byte(sb.String()), 0o644)
}

// ReplaceEngine atomically swaps the configured MemoryEngine, closing the old
// one. It acquires the Manager's write lock so the swap is serialized with any
// in-flight Store / Search / Delete: those operations complete on the old
// engine before Close is called, and subsequent operations see the new engine.
//
// The old engine's Close error is logged but does NOT prevent the swap — by
// the time Close runs the new engine is already in the engine field, so
// returning an error would mislead the caller into thinking the swap failed.
//
// This method is the runtime-safe path used by Engine.ReloadMemoryEngine.
// The startup-time path in StartWithCorpID may replace the entire
// *MemoryManager pointer instead because no concurrent operations are in
// flight during boot.
func (m *Manager) ReplaceEngine(newEngine MemoryEngine) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	old := m.engine
	m.engine = newEngine

	if old != nil {
		if err := old.Close(); err != nil {
			slog.Warn("memory manager: close old engine during swap failed",
				"error", err)
		}
	}
	return nil
}

// Reindex rebuilds the LadyM index from the authoritative SQLite data. It
// delegates to the current engine's Reindex method (LadyMEngine implements
// Reindexer).
//
// The Manager's read lock is released before the potentially long-running
// Reindex call so concurrent Store operations are not blocked. This is safe
// because SQLite and LadyM's store are individually thread-safe; if
// ReplaceEngine swaps the engine while Reindex is running, Reindex continues
// on the old engine whose store remains valid.
//
// Returns an error when the current engine does not implement Reindexer.
func (m *Manager) Reindex(ctx context.Context, ownerID, scope string) (int, error) {
	m.mu.RLock()
	engine := m.engine
	m.mu.RUnlock()

	r, ok := engine.(Reindexer)
	if !ok {
		return 0, fmt.Errorf("current engine (%T) does not support reindex", engine)
	}
	return r.Reindex(ctx, ownerID, scope)
}

// EngineForTest returns the current engine. Exported for test assertions only;
// not part of any public interface contract.
func (m *Manager) EngineForTest() MemoryEngine {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.engine
}

// Close releases the configured engine's resources. The Manager does not own
// the *sql.DB handle (the Engine layer does), so only the engine is closed.
// This is invoked by Engine when swapping MemoryManager for a per-corp engine
// during StartWithCorpID (DSN_28 §4.2), to avoid leaking resources from the
// default engine created in NewEngine.
func (m *Manager) Close() error {
	if m.engine == nil {
		return nil
	}
	return m.engine.Close()
}
