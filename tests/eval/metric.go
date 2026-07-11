//go:build eval

// Package eval implements a lightweight DeepEval-style agent behaviour
// evaluation suite for Corpit.  It is gated behind the `eval` build tag and
// is not included in normal CI runs.  See DSN_35 for the full design.
package eval

import (
	"context"
	"time"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// CaseCategory classifies an EvalCase into a behavioural dimension.
type CaseCategory string

const (
	// CategoryToolCalling covers cases that verify MCP tool invocation
	// side-effects (room creation, member invitation, @mention syntax).
	CategoryToolCalling CaseCategory = "tool_calling"
	// CategoryDecision covers cases that verify agent perception/reply
	// decisions (reply when mentioned, stay silent on unrelated topics).
	CategoryDecision CaseCategory = "decision"
)

// EvalDeps carries the database handles and lookup tables that metrics need
// to evaluate a trace.  It is populated by the runner and attached to each
// EvalTrace so that every Metric.Evaluate call can query live state.
type EvalDeps struct {
	CorpID        string
	RoomRepo      *repository.RoomRepo
	MessageRepo   *repository.MessageRepo
	DecisionRepo  *repository.DecisionRecordRepo
	AgentNameToID map[string]string // agent display name -> agent ID
	Registry      *engine.AgentRegistry
}

// EvalTrace records everything observable during a single Case run
// (Given -> When -> wait -> snapshot).  The runner populates all fields
// before handing the trace to Metrics for evaluation.
type EvalTrace struct {
	RoomID         string
	StartTime      time.Time // when this run started (for side-effect diffing)
	TriggerMessage *repository.Message
	AgentMessages  []*repository.Message
	ToolCalls      []ToolCallRecord // v1: always empty (phase 2)
	Decisions      []*repository.DecisionRecord
	MentionEvents  []engine.Event
	RoomSnapshot   *repository.ChatRoom
	Members        []*repository.RoomMember
	Duration       time.Duration
	Error          error // timeout / provider error
	Deps           *EvalDeps
}

// ToolCallRecord records a single MCP tool invocation.
//
// In v1 (Q2 ruling) this slice is never populated — ToolCalledMetric uses
// side-effect inference instead.  The type is retained for phase 2 when a
// read-only tool-call event will populate it.
type ToolCallRecord struct {
	ToolName string
	AgentID  string
	Args     map[string]any
	Result   map[string]any
	At       time.Time
}

// Metric is the uniform interface for evaluating a trace (DeepEval parity).
type Metric interface {
	// Name returns the metric's unique identifier (e.g. "room_exists:q3-planning").
	Name() string
	// Evaluate inspects the trace and returns a pass/fail result with
	// a human-readable reason.
	Evaluate(trace *EvalTrace) MetricResult
}

// MetricResult is the outcome of a single Metric evaluation.
type MetricResult struct {
	Passed  bool           // true = this run passes the metric
	Reason  string         // human-readable pass/fail explanation
	Score   float64        // normalised 0.0–1.0 (v1: 0 or 1)
	Details map[string]any // extra diagnostic fields
}

// EvalCase defines one behavioural evaluation case.
//
// Design deviation from DSN_35 §3.2: Given returns (roomID, error) instead
// of void, When takes roomID + returns (string, error), and Then is a
// function of runIdx instead of a static slice.  These changes are
// necessary because the runner shares one env across repeats — unique
// room names per repeat (derived from runIdx) prevent cross-repeat state
// contamination without the overhead of recreating the env (and re-booting
// 4 agents with real provider connections) on every run.
type EvalCase struct {
	Name        string
	Category    CaseCategory
	Description string
	// Given sets up the initial context (creates rooms, adds members) and
	// returns the room ID that the runner will monitor.  runIdx allows
	// unique artifact names per repeat.
	Given func(ctx context.Context, env *EvalEnv, runIdx int) (roomID string, err error)
	// When sends the trigger message in the given room and returns the
	// message text for logging.
	When func(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error)
	// Then returns the metric list for a given run.  runIdx allows metrics
	// to reference unique room names created in Given/When.
	Then      func(runIdx int) []Metric
	Timeout   time.Duration // per-run deadline (default 180s)
	Repeats   int           // run count (default 5)
	Threshold float64       // per-metric pass-rate required (default 0.8)
}
