//go:build eval

package eval

import (
	"sync"
	"time"
)

// RecordedToolResult captures the return value of ONE real MCP tool handler
// invocation performed by the scripted provider. The result is exactly what
// the production bridge returned to the agent (mcp.Server.bridgeHandler's
// wrapped map) — recording it only adds observability, never content.
//
// TC-S1 uses this to assert that corpit_run_python_script's output contains
// the greeting produced by the real hello_world.py execution.
type RecordedToolResult struct {
	AgentName string // scripted provider identity ("" when unresolved)
	Tool      string
	Args      map[string]any
	Result    map[string]any
	Err       string // handler error text, "" on success
	At        time.Time
}

// ToolResultRecorder is a thread-safe, append-only log of recorded tool
// results. It lives on the ScriptSource so every ScriptedProvider instance
// (one per agent boot) writes into the same shared log; metrics filter by
// timestamp to isolate a single repeat's entries.
type ToolResultRecorder struct {
	mu      sync.Mutex
	entries []RecordedToolResult
}

// NewToolResultRecorder creates an empty recorder.
func NewToolResultRecorder() *ToolResultRecorder {
	return &ToolResultRecorder{}
}

// Record appends one entry (timestamped by the caller so tests can backdate).
func (r *ToolResultRecorder) Record(e RecordedToolResult) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, e)
}

// RecordNow appends one entry stamped with the current time.
func (r *ToolResultRecorder) RecordNow(agentName, tool string, args, result map[string]any, errText string) {
	r.Record(RecordedToolResult{
		AgentName: agentName,
		Tool:      tool,
		Args:      args,
		Result:    result,
		Err:       errText,
		At:        time.Now(),
	})
}

// Since returns every entry recorded at or after t (chronological order).
// Repeats of a case share the recorder; the timestamp filter keeps repeat N
// from being satisfied by repeat N-1's results.
func (r *ToolResultRecorder) Since(t time.Time) []RecordedToolResult {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []RecordedToolResult
	for _, e := range r.entries {
		if !e.At.Before(t) {
			out = append(out, e)
		}
	}
	return out
}

// Len reports the total number of recorded entries (diagnostics).
func (r *ToolResultRecorder) Len() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.entries)
}
