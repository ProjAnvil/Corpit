package repository_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

func TestIdempotencyRepo_InFlightToDone(t *testing.T) {
	raw := setupTestDB(t).DB
	repo := repository.NewIdempotencyRepo(raw)
	ctx := context.Background()

	rec, err := repo.Get(ctx, "key-1")
	require.NoError(t, err)
	assert.Nil(t, rec, "an unknown key must have no record")

	require.NoError(t, repo.InsertInFlight(ctx, "key-1"))
	assert.ErrorIs(t, repo.InsertInFlight(ctx, "key-1"), repository.ErrIdempotencyConflict,
		"a second in-flight claim must conflict")

	rec, err = repo.Get(ctx, "key-1")
	require.NoError(t, err)
	require.NotNil(t, rec)
	assert.Equal(t, repository.IdempotencyInFlight, rec.Status)
	assert.Empty(t, rec.Result)
	assert.False(t, rec.CreatedAt.IsZero(), "created_at must be populated")

	require.NoError(t, repo.Finish(ctx, "key-1", repository.IdempotencyDone, `{"content":[]}`, ""))
	rec, err = repo.Get(ctx, "key-1")
	require.NoError(t, err)
	require.NotNil(t, rec)
	assert.Equal(t, repository.IdempotencyDone, rec.Status)
	assert.Equal(t, `{"content":[]}`, rec.Result)
	assert.Empty(t, rec.Error)
	assert.NotNil(t, rec.FinishedAt, "finished_at must be populated")
}

func TestIdempotencyRepo_FailedStatusAndFinishGuard(t *testing.T) {
	raw := setupTestDB(t).DB
	repo := repository.NewIdempotencyRepo(raw)
	ctx := context.Background()

	require.NoError(t, repo.InsertInFlight(ctx, "key-2"))
	require.NoError(t, repo.Finish(ctx, "key-2", repository.IdempotencyFailed, "", "boom"))
	rec, err := repo.Get(ctx, "key-2")
	require.NoError(t, err)
	assert.Equal(t, repository.IdempotencyFailed, rec.Status)
	assert.Equal(t, "boom", rec.Error)
	assert.Empty(t, rec.Result, "a failed call must not carry a result")

	// Finish only applies to an in_flight row; a second finish is a no-op.
	require.NoError(t, repo.Finish(ctx, "key-2", repository.IdempotencyDone, `{"x":1}`, ""))
	rec, err = repo.Get(ctx, "key-2")
	require.NoError(t, err)
	assert.Equal(t, repository.IdempotencyFailed, rec.Status)
	assert.Empty(t, rec.Result)
}

func TestIdempotencyRepo_DeleteExpired(t *testing.T) {
	raw := setupTestDB(t).DB
	repo := repository.NewIdempotencyRepo(raw)
	ctx := context.Background()

	require.NoError(t, repo.InsertInFlight(ctx, "old"))
	require.NoError(t, repo.InsertInFlight(ctx, "fresh"))
	_, err := raw.Exec(`UPDATE idempotency_records SET created_at = '2000-01-01 00:00:00' WHERE idempotency_key = 'old'`)
	require.NoError(t, err)

	n, err := repo.DeleteExpired(ctx, time.Now().Add(-24*time.Hour))
	require.NoError(t, err)
	assert.Equal(t, int64(1), n, "only the stale row must be deleted")

	stale, err := repo.Get(ctx, "old")
	require.NoError(t, err)
	assert.Nil(t, stale)
	fresh, err := repo.Get(ctx, "fresh")
	require.NoError(t, err)
	assert.NotNil(t, fresh, "fresh rows must survive expiry cleanup")
}

func TestIdempotencyRepo_ConflictingKeyIsNotCorrupted(t *testing.T) {
	raw := setupTestDB(t).DB
	repo := repository.NewIdempotencyRepo(raw)
	ctx := context.Background()

	require.NoError(t, repo.InsertInFlight(ctx, "key-3"))
	require.NoError(t, repo.Finish(ctx, "key-3", repository.IdempotencyDone, `{"ok":true}`, ""))
	err := repo.InsertInFlight(ctx, "key-3")
	require.True(t, errors.Is(err, repository.ErrIdempotencyConflict), "duplicate claim must be a conflict")
	rec, err := repo.Get(ctx, "key-3")
	require.NoError(t, err)
	assert.Equal(t, `{"ok":true}`, rec.Result, "a conflicting insert must not overwrite the stored result")
}

func TestIdempotencyRepo_DeleteAllowsFreshClaim(t *testing.T) {
	raw := setupTestDB(t).DB
	repo := repository.NewIdempotencyRepo(raw)
	ctx := context.Background()

	require.NoError(t, repo.InsertInFlight(ctx, "key-delete"))
	require.NoError(t, repo.Delete(ctx, "key-delete"))
	gone, err := repo.Get(ctx, "key-delete")
	require.NoError(t, err)
	assert.Nil(t, gone, "a deleted claim must be gone")
	require.NoError(t, repo.InsertInFlight(ctx, "key-delete"),
		"the same key must be claimable again after deletion")
}
