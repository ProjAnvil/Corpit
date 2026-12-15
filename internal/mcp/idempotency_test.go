package mcp

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/projanvil/woca/engine/tracing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// fakeIdempotencyStore is an in-memory stand-in for the corp DB repo.
type fakeIdempotencyStore struct {
	mu            sync.Mutex
	records       map[string]*repository.IdempotencyRecord
	finishes      []string
	finishErr     error
	expiryCutoffs []time.Time
}

func newFakeIdempotencyStore() *fakeIdempotencyStore {
	return &fakeIdempotencyStore{records: map[string]*repository.IdempotencyRecord{}}
}

func (s *fakeIdempotencyStore) Get(_ context.Context, key string) (*repository.IdempotencyRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.records[key]
	if !ok {
		return nil, nil
	}
	copy := *rec
	return &copy, nil
}

func (s *fakeIdempotencyStore) InsertInFlight(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.records[key]; exists {
		return repository.ErrIdempotencyConflict
	}
	s.records[key] = &repository.IdempotencyRecord{Key: key, Status: repository.IdempotencyInFlight}
	return nil
}

func (s *fakeIdempotencyStore) Finish(_ context.Context, key, status, result, errMsg string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec := s.records[key]
	if rec == nil || rec.Status != repository.IdempotencyInFlight {
		return nil
	}
	rec.Status, rec.Result, rec.Error = status, result, errMsg
	s.finishes = append(s.finishes, status)
	// Simulate a timeout after the write committed: the caller sees an error
	// but a re-read finds the finished record.
	return s.finishErr
}

func (s *fakeIdempotencyStore) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.records, key)
	return nil
}

func (s *fakeIdempotencyStore) DeleteExpired(_ context.Context, cutoff time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expiryCutoffs = append(s.expiryCutoffs, cutoff)
	return 0, nil
}

func (s *fakeIdempotencyStore) cutoffs() []time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]time.Time{}, s.expiryCutoffs...)
}

func (s *fakeIdempotencyStore) statuses() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.finishes...)
}

func TestIdempotencyKey_UsesAgentToolArgsHashAndTurnID(t *testing.T) {
	a := IdempotencyKey("agent-1", "tool", map[string]any{"b": 2, "a": 1}, "turn-1")
	b := IdempotencyKey("agent-1", "tool", map[string]any{"a": 1, "b": 2}, "turn-1")
	assert.Equal(t, a, b, "canonical args must make key order irrelevant")
	assert.Len(t, a, 64, "key must be a sha256 hex digest")
	for name, other := range map[string]string{
		"agent": IdempotencyKey("agent-2", "tool", map[string]any{"a": 1, "b": 2}, "turn-1"),
		"tool":  IdempotencyKey("agent-1", "other", map[string]any{"a": 1, "b": 2}, "turn-1"),
		"args":  IdempotencyKey("agent-1", "tool", map[string]any{"a": 1, "b": 3}, "turn-1"),
		"turn":  IdempotencyKey("agent-1", "tool", map[string]any{"a": 1, "b": 2}, "turn-2"),
	} {
		assert.NotEqual(t, a, other, "changing %s must change the key", name)
	}
}

func TestIdempotentCall_ExecutesOnceAndReplaysResult(t *testing.T) {
	store := newFakeIdempotencyStore()
	key := IdempotencyKey("agent-1", "tool", nil, "turn-1")
	calls := 0
	call := func(context.Context) (any, error) {
		calls++
		return map[string]any{"n": calls}, nil
	}

	first, err := IdempotentCall(context.Background(), store, key, call)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"n": 1}, first)
	second, err := IdempotentCall(context.Background(), store, key, call)
	require.NoError(t, err)
	assert.Equal(t, 1, calls, "the tool must execute only once")
	assert.Equal(t, toJSON(first), toJSON(second), "the cached result must be replayed (JSON round-tripped)")
	assert.Equal(t, []string{repository.IdempotencyDone}, store.statuses())
}

func TestIdempotentCall_InFlightConflict(t *testing.T) {
	store := newFakeIdempotencyStore()
	key := IdempotencyKey("agent-1", "tool", nil, "turn-1")
	require.NoError(t, store.InsertInFlight(context.Background(), key))

	calls := 0
	_, err := IdempotentCall(context.Background(), store, key, func(context.Context) (any, error) {
		calls++
		return "ok", nil
	})
	assert.ErrorIs(t, err, ErrIdempotencyInFlight, "a concurrent claim must be an explicit conflict")
	assert.Equal(t, 0, calls, "an in-flight key must not execute the tool")
}

func TestIdempotentCall_DoesNotCacheFailureAsDone(t *testing.T) {
	store := newFakeIdempotencyStore()
	key := IdempotencyKey("agent-1", "tool", nil, "turn-1")
	boom := errors.New("boom")
	calls := 0
	call := func(context.Context) (any, error) {
		calls++
		return nil, boom
	}

	_, err := IdempotentCall(context.Background(), store, key, call)
	require.ErrorIs(t, err, boom)
	rec, err := store.Get(context.Background(), key)
	require.NoError(t, err)
	require.NotNil(t, rec)
	assert.Equal(t, repository.IdempotencyFailed, rec.Status, "a failure must not be marked done")
	assert.Empty(t, rec.Result, "a failure must not cache a result")
	assert.Contains(t, rec.Error, "boom")

	_, err = IdempotentCall(context.Background(), store, key, call)
	require.ErrorIs(t, err, boom, "a failed record must be cleared so a transient failure can be retried")
	assert.Equal(t, 2, calls, "the retry must execute the tool again")
	assert.NotContains(t, store.statuses(), repository.IdempotencyDone,
		"no failed call may be cached as done")
}

func TestIdempotentCall_NilStoreExecutesDirectly(t *testing.T) {
	calls := 0
	res, err := IdempotentCall(context.Background(), nil, "key", func(context.Context) (any, error) {
		calls++
		return "ok", nil
	})
	require.NoError(t, err)
	assert.Equal(t, "ok", res)
	assert.Equal(t, 1, calls, "without a store the wrapper must be transparent")
}

// ─── wrapper wiring on both MCP call paths (task 10) ────────────────

func TestBridgeHandler_ReplaysIdempotentResult(t *testing.T) {
	env := mcNewEnv(t)
	calls := 0
	env.server.tools.Register(ToolSchema{Name: "mc_idem"}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		calls++
		return map[string]any{"n": calls}, nil
	})
	sess := env.mcSession("CEO")
	h := env.server.bridgeHandler(sess, "mc_idem")
	ctx := WithTurnID(context.Background(), "turn-1")
	args := map[string]any{"msg": "hi"}

	first, err := h(ctx, args)
	require.NoError(t, err)
	second, err := h(ctx, args)
	require.NoError(t, err)
	assert.Equal(t, 1, calls, "the bridge path must execute the tool only once")
	assert.Equal(t, first, second, "the bridge path must replay the wrapped result")

	rec, err := repository.NewIdempotencyRepo(env.db.DB).Get(ctx,
		IdempotencyKey(sess.AgentID, "mc_idem", args, "turn-1"))
	require.NoError(t, err)
	require.NotNil(t, rec, "the bridge path must persist a claim")
	assert.Equal(t, repository.IdempotencyDone, rec.Status)
}

func TestHandleToolsCall_ReplaysIdempotentResult(t *testing.T) {
	env := mcNewEnv(t)
	calls := 0
	env.server.tools.Register(ToolSchema{Name: "mc_rpc_idem"}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		calls++
		return map[string]any{"n": calls}, nil
	})
	sess := env.mcSession("CEO")
	params := mcMustJSON(t, toolCallParams{Name: "mc_rpc_idem", Arguments: map[string]any{"x": 1}})
	ctx := WithTurnID(context.Background(), "turn-2")

	first := env.server.dispatch(ctx, sess.SessionID, &jsonrpcRequest{Method: "tools/call", Params: params})
	require.Nil(t, first.Error, "first tools/call must succeed: %+v", first.Error)
	second := env.server.dispatch(ctx, sess.SessionID, &jsonrpcRequest{Method: "tools/call", Params: params})
	require.Nil(t, second.Error, "second tools/call must succeed: %+v", second.Error)
	assert.Equal(t, 1, calls, "the HTTP path must execute the tool only once")
	assert.Equal(t, first.Result, second.Result, "the HTTP path must replay the content result")
	assert.Contains(t, first.Result, "content", "tools/call must keep its content shape")
}

func TestBothPathsShareTheIdempotencyStore(t *testing.T) {
	env := mcNewEnv(t)
	calls := 0
	env.server.tools.Register(ToolSchema{Name: "mc_shared"}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		calls++
		return map[string]any{"n": calls}, nil
	})
	sess := env.mcSession("CEO")
	ctx := WithTurnID(context.Background(), "turn-3")
	args := map[string]any{"a": 1}

	bridge := env.server.bridgeHandler(sess, "mc_shared")
	_, err := bridge(ctx, args)
	require.NoError(t, err)
	resp := env.server.dispatch(ctx, sess.SessionID, &jsonrpcRequest{
		Method: "tools/call",
		Params: mcMustJSON(t, toolCallParams{Name: "mc_shared", Arguments: args}),
	})
	require.Nil(t, resp.Error)
	assert.Equal(t, 1, calls, "both paths must share one claim store")
}

func TestIdempotency_GovernanceStaysOutsideTheWrapper(t *testing.T) {
	env := mcNewEnv(t)
	env.server.tools.Register(ToolSchema{Name: "mc_governed"}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		return "ok", nil
	})
	sess := env.mcSession("CEO")
	ctx := WithTurnID(context.Background(), "turn-4")
	args := map[string]any{"a": 1}
	params := mcMustJSON(t, toolCallParams{Name: "mc_governed", Arguments: args})

	first := env.server.dispatch(ctx, sess.SessionID, &jsonrpcRequest{Method: "tools/call", Params: params})
	require.Nil(t, first.Error, "the first call must populate the cache")

	for env.server.limiter.Allow(sess.AgentID, "default") {
		// exhaust the "default" bucket beyond the first tool call
	}
	second := env.server.dispatch(ctx, sess.SessionID, &jsonrpcRequest{Method: "tools/call", Params: params})
	require.NotNil(t, second.Error, "a cache hit must not bypass rate limiting")
	assert.Contains(t, second.Error.Message, "rate limit exceeded")
}

func TestIdempotency_TurnIDFallbackToRunIDWritesAudit(t *testing.T) {
	env := mcNewEnv(t)
	env.server.tools.Register(ToolSchema{Name: "mc_fallback"}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		return "ok", nil
	})
	sess := env.mcSession("CEO")
	h := env.server.bridgeHandler(sess, "mc_fallback")
	ctx := WithRunID(context.Background(), "run-77")

	_, err := h(ctx, nil)
	require.NoError(t, err)

	logs, err := repository.NewAuditLogRepo(env.db.DB).ListByAgentID(ctx, sess.AgentID, 10)
	require.NoError(t, err)
	var degraded *repository.AuditLog
	for _, l := range logs {
		if l.Action == "mcp:idempotency_turn_id_degraded" {
			degraded = l
		}
	}
	require.NotNil(t, degraded, "a degraded turn_id must be audited, not silent")
	assert.Contains(t, degraded.Detail, "run_id", "the audit must name the fallback source")

	rec, err := repository.NewIdempotencyRepo(env.db.DB).Get(ctx,
		IdempotencyKey(sess.AgentID, "mc_fallback", nil, "run-77"))
	require.NoError(t, err)
	assert.NotNil(t, rec, "the fallback key must use run_id")
}

// ─── turn identity from the woca tracing run scope ──────────────────

func TestCallKey_UsesWoCARunScopeWithoutDegradationAudit(t *testing.T) {
	env := mcNewEnv(t)
	sess := env.mcSession("CEO")
	args := map[string]any{"a": 1}
	ctx := tracing.WithRun(context.Background(), "run-xyz", "thread-abc")

	got := env.server.callKey(ctx, sess, "mc_scoped", args)
	assert.Equal(t, IdempotencyKey(sess.AgentID, "mc_scoped", args, "run-xyz"), got,
		"the woca run scope run id must be used as turn identity")

	logs, err := repository.NewAuditLogRepo(env.db.DB).ListByAgentID(ctx, sess.AgentID, 10)
	require.NoError(t, err)
	for _, l := range logs {
		assert.NotEqual(t, "mcp:idempotency_turn_id_degraded", l.Action,
			"a normal woca run scope must not be reported as a degradation")
	}
}

func TestCallKey_TurnIDBeatsWoCARunScope(t *testing.T) {
	env := mcNewEnv(t)
	sess := env.mcSession("CEO")
	args := map[string]any{"a": 1}
	ctx := WithTurnID(tracing.WithRun(context.Background(), "run-xyz", "thread-abc"), "turn-explicit")

	got := env.server.callKey(ctx, sess, "mc_scoped", args)
	assert.Equal(t, IdempotencyKey(sess.AgentID, "mc_scoped", args, "turn-explicit"), got,
		"an explicit turn id must take priority over the woca run scope")
}

func TestCallKey_DegradationFallbacksRemainUnchanged(t *testing.T) {
	t.Run("run_id fallback", func(t *testing.T) {
		env := mcNewEnv(t)
		sess := env.mcSession("CEO")
		ctx := WithRunID(context.Background(), "run-77")

		got := env.server.callKey(ctx, sess, "mc_fallback", nil)
		assert.Equal(t, IdempotencyKey(sess.AgentID, "mc_fallback", nil, "run-77"), got,
			"run_id must remain the fallback when no woca run scope exists")

		logs, err := repository.NewAuditLogRepo(env.db.DB).ListByAgentID(ctx, sess.AgentID, 10)
		require.NoError(t, err)
		require.Len(t, logs, 1, "the fallback must be audited exactly once")
		assert.Equal(t, "mcp:idempotency_turn_id_degraded", logs[0].Action)
		assert.Contains(t, logs[0].Detail, "run_id", "the audit must name the source")
	})

	t.Run("time_window fallback", func(t *testing.T) {
		env := mcNewEnv(t)
		sess := env.mcSession("CEO")
		ctx := context.Background()

		first := env.server.callKey(ctx, sess, "mc_window", nil)
		second := env.server.callKey(ctx, sess, "mc_window", nil)
		assert.NotEmpty(t, first, "a time-window key must be generated")
		assert.Equal(t, first, second, "the same minute must yield the same key")

		logs, err := repository.NewAuditLogRepo(env.db.DB).ListByAgentID(ctx, sess.AgentID, 10)
		require.NoError(t, err)
		require.Len(t, logs, 2, "each degraded call must be audited")
		for _, l := range logs {
			assert.Contains(t, l.Detail, "time_window", "the audit must name the time-window source")
		}
	})
}

// ─── review findings: Finish failure, failed-record retry, TTL cleanup ───

func TestIdempotentCall_FinishErrorWithCommittedWriteReplaysResult(t *testing.T) {
	store := newFakeIdempotencyStore()
	store.finishErr = errors.New("finish timeout after commit")
	key := IdempotencyKey("agent-1", "tool", nil, "turn-finish")
	calls := 0
	call := func(context.Context) (any, error) {
		calls++
		return map[string]any{"n": calls}, nil
	}

	first, err := IdempotentCall(context.Background(), store, key, call)
	require.NoError(t, err, "a committed Finish must not be reported as a call failure")
	assert.Equal(t, 1, calls)
	second, replayed, err := IdempotentCallWithStatus(context.Background(), store, key, call)
	require.NoError(t, err)
	assert.True(t, replayed, "the committed done record must be replayed")
	assert.Equal(t, toJSON(first), toJSON(second))
	assert.Equal(t, 1, calls, "no permanent in_flight record may remain")
}

func TestIdempotentCall_FailedRecordIsClearedForRetry(t *testing.T) {
	store := newFakeIdempotencyStore()
	key := IdempotencyKey("agent-1", "tool", nil, "turn-retry")
	calls := 0
	call := func(context.Context) (any, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("transient")
		}
		return map[string]any{"n": calls}, nil
	}

	_, err := IdempotentCall(context.Background(), store, key, call)
	require.Error(t, err)
	rec, err := store.Get(context.Background(), key)
	require.NoError(t, err)
	assert.Equal(t, repository.IdempotencyFailed, rec.Status, "the first failure must be recorded as failed")

	got, err := IdempotentCall(context.Background(), store, key, call)
	require.NoError(t, err, "a failed claim must not be replayed as a permanent error")
	assert.Equal(t, 2, calls, "the retry must execute the tool")
	assert.Equal(t, map[string]any{"n": 2}, got)
	rec, err = store.Get(context.Background(), key)
	require.NoError(t, err)
	assert.Equal(t, repository.IdempotencyDone, rec.Status)
}

func TestIdempotentCall_LazilyDeletesExpiredRecords(t *testing.T) {
	store := newFakeIdempotencyStore()
	before := len(store.cutoffs())
	for i := range cleanupInterval {
		_, err := IdempotentCall(context.Background(), store,
			IdempotencyKey("agent-1", "tool", nil, fmt.Sprintf("turn-%d", i)),
			func(context.Context) (any, error) { return "ok", nil })
		require.NoError(t, err)
	}
	cutoffs := store.cutoffs()
	require.Greater(t, len(cutoffs), before, "the TTL sweep must run in production calls")
	assert.WithinDuration(t, time.Now().Add(-idempotencyRecordTTL), cutoffs[len(cutoffs)-1], time.Minute,
		"the sweep cutoff must match the record TTL")
}
