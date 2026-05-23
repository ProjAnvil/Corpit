package memory

import (
	"context"
	"database/sql"
	"fmt"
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

// Manager manages all memory operations across scopes.
type Manager struct {
	repo *repository.MemoryRepo
	db   *sql.DB
	mu   sync.RWMutex
}

// NewManager creates a new memory manager.
func NewManager(db *sql.DB) *Manager {
	return &Manager{
		repo: repository.NewMemoryRepo(db),
		db:   db,
	}
}

// StoreResult is the return value of a Store operation.
type StoreResult struct {
	ID string `json:"id"`
}

// Store persists a new memory entry.
func (m *Manager) Store(ctx context.Context, ownerID, scope, category, content string, importance float64, tags []string) (*StoreResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	mem := &repository.Memory{
		Scope:      scope,
		OwnerID:    ownerID,
		Category:   category,
		Content:    content,
		Importance: importance,
		Tags:       tags,
	}
	if err := m.repo.Create(ctx, mem); err != nil {
		return nil, fmt.Errorf("store memory: %w", err)
	}
	return &StoreResult{ID: mem.ID}, nil
}

// SearchResult holds a single search hit.
type SearchResult struct {
	ID         string   `json:"id"`
	Category   string   `json:"category"`
	Content    string   `json:"content"`
	Importance float64  `json:"importance"`
	Tags       []string `json:"tags"`
}

// Search performs full-text search on memories within a given scope.
func (m *Manager) Search(ctx context.Context, ownerID, scope, query string, limit int) ([]SearchResult, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if limit <= 0 {
		limit = 10
	}

	var memories []*repository.Memory
	var err error

	if query != "" {
		memories, err = m.repo.Search(ctx, query, ownerID, scope, limit)
		if err != nil {
			memories, err = m.repo.ListByOwner(ctx, ownerID, scope, limit)
			if err != nil {
				return nil, fmt.Errorf("search memories: %w", err)
			}
		}
	} else {
		memories, err = m.repo.ListByOwner(ctx, ownerID, scope, limit)
		if err != nil {
			return nil, fmt.Errorf("search memories: %w", err)
		}
	}

	results := make([]SearchResult, 0, len(memories))
	for _, mem := range memories {
		results = append(results, SearchResult{
			ID:         mem.ID,
			Category:   mem.Category,
			Content:    mem.Content,
			Importance: mem.Importance,
			Tags:       mem.Tags,
		})
	}

	// Update accessed_at for returned memories (non-blocking best-effort)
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

// Delete removes a memory entry by ID.
func (m *Manager) Delete(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.repo.Delete(ctx, id)
}

// ListByOwner returns memories for an owner/scope, ordered by importance.
func (m *Manager) ListByOwner(ctx context.Context, ownerID, scope string, limit int) ([]*repository.Memory, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.repo.ListByOwner(ctx, ownerID, scope, limit)
}

// Reflect summarizes memories for a given owner on a topic.
func (m *Manager) Reflect(ctx context.Context, ownerID, scope, topic string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	memories, err := m.repo.Search(ctx, topic, ownerID, scope, 20)
	if err != nil {
		memories, _ = m.repo.ListByOwner(ctx, ownerID, scope, 20)
	}

	if len(memories) == 0 {
		return "No memories found on this topic.", nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Reflection on '%s' (%d memories):\n\n", topic, len(memories)))
	for i, mem := range memories {
		sb.WriteString(fmt.Sprintf("%d. [%s] (importance: %.1f) %s\n", i+1, mem.Category, mem.Importance, mem.Content))
	}
	return sb.String(), nil
}

// SearchHierarchical searches memories across multiple scope levels
// (agent → room → department → corp), merging results and deduplicating by ID.
func (m *Manager) SearchHierarchical(ctx context.Context, agentID, deptID, corpID, query string, limit int) ([]SearchResult, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if limit <= 0 {
		limit = 10
	}

	type scopeEntry struct {
		ownerID string
		scope   string
	}

	scopes := []scopeEntry{
		{ownerID: agentID, scope: ScopeAgent},
	}
	if deptID != "" {
		scopes = append(scopes, scopeEntry{ownerID: deptID, scope: ScopeDepartment})
	}
	if corpID != "" {
		scopes = append(scopes, scopeEntry{ownerID: corpID, scope: ScopeCorp})
	}

	perScope := limit / len(scopes)
	if perScope < 1 {
		perScope = 1
	}

	seen := make(map[string]bool)
	var results []SearchResult

	for _, s := range scopes {
		hits, err := m.repo.Search(ctx, query, s.ownerID, s.scope, perScope)
		if err != nil {
			hits, _ = m.repo.ListByOwner(ctx, s.ownerID, s.scope, perScope)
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

// SyncToFile writes all memories for an agent to a human-readable markdown file
// at the given directory (typically the agent's memory/ workspace directory).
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
