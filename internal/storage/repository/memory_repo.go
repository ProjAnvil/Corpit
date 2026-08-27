package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Memory represents a row in the memories table.
type Memory struct {
	ID         string
	Scope      string
	OwnerID    string
	Category   string
	Content    string
	Importance float64
	Tags       []string
	CreatedAt  time.Time
	AccessedAt time.Time
	ExpiresAt  *time.Time
}

// MemoryRepo provides CRUD + FTS5 search for memories.
type MemoryRepo struct {
	db *sql.DB
}

func NewMemoryRepo(db *sql.DB) *MemoryRepo {
	return &MemoryRepo{db: db}
}

func (r *MemoryRepo) Create(ctx context.Context, m *Memory) error {
	if m.ID == "" {
		m.ID = NewID()
	}
	tagsJSON, _ := json.Marshal(m.Tags)
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO memories (id, scope, owner_id, category, content, importance, tags, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.Scope, m.OwnerID, m.Category, m.Content, m.Importance, string(tagsJSON), m.ExpiresAt)
	if err != nil {
		return fmt.Errorf("insert memory: %w", err)
	}
	return nil
}

func (r *MemoryRepo) GetByID(ctx context.Context, id string) (*Memory, error) {
	m := &Memory{}
	var tagsStr string
	var expiresAt sql.NullTime
	err := r.db.QueryRowContext(ctx,
		`SELECT id, scope, owner_id, category, content, importance, COALESCE(tags,'[]'), created_at, accessed_at, expires_at
		 FROM memories WHERE id = ?`, id).
		Scan(&m.ID, &m.Scope, &m.OwnerID, &m.Category, &m.Content, &m.Importance, &tagsStr, &m.CreatedAt, &m.AccessedAt, &expiresAt)
	if err != nil {
		return nil, fmt.Errorf("get memory: %w", err)
	}
	json.Unmarshal([]byte(tagsStr), &m.Tags)
	if expiresAt.Valid {
		m.ExpiresAt = &expiresAt.Time
	}
	// Update accessed_at
	r.db.ExecContext(ctx, `UPDATE memories SET accessed_at=CURRENT_TIMESTAMP WHERE id=?`, id)
	return m, nil
}

func (r *MemoryRepo) ListByOwner(ctx context.Context, ownerID, scope string, limit int) ([]*Memory, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, scope, owner_id, category, content, importance, COALESCE(tags,'[]'), created_at, accessed_at, expires_at
		 FROM memories WHERE owner_id = ? AND scope = ? ORDER BY importance DESC, created_at DESC LIMIT ?`,
		ownerID, scope, limit)
	if err != nil {
		return nil, fmt.Errorf("list memories: %w", err)
	}
	defer rows.Close()
	return scanMemories(rows)
}

// ListByCategory returns up to limit most recent memories for an owner/scope
// filtered to one category. Category membership is relational metadata — not a
// semantic property a recall engine can filter on — so callers that need "the
// episodic memories of an agent" (e.g. the Distiller input selection) read it
// here rather than through a search query.
func (r *MemoryRepo) ListByCategory(ctx context.Context, ownerID, scope, category string, limit int) ([]*Memory, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, scope, owner_id, category, content, importance, COALESCE(tags,'[]'), created_at, accessed_at, expires_at
		 FROM memories WHERE owner_id = ? AND scope = ? AND category = ? ORDER BY created_at DESC, id LIMIT ?`,
		ownerID, scope, category, limit)
	if err != nil {
		return nil, fmt.Errorf("list memories by category: %w", err)
	}
	defer rows.Close()
	return scanMemories(rows)
}

// ListAllPaged returns up to limit memories starting at offset, ordered by id
// for stable pagination. It applies no owner/scope filter, so callers can page
// through the entire memories table regardless of how owner_id/scope columns
// are populated. This is the "scan all" path used by ChromemEngine.Reindex
// when the caller passes empty ownerID and scope.
//
// The id-based ordering (rather than importance DESC) is deliberate: it makes
// the offset stable across pages even when concurrent Store/Delete operations
// change row importance between page fetches. Reindex only needs to visit each
// row once, so ordering does not affect correctness.
func (r *MemoryRepo) ListAllPaged(ctx context.Context, offset, limit int) ([]*Memory, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, scope, owner_id, category, content, importance, COALESCE(tags,'[]'), created_at, accessed_at, expires_at
		 FROM memories ORDER BY id LIMIT ? OFFSET ?`,
		limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list all memories paged: %w", err)
	}
	defer rows.Close()
	return scanMemories(rows)
}

// ListByOwnerPaged returns up to limit memories for the given owner/scope
// starting at offset, ordered by id for stable pagination. This is the
// owner-filtered counterpart to ListAllPaged, used by ChromemEngine.Reindex
// when the caller wants to reindex a specific owner/scope slice.
//
// ownerID and scope are matched with exact equality (NOT the empty-means-all
// semantics); callers who want "all" must use ListAllPaged instead.
func (r *MemoryRepo) ListByOwnerPaged(ctx context.Context, ownerID, scope string, offset, limit int) ([]*Memory, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, scope, owner_id, category, content, importance, COALESCE(tags,'[]'), created_at, accessed_at, expires_at
		 FROM memories WHERE owner_id = ? AND scope = ? ORDER BY id LIMIT ? OFFSET ?`,
		ownerID, scope, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list memories by owner paged: %w", err)
	}
	defer rows.Close()
	return scanMemories(rows)
}

// Search uses FTS5 full-text search against the memories table.
//
// Queries shorter than 3 runes are routed to searchLike because the trigram
// tokenizer (DSN_37) cannot produce tokens for fewer than 3 characters and
// FTS5 would silently return an empty result set without error.
func (r *MemoryRepo) Search(ctx context.Context, query, ownerID, scope string, limit int) ([]*Memory, error) {
	if utf8.RuneCountInString(query) < 3 {
		return r.searchLike(ctx, query, ownerID, scope, limit)
	}
	match := ftsMatchExpr(query)
	if match == "" {
		return r.searchLike(ctx, query, ownerID, scope, limit)
	}

	rows, err := r.db.QueryContext(ctx,
		`SELECT m.id, m.scope, m.owner_id, m.category, m.content, m.importance, COALESCE(m.tags,'[]'), m.created_at, m.accessed_at, m.expires_at
		 FROM memories m
		 JOIN memories_fts f ON m.rowid = f.rowid
		 WHERE memories_fts MATCH ? AND m.owner_id = ? AND m.scope = ?
		 ORDER BY m.importance DESC, rank
		 LIMIT ?`,
		match, ownerID, scope, limit)
	if err != nil {
		return nil, fmt.Errorf("search memories: %w", err)
	}
	defer rows.Close()
	return scanMemories(rows)
}

// searchLike performs a parameterized LIKE substring search for queries too
// short for the FTS5 trigram tokenizer (fewer than 3 runes). LIKE wildcards in
// the query are escaped so the user input is treated as a literal substring,
// not a LIKE pattern.
func (r *MemoryRepo) searchLike(ctx context.Context, query, ownerID, scope string, limit int) ([]*Memory, error) {
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(query)
	rows, err := r.db.QueryContext(ctx,
		`SELECT m.id, m.scope, m.owner_id, m.category, m.content, m.importance, COALESCE(m.tags,'[]'), m.created_at, m.accessed_at, m.expires_at
		 FROM memories m
		 WHERE m.owner_id = ? AND m.scope = ?
		   AND m.content LIKE ? ESCAPE '\'
		 ORDER BY m.importance DESC, m.created_at DESC
		 LIMIT ?`,
		ownerID, scope, "%"+escaped+"%", limit)
	if err != nil {
		return nil, fmt.Errorf("search memories (like fallback): %w", err)
	}
	defer rows.Close()
	return scanMemories(rows)
}

func (r *MemoryRepo) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM memories WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete memory: %w", err)
	}
	return nil
}

func (r *MemoryRepo) DeleteByOwner(ctx context.Context, ownerID, scope string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM memories WHERE owner_id = ? AND scope = ?`, ownerID, scope)
	if err != nil {
		return fmt.Errorf("delete memories by owner: %w", err)
	}
	return nil
}

func scanMemories(rows *sql.Rows) ([]*Memory, error) {
	var memories []*Memory
	for rows.Next() {
		m := &Memory{}
		var tagsStr string
		var expiresAt sql.NullTime
		if err := rows.Scan(&m.ID, &m.Scope, &m.OwnerID, &m.Category, &m.Content, &m.Importance, &tagsStr, &m.CreatedAt, &m.AccessedAt, &expiresAt); err != nil {
			return nil, fmt.Errorf("scan memory: %w", err)
		}
		json.Unmarshal([]byte(tagsStr), &m.Tags)
		if expiresAt.Valid {
			m.ExpiresAt = &expiresAt.Time
		}
		memories = append(memories, m)
	}
	return memories, rows.Err()
}
