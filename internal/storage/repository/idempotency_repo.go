package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Idempotency claim lifecycle states (DSN_55 §4.3).
const (
	IdempotencyInFlight = "in_flight"
	IdempotencyDone     = "done"
	IdempotencyFailed   = "failed"
)

// ErrIdempotencyConflict reports that a key was already claimed, either by a
// concurrent in-flight call or by a finished record.
var ErrIdempotencyConflict = errors.New("idempotency key already claimed")

// IdempotencyRecord is one tool-call claim in idempotency_records. Result
// holds JSON for a done claim; Error holds the failure text for a failed one.
type IdempotencyRecord struct {
	Key        string
	Status     string
	Result     string
	Error      string
	CreatedAt  time.Time
	FinishedAt *time.Time
}

// IdempotencyRepo persists tool-call claims in the corp database.
type IdempotencyRepo struct {
	db *sql.DB
}

// NewIdempotencyRepo creates a repo backed by the corp DB.
func NewIdempotencyRepo(db *sql.DB) *IdempotencyRepo {
	return &IdempotencyRepo{db: db}
}

const idempotencyColumns = `idempotency_key, status, result, error, created_at, finished_at`

// Get returns the claim for key, or nil when there is none.
func (r *IdempotencyRepo) Get(ctx context.Context, key string) (*IdempotencyRecord, error) {
	rec := &IdempotencyRecord{}
	var finishedAt sql.NullTime
	err := r.db.QueryRowContext(ctx,
		`SELECT `+idempotencyColumns+` FROM idempotency_records WHERE idempotency_key = ?`, key,
	).Scan(&rec.Key, &rec.Status, &rec.Result, &rec.Error, &rec.CreatedAt, &finishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get idempotency record: %w", err)
	}
	if finishedAt.Valid {
		rec.FinishedAt = &finishedAt.Time
	}
	return rec, nil
}

// InsertInFlight claims key before execution. A duplicate key (in flight or
// finished) returns ErrIdempotencyConflict so the caller can look up the
// existing record without overwriting its result.
func (r *IdempotencyRepo) InsertInFlight(ctx context.Context, key string) error {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO idempotency_records (idempotency_key, status) VALUES (?, ?)
		 ON CONFLICT(idempotency_key) DO NOTHING`, key, IdempotencyInFlight)
	if err != nil {
		return fmt.Errorf("insert in-flight idempotency record: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("insert in-flight idempotency record: %w", err)
	}
	if n == 0 {
		return ErrIdempotencyConflict
	}
	return nil
}

// Finish closes an in-flight claim with its outcome. A late finish on a
// record that is no longer in flight is a no-op, so a replay can never be
// overwritten by a stale execution's result.
func (r *IdempotencyRepo) Finish(ctx context.Context, key, status, result, errMsg string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE idempotency_records SET status=?, result=?, error=?, finished_at=CURRENT_TIMESTAMP
		 WHERE idempotency_key=? AND status=?`, status, result, errMsg, key, IdempotencyInFlight)
	if err != nil {
		return fmt.Errorf("finish idempotency record: %w", err)
	}
	return nil
}

// Delete removes one claim, used when a failed call must be retried or a
// Finish write could not be confirmed.
func (r *IdempotencyRepo) Delete(ctx context.Context, key string) error {
	_, err := r.db.ExecContext(ctx,
		`DELETE FROM idempotency_records WHERE idempotency_key = ?`, key)
	if err != nil {
		return fmt.Errorf("delete idempotency record: %w", err)
	}
	return nil
}

// DeleteExpired removes claims older than cutoff (in any state) and returns
// the number of deleted rows. created_at is stored as SQLite's CURRENT_TIMESTAMP
// text, so cutoff is formatted to the same representation.
func (r *IdempotencyRepo) DeleteExpired(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM idempotency_records WHERE created_at < ?`,
		cutoff.UTC().Format("2006-01-02 15:04:05"))
	if err != nil {
		return 0, fmt.Errorf("delete expired idempotency records: %w", err)
	}
	return res.RowsAffected()
}
