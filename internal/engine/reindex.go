package engine

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Reindex job status constants.
const (
	ReindexStatusRunning   = "running"
	ReindexStatusCompleted = "completed"
	ReindexStatusFailed    = "failed"
)

// ReindexJobStatus is the JSON-serializable snapshot of a reindex operation.
// The frontend polls the POST endpoint to observe progress through these states.
type ReindexJobStatus struct {
	Status     string     `json:"status"`
	Added      int        `json:"added"`
	Error      string     `json:"error,omitempty"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// reindexJob tracks the state of an asynchronous memory reindex operation.
// It is protected by a mutex so the background goroutine and the HTTP handler
// can safely read/write concurrently.
type reindexJob struct {
	mu         sync.Mutex
	status     string
	added      int
	err        string
	startedAt  time.Time
	finishedAt time.Time
}

// snapshot returns an immutable copy of the job state for JSON serialization.
func (j *reindexJob) snapshot() ReindexJobStatus {
	j.mu.Lock()
	defer j.mu.Unlock()

	s := ReindexJobStatus{
		Status:    j.status,
		Added:     j.added,
		Error:     j.err,
		StartedAt: j.startedAt,
	}
	if !j.finishedAt.IsZero() {
		fa := j.finishedAt
		s.FinishedAt = &fa
	}
	return s
}

// StartReindex kicks off an asynchronous reindex of the corp's memories into
// the vector index. It returns the current job status immediately — the actual
// reindex runs in a background goroutine.
//
// If a reindex is already running, StartReindex returns the existing job's
// status without starting a duplicate. This prevents resource exhaustion from
// concurrent embedding calls.
//
// ownerID and scope are forwarded to memory.Manager.Reindex. Pass "" for both
// to reindex everything (see ChromemEngine.Reindex godoc).
//
// The caller must ensure the MemoryManager has a Reindexer-capable engine
// (ChromemEngine or HybridEngine). If the current engine does not support
// reindex (e.g. FTS5), the background goroutine fails fast and the job status
// reflects the error.
func (e *Engine) StartReindex(ctx context.Context, ownerID, scope string) ReindexJobStatus {
	e.reindexMu.Lock()
	defer e.reindexMu.Unlock()

	// If a job is already running, return its status without starting a new one.
	if e.reindexJob != nil {
		e.reindexJob.mu.Lock()
		running := e.reindexJob.status == ReindexStatusRunning
		e.reindexJob.mu.Unlock()
		if running {
			return e.reindexJob.snapshot()
		}
	}

	job := &reindexJob{
		status:    ReindexStatusRunning,
		startedAt: time.Now(),
	}
	e.reindexJob = job

	// Snapshot the "running" status BEFORE launching the goroutine.
	// runReindex updates job.status under job.mu; if we snapshot after the
	// go statement, a fast-failing FTS5 reindex can flip status to Failed
	// before snapshot() reads it, causing StartReindex to return "failed"
	// instead of "running". Pre-snapshot makes the return-value contract
	// deterministic: callers always see the just-registered running job.
	snap := job.snapshot()

	// Use a detached context so the reindex survives the HTTP request
	// cancellation. The goroutine runs until completion or until the Engine
	// is stopped.
	reindexCtx := context.Background()
	if ctx != nil {
		// Preserve trace/request values if present, but detach cancellation
		// so the background work outlives the HTTP handler.
		reindexCtx = context.WithoutCancel(ctx)
	}

	go e.runReindex(reindexCtx, job, ownerID, scope)

	return snap
}

// runReindex is the background goroutine that performs the actual reindex.
// It updates the job's status on completion or failure.
func (e *Engine) runReindex(ctx context.Context, job *reindexJob, ownerID, scope string) {
	added, err := e.MemoryManager.Reindex(ctx, ownerID, scope)

	job.mu.Lock()
	defer job.mu.Unlock()
	job.added = added
	job.finishedAt = time.Now()

	if err != nil {
		job.status = ReindexStatusFailed
		job.err = err.Error()
		slog.Warn("memory reindex failed",
			"corp_id", e.corpID, "error", err, "added_before_failure", added)
		return
	}

	job.status = ReindexStatusCompleted
	slog.Info("memory reindex completed",
		"corp_id", e.corpID, "added", added)
}

// GetReindexStatus returns the status of the most recent (or currently
// running) reindex job. Returns nil if no reindex has ever been started.
func (e *Engine) GetReindexStatus() *ReindexJobStatus {
	e.reindexMu.Lock()
	job := e.reindexJob
	e.reindexMu.Unlock()

	if job == nil {
		return nil
	}
	s := job.snapshot()
	return &s
}
