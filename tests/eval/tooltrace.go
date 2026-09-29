//go:build eval

package eval

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// parseTaskMapEvent extracts a TaskEventRecord from an EventTaskUpdated /
// EventTaskCompleted / EventTaskAssigned payload.  Updated/Completed carry
// map[string]string{task_id, status, actor}; Assigned carries
// map[string]string{task_id, agent_id, action}.
func parseTaskMapEvent(evt engine.Event, at time.Time) TaskEventRecord {
	rec := TaskEventRecord{Type: string(evt.Type), At: at}
	if data, ok := evt.Data.(map[string]string); ok {
		rec.TaskID = data["task_id"]
		rec.Status = data["status"]
		rec.Actor = data["actor"]
		if rec.Actor == "" {
			rec.Actor = data["agent_id"]
		}
	}
	return rec
}

// snapshotWorldState collects the end-of-run world state onto the trace:
//
//  1. ToolCalls — every MCP tool invocation audited since run start
//     (action "mcp:<tool>", detail {tool, args}).  This is the τ-bench-style
//     tool-trajectory observability layer: metrics can deterministically
//     assert "agent X called tool Y with args containing Z" without any
//     LLM-as-judge.
//  2. FinalTasks — re-fetch every task touched during the run (from
//     TaskEvents) so metrics judge the final status/assignee, not any
//     intermediate transition.
//  3. ScopeDirs — resolve each registered agent's workspace scope dir for
//     artifact / work-folder existence assertions.
//
// The snapshot uses a background context with its own deadline because the
// run context may already be expired (timeout) when the snapshot runs.
func (r *Runner) snapshotWorldState(trace *EvalTrace) {
	snapCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	r.collectToolCalls(snapCtx, trace)
	r.collectFinalTasks(snapCtx, trace)
	r.collectScopeDirs(snapCtx, trace)
}

// collectToolCalls reads the audit trail for MCP tool invocations from this
// run and decodes them into trace.ToolCalls.
//
// The repo's created_at column is filled by SQLite CURRENT_TIMESTAMP (UTC,
// second resolution), so the `since` SQL filter is unusable from a local
// timezone — query unfiltered and compare timestamps in Go with a small
// backward margin instead.
func (r *Runner) collectToolCalls(ctx context.Context, trace *EvalTrace) {
	al := r.env.Engine.AuditLogger
	if al == nil {
		return
	}
	logs, err := al.ListLogs(ctx, nil, nil, nil, 500)
	if err != nil {
		r.logger.Warn("eval snapshot: list audit logs", "error", err)
		return
	}
	// Rows are ordered DESC by created_at; keep rows from this run only.
	// Margin covers SQLite's 1-second resolution rounding.
	cutoff := trace.StartTime.Add(-2 * time.Second)
	for _, row := range logs {
		if row == nil || !strings.HasPrefix(row.Action, "mcp:") {
			continue
		}
		if row.CreatedAt.Before(cutoff) {
			break // DESC order: everything after is older
		}
		rec := ToolCallRecord{
			ToolName: strings.TrimPrefix(row.Action, "mcp:"),
			AgentID:  row.AgentID,
			At:       row.CreatedAt,
		}
		// Detail JSON shape (mcp.Server.auditToolCall): {"tool": ..., "args": {...}}
		var detail struct {
			Tool string         `json:"tool"`
			Args map[string]any `json:"args"`
		}
		if err := json.Unmarshal([]byte(row.Detail), &detail); err == nil {
			if detail.Args != nil {
				rec.Args = detail.Args
			}
		}
		trace.ToolCalls = append(trace.ToolCalls, rec)
	}
}

// collectFinalTasks re-fetches the end state of every task observed in
// TaskEvents into trace.FinalTasks (keyed by task ID).
func (r *Runner) collectFinalTasks(ctx context.Context, trace *EvalTrace) {
	if len(trace.TaskEvents) == 0 || r.env.Engine.TaskManager == nil {
		return
	}
	trace.FinalTasks = make(map[string]*repository.Task, len(trace.TaskEvents))
	for _, evt := range trace.TaskEvents {
		if evt.TaskID == "" {
			continue
		}
		if _, seen := trace.FinalTasks[evt.TaskID]; seen {
			continue
		}
		task, err := r.env.Engine.TaskManager.GetTask(ctx, evt.TaskID)
		if err != nil {
			r.logger.Warn("eval snapshot: get task", "task_id", evt.TaskID, "error", err)
			continue
		}
		trace.FinalTasks[evt.TaskID] = task
	}
}

// collectScopeDirs resolves every registered agent's workspace scope dir
// into trace.ScopeDirs (agent ID -> absolute path).
func (r *Runner) collectScopeDirs(ctx context.Context, trace *EvalTrace) {
	if r.env.Engine == nil || r.env.Engine.AgentRegistry == nil {
		return
	}
	trace.ScopeDirs = make(map[string]string)
	for _, rt := range r.env.Engine.AgentRegistry.List() {
		dir, err := r.env.Engine.ResolveAgentScopeDir(ctx, rt.Profile.ID)
		if err != nil {
			r.logger.Warn("eval snapshot: resolve scope dir",
				"agent_id", rt.Profile.ID, "error", err)
			continue
		}
		trace.ScopeDirs[rt.Profile.ID] = dir
	}
}
