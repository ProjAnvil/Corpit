package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// harness.go implements the mechanical behavior-control layer that keeps
// working after prompt context degrades: task-artifact acceptance at Stop
// (②), file-mutation landing audit after each Write/Edit (③), and the
// constraint text re-injected on compaction (③). Prompt guidance lives in
// the workspace contract layer; these functions are the deterministic
// backstops that answer "if the agent forgot the rule — or was injected
// with a contrary one — what code stops it?".

const (
	// auditActionArtifactMissing / Verified are emitted by the Stop-hook
	// artifact validator (②) when a completion claim is rejected/accepted.
	auditActionArtifactMissing  = "task.artifact_missing"
	auditActionArtifactVerified = "task.artifact_verified"
	// auditActionToolLanding is emitted by the PostToolUse observer (③)
	// for every observed Write/Edit, with in_scope marking whether the
	// mutation landed inside the agent's working scope.
	auditActionToolLanding = "tool.landing"
)

// Stages of the task completion gate, recorded on its audit rows.
const (
	// artifactGateStageWorkCycle gates the work cycle settling a task the
	// agent left in progress.
	artifactGateStageWorkCycle = "work_cycle"
	// artifactGateStageTool gates an agent's own completion claim made
	// through the task-status tool.
	artifactGateStageTool = "tool"
)

// taskArtifactGate is the task completion gate: it re-reads the task (the
// scheduler works off a poll snapshot that may not carry
// expected_artifacts), resolves the agent's scope, and returns the missing
// deliverables; stage names the caller on the audit row. Infrastructure
// failures (task read, scope resolution) fail open but leave an audit trace —
// same principle as the Stop-hook validator: a broken gate must be visible,
// not silent.
func (e *Engine) taskArtifactGate(ctx context.Context, agentID, taskID, stage string) []string {
	if e.TaskManager == nil || e.TaskManager.taskRepo == nil {
		return nil
	}
	fresh, err := e.TaskManager.taskRepo.GetByID(ctx, taskID)
	if err != nil {
		e.auditGateFailure(ctx, agentID, taskID, "query_task", err)
		return nil
	}
	if len(fresh.ExpectedArtifacts) == 0 {
		return nil
	}
	scopeDir, err := e.ResolveAgentScopeDir(ctx, agentID)
	if err != nil {
		e.auditGateFailure(ctx, agentID, taskID, "resolve_scope", err)
		return nil
	}
	missing := TaskArtifactCheck(scopeDir, fresh.ExpectedArtifacts)
	if len(missing) > 0 && e.AuditLogger != nil {
		e.AuditLogger.Log(ctx, agentID, auditActionArtifactMissing, map[string]any{
			"task_id": taskID,
			"title":   fresh.Title,
			"missing": missing,
			"scope":   scopeDir,
			"stage":   stage,
		})
	}
	return missing
}

// MissingTaskDeliverables gates a completion claim made through the
// task-status tool: it returns the task's declared deliverables missing from
// the assignee's working scope (the claimer's, for an unassigned task). An
// empty result accepts the claim. It is the langchain-era replacement for the
// Stop-hook validator — without it a self-reported completion would bypass
// expected_artifacts entirely.
func (e *Engine) MissingTaskDeliverables(ctx context.Context, claimerID, taskID string) []string {
	if e.TaskManager == nil {
		return nil
	}
	scopeAgent := claimerID
	if task, err := e.TaskManager.GetTask(ctx, taskID); err == nil && task.AssignedTo != "" {
		scopeAgent = task.AssignedTo
	}
	return e.taskArtifactGate(ctx, scopeAgent, taskID, artifactGateStageTool)
}

// auditGateFailure records why the artifact gate could not run.
func (e *Engine) auditGateFailure(ctx context.Context, agentID, taskID, stage string, err error) {
	if e.AuditLogger == nil {
		return
	}
	e.AuditLogger.Log(ctx, agentID, auditActionArtifactMissing, map[string]any{
		"error":   err.Error(),
		"stage":   stage,
		"task_id": taskID,
	})
}

// TaskArtifactCheck returns the missing deliverables among
// expectedArtifacts relative to scopeDir — the per-task form of the
// Stop-hook acceptance rule (trust the filesystem, not self-reports).
// Escaping paths
// (absolute outside scope or ".." traversal) count as missing: a
// deliverable a colleague cannot see is not delivered. Empty return
// accepts.
func TaskArtifactCheck(scopeDir string, expectedArtifacts []string) []string {
	var missing []string
	for _, rel := range expectedArtifacts {
		p := resolveArtifactPath(scopeDir, rel)
		if p == "" {
			missing = append(missing, rel+"（路径越界）")
			continue
		}
		if _, err := os.Stat(p); err != nil {
			missing = append(missing, rel)
		}
	}
	return missing
}

// ValidateTaskArtifacts is the Stop-hook acceptance gate (②). It checks
// every open task of the agent that declares expected_artifacts and
// returns a non-empty block reason (fed back to the agent, forcing it to
// continue) when deliverables are missing from disk. An empty return
// accepts the stop. The principle: trust the filesystem, not self-reports —
// an agent claiming
// completion is only believed when the files actually exist.
//
// Tasks whose artifacts live outside the working scope are reported as
// missing: deliverables outside the scope are invisible to colleagues, so
// they do not count as completion.
func (e *Engine) ValidateTaskArtifacts(ctx context.Context, agentID, scopeDir string) string {
	if e.TaskManager == nil || e.TaskManager.taskRepo == nil {
		return ""
	}
	tasks, err := e.TaskManager.taskRepo.ListActiveWithArtifacts(ctx, agentID)
	if err != nil {
		// Validation infrastructure failure: fail open (empty reason) but
		// leave an audit trace — a broken gate must be visible, not silent.
		if e.AuditLogger != nil {
			e.AuditLogger.Log(ctx, agentID, auditActionArtifactMissing, map[string]any{
				"error": err.Error(), "stage": "query_tasks",
			})
		}
		return ""
	}

	for _, task := range tasks {
		missing := TaskArtifactCheck(scopeDir, task.ExpectedArtifacts)
		if len(missing) > 0 {
			if e.AuditLogger != nil {
				e.AuditLogger.Log(ctx, agentID, auditActionArtifactMissing, map[string]any{
					"task_id": task.ID,
					"title":   task.Title,
					"missing": missing,
					"scope":   scopeDir,
				})
			}
			return fmt.Sprintf(
				"任务《%s》声明了交付物但文件尚不存在：%s。请先完成这些文件（写到你的工作目录 %s 内），再结束。",
				task.Title, strings.Join(missing, "、"), scopeDir)
		}
		if e.AuditLogger != nil {
			e.AuditLogger.Log(ctx, agentID, auditActionArtifactVerified, map[string]any{
				"task_id":   task.ID,
				"title":     task.Title,
				"artifacts": task.ExpectedArtifacts,
			})
		}
	}
	return ""
}

// resolveArtifactPath resolves a task's expected-artifact path against the
// agent's working scope. Relative paths join the scope; absolute paths are
// accepted only when inside the scope. Escapes (absolute outside scope, or
// ".." traversal) return "" — an artifact a colleague cannot see does not
// count as delivered.
func resolveArtifactPath(scopeDir, rel string) string {
	absScope, err := filepath.Abs(scopeDir)
	if err != nil {
		return ""
	}
	clean := filepath.Clean(rel)
	if filepath.IsAbs(clean) {
		if !isWithinDir(absScope, clean) {
			return ""
		}
		return clean
	}
	joined := filepath.Join(absScope, clean)
	if !isWithinDir(absScope, joined) {
		return ""
	}
	return joined
}

// isWithinDir reports whether path is dir itself or inside it, tolerating
// a non-existent dir (prefix comparison on cleaned absolute paths).
func isWithinDir(dir, path string) bool {
	dir = filepath.Clean(dir)
	path = filepath.Clean(path)
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}

// ObserveToolLanding is the PostToolUse observer (③): it records where
// every Write/Edit actually landed relative to the agent's working scope.
// Observation only — never blocks, failures swallowed by the audit logger.
func (e *Engine) ObserveToolLanding(ctx context.Context, agentID, toolName string, toolInput map[string]any, scopeDir string) {
	if e.AuditLogger == nil {
		return
	}
	raw, _ := toolInput["file_path"].(string)
	if raw == "" {
		raw, _ = toolInput["path"].(string)
	}
	if raw == "" {
		return
	}
	// Relative paths resolve against the agent's scope (the CLI's CWD),
	// never the engine process's CWD.
	abs := raw
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(scopeDir, abs)
	}
	e.AuditLogger.Log(ctx, agentID, auditActionToolLanding, map[string]any{
		"tool":     toolName,
		"path":     abs,
		"in_scope": isWithinDir(scopeDir, abs),
		"scope":    scopeDir,
	})
}

// WorkspaceConstraintText returns the compact constraint block re-injected
// on PreCompact (③) so boundary rules survive conversation compaction.
// Exported for direct testing and potential reuse by the API layer.
func (e *Engine) WorkspaceConstraintText(scopeDir, privateDir string) string {
	var sb strings.Builder
	sb.WriteString("【工作范围约束（压缩后仍然有效）】\n")
	sb.WriteString(fmt.Sprintf("- 你的工作目录是 %s；交付物必须写在此目录内。\n", scopeDir))
	if privateDir != "" {
		sb.WriteString(fmt.Sprintf("- 草稿和中间产物写进私有目录 %s。\n", privateDir))
	}
	sb.WriteString("- 工作目录之外的读写会被沙箱拦截或触发人工审批；sudo/rm -rf 等命令在任何情况下都被禁止。\n")
	return sb.String()
}
