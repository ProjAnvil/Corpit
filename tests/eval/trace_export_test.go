//go:build eval

package eval

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/observer"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

func TestBuildTraceDocumentMapsAllSignals(t *testing.T) {
	start := time.Now().Add(-time.Minute)
	rec := NewToolResultRecorder()
	rec.Record(RecordedToolResult{
		CorpID: "c1", AgentID: "ag-1", AgentName: "Alice",
		Tool:   "corpit_send_message",
		Args:   map[string]any{"room_id": "r1"},
		Result: map[string]any{"content": []map[string]any{{"type": "text", "text": "sent"}}},
		Status: "ok",
		Duration: 120 * time.Millisecond,
		At:      start.Add(5 * time.Second),
	})

	trace := &EvalTrace{
		RoomID:    "room-1",
		StartTime: start,
		Duration:  90 * time.Second,
		TriggerMessage: &repository.Message{
			SenderID: "human", Content: "@Alice 建个群",
			CreatedAt: start,
		},
		AgentMessages: []*repository.Message{
			{SenderID: "ag-1", Content: "建好了", CreatedAt: start.Add(10 * time.Second)},
		},
		AgentDecisions: []engine.AgentDecision{{
			AgentID: "ag-1", AgentName: "Alice", Reply: true,
			Reason: "directly addressed", Source: "event_scheduler", At: start.Add(3 * time.Second),
		}},
		LLMTurns: []observer.LLMTurnEnd{
			{
				AgentID: "ag-1", AgentName: "Alice", Purpose: observer.LLMPurposeDecide,
				Status: observer.LLMStatusOK, Duration: 900 * time.Millisecond, InputLen: 40, At: start.Add(2 * time.Second),
			},
			{
				AgentID: "ag-1", AgentName: "Alice", Purpose: observer.LLMPurposeAnswer,
				Status: observer.LLMStatusOK, Duration: 5100 * time.Millisecond, InputLen: 900, ResponseLen: 24, At: start.Add(8 * time.Second),
			},
		},
		FinalTasks: map[string]*repository.Task{
			"t1": {ID: "t1", Title: "写报告", Status: repository.TaskStatusCompleted, AssignedTo: "ag-1"},
		},
		RoomsCreated:  []*repository.ChatRoom{{Name: "Q3 规划"}},
		MembersJoined: []JoinedMember{{AgentID: "ag-2"}, {AgentID: "ag-3"}},
		Deps: &EvalDeps{
			AgentNameToID: map[string]string{"Alice": "ag-1"},
			ToolResults:   rec,
		},
	}

	doc := buildTraceDocument("opc/建群 case", 2, trace)

	if doc.Schema != traceSchemaVersion {
		t.Fatalf("schema = %s", doc.Schema)
	}
	if doc.Case != "opc/建群 case" || doc.RunIndex != 2 {
		t.Fatalf("case/run = %s/%d", doc.Case, doc.RunIndex)
	}
	if doc.Input != "@Alice 建个群" {
		t.Fatalf("input = %q", doc.Input)
	}
	if doc.ActualOutput != "Alice: 建好了" {
		t.Fatalf("actual_output = %q (sender must resolve via name map)", doc.ActualOutput)
	}
	if len(doc.Messages) != 1 || doc.Messages[0].Sender != "Alice" || doc.Messages[0].Role != "agent" {
		t.Fatalf("messages = %+v", doc.Messages)
	}
	if doc.DurationMs != 90000 {
		t.Fatalf("duration_ms = %d", doc.DurationMs)
	}

	if len(doc.ToolsCalled) != 1 {
		t.Fatalf("tools_called = %+v", doc.ToolsCalled)
	}
	tc := doc.ToolsCalled[0]
	if tc.Name != "corpit_send_message" || tc.Status != "ok" || tc.DurationMs != 120 {
		t.Fatalf("tool call = %+v", tc)
	}
	if tc.InputParameters["room_id"] != "r1" || tc.Output == nil {
		t.Fatalf("tool call params/output = %+v", tc)
	}
	if tc.Agent != "Alice" {
		t.Fatalf("tool call agent = %q", tc.Agent)
	}

	if len(doc.Decisions) != 1 || doc.Decisions[0].Action != "reply" || doc.Decisions[0].Reason != "directly addressed" {
		t.Fatalf("decisions = %+v", doc.Decisions)
	}

	if len(doc.LLMTurns) != 2 {
		t.Fatalf("llm_turns = %+v", doc.LLMTurns)
	}
	if doc.LLMTurns[0].Purpose != "decide" || doc.LLMTurns[0].DurationMs != 900 {
		t.Fatalf("decide turn = %+v", doc.LLMTurns[0])
	}
	if doc.LLMTurns[1].Purpose != "answer" || doc.LLMTurns[1].ResponseLen != 24 || doc.LLMTurns[1].DurationMs != 5100 {
		t.Fatalf("answer turn = %+v", doc.LLMTurns[1])
	}

	if len(doc.WorldState.Tasks) != 1 || doc.WorldState.Tasks[0].Status != "completed" {
		t.Fatalf("world tasks = %+v", doc.WorldState.Tasks)
	}
	if len(doc.WorldState.RoomsCreated) != 1 || doc.WorldState.RoomsCreated[0] != "Q3 规划" {
		t.Fatalf("rooms = %+v", doc.WorldState.RoomsCreated)
	}
	if doc.WorldState.MembersAdded != 2 {
		t.Fatalf("members_added = %d", doc.WorldState.MembersAdded)
	}
}

func TestBuildTraceDocumentAuditFallback(t *testing.T) {
	// No recorder wired — audit-trace ToolCalls become tools_called with
	// null output and "unknown" status.
	trace := &EvalTrace{
		StartTime: time.Now(),
		ToolCalls: []ToolCallRecord{{ToolName: "corpit_whoami", AgentID: "ag-1", Args: map[string]any{}}},
		Deps:      &EvalDeps{},
	}
	doc := buildTraceDocument("fallback", 0, trace)
	if len(doc.ToolsCalled) != 1 {
		t.Fatalf("tools_called = %+v", doc.ToolsCalled)
	}
	if doc.ToolsCalled[0].Output != nil || doc.ToolsCalled[0].Status != "unknown" {
		t.Fatalf("fallback entry = %+v", doc.ToolsCalled[0])
	}
}

func TestWriteTraceDocumentSanitizesAndRoundTrips(t *testing.T) {
	dir := t.TempDir()
	trace := &EvalTrace{
		StartTime:     time.Now(),
		TriggerMessage: &repository.Message{SenderID: "human", Content: "hi"},
		Deps:          &EvalDeps{},
	}
	doc := buildTraceDocument("case/with spaces+weird:chars", 0, trace)

	path, err := writeTraceDocument(dir, doc)
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if filepath.Base(path) != "case_with_spaces_weird_chars.run00.json" {
		t.Fatalf("file name = %s", filepath.Base(path))
	}

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var back TraceDocument
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.Schema != traceSchemaVersion || back.Input != "hi" {
		t.Fatalf("round trip = %+v", back)
	}
}

func TestResolveTraceDirDefaultsAndOverride(t *testing.T) {
	cfg := &EvalConfig{ReportDir: filepath.Join(t.TempDir(), "report")}
	cfg.resolveTraceDir()
	if want := filepath.Join(cfg.ReportDir, "traces"); cfg.TraceDir != want {
		t.Fatalf("default trace dir = %s, want %s", cfg.TraceDir, want)
	}

	abs := filepath.Join(t.TempDir(), "traces-abs")
	cfg2 := &EvalConfig{TraceDir: abs}
	cfg2.resolveTraceDir()
	if cfg2.TraceDir != abs {
		t.Fatalf("absolute override = %s, want %s", cfg2.TraceDir, abs)
	}
}
