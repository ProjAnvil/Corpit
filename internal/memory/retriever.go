package memory

// DSN_42 W3: hybrid retrieval over the memory corpus. The LadyM vector leg
// (direct engine call — deliberately NOT Manager.Search, which would recurse
// once the hybrid flag routes Search here, and would re-enter m.mu.RLock)
// is fused with the SQLite FTS5 keyword leg via langchain-golang's
// rank-reciprocal EnsembleRetriever — zero LLM cost. Each leg degrades to
// empty results on error so a broken FTS index cannot take the vector leg
// down with it (the ensemble fails the whole search on member errors).

import (
	"context"

	"github.com/projanvil/langchain-golang/core/documents"
	lcretrievers "github.com/projanvil/langchain-golang/core/retrievers"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// ladymRetriever adapts the LadyM engine recall to langchain's Retriever.
// ownerID/scope are closed over; the limit is padded because ensemble RRF
// needs headroom to out-rank either leg alone.
type ladymRetriever struct {
	engine MemoryEngine
	owner  string
	scope  string
	limit  int
}

func (r ladymRetriever) GetRelevantDocuments(ctx context.Context, query string) ([]documents.Document, error) {
	if r.engine == nil || query == "" {
		return nil, nil
	}
	results, err := r.engine.Search(ctx, r.owner, r.scope, query, r.limit)
	if err != nil {
		// Degrade, never propagate: one leg failing must not void the other.
		return nil, nil
	}
	return searchResultsToDocuments(results), nil
}

// ftsRetriever adapts the SQLite FTS5 keyword search to langchain's
// Retriever with the same degradation contract.
type ftsRetriever struct {
	repo  resultsLister
	owner string
	scope string
	limit int
}

// resultsLister is the slice of MemoryRepo.Search actually used here.
type resultsLister interface {
	Search(ctx context.Context, query, ownerID, scope string, limit int) ([]*repository.Memory, error)
}

func (r ftsRetriever) GetRelevantDocuments(ctx context.Context, query string) ([]documents.Document, error) {
	if r.repo == nil || query == "" {
		return nil, nil
	}
	rows, err := r.repo.Search(ctx, query, r.owner, r.scope, r.limit)
	if err != nil {
		return nil, nil
	}
	results := make([]SearchResult, 0, len(rows))
	for _, m := range rows {
		results = append(results, SearchResult{
			ID: m.ID, Category: m.Category, Content: m.Content,
			Importance: m.Importance, Tags: m.Tags,
		})
	}
	return searchResultsToDocuments(results), nil
}

// hybridSearch runs the RRF ensemble over both legs and maps the fused
// documents back to SearchResults. Each leg fetches max(2×limit, 20)
// candidates; the ensemble dedups by metadata id and ranks by reciprocal
// rank; the final list is truncated to limit by the caller (Manager.Search).
func (m *Manager) runHybridSearch(ctx context.Context, ownerID, scope, query string, limit int) ([]SearchResult, error) {
	perLeg := limit * 2
	if perLeg < 20 {
		perLeg = 20
	}
	ensemble, err := lcretrievers.NewEnsembleRetriever([]lcretrievers.Retriever{
		ladymRetriever{engine: m.engine, owner: ownerID, scope: scope, limit: perLeg},
		ftsRetriever{repo: m.repo, owner: ownerID, scope: scope, limit: perLeg},
	})
	if err != nil {
		return nil, err
	}
	docs, err := ensemble.GetRelevantDocuments(ctx, query)
	if err != nil {
		return nil, err
	}
	if len(docs) > limit {
		docs = docs[:limit]
	}
	results := make([]SearchResult, 0, len(docs))
	for _, d := range docs {
		results = append(results, documentsToSearchResult(d))
	}
	return results, nil
}

func searchResultsToDocuments(results []SearchResult) []documents.Document {
	docs := make([]documents.Document, 0, len(results))
	for _, r := range results {
		docs = append(docs, documents.Document{
			PageContent: r.Content,
			Metadata: map[string]any{
				"id":         r.ID,
				"category":   r.Category,
				"importance": r.Importance,
				"tags":       r.Tags,
			},
		})
	}
	return docs
}

func documentsToSearchResult(d documents.Document) SearchResult {
	res := SearchResult{Content: d.PageContent}
	if v, ok := d.Metadata["id"].(string); ok {
		res.ID = v
	}
	if v, ok := d.Metadata["category"].(string); ok {
		res.Category = v
	}
	switch v := d.Metadata["importance"].(type) {
	case float64:
		res.Importance = v
	case int:
		res.Importance = float64(v)
	}
	return res
}
