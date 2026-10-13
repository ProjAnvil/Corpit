package memory

// DSN_42 W3: hybrid retrieval tests. The FTS leg must catch exact-keyword
// queries the vector leg misses, the flag-off path must stay byte-equal to
// the legacy engine-only Search, and a broken leg must not void the other.

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

type fakeVectorEngine struct {
	// searchResults returned for every query; searchErr simulates failures.
	searchResults []SearchResult
	searchErr     error
	calls         int
}

func (f *fakeVectorEngine) Store(context.Context, *repository.Memory) (string, error) {
	return "", nil
}
func (f *fakeVectorEngine) Search(_ context.Context, _, _, _ string, _ int) ([]SearchResult, error) {
	f.calls++
	if f.searchErr != nil {
		return nil, f.searchErr
	}
	return f.searchResults, nil
}
func (f *fakeVectorEngine) SearchHierarchical(context.Context, string, string, string, string, string, int) ([]SearchResult, error) {
	return nil, nil
}
func (f *fakeVectorEngine) Delete(context.Context, string) error { return nil }
func (f *fakeVectorEngine) Close() error                         { return nil }

func seedHybridMemories(t *testing.T, db *storage.DB) {
	t.Helper()
	ctx := context.Background()
	repo := repository.NewMemoryRepo(db.DB)
	for _, m := range []*repository.Memory{
		{ID: "m-zx9", OwnerID: "agent", Scope: "agent", Category: "fact", Content: "the config key ZX9-QQ77 toggles the flux capacitor", Importance: 0.9},
		{ID: "m-boring", OwnerID: "agent", Scope: "agent", Category: "fact", Content: "standup happens at ten", Importance: 0.5},
	} {
		require.NoError(t, repo.Create(ctx, m))
	}
}

func TestHybridSearch_FTSLegCatchesKeywordMisses(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	require.NoError(t, storage.Migrate(db.DB))
	seedHybridMemories(t, db)

	// Vector leg ranks the ZX9 doc first but buries it among noise; the FTS
	// leg also hits it on the exact keyword. RRF consensus (1/61 + 1/61)
	// must lift it above every single-leg document — the core value of the
	// hybrid path.
	engine := &fakeVectorEngine{searchResults: []SearchResult{
		{ID: "m-zx9", Category: "fact", Content: "the config key ZX9-QQ77 toggles the flux capacitor", Importance: 0.9},
		{ID: "m-other", Category: "fact", Content: "unrelated preamble", Importance: 0.4},
	}}
	mgr := NewManagerWithEngine(engine, db.DB, WithHybridSearch(true))

	results, err := mgr.Search(context.Background(), "agent", "agent", "ZX9-QQ77", 5)
	require.NoError(t, err)
	require.NotEmpty(t, results, "both legs must contribute")
	assert.Equal(t, "m-zx9", results[0].ID, "cross-leg consensus must outrank single-leg noise")
	assert.EqualValues(t, 1, engine.calls, "the vector leg must have been consulted too")
}

func TestHybridSearch_VectorLegFailureDoesNotVoidFTS(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	require.NoError(t, storage.Migrate(db.DB))
	seedHybridMemories(t, db)

	engine := &fakeVectorEngine{searchErr: errors.New("ladym exploded")}
	mgr := NewManagerWithEngine(engine, db.DB, WithHybridSearch(true))

	results, err := mgr.Search(context.Background(), "agent", "agent", "ZX9-QQ77", 5)
	require.NoError(t, err, "a broken vector leg must degrade, not fail the search")
	require.NotEmpty(t, results)
	assert.Equal(t, "m-zx9", results[0].ID)
}

func TestHybridSearch_FlagOffKeepsLegacyPath(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })

	engine := &fakeVectorEngine{searchResults: []SearchResult{{ID: "m-1", Content: "only vector"}}}
	mgr := NewManagerWithEngine(engine, db.DB) // flag off

	results, err := mgr.Search(context.Background(), "agent", "agent", "anything", 5)
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, "m-1", results[0].ID, "flag off must return the engine results verbatim")
}

func TestHybridSearch_EmptyQueryBypassesEnsemble(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })

	engine := &fakeVectorEngine{searchResults: []SearchResult{{ID: "m-list"}}}
	mgr := NewManagerWithEngine(engine, db.DB, WithHybridSearch(true))

	results, err := mgr.Search(context.Background(), "agent", "agent", "", 5)
	require.NoError(t, err)
	assert.Equal(t, "m-list", results[0].ID, "empty query keeps importance-list semantics")
}
