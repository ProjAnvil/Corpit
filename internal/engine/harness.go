package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/agent"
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
// on PreCompact so boundary rules survive conversation compaction. Localized to
// match the rest of the agent's prompt.
func (e *Engine) WorkspaceConstraintText(locale agent.Locale, scopeDir, privateDir string) string {
	var sb strings.Builder
	if locale == agent.LocaleEN {
		sb.WriteString("[Workspace contract — still in effect after compaction]\n")
		sb.WriteString(fmt.Sprintf("- Your working directory is %s; deliverables must be written inside it.\n", scopeDir))
		if privateDir != "" {
			sb.WriteString(fmt.Sprintf("- Put drafts and intermediates in your private directory %s.\n", privateDir))
		}
		sb.WriteString("- Reads/writes outside the working directory are blocked or require approval; sudo and rm -rf are refused everywhere.\n")
		return sb.String()
	}
	sb.WriteString("【工作范围约束（压缩后仍然有效）】\n")
	sb.WriteString(fmt.Sprintf("- 你的工作目录是 %s；交付物必须写在此目录内。\n", scopeDir))
	if privateDir != "" {
		sb.WriteString(fmt.Sprintf("- 草稿和中间产物写进私有目录 %s。\n", privateDir))
	}
	sb.WriteString("- 工作目录之外的读写会被拦截或触发人工审批；sudo/rm -rf 等命令在任何情况下都被禁止。\n")
	return sb.String()
}

// codeArtifactExts are the file types that only a producing level writes.
// Executing a build and hand-writing source are the same act: both mean the
// agent is doing implementation rather than directing it.
var codeArtifactExts = map[string]bool{
	".go": true, ".py": true, ".js": true, ".jsx": true, ".ts": true, ".tsx": true,
	".rs": true, ".java": true, ".kt": true, ".c": true, ".cc": true, ".cpp": true,
	".h": true, ".hpp": true, ".rb": true, ".php": true, ".cs": true, ".swift": true,
	".sh": true, ".bash": true, ".zsh": true, ".sql": true, ".ipynb": true,
}

// nonProducingLevels may not author code artifacts. They direct, review and
// decide; implementation belongs to a level holding exec.shell. This is the
// artifact-side twin of the capability gate: even with file.write granted
// (executives need it for decision records), the extension decides.
var nonProducingLevels = map[string]bool{"CEO": true, "VP": true}

// CheckArtifactType is the artifact contract (harness layer ② extended from
// task artifacts to artifact types). It answers "may this agent produce this
// kind of file at all", independent of path and task.
//
// Failure is a rejection with an actionable message, not a silent skip: the
// agent is told to delegate. Downgrading to a warning would leave the drift
// intact — the agent would still be writing code, only with a log line.
func (e *Engine) CheckArtifactType(ctx context.Context, agentID, absPath string) error {
	if e.OrgManager == nil {
		return nil
	}
	ag, err := e.OrgManager.GetAgent(ctx, agentID)
	if err != nil {
		return nil // fail open on infrastructure failure, consistent with the artifact gate
	}
	if !nonProducingLevels[ag.Level] {
		return nil
	}
	ext := strings.ToLower(filepath.Ext(absPath))
	if !codeArtifactExts[ext] {
		return nil
	}
	if e.AuditLogger != nil {
		e.AuditLogger.Log(ctx, agentID, auditActionRoleBoundaryViolation, map[string]any{
			"level":  ag.Level,
			"role":   ag.Role,
			"path":   absPath,
			"reason": "non-producing level attempted a code artifact",
		})
	}
	return fmt.Errorf(
		"角色边界：%s（%s）不产出代码文件（%s）。请把实现拆成任务指派给执行层同事，你只交付决策、拆解与验收。",
		ag.Role, ag.Level, filepath.Base(absPath))
}

// auditActionRoleBoundaryViolation records attempts to exceed the role's
// artifact contract. Kept separate from task.artifact_missing so operators can
// alert on drift rather than on unfinished work.
const auditActionRoleBoundaryViolation = "role.boundary_violation"
