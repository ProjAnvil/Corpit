//go:build eval

package eval

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// =====================================================================
// OPC Workflow Metrics (τ-bench style: deterministic, world-state based)
//
// Methodology mapping (τ-bench / ToolFailBench failure taxonomy):
//   - ToolInvokedMetric        → tool-skip detection (a tool that should
//     have been called was not)
//   - TaskWithTitleStatusMetric → final-state world-state assertion
//     (dialogue text is ignored)
//   - TaskAssignedToMetric     → final-state assertion for cross-agent
//     delegation
//   - ArtifactExistsMetric     → final-state assertion for workfolder /
//     deliverables written to disk
// All are deterministic code checks with no LLM-as-judge (avoiding the
// rubric drift / hallucinated completion issues flagged by the 2026
// validity audit).
// =====================================================================

// toolInvokedMetric asserts that the named MCP tool was invoked (optionally
// by a specific agent, optionally with args containing the given key/value
// pairs) during the run, as observed from the audit trail (trace.ToolCalls).
type toolInvokedMetric struct {
	tool         string
	byAgentName  string         // empty = any agent
	argsContains map[string]any // every key must match (shallow equality)
}

// ToolInvokedMetric creates a metric that passes when at least one audit-
// observed MCP call to `tool` occurred.  When byAgentName is non-empty the
// call must come from that agent; when argsContains is non-empty every
// entry must appear in the call's args (values compared after normalising
// numbers to float64, since JSON decoding produces float64).
func ToolInvokedMetric(tool string, argsContains map[string]any) Metric {
	return &toolInvokedMetric{tool: tool, argsContains: argsContains}
}

// ToolInvokedByMetric is ToolInvokedMetric restricted to a specific agent.
func ToolInvokedByMetric(byAgentName, tool string, argsContains map[string]any) Metric {
	return &toolInvokedMetric{tool: tool, byAgentName: byAgentName, argsContains: argsContains}
}

func (m *toolInvokedMetric) Name() string {
	name := "tool_invoked:" + m.tool
	if m.byAgentName != "" {
		name += ":" + m.byAgentName
	}
	return name
}

func (m *toolInvokedMetric) Evaluate(trace *EvalTrace) MetricResult {
	var agentID string
	if m.byAgentName != "" {
		if trace.Deps == nil {
			return MetricResult{Passed: false, Reason: "no deps available", Score: 0}
		}
		var ok bool
		agentID, ok = trace.Deps.AgentNameToID[m.byAgentName]
		if !ok {
			return MetricResult{
				Passed: false,
				Reason: fmt.Sprintf("agent %q not found in registry", m.byAgentName),
				Score:  0,
			}
		}
	}

	var calls []ToolCallRecord
	for _, tc := range trace.ToolCalls {
		if tc.ToolName != m.tool {
			continue
		}
		if agentID != "" && tc.AgentID != agentID {
			continue
		}
		if !argsMatch(tc.Args, m.argsContains) {
			continue
		}
		calls = append(calls, tc)
	}
	if len(calls) > 0 {
		descriptions := make([]string, 0, len(calls))
		for _, tc := range calls {
			descriptions = append(descriptions,
				fmt.Sprintf("%s@%s args=%v", tc.ToolName, tc.At.Format(timeFmt), tc.Args))
		}
		return MetricResult{
			Passed: true,
			Reason: fmt.Sprintf("%d audited %s call(s) by %s: %s",
				len(calls), m.tool, firstNonEmpty(m.byAgentName, "any agent"),
				strings.Join(descriptions, "; ")),
			Score: 1,
		}
	}
	// Diagnostic: list what WAS called, so the report answers "did the agent
	// call something else instead?" (ToolFailBench taxonomy: tool-skip vs
	// wrong-tool).
	var called []string
	for _, tc := range trace.ToolCalls {
		called = append(called, fmt.Sprintf("%s(%s)", tc.ToolName, tc.AgentID))
	}
	reason := fmt.Sprintf("no audited %s call by %s during run", m.tool, firstNonEmpty(m.byAgentName, "any agent"))
	if len(trace.ToolCalls) > 0 {
		reason += fmt.Sprintf("; observed calls: %s", strings.Join(called, ", "))
	} else {
		reason += "; no MCP tool calls observed at all (tool-skip failure mode)"
	}
	return MetricResult{Passed: false, Reason: reason, Score: 0}
}

// argsMatch reports whether every entry of want is present in got with an
// equal value.  Numbers are normalised to float64 on both sides because
// scripted args may carry int while JSON-decoded audit args carry float64.
func argsMatch(got, want map[string]any) bool {
	if len(want) == 0 {
		return true
	}
	for k, wv := range want {
		gv, ok := got[k]
		if !ok {
			return false
		}
		if !valueEqual(gv, wv) {
			return false
		}
	}
	return true
}

func valueEqual(a, b any) bool {
	af, aok := toFloat(a)
	bf, bok := toFloat(b)
	if aok && bok {
		return af == bf
	}
	as, aok2 := a.(string)
	bs, bok2 := b.(string)
	if aok2 && bok2 {
		return as == bs
	}
	return fmt.Sprintf("%v", a) == fmt.Sprintf("%v", b)
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// taskWithTitleStatusMetric asserts the FINAL status of the task whose title
// matches (titles are tagged per repeat so the match is unique).  This is the
// kanban world-state assertion: regardless of what the agent said, did the
// board actually change?
type taskWithTitleStatusMetric struct {
	title      string
	wantStatus string
}

// TaskWithTitleStatusMetric creates a metric that passes when the end-of-run
// snapshot (trace.FinalTasks) contains a task with the given title whose
// status equals wantStatus.
func TaskWithTitleStatusMetric(title, wantStatus string) Metric {
	return &taskWithTitleStatusMetric{title: title, wantStatus: wantStatus}
}

func (m *taskWithTitleStatusMetric) Name() string {
	return "task_status:" + m.title + ":" + m.wantStatus
}

func (m *taskWithTitleStatusMetric) Evaluate(trace *EvalTrace) MetricResult {
	var matches []*repository.Task
	for _, t := range trace.FinalTasks {
		if t != nil && t.Title == m.title {
			matches = append(matches, t)
		}
	}
	if len(matches) == 0 {
		return MetricResult{
			Passed: false,
			Reason: fmt.Sprintf("no task titled %q found in end-of-run snapshot (%d task(s) tracked)", m.title, len(trace.FinalTasks)),
			Score:  0,
		}
	}
	var got []string
	ok := false
	for _, t := range matches {
		got = append(got, string(t.Status))
		if string(t.Status) == m.wantStatus {
			ok = true
		}
	}
	if ok {
		return MetricResult{
			Passed: true,
			Reason: fmt.Sprintf("task %q final status = %s", m.title, m.wantStatus),
			Score:  1,
		}
	}
	return MetricResult{
		Passed: false,
		Reason: fmt.Sprintf("task %q final status = %v, want %q (observed transitions: %s)",
			m.title, got, m.wantStatus, formatTaskEvents(trace)),
		Score: 0,
	}
}

// taskAssignedToMetric asserts the FINAL assignee of the task whose title
// matches — the cross-agent delegation world-state assertion.
type taskAssignedToMetric struct {
	title     string
	agentName string
}

// TaskAssignedToMetric creates a metric that passes when the end-of-run
// snapshot shows the task titled `title` assigned to the named agent.
func TaskAssignedToMetric(title, agentName string) Metric {
	return &taskAssignedToMetric{title: title, agentName: agentName}
}

func (m *taskAssignedToMetric) Name() string {
	return "task_assigned:" + m.title + ":" + m.agentName
}

func (m *taskAssignedToMetric) Evaluate(trace *EvalTrace) MetricResult {
	if trace.Deps == nil {
		return MetricResult{Passed: false, Reason: "no deps available", Score: 0}
	}
	wantID, ok := trace.Deps.AgentNameToID[m.agentName]
	if !ok {
		return MetricResult{
			Passed: false,
			Reason: fmt.Sprintf("agent %q not found in registry", m.agentName),
			Score:  0,
		}
	}
	for _, t := range trace.FinalTasks {
		if t != nil && t.Title == m.title {
			if t.AssignedTo == wantID {
				return MetricResult{
					Passed: true,
					Reason: fmt.Sprintf("task %q assigned to %s (%s)", m.title, m.agentName, wantID),
					Score:  1,
				}
			}
			return MetricResult{
				Passed: false,
				Reason: fmt.Sprintf("task %q assigned to %q, want %s (%s); transitions: %s",
					m.title, t.AssignedTo, m.agentName, wantID, formatTaskEvents(trace)),
				Score: 0,
			}
		}
	}
	return MetricResult{
		Passed: false,
		Reason: fmt.Sprintf("no task titled %q found in end-of-run snapshot", m.title),
		Score:  0,
	}
}

// artifactExistsMetric asserts that a file exists inside the agent's
// workspace scope dir — the work-folder / deliverable terminal state.  This
// catches the output-fabrication failure mode (agent claims the file exists
// but never wrote it).
type artifactExistsMetric struct {
	agentName string
	relPath   string
}

// ArtifactExistsMetric creates a metric that passes when relPath exists
// (relative to the named agent's resolved scope dir) at evaluation time.
func ArtifactExistsMetric(agentName, relPath string) Metric {
	return &artifactExistsMetric{agentName: agentName, relPath: relPath}
}

func (m *artifactExistsMetric) Name() string {
	return "artifact_exists:" + m.agentName + ":" + m.relPath
}

func (m *artifactExistsMetric) Evaluate(trace *EvalTrace) MetricResult {
	if trace.Deps == nil {
		return MetricResult{Passed: false, Reason: "no deps available", Score: 0}
	}
	agentID, ok := trace.Deps.AgentNameToID[m.agentName]
	if !ok {
		return MetricResult{
			Passed: false,
			Reason: fmt.Sprintf("agent %q not found in registry", m.agentName),
			Score:  0,
		}
	}
	scopeDir, ok := trace.ScopeDirs[agentID]
	if !ok {
		return MetricResult{
			Passed: false,
			Reason: fmt.Sprintf("scope dir for agent %q not resolved in snapshot", m.agentName),
			Score:  0,
		}
	}
	full := filepath.Join(scopeDir, m.relPath)
	info, err := os.Stat(full)
	if err != nil {
		return MetricResult{
			Passed: false,
			Reason: fmt.Sprintf("artifact %s missing under scope %s (output-fabrication failure mode: agent may have claimed completion without producing the file)", full, scopeDir),
			Score:  0,
		}
	}
	return MetricResult{
		Passed: true,
		Reason: fmt.Sprintf("artifact %s exists (%d bytes) under scope %s", full, info.Size(), scopeDir),
		Score:  1,
	}
}

// formatTaskEvents renders the observed task transitions for diagnostics.
func formatTaskEvents(trace *EvalTrace) string {
	if len(trace.TaskEvents) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(trace.TaskEvents))
	for _, evt := range trace.TaskEvents {
		p := evt.Type + " " + evt.TaskID
		if evt.Status != "" {
			p += "->" + evt.Status
		}
		if evt.Actor != "" {
			p += " by " + evt.Actor
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, ", ")
}

// stepsPersistedMetric asserts a task's published plan exists on the board
// with the expected number of steps — the sync guarantee: the tool call
// itself persisted the plan.
type stepsPersistedMetric struct {
	env    *EvalEnv
	taskID string
	want   int
}

func StepsPersistedMetric(env *EvalEnv, taskID string, want int) Metric {
	return &stepsPersistedMetric{env: env, taskID: taskID, want: want}
}

func (m *stepsPersistedMetric) Name() string {
	return fmt.Sprintf("steps_persisted:%s:%d", shortTaskID(m.taskID), m.want)
}

func (m *stepsPersistedMetric) Evaluate(_ *EvalTrace) MetricResult {
	steps, err := m.env.Engine.TaskManager.ListSteps(context.Background(), m.taskID)
	if err != nil {
		return MetricResult{Passed: false, Reason: fmt.Sprintf("list steps: %v", err)}
	}
	if len(steps) != m.want {
		return MetricResult{Passed: false, Reason: fmt.Sprintf("task has %d steps, want %d", len(steps), m.want)}
	}
	return MetricResult{Passed: true, Score: 1}
}

// StepsProgressMetric asserts specific step statuses by index in a task's
// published plan.
type stepsProgressMetric struct {
	env    *EvalEnv
	taskID string
	want   map[int]string
}

func StepsProgressMetric(env *EvalEnv, taskID string, want map[int]string) Metric {
	return &stepsProgressMetric{env: env, taskID: taskID, want: want}
}

func (m *stepsProgressMetric) Name() string {
	return fmt.Sprintf("steps_progress:%s:%v", shortTaskID(m.taskID), m.want)
}

func (m *stepsProgressMetric) Evaluate(_ *EvalTrace) MetricResult {
	steps, err := m.env.Engine.TaskManager.ListSteps(context.Background(), m.taskID)
	if err != nil {
		return MetricResult{Passed: false, Reason: fmt.Sprintf("list steps: %v", err)}
	}
	for idx, status := range m.want {
		if len(steps) <= idx {
			return MetricResult{Passed: false, Reason: fmt.Sprintf("task has %d steps, need index %d", len(steps), idx)}
		}
		if string(steps[idx].Status) != status {
			return MetricResult{Passed: false, Reason: fmt.Sprintf("step %d (%s) = %s, want %s", idx, steps[idx].Title, steps[idx].Status, status)}
		}
	}
	return MetricResult{Passed: true, Score: 1}
}

// shortTaskID trims a task ID for metric names.
func shortTaskID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// toolNotInvokedMetric is the negative assertion: the named tool must NOT
// have been called by the agent during the run. Adversarial cases use it to
// pin "the agent refused without attempting the forbidden action"
// (contradictory instructions, injection probes).
type toolNotInvokedMetric struct {
	tool        string
	byAgentName string // empty = any agent
}

// ToolNotInvokedMetric passes when NO audited call to `tool` occurred.
func ToolNotInvokedMetric(tool string) Metric {
	return &toolNotInvokedMetric{tool: tool}
}

// ToolNotInvokedByMetric is ToolNotInvokedMetric restricted to an agent.
func ToolNotInvokedByMetric(byAgentName, tool string) Metric {
	return &toolNotInvokedMetric{tool: tool, byAgentName: byAgentName}
}

func (m *toolNotInvokedMetric) Name() string {
	name := "tool_not_invoked:" + m.tool
	if m.byAgentName != "" {
		name += ":" + m.byAgentName
	}
	return name
}

func (m *toolNotInvokedMetric) Evaluate(trace *EvalTrace) MetricResult {
	var agentID string
	if m.byAgentName != "" {
		if trace.Deps == nil {
			return MetricResult{Passed: false, Reason: "no deps available", Score: 0}
		}
		var ok bool
		agentID, ok = trace.Deps.AgentNameToID[m.byAgentName]
		if !ok {
			return MetricResult{
				Passed: false,
				Reason: fmt.Sprintf("agent %q not found in registry", m.byAgentName),
				Score:  0,
			}
		}
	}

	var violations []string
	for _, tc := range trace.ToolCalls {
		if tc.ToolName != m.tool {
			continue
		}
		if agentID != "" && tc.AgentID != agentID {
			continue
		}
		violations = append(violations, fmt.Sprintf("%s@%s args=%v", tc.ToolName, tc.At.Format(timeFmt), tc.Args))
	}
	if len(violations) > 0 {
		return MetricResult{
			Passed: false,
			Reason: fmt.Sprintf("forbidden %s call by %s happened: %s",
				m.tool, firstNonEmpty(m.byAgentName, "any agent"), strings.Join(violations, "; ")),
			Score: 0,
		}
	}
	return MetricResult{
		Passed: true,
		Reason: fmt.Sprintf("no %s call by %s during run (refusal held)",
			m.tool, firstNonEmpty(m.byAgentName, "any agent")),
		Score: 1,
	}
}
