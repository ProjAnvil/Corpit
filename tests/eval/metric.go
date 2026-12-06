//go:build eval

// Package eval implements a lightweight DeepEval-style agent behaviour
// evaluation suite for Corpit.  It is gated behind the `eval` build tag and
// is not included in normal CI runs.  See DSN_35 for the full design.
package eval

import (
	"context"
	"time"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/observer"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// JoinedMember records a single agent-joined-room observation captured live
// from engine.EventAgentJoinedRoom.  It is the event-driven equivalent of
// repository.RoomRepo.ListMembers: metric evaluation reads this slice instead
// of querying the DB, so the assertion layer is fully decoupled from storage
// (DSN_35 eval architecture refactor).
type JoinedMember struct {
	AgentID string // the agent that joined
	RoomID  string // the room they joined
	At      time.Time
}

// TaskEventRecord captures one task-lifecycle event observed live from the
// EventBus (EventTaskCreated / EventTaskUpdated / EventTaskCompleted /
// EventTaskAssigned).  It is the τ-bench-style "world state transition"
// observation: the OPC tool-calling eval asserts on the FINAL task snapshot
// (trace.FinalTasks), while this slice records who changed what and when.
type TaskEventRecord struct {
	Type   string // event type name (task.updated / task.assigned / ...)
	TaskID string
	Status string // new status for task.updated / task.completed
	Actor  string // EventTaskUpdated carries the acting agent/human ID
	At     time.Time
}

// CaseCategory classifies an EvalCase into a behavioural dimension.
type CaseCategory string

const (
	// CategoryToolCalling covers cases that verify MCP tool invocation
	// side-effects (room creation, member invitation, @mention syntax).
	CategoryToolCalling CaseCategory = "tool_calling"
	// CategoryDecision covers cases that verify agent perception/reply
	// decisions (reply when mentioned, stay silent on unrelated topics).
	CategoryDecision CaseCategory = "decision"
	// CategoryContext covers cases that verify ContextAssembler behaviour
	// (DSN_36): compaction preserves critical early-conversation
	// information across a long multi-turn dialogue.
	CategoryContext CaseCategory = "context"
	// CategoryMemory covers cases that verify per-turn MemorySelector
	// injection (DSN_36): query-relevant memories are retrieved and
	// surfaced in the agent's reply.
	CategoryMemory CaseCategory = "memory"
	// CategoryOPCWorkflow covers cases that verify an OPC agent executes its
	// role-typical operating chores (kanban/task lifecycle, work-folder /
	// artifact creation, cross-agent delegation) through the corpit_* MCP
	// tools — τ-bench style: judge the final world state, not the talk.
	CategoryOPCWorkflow CaseCategory = "opc_workflow"
)

// EvalDeps carries the lookup tables that metrics need to evaluate a trace.
// It is populated by the runner and attached to each EvalTrace so that every
// Metric.Evaluate call can resolve names/IDs.
//
// DSN_35 eval-architecture refactor: RoomRepo / MessageRepo / DecisionRepo
// were removed because tool-calling metrics now read trace.RoomsCreated /
// trace.MembersJoined (captured live from the event bus) instead of querying
// the DB.  The assertion layer is now fully DB-agnostic — EvalDeps contains
// only in-memory lookups (AgentRegistry, name→ID map) that mirror production
// runtime state without touching storage.
type EvalDeps struct {
	AgentNameToID map[string]string // agent display name -> agent ID
	Registry      *engine.AgentRegistry

	// ToolResults, when non-nil, exposes the tool OUTCOME log recorded by
	// the mcp bridge aspect (what the real handlers returned to the agent,
	// with status and latency). Both scripted and real-LLM modes populate
	// it — the bridge is the single recording path. See
	// ToolOutputContainsMetric (TC-S1).
	ToolResults *ToolResultRecorder
}

// EvalTrace records everything observable during a single Case run
// (Given -> When -> wait -> snapshot).  The runner populates all fields
// before handing the trace to Metrics for evaluation.
//
// DSN_35 refactor: every field is populated from the engine EventBus or the
// in-memory AgentRegistry — the trace never carries DB handles and no metric
// touches storage.  RoomsCreated and MembersJoined are captured live from
// EventRoomCreated / EventAgentJoinedRoom; they carry the same information
// the old DB-side-effect queries returned, but with no storage dependency.
//
// The previous RoomSnapshot (*repository.ChatRoom) and Members
// ([]*repository.RoomMember) diagnostic fields were removed: they were
// populated by snapshotTrace's GetRoom/ListMembers DB calls but never read
// by any metric or report generator (dead code).  Removing them eliminates
// the last storage touchpoint in the trace type.
type EvalTrace struct {
	RoomID         string
	StartTime      time.Time // when this run started (for side-effect diffing)
	TriggerMessage *repository.Message
	AgentMessages  []*repository.Message
	// ToolCalls is populated from the audit trail: every MCP tool invocation
	// is logged by mcp.Server.auditToolCall as action "mcp:<tool>" with
	// {tool, args} detail (τ-bench-style tool-trajectory observability).
	// The runner collects rows newer than StartTime at snapshot time.
	ToolCalls     []ToolCallRecord
	Decisions     []*repository.DecisionRecord
	MentionEvents []engine.Event
	// AgentDecisions captures the explicit decide-stage outcomes (reply vs
	// silence with reason, engine.EventAgentDecided) observed during this
	// run — the group-chat gating signal for the judge layer.
	AgentDecisions []engine.AgentDecision
	// LLMTurns captures settled LLM calls (engine.EventLLMTurnCompleted):
	// answer/decide stage, round-trip latency, error attribution, response
	// size. Judge-layer signal for "which stage is slow / where it failed".
	LLMTurns []observer.LLMTurnEnd
	// RoomsCreated is the live-captured list of rooms created during this
	// run (subscribed to engine.EventRoomCreated).  Used by
	// RoomExistsMetric / ToolCalledMetric("corpit_create_room") instead of
	// RoomRepo.ListActiveRooms.
	RoomsCreated []*repository.ChatRoom
	// MembersJoined is the live-captured list of agent-joined events fired
	// during this run (subscribed to engine.EventAgentJoinedRoom).  Used by
	// MemberInvitedMetric / ToolCalledMetric("corpit_invite_agent") instead
	// of RoomRepo.ListMembers / IsMember.
	MembersJoined []JoinedMember
	// TaskEvents captures task-lifecycle transitions observed during this
	// run (EventTaskCreated / EventTaskUpdated / EventTaskCompleted /
	// EventTaskAssigned).  It also drives the FinalTasks snapshot: every
	// task ID seen here is re-fetched after the run settles.
	TaskEvents []TaskEventRecord
	// FinalTasks is the end-of-run world-state snapshot for every task
	// touched during the run (keyed by task ID).  τ-bench methodology:
	// success is judged on this final state, not on the conversation.
	FinalTasks map[string]*repository.Task
	// ScopeDirs maps agent ID -> resolved workspace scope directory
	// (Engine.ResolveAgentScopeDir), snapshotted at run end for
	// artifact/work-folder existence metrics.
	ScopeDirs map[string]string
	Duration  time.Duration
	Error     error // timeout / provider error
	Deps      *EvalDeps
}

// ToolCallRecord records a single MCP tool invocation as observed from the
// audit trail (action "mcp:<tool>", detail {tool, args}).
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

	// Features, when non-nil, overrides the engine's FeaturesConfig for
	// this case. The runner applies it before StartAutoConversation and
	// clears the ContextAssembler cache so the assembler is rebuilt with
	// the new flags. When nil, the runner resets Features to zero-value
	// (all flags off) to prevent state leakage between cases (DSN_36
	// Batch D).
	Features *config.FeaturesConfig

	// MaxTurns overrides the AutoChatScheduler's MaxTurns for this case.
	// When 0 (default) the runner uses 20. Multi-turn cases like TC-C1
	// (28 setup turns + trigger) must set this high enough to avoid the
	// scheduler stopping mid-sequence.
	MaxTurns int
}
