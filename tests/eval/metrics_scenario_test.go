//go:build eval

package eval

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// recordedHelloWorldResult mirrors what the scripted provider observes from
// the real corpit_run_python_script handler: the MCP content-wrapped
// ScriptResult whose stdout text embeds the greeting produced by the actual
// hello_world.py run.
func recordedHelloWorldResult() map[string]any {
	return map[string]any{
		"content": []any{
			map[string]any{
				"type": "text",
				"text": `{"stdout":"{\"message\":\"Hello, World!\",\"script\":\"hello_world\",\"error\":null}\n","stderr":"","exit_code":0,"result":{"error":null,"message":"Hello, World!","script":"hello_world"}}`,
			},
		},
	}
}

// TestToolOutputContainsMetric_PassesOnRealGreeting verifies the TC-S1 output
// assertion: the recorded result of the named tool must contain the substring
// (case-insensitive) when recorded after the run's StartTime.
func TestToolOutputContainsMetric_PassesOnRealGreeting(t *testing.T) {
	rec := NewToolResultRecorder()
	start := time.Now()
	rec.Record(RecordedToolResult{
		AgentName: "Eve",
		Tool:      "corpit_run_python_script",
		Args:      map[string]any{"script_name": "hello_world"},
		Result:    recordedHelloWorldResult(),
		At:        start.Add(500 * time.Millisecond),
	})

	deps := &EvalDeps{ToolResults: rec}
	trace := &EvalTrace{StartTime: start, Deps: deps}

	m := ToolOutputContainsMetric("corpit_run_python_script", "Hello, World!")
	res := m.Evaluate(trace)
	assert.True(t, res.Passed, "reason: %s", res.Reason)
	assert.Equal(t, 1.0, res.Score)
	assert.Equal(t, "tool_output_contains:corpit_run_python_script:Hello, World!", m.Name())
}

// TestToolOutputContainsMetric_FailsWhenAbsent pins the failure modes:
// substring missing, wrong tool, and entries recorded before StartTime
// (previous repeats must not satisfy this repeat's assertion).
func TestToolOutputContainsMetric_FailsWhenAbsent(t *testing.T) {
	m := ToolOutputContainsMetric("corpit_run_python_script", "Hello, World!")

	t.Run("no recorder", func(t *testing.T) {
		res := m.Evaluate(&EvalTrace{StartTime: time.Now(), Deps: &EvalDeps{}})
		assert.False(t, res.Passed)
	})

	t.Run("wrong tool only", func(t *testing.T) {
		rec := NewToolResultRecorder()
		start := time.Now()
		rec.Record(RecordedToolResult{
			Tool:   "corpit_send_message",
			Result: map[string]any{"text": "Hello, World!"},
			At:     start.Add(time.Second),
		})
		res := m.Evaluate(&EvalTrace{StartTime: start, Deps: &EvalDeps{ToolResults: rec}})
		assert.False(t, res.Passed, "result from another tool must not satisfy this metric")
	})

	t.Run("stale entry from previous repeat", func(t *testing.T) {
		rec := NewToolResultRecorder()
		start := time.Now()
		rec.Record(RecordedToolResult{
			Tool:   "corpit_run_python_script",
			Result: recordedHelloWorldResult(),
			At:     start.Add(-10 * time.Second), // before this run started
		})
		res := m.Evaluate(&EvalTrace{StartTime: start, Deps: &EvalDeps{ToolResults: rec}})
		assert.False(t, res.Passed, "entries older than trace.StartTime belong to earlier repeats")
	})

	t.Run("substring missing", func(t *testing.T) {
		rec := NewToolResultRecorder()
		start := time.Now()
		rec.Record(RecordedToolResult{
			Tool:   "corpit_run_python_script",
			Result: map[string]any{"text": "script failed"},
			At:     start.Add(time.Second),
		})
		res := m.Evaluate(&EvalTrace{StartTime: start, Deps: &EvalDeps{ToolResults: rec}})
		assert.False(t, res.Passed)
	})
}

// TestToolOutputContainsMetric_CaseInsensitive verifies the match ignores
// case (spec: "Hello, World!" matched case-insensitively).
func TestToolOutputContainsMetric_CaseInsensitive(t *testing.T) {
	rec := NewToolResultRecorder()
	start := time.Now()
	rec.Record(RecordedToolResult{
		Tool:   "corpit_run_python_script",
		Result: map[string]any{"text": "greeting: hELlo, wORLd!"},
		At:     start.Add(time.Second),
	})

	res := ToolOutputContainsMetric("corpit_run_python_script", "Hello, World!").
		Evaluate(&EvalTrace{StartTime: start, Deps: &EvalDeps{ToolResults: rec}})
	assert.True(t, res.Passed, "reason: %s", res.Reason)
}
