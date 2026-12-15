package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/projanvil/woca/engine/tracing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// ErrIdempotencyInFlight reports a duplicate call whose first attempt is
// still executing (or whose claim was never finished).
var ErrIdempotencyInFlight = errors.New("idempotency call already in flight")

const (
	// idempotencyRecordTTL is how long a finished claim may be replayed;
	// finished records are swept lazily by maybeCleanupExpired.
	idempotencyRecordTTL = 24 * time.Hour
	// cleanupInterval bounds the TTL sweep to one DELETE in every N calls.
	cleanupInterval = 64
)

var cleanupTick atomic.Uint64

// IdempotencyStore is the subset of repository.IdempotencyRepo that the
// wrapper needs. Keeping it as an interface lets both MCP call paths and the
// tests share exactly the same claim semantics.
type IdempotencyStore interface {
	Get(ctx context.Context, key string) (*repository.IdempotencyRecord, error)
	InsertInFlight(ctx context.Context, key string) error
	Finish(ctx context.Context, key, status, result, errMsg string) error
	Delete(ctx context.Context, key string) error
	DeleteExpired(ctx context.Context, cutoff time.Time) (int64, error)
}

// maybeCleanupExpired keeps idempotency_records bounded without a background
// goroutine: one in cleanupInterval calls sweeps records past the TTL.
func maybeCleanupExpired(ctx context.Context, store IdempotencyStore) {
	if cleanupTick.Add(1)%cleanupInterval != 0 {
		return
	}
	_, _ = store.DeleteExpired(ctx, time.Now().Add(-idempotencyRecordTTL))
}

// IdempotencyKey derives the claim key: agent_id + tool +
// sha256(canonical_args) + turn_id, hashed into a stable digest for storage.
// encoding/json marshals map keys in sorted order, so argument key order
// cannot change the key.
func IdempotencyKey(agentID, tool string, args map[string]any, turnID string) string {
	canonical, err := json.Marshal(args)
	if err != nil {
		// map[string]any may carry a non-marshalable value (e.g. a func) when
		// the in-process bridge is called directly. Fall back to a stable
		// representation instead of silently colliding on "null".
		canonical = []byte(fmt.Sprintf("%v", args))
	}
	argsHash := sha256.Sum256(canonical)
	composite := agentID + "\x00" + tool + "\x00" + hex.EncodeToString(argsHash[:]) + "\x00" + turnID
	digest := sha256.Sum256([]byte(composite))
	return hex.EncodeToString(digest[:])
}

// IdempotentCall runs call at most once for key. Permission, rate limiting
// and auditing belong to the caller outside this wrapper so a cache hit can
// never bypass governance.
func IdempotentCall(ctx context.Context, store IdempotencyStore, key string,
	call func(context.Context) (any, error)) (any, error) {
	result, _, err := IdempotentCallWithStatus(ctx, store, key, call)
	return result, err
}

// IdempotentCallWithStatus is IdempotentCall plus a replayed flag the callers
// use to label a cache hit as idempotent_replay rather than a fresh execution.
// A done claim replays its stored result, an in-flight claim is a conflict,
// and a failed claim is cleared so a transient failure can be retried.
func IdempotentCallWithStatus(ctx context.Context, store IdempotencyStore, key string,
	call func(context.Context) (any, error)) (any, bool, error) {
	if store == nil {
		result, err := call(ctx)
		return result, false, err
	}
	maybeCleanupExpired(ctx, store)

	rec, err := store.Get(ctx, key)
	if err != nil {
		return nil, false, err
	}
	if rec != nil {
		switch rec.Status {
		case repository.IdempotencyDone:
			replayed, err := decodeResult(rec.Result)
			return replayed, true, err
		case repository.IdempotencyFailed:
			// A failed claim must not pin the key forever: drop it and go
			// through the normal in-flight claim below.
			if err := store.Delete(ctx, key); err != nil {
				return nil, false, err
			}
		default:
			return nil, false, ErrIdempotencyInFlight
		}
	}

	if err := store.InsertInFlight(ctx, key); err != nil {
		if errors.Is(err, repository.ErrIdempotencyConflict) {
			return nil, false, ErrIdempotencyInFlight
		}
		return nil, false, err
	}

	result, err := call(ctx)
	if err != nil {
		// A failure is recorded as failed, never as done. If even that write
		// fails, remove the in-flight claim so no key is stuck forever.
		if ferr := store.Finish(ctx, key, repository.IdempotencyFailed, "", err.Error()); ferr != nil {
			_ = store.Delete(ctx, key)
		}
		return nil, false, err
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		if ferr := store.Finish(ctx, key, repository.IdempotencyFailed, "", err.Error()); ferr != nil {
			_ = store.Delete(ctx, key)
		}
		return nil, false, fmt.Errorf("encode idempotent result: %w", err)
	}
	if err := store.Finish(ctx, key, repository.IdempotencyDone, string(encoded), ""); err != nil {
		// The write may have committed before a timeout surfaced. Re-read:
		// a done record is a legitimate replay, not a failed call.
		latest, rerr := store.Get(ctx, key)
		if rerr == nil && latest != nil && latest.Status == repository.IdempotencyDone {
			replayed, derr := decodeResult(latest.Result)
			return replayed, true, derr
		}
		return nil, false, err
	}
	return result, false, nil
}

func decodeResult(encoded string) (any, error) {
	var result any
	if err := json.Unmarshal([]byte(encoded), &result); err != nil {
		return nil, fmt.Errorf("decode idempotent result: %w", err)
	}
	return result, nil
}

type callContextKey int

const (
	turnIDContextKey callContextKey = iota
	runIDContextKey
)

// WithTurnID puts the woca turn identity into ctx for the idempotency key.
func WithTurnID(ctx context.Context, turnID string) context.Context {
	return context.WithValue(ctx, turnIDContextKey, turnID)
}

// WithRunID puts the task run identity into ctx; it is the documented
// fallback when the turn identity is not exposed.
func WithRunID(ctx context.Context, runID string) context.Context {
	return context.WithValue(ctx, runIDContextKey, runID)
}

func contextString(ctx context.Context, key callContextKey) string {
	v, _ := ctx.Value(key).(string)
	return v
}

// idempotencyFallbackWindow bounds the last-resort key when neither a turn
// identity nor a run identity is available, so an unkeyed call cannot be
// pinned forever.
const idempotencyFallbackWindow = time.Minute

// callTurnID resolves the turn identity used in the idempotency key. The
// woca tracing run scope is the normal source for in-process bridge calls:
// engine.Session.turn tags its ctx with tracing.WithRun before invoking tool
// handlers. An empty source means no degradation and therefore no audit.
func callTurnID(ctx context.Context) (string, string) {
	if turnID := contextString(ctx, turnIDContextKey); turnID != "" {
		return turnID, ""
	}
	if scope, ok := tracing.RunFrom(ctx); ok && scope.RunID != "" {
		return scope.RunID, ""
	}
	if runID := contextString(ctx, runIDContextKey); runID != "" {
		return runID, "run_id"
	}
	return time.Now().UTC().Truncate(idempotencyFallbackWindow).Format(time.RFC3339), "time_window"
}
