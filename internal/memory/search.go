package memory

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// SearchOptions provides filtering for memory searches.
type SearchOptions struct {
	OwnerID  string
	Scope    string
	Category string
	Tags     []string
	Query    string
	Limit    int
}

// Searcher provides advanced memory search capabilities using FTS5.
type Searcher struct {
	repo *repository.MemoryRepo
	db   *sql.DB
}

// NewSearcher creates a new Searcher.
func NewSearcher(db *sql.DB) *Searcher {
	return &Searcher{
		repo: repository.NewMemoryRepo(db),
		db:   db,
	}
}

// Search performs a filtered full-text search across memories.
func (s *Searcher) Search(ctx context.Context, opts SearchOptions) ([]SearchResult, error) {
	if opts.Limit <= 0 {
		opts.Limit = 10
	}

	// If there's an FTS query, use FTS5
	if opts.Query != "" {
		return s.ftsSearch(ctx, opts)
	}

	// Otherwise fall back to filtered listing
	return s.filteredList(ctx, opts)
}

func (s *Searcher) ftsSearch(ctx context.Context, opts SearchOptions) ([]SearchResult, error) {
	memories, err := s.repo.Search(ctx, opts.Query, opts.OwnerID, opts.Scope, opts.Limit)
	if err != nil {
		return nil, fmt.Errorf("fts search: %w", err)
	}
	return toSearchResults(memories), nil
}

func (s *Searcher) filteredList(ctx context.Context, opts SearchOptions) ([]SearchResult, error) {
	memories, err := s.repo.ListByOwner(ctx, opts.OwnerID, opts.Scope, opts.Limit)
	if err != nil {
		return nil, fmt.Errorf("filtered list: %w", err)
	}

	// Apply category filter if specified
	if opts.Category != "" {
		filtered := make([]*repository.Memory, 0)
		for _, m := range memories {
			if m.Category == opts.Category {
				filtered = append(filtered, m)
			}
		}
		memories = filtered
	}

	return toSearchResults(memories), nil
}

func toSearchResults(memories []*repository.Memory) []SearchResult {
	results := make([]SearchResult, 0, len(memories))
	for _, m := range memories {
		results = append(results, SearchResult{
			ID:         m.ID,
			Category:   m.Category,
			Content:    m.Content,
			Importance: m.Importance,
			Tags:       m.Tags,
		})
	}
	return results
}
