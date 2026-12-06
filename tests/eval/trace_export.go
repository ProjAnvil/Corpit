//go:build eval

package eval

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// traceSchemaVersion identifies the exported trace format. The python
// judge layer (evaljudge/) keys off this value.
const traceSchemaVersion = "corpit.eval.trace/v1"

// TraceDocument is the per-repeat export consumed by the uv+python+deepeval
// judge layer. Field names follow deepeval conventions where they overlap —
// input / actual_output / tools_called[{name, input_parameters, output}] map
// straight onto LLMTestCase + ToolCall — so the python side is a direct
// mapping, not a transformation. Everything Corpit-specific (decisions,
// world_state, latency) rides along as sibling keys.
type TraceDocument struct {
	Schema     string    `json:"schema"`
	Case       string    `json:"case"`
	RunIndex   int       `json:"run_index"`
	RoomID     string    `json:"room_id"`
	StartedAt  time.Time `json:"started_at"`
	DurationMs int64     `json:"duration_ms"`
	Error      string    `json:"error,omitempty"`

	// Input is the human trigger message content (deepeval LLMTestCase.input).
	Input string `json:"input"`
	// ActualOutput joins the agent messages ("Name: content" per line) —
	// the deepeval-ready single-string view of the run's replies.
	ActualOutput string `json:"actual_output"`
	// Messages is the full-fidelity ordered transcript.
	Messages []TraceMessage `json:"messages"`

	// ToolsCalled carries every tool invocation with its settled outcome.
	// Preferred source is the bridge-aspect recorder (args already
	// redacted, output + status + latency included); the audit trail is
	// the fallback (args only, output null).
	ToolsCalled []TraceToolCall `json:"tools_called"`

	// Decisions carries the decide-stage gating outcomes (reply vs silence
	// with the model's reason) — the group-chat self-evaluation signal.
	Decisions []TraceDecision `json:"decisions"`

	// LLMTurns carries every settled model call (answer/decide) with
	// round-trip latency and error attribution — stage-level performance
	// evidence for the judge layer.
	LLMTurns []TraceLLMTurn `json:"llm_turns"`

	// WorldState is the τ-bench end-state snapshot.
	WorldState TraceWorldState `json:"world_state"`
}

// TraceMessage is one transcript entry.
type TraceMessage struct {
	SenderID string    `json:"sender_id"`
	Sender   string    `json:"sender"` // display name when resolvable, else SenderID
	Role     string    `json:"role"`   // "human" | "agent" | "system"
	Content  string    `json:"content"`
	At       time.Time `json:"at"`
}

// TraceToolCall mirrors deepeval's ToolCall (name / input_parameters /
// output) plus Corpit execution facts.
type TraceToolCall struct {
	Name            string         `json:"name"`
	InputParameters map[string]any `json:"input_parameters"`
	Output          any            `json:"output"` // wrapped agent-visible result; null when unavailable
	Status          string         `json:"status"` // ok/error/permission_denied/rate_limited
	Error           string         `json:"error,omitempty"`
	DurationMs      int64          `json:"duration_ms"`
	Agent           string         `json:"agent"` // agent name when known
	At              time.Time      `json:"at"`
}

// TraceDecision is one decide-stage outcome.
type TraceDecision struct {
	Agent    string    `json:"agent"`
	AgentID  string    `json:"agent_id"`
	Action   string    `json:"action"` // "reply" | "silence"
	Reason   string    `json:"reason"`
	Thinking string    `json:"thinking,omitempty"`
	Source   string    `json:"source"` // event_scheduler | auto_chat_scheduler
	At       time.Time `json:"at"`
}

// TraceLLMTurn is one settled model call.
type TraceLLMTurn struct {
	Agent       string    `json:"agent"`
	AgentID     string    `json:"agent_id"`
	Purpose     string    `json:"purpose"` // answer | decide
	Status      string    `json:"status"`  // ok | error
	Error       string    `json:"error,omitempty"`
	DurationMs  int64     `json:"duration_ms"`
	InputLen    int       `json:"input_len"`
	ResponseLen int       `json:"response_len"`
	At          time.Time `json:"at"`
}

// TraceWorldState is the end-of-run world snapshot (τ-bench judge target).
type TraceWorldState struct {
	Tasks        []TraceTask `json:"tasks"`
	RoomsCreated []string    `json:"rooms_created"`
	MembersAdded int         `json:"members_added"`
}

// TraceTask is one task's final state.
type TraceTask struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Status     string   `json:"status"`
	AssignedTo string   `json:"assigned_to"`
	Artifacts  []string `json:"expected_artifacts,omitempty"`
}

// buildTraceDocument assembles the export from one repeat's trace.
func buildTraceDocument(caseName string, runIdx int, trace *EvalTrace) *TraceDocument {
	doc := &TraceDocument{
		Schema:     traceSchemaVersion,
		Case:       caseName,
		RunIndex:   runIdx,
		RoomID:     trace.RoomID,
		StartedAt:  trace.StartTime,
		DurationMs: trace.Duration.Milliseconds(),
	}
	if trace.Error != nil {
		doc.Error = trace.Error.Error()
	}
	if trace.TriggerMessage != nil {
		doc.Input = trace.TriggerMessage.Content
	}

	var sb strings.Builder
	senders := agentMessageSenders(trace)
	for _, msg := range trace.AgentMessages {
		sender := msg.SenderID
		if name, ok := senders[msg.SenderID]; ok && name != "" {
			sender = name
		}
		doc.Messages = append(doc.Messages, TraceMessage{
			SenderID: msg.SenderID,
			Sender:   sender,
			Role:     "agent",
			Content:  msg.Content,
			At:       msg.CreatedAt,
		})
		if sb.Len() > 0 {
			sb.WriteString("\n")
		}
		fmt.Fprintf(&sb, "%s: %s", sender, msg.Content)
	}
	doc.ActualOutput = sb.String()

	// tools_called: bridge-aspect recorder first (full outcome), audit
	// trail as fallback (args only).
	if trace.Deps != nil && trace.Deps.ToolResults != nil {
		for _, e := range trace.Deps.ToolResults.Since(trace.StartTime) {
			doc.ToolsCalled = append(doc.ToolsCalled, TraceToolCall{
				Name:            e.Tool,
				InputParameters: e.Args,
				Output:          e.Result,
				Status:          e.Status,
				Error:           e.Err,
				DurationMs:      e.Duration.Milliseconds(),
				Agent:           e.AgentName,
				At:              e.At,
			})
		}
	} else {
		for _, c := range trace.ToolCalls {
			doc.ToolsCalled = append(doc.ToolsCalled, TraceToolCall{
				Name:            c.ToolName,
				InputParameters: c.Args,
				Output:          nil, // audit trail carries args only
				Status:          "unknown",
				Agent:           c.AgentID,
				At:              c.At,
			})
		}
	}

	for _, d := range trace.AgentDecisions {
		action := "silence"
		if d.Reply {
			action = "reply"
		}
		doc.Decisions = append(doc.Decisions, TraceDecision{
			Agent:    d.AgentName,
			AgentID:  d.AgentID,
			Action:   action,
			Reason:   d.Reason,
			Thinking: d.Thinking,
			Source:   d.Source,
			At:       d.At,
		})
	}

	for _, t := range trace.LLMTurns {
		doc.LLMTurns = append(doc.LLMTurns, TraceLLMTurn{
			Agent:       t.AgentName,
			AgentID:     t.AgentID,
			Purpose:     t.Purpose,
			Status:      t.Status,
			Error:       t.Err,
			DurationMs:  t.Duration.Milliseconds(),
			InputLen:    t.InputLen,
			ResponseLen: t.ResponseLen,
			At:          t.At,
		})
	}

	for _, t := range trace.FinalTasks {
		if t == nil {
			continue
		}
		doc.WorldState.Tasks = append(doc.WorldState.Tasks, TraceTask{
			ID:         t.ID,
			Title:      t.Title,
			Status:     string(t.Status),
			AssignedTo: t.AssignedTo,
			Artifacts:  t.ExpectedArtifacts,
		})
	}
	for _, r := range trace.RoomsCreated {
		if r != nil {
			doc.WorldState.RoomsCreated = append(doc.WorldState.RoomsCreated, r.Name)
		}
	}
	doc.WorldState.MembersAdded = len(trace.MembersJoined)

	return doc
}

// traceFileName sanitizes a stable file name for one repeat.
func traceFileName(caseName string, runIdx int) string {
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		default:
			return '_'
		}
	}, caseName)
	return fmt.Sprintf("%s.run%02d.json", safe, runIdx)
}

// writeTraceDocument writes one trace JSON into dir (created on demand).
func writeTraceDocument(dir string, doc *TraceDocument) (string, error) {
	if dir == "" {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("trace dir: %w", err)
	}
	path := filepath.Join(dir, traceFileName(doc.Case, doc.RunIndex))
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal trace: %w", err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return "", fmt.Errorf("write trace: %w", err)
	}
	return path, nil
}

// agentMessageSenders resolves agent message senders to display names via
// the name→ID map when available.
func agentMessageSenders(trace *EvalTrace) map[string]string {
	out := make(map[string]string)
	if trace.Deps == nil {
		return out
	}
	for name, id := range trace.Deps.AgentNameToID {
		out[id] = name
	}
	return out
}
