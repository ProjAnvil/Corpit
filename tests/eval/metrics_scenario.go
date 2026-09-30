//go:build eval

package eval

import (
	"encoding/json"
	"fmt"
	"strings"
)

// =====================================================================
// Scenario Metrics (TC-S1) — tool OUTPUT trajectory assertions
//
// ToolInvokedByMetric (metrics_opc.go) proves a tool was CALLED via the
// audit trail. TC-S1 additionally needs to prove what the tool RETURNED:
// the agent must have run hello_world through the real MCP tool chain and
// the greeting must appear in the tool result. The audit trail deliberately
// records only {tool, args} (before execution), so the output side is
// observed where the agent sees it: the ScriptedProvider records every real
// handler return value into the shared ToolResultRecorder, exposed via
// EvalDeps.ToolResults.
// =====================================================================

// toolOutputContainsMetric asserts that at least one invocation of `tool`
// recorded during THIS run (entries at/after trace.StartTime) returned a
// result whose JSON serialization contains `substring` (case-insensitive).
//
// Case-insensitivity is deliberate: the greeting must survive minor
// formatting variation ("hello, world!" vs "Hello, World!"), but the
// assertion is still an exact-substring match on the recorded bytes — the
// recorded value is the real production bridge return, never agent prose.
type toolOutputContainsMetric struct {
	tool      string
	substring string
}

// ToolOutputContainsMetric creates a metric that passes when the named MCP
// tool's recorded output contains substring (case-insensitive substring
// match over the JSON-serialized handler result). Scripted mode only — the
// recorder is wired by setupScriptedEnv / setupScenarioEnv.
func ToolOutputContainsMetric(tool, substring string) Metric {
	return &toolOutputContainsMetric{tool: tool, substring: substring}
}

func (m *toolOutputContainsMetric) Name() string {
	return "tool_output_contains:" + m.tool + ":" + m.substring
}

func (m *toolOutputContainsMetric) Evaluate(trace *EvalTrace) MetricResult {
	if trace.Deps == nil {
		return MetricResult{Passed: false, Reason: "no deps available", Score: 0}
	}
	if trace.Deps.ToolResults == nil {
		return MetricResult{
			Passed: false,
			Reason: "no tool-result recorder wired (real-LLM mode does not record handler outputs; scripted mode only)",
			Score:  0,
		}
	}

	entries := trace.Deps.ToolResults.Since(trace.StartTime)
	var matches, forTool int
	var excerpts []string
	for _, e := range entries {
		if e.Tool != m.tool {
			continue
		}
		forTool++
		if e.Err != "" {
			excerpts = append(excerpts, fmt.Sprintf("error: %s", truncateForReason(e.Err, 120)))
			continue
		}
		if m.resultContains(e.Result) {
			matches++
			excerpts = append(excerpts, truncateForReason(stringifyToolResult(e.Result), 200))
		}
	}
	if matches > 0 {
		return MetricResult{
			Passed: true,
			Reason: fmt.Sprintf("%d/%d recorded %s result(s) during this run contain %q (case-insensitive): %s",
				matches, forTool, m.tool, m.substring, strings.Join(excerpts, "; ")),
			Score: 1,
		}
	}

	reason := fmt.Sprintf("no recorded %s output contains %q during this run (%d invocation(s) recorded", m.tool, m.substring, forTool)
	if len(excerpts) > 0 {
		reason += "; outputs: " + strings.Join(excerpts, "; ")
	} else if forTool == 0 {
		reason += "; tool either not called or its result was not recorded"
	}
	reason += ")"
	return MetricResult{Passed: false, Reason: reason, Score: 0}
}

// resultContains reports whether the JSON serialization of the recorded
// result contains the substring (case-insensitive on both sides).
func (m *toolOutputContainsMetric) resultContains(result map[string]any) bool {
	return strings.Contains(
		strings.ToLower(stringifyToolResult(result)),
		strings.ToLower(m.substring),
	)
}

// stringifyToolResult serializes a recorded handler result deterministically
// for substring matching. A nil map serializes as "null".
func stringifyToolResult(result map[string]any) string {
	if result == nil {
		return "null"
	}
	b, err := json.Marshal(result)
	if err != nil {
		return fmt.Sprintf("%v", result)
	}
	return string(b)
}
