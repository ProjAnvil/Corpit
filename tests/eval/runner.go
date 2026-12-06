//go:build eval

package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/observer"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// =====================================================================
// Report Types
// =====================================================================

// MetricRunResult records a single metric's evaluation of a single repeat.
type MetricRunResult struct {
	Passed        bool     `json:"passed"`
	Reason        string   `json:"reason"`
	Score         float64  `json:"score"`
	AgentMessages []string `json:"agent_messages,omitempty"`
}

// MetricReport aggregates a metric's results across all repeats.
type MetricReport struct {
	Name     string            `json:"name"`
	Passes   int               `json:"passes"`
	Total    int               `json:"total"`
	PassRate float64           `json:"pass_rate"`
	Result   string            `json:"result"` // PASS | FAIL
	Runs     []MetricRunResult `json:"runs"`
}

// CaseReport aggregates a case's metric results.
type CaseReport struct {
	Name      string         `json:"name"`
	Category  CaseCategory   `json:"category"`
	Repeats   int            `json:"repeats"`
	Threshold float64        `json:"threshold"`
	Metrics   []MetricReport `json:"metrics"`
	Result    string         `json:"result"` // PASS | FAIL
}

// SuiteReport is the top-level report.
type SuiteReport struct {
	Suite     string       `json:"suite"`
	Timestamp string       `json:"timestamp"`
	Provider  string       `json:"provider"`
	Model     string       `json:"model"`
	Cases     []CaseReport `json:"cases"`
	Summary   SuiteSummary `json:"summary"`
}

// SuiteSummary is the aggregate pass/fail count.
type SuiteSummary struct {
	TotalCases int `json:"total_cases"`
	Passed     int `json:"passed"`
	Failed     int `json:"failed"`
	Skipped    int `json:"skipped"`
}

// =====================================================================
// Runner
// =====================================================================

// Runner executes eval cases against a shared engine environment and
// generates JSON + Markdown reports.
type Runner struct {
	cfg    *EvalConfig
	env    *EvalEnv
	cases  []EvalCase
	logger *slog.Logger
}

// NewRunner creates a Runner for the given cases.
func NewRunner(cfg *EvalConfig, env *EvalEnv, cases []EvalCase) *Runner {
	return &Runner{
		cfg:    cfg,
		env:    env,
		cases:  cases,
		logger: slog.With("component", "eval-runner"),
	}
}

// Run executes all cases and writes reports to cfg.ReportDir.
// Returns the SuiteReport.
func (r *Runner) Run(ctx context.Context) *SuiteReport {
	prov, model, _, _, _ := r.cfg.ResolveAgentProvider("")

	report := &SuiteReport{
		Suite:     "DSN_35 Agent Eval",
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Provider:  prov,
		Model:     model,
	}

	for _, ec := range r.cases {
		caseRpt := r.runCase(ctx, ec)
		report.Cases = append(report.Cases, caseRpt)
		report.Summary.TotalCases++
		if caseRpt.Result == "PASS" {
			report.Summary.Passed++
		} else {
			report.Summary.Failed++
		}
	}

	r.writeReports(report)
	return report
}

// runCase runs all repeats of a single case and returns the aggregated report.
func (r *Runner) runCase(parentCtx context.Context, ec EvalCase) CaseReport {
	r.logger.Info("running case", "name", ec.Name, "repeats", ec.Repeats)

	// Collect per-metric run results: metricName -> []MetricRunResult
	metricRuns := make(map[string][]MetricRunResult)
	metricOrder := []string{} // preserve metric name order from first run

	for i := 0; i < ec.Repeats; i++ {
		r.logger.Info("repeat", "case", ec.Name, "run", i+1, "of", ec.Repeats)
		trace := r.runSingleRepeat(parentCtx, ec, i)

		// Export the deepeval-aligned trace JSON for the python judge
		// layer.  Failure to export is logged, never fatal — the Go
		// metric suite remains the primary gate.
		if path, err := writeTraceDocument(r.cfg.TraceDir, buildTraceDocument(ec.Name, i, trace)); err != nil {
			r.logger.Warn("trace export failed", "case", ec.Name, "run", i, "error", err)
		} else if path != "" {
			r.logger.Info("trace exported", "case", ec.Name, "run", i, "path", path)
		}

		agentMsgs := extractAgentMessages(trace)

		metrics := ec.Then(i)
		for _, m := range metrics {
			result := m.Evaluate(trace)
			if _, exists := metricRuns[m.Name()]; !exists {
				metricOrder = append(metricOrder, m.Name())
			}
			metricRuns[m.Name()] = append(metricRuns[m.Name()], MetricRunResult{
				Passed:        result.Passed,
				Reason:        result.Reason,
				Score:         result.Score,
				AgentMessages: agentMsgs,
			})
		}
	}

	// Build metric reports in order.
	var metricReports []MetricReport
	allPass := true
	for _, name := range metricOrder {
		runs := metricRuns[name]
		passes := 0
		for _, run := range runs {
			if run.Passed {
				passes++
			}
		}
		passRate := float64(passes) / float64(len(runs))
		result := "FAIL"
		if passRate >= ec.Threshold {
			result = "PASS"
		} else {
			allPass = false
		}
		metricReports = append(metricReports, MetricReport{
			Name:     name,
			Passes:   passes,
			Total:    len(runs),
			PassRate: passRate,
			Result:   result,
			Runs:     runs,
		})
	}

	caseResult := "FAIL"
	if allPass {
		caseResult = "PASS"
	}

	r.logger.Info("case complete", "name", ec.Name, "result", caseResult)

	return CaseReport{
		Name:      ec.Name,
		Category:  ec.Category,
		Repeats:   ec.Repeats,
		Threshold: ec.Threshold,
		Metrics:   metricReports,
		Result:    caseResult,
	}
}

// runSingleRepeat executes one repeat of a case and returns the collected trace.
func (r *Runner) runSingleRepeat(parentCtx context.Context, ec EvalCase, runIdx int) *EvalTrace {
	timeout := ec.Timeout
	if timeout <= 0 {
		timeout = 180 * time.Second
	}

	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	startTime := time.Now()
	trace := &EvalTrace{
		StartTime: startTime,
		Deps:      r.env.Deps,
	}

	// ── Subscribe to EventBus for mention + participation events ──

	var mu sync.Mutex
	var mentionEvents []engine.Event
	var decisions []*repository.DecisionRecord

	// lastActivity is the event-driven settle signal: any agent-originated
	// activity (message, decision, room creation, room join) observed via the
	// EventBus refreshes this timestamp.  waitForAgentActivity reads it —
	// through &lastActivity — instead of polling the DB, so the runner's
	// control flow no longer touches storage (DSN_35 refactor: zero-DB eval
	// component).  Initialised to startTime so the first settleDelay window
	// starts counting from run start.
	lastActivity := startTime

	// liveAgentMsgs collects agent messages in real-time via EventBus
	// subscription.  This avoids the timing race in snapshotTrace where
	// GetMessages may miss messages just written before StopConversation
	// (DSN_35 TC-T3: mention_targeted FAIL with 0 agent messages while
	// mention_event PASS — the event was captured live but the snapshot
	// missed the message).
	var liveAgentMsgs []*repository.Message
	// liveTriggerMsg captures the last human message seen during this run
	// (the trigger message).  Snapshot no longer reads GetMessages, so we
	// must observe the trigger via the same subscription.
	var liveTriggerMsg *repository.Message

	// liveRoomsCreated / liveMembersJoined are populated from
	// engine.EventRoomCreated / engine.EventAgentJoinedRoom and become the
	// primary source for tool-calling metrics (RoomExistsMetric,
	// MemberInvitedMetric, ToolCalledMetric).  This fully decouples the
	// metric layer from the storage layer — metrics read only trace data
	// captured via the event bus, never the DB (DSN_35 refactor).
	var liveRoomsCreated []*repository.ChatRoom
	var liveMembersJoined []JoinedMember

	// liveTaskEvents captures task-lifecycle transitions (τ-bench world
	// state observations) for the OPC tool-calling eval: created / updated /
	// completed / assigned.  They drive both the TaskEvents trace field and
	// the FinalTasks end-of-run snapshot.
	var liveTaskEvents []TaskEventRecord

	// liveAgentDecisions captures decide-stage outcomes (EventAgentDecided)
	// for the trace export — judge-layer signal for gating behaviour.
	var liveAgentDecisions []engine.AgentDecision

	mentionSub := r.env.Engine.EventBus.Subscribe(engine.EventAgentMentioned, func(evt engine.Event) {
		mu.Lock()
		mentionEvents = append(mentionEvents, evt)
		mu.Unlock()
	})
	defer r.env.Engine.EventBus.Unsubscribe(mentionSub)

	participationSub := r.env.Engine.EventBus.Subscribe(engine.EventParticipation, func(evt engine.Event) {
		if rec, ok := evt.Data.(*repository.DecisionRecord); ok {
			mu.Lock()
			decisions = append(decisions, rec)
			lastActivity = time.Now()
			mu.Unlock()
		}
	})
	defer r.env.Engine.EventBus.Unsubscribe(participationSub)

	// Subscribe to EventRoomMessage to capture agent messages in real-time.
	// The event Data carries *repository.Message (see SendMessage in
	// chatroom.go — Create is called before Publish, so the message has its
	// DB-assigned ID).  We also observe the human trigger message here so
	// snapshotTrace no longer needs to call GetMessages (DSN_35 refactor §5).
	msgSub := r.env.Engine.EventBus.Subscribe(engine.EventRoomMessage, func(evt engine.Event) {
		msg, ok := evt.Data.(*repository.Message)
		if !ok || msg == nil {
			return
		}
		if msg.SenderID == "human" {
			mu.Lock()
			liveTriggerMsg = msg // keep the latest human message as trigger
			mu.Unlock()
			return
		}
		if msg.SenderID == "system" {
			return
		}
		mu.Lock()
		liveAgentMsgs = append(liveAgentMsgs, msg)
		lastActivity = time.Now() // agent-originated message → refresh settle signal
		mu.Unlock()
	})
	defer r.env.Engine.EventBus.Unsubscribe(msgSub)

	// Subscribe to EventRoomCreated so metrics can assert "room exists"
	// without querying RoomRepo.FindByName.  The Data payload is a
	// *repository.ChatRoom published by ChatRoomManager.CreateRoom
	// (chatroom.go:58-62).
	roomCreatedSub := r.env.Engine.EventBus.Subscribe(engine.EventRoomCreated, func(evt engine.Event) {
		if room, ok := evt.Data.(*repository.ChatRoom); ok && room != nil {
			mu.Lock()
			liveRoomsCreated = append(liveRoomsCreated, room)
			lastActivity = time.Now() // room creation (incl. agent tool call) → refresh settle signal
			mu.Unlock()
		}
	})
	defer r.env.Engine.EventBus.Unsubscribe(roomCreatedSub)

	// Subscribe to EventAgentJoinedRoom so metrics can assert "member
	// invited" without querying RoomRepo.IsMember.  Published by
	// ChatRoomManager.JoinRoom (chatroom.go:122-126) and InviteToRoom
	// (chatroom.go:222-226) with AgentID + RoomID on the event itself.
	joinedSub := r.env.Engine.EventBus.Subscribe(engine.EventAgentJoinedRoom, func(evt engine.Event) {
		mu.Lock()
		liveMembersJoined = append(liveMembersJoined, JoinedMember{
			AgentID: evt.AgentID,
			RoomID:  evt.RoomID,
			At:      time.Now(),
		})
		lastActivity = time.Now() // agent joined (incl. invite tool result) → refresh settle signal
		mu.Unlock()
	})
	defer r.env.Engine.EventBus.Unsubscribe(joinedSub)

	// Subscribe to task lifecycle events so OPC workflow metrics can assert
	// on world-state transitions and the FinalTasks end-of-run snapshot
	// knows which tasks to re-fetch.  Payload shapes (task.go):
	//   EventTaskCreated/…Assigned: Data is *repository.Task / map[string]string
	//   EventTaskUpdated/Completed: Data is map[string]string{task_id,status,actor}
	recordTaskEvent := func(evt engine.Event, rec TaskEventRecord) {
		mu.Lock()
		liveTaskEvents = append(liveTaskEvents, rec)
		lastActivity = time.Now() // task mutation (agent tool call) → refresh settle signal
		mu.Unlock()
	}
	taskCreatedSub := r.env.Engine.EventBus.Subscribe(engine.EventTaskCreated, func(evt engine.Event) {
		rec := TaskEventRecord{Type: string(evt.Type), TaskID: evt.RoomID, At: time.Now()}
		switch data := evt.Data.(type) {
		case *repository.Task:
			if data != nil {
				rec.TaskID = data.ID
				rec.Status = string(data.Status)
				rec.Actor = data.CreatedBy
			}
		}
		recordTaskEvent(evt, rec)
	})
	defer r.env.Engine.EventBus.Unsubscribe(taskCreatedSub)

	taskUpdatedSub := r.env.Engine.EventBus.Subscribe(engine.EventTaskUpdated, func(evt engine.Event) {
		recordTaskEvent(evt, parseTaskMapEvent(evt, time.Now()))
	})
	defer r.env.Engine.EventBus.Unsubscribe(taskUpdatedSub)

	taskCompletedSub := r.env.Engine.EventBus.Subscribe(engine.EventTaskCompleted, func(evt engine.Event) {
		recordTaskEvent(evt, parseTaskMapEvent(evt, time.Now()))
	})
	defer r.env.Engine.EventBus.Unsubscribe(taskCompletedSub)

	taskAssignedSub := r.env.Engine.EventBus.Subscribe(engine.EventTaskAssigned, func(evt engine.Event) {
		rec := parseTaskMapEvent(evt, time.Now())
		if rec.Actor == "" {
			rec.Actor = evt.AgentID
		}
		recordTaskEvent(evt, rec)
	})
	defer r.env.Engine.EventBus.Unsubscribe(taskAssignedSub)

	agentDecidedSub := r.env.Engine.EventBus.Subscribe(engine.EventAgentDecided, func(evt engine.Event) {
		if dec, ok := evt.Data.(engine.AgentDecision); ok {
			mu.Lock()
			liveAgentDecisions = append(liveAgentDecisions, dec)
			lastActivity = time.Now()
			mu.Unlock()
		}
	})
	defer r.env.Engine.EventBus.Unsubscribe(agentDecidedSub)

	// liveLLMTurns captures settled model calls (answer/decide) with
	// round-trip latency — trace-export signal for stage-level performance.
	var liveLLMTurns []observer.LLMTurnEnd
	llmTurnSub := r.env.Engine.EventBus.Subscribe(engine.EventLLMTurnCompleted, func(evt engine.Event) {
		if turn, ok := evt.Data.(observer.LLMTurnEnd); ok {
			mu.Lock()
			liveLLMTurns = append(liveLLMTurns, turn)
			mu.Unlock()
		}
	})
	defer r.env.Engine.EventBus.Unsubscribe(llmTurnSub)

	// ── Apply feature overrides (DSN_36 Batch D) ──

	// Each case may need different FeaturesConfig flags (context assembler,
	// budget total, memory enabled). The runner applies the override before
	// Given/StartAutoConversation and clears the assembler cache so the
	// assembler is rebuilt with the new config. When ec.Features is nil the
	// flags are reset to zero-value (all off) to prevent state leakage from
	// a previous case.
	if ec.Features != nil {
		r.env.Engine.Config.Features = *ec.Features
	} else {
		r.env.Engine.Config.Features = config.FeaturesConfig{}
	}
	r.env.Engine.ResetContextAssemblers()

	// ── Given: set up initial context ──

	roomID, err := ec.Given(ctx, r.env, runIdx)
	if err != nil {
		trace.Error = fmt.Errorf("given: %w", err)
		trace.Duration = time.Since(startTime)
		return trace
	}
	trace.RoomID = roomID

	// ── Start AutoConversation scheduler ──

	acCfg := engine.DefaultAutoChatConfig()
	maxTurns := ec.MaxTurns
	if maxTurns <= 0 {
		maxTurns = 20
	}
	acCfg.MaxTurns = maxTurns
	acCfg.ThinkTimeout = timeout
	acCfg.IdleTimeout = 5 * time.Minute
	acCfg.StreamOutput = false
	acCfg.DegradationMode = engine.DegradeFull
	acCfg.MentionMode = engine.MentionModeExclusive
	r.env.Engine.StartAutoConversation(ctx, roomID, acCfg)

	// ── When: send trigger message ──

	_, err = ec.When(ctx, r.env, roomID, runIdx)
	if err != nil {
		r.env.Engine.StopConversation(roomID)
		trace.Error = fmt.Errorf("when: %w", err)
		trace.Duration = time.Since(startTime)
		return trace
	}

	// ── Wait for agent activity ──

	r.waitForAgentActivity(ctx, startTime, &mu, &lastActivity)

	// ── Stop scheduler ──

	r.env.Engine.StopConversation(roomID)

	// ── Copy collected events into trace ──

	mu.Lock()
	trace.MentionEvents = mentionEvents
	trace.Decisions = decisions
	// Live-captured agent messages are the sole source for
	// trace.AgentMessages.  The previous snapshot fallback (GetMessages)
	// has been removed — capture is now fully event-driven via
	// EventRoomMessage (DSN_35 refactor §5).
	trace.AgentMessages = dedupMessagesByID(liveAgentMsgs)
	// Trigger message: take the latest human message observed live.
	if liveTriggerMsg != nil {
		trace.TriggerMessage = liveTriggerMsg
	}
	// Populate the event-driven room/member captures so tool-calling
	// metrics can evaluate without touching the DB.
	trace.RoomsCreated = liveRoomsCreated
	trace.MembersJoined = liveMembersJoined
	trace.TaskEvents = liveTaskEvents
	trace.AgentDecisions = liveAgentDecisions
	trace.LLMTurns = liveLLMTurns
	mu.Unlock()

	// ── World-state snapshot (τ-bench: judge the end state) ──
	// Collects (1) MCP tool calls from the audit trail, (2) final task
	// state for every task touched during the run, (3) resolved workspace
	// scope dirs for artifact-existence metrics.
	r.snapshotWorldState(trace)

	trace.Duration = time.Since(startTime)

	// ── Handle context timeout ──

	if ctx.Err() != nil {
		trace.Error = ctx.Err()
	}

	return trace
}

// inFlightStatuses defines which agent statuses indicate an in-flight turn.
// During these states the agent is actively processing (LLM generation,
// composing a message, or working on a task) and waitForAgentActivity must
// NOT settle — settling would cause StopConversation to cancel the scheduler
// context and abort the in-progress LLM call ("error reading response body:
// context canceled").
//
// Idle and Offline are excluded: Idle means the agent finished its turn;
// Offline means the agent was never started (no in-flight work possible).
var inFlightStatuses = map[agent.AgentStatus]bool{
	agent.StatusThinking:  true,
	agent.StatusSpeaking:  true,
	agent.StatusWorking:   true,
	agent.StatusReporting: true,
}

// isAgentInFlight returns true if the agent status indicates active work
// (LLM call in progress, message being composed, etc.).  This is the primary
// signal that prevents waitForAgentActivity from prematurely settling during
// long LLM generation times.
func isAgentInFlight(status agent.AgentStatus) bool {
	return inFlightStatuses[status]
}

// anyAgentInFlight returns true if any agent in the registry has a non-idle
// status, indicating an in-flight LLM turn.  This walks the AgentRegistry —
// a live, in-memory, read-only view of every agent Runtime's atomic status
// field — and has zero storage dependency (DSN_35 refactor: zero-DB eval
// component).
//
// The previous implementation called ChatRoomManager.ListMembers (a DB query)
// to filter by room membership.  In the eval harness every registered agent
// belongs to the single shared test environment, so iterating the registry
// directly is equivalent and avoids touching storage.  The roomID parameter
// was dropped for the same reason.
//
// When any agent is in-flight, waitForAgentActivity keeps polling instead of
// settling, ensuring the LLM call completes before StopConversation cancels
// the scheduler context.  This fixes the root cause of "context canceled"
// errors during DeepSeek's 12-22s generation windows where no events fire
// for the entire duration.
func (r *Runner) anyAgentInFlight() bool {
	for _, rt := range r.env.Engine.AgentRegistry.List() {
		if isAgentInFlight(rt.GetStatus()) {
			r.logger.Debug("agent in-flight, deferring settle",
				"agent_id", rt.Profile.ID, "status", rt.GetStatus())
			return true
		}
	}
	return false
}

// waitForAgentActivity polls for agent responses until the context is
// cancelled (timeout) or both conditions are met:
//  1. A quiet period (settleDelay) has elapsed since the last agent activity.
//  2. No registered agent has an in-flight status (Thinking/Speaking/etc.).
//
// The activity signal is fully event-driven: runSingleRepeat subscribes to
// EventRoomMessage / EventParticipation / EventRoomCreated /
// EventAgentJoinedRoom and refreshes *lastActivity under mu on every
// agent-originated event.  This replaces the previous DB polling
// (GetMessages + DecisionRecordRepo.ListByRoom) and removes the last storage
// dependency from the runner control flow (DSN_35 refactor: zero-DB eval
// component).
//
// The in-flight check (anyAgentInFlight, reading Runtime.GetStatus from the
// in-memory AgentRegistry) is the primary guard against prematurely canceling
// long-running LLM calls — it covers the gap between "LLM started thinking"
// and "first event emitted".
func (r *Runner) waitForAgentActivity(ctx context.Context, startTime time.Time, mu *sync.Mutex, lastActivity *time.Time) {
	settleDelay := r.cfg.SettleDelay
	if settleDelay <= 0 {
		settleDelay = defaultSettleDelay
	}

	const (
		pollInterval = 2 * time.Second
		minWait      = 10 * time.Second // minimum wait even if no activity
	)

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	minWaitDeadline := startTime.Add(minWait)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// Snapshot the latest event-driven activity timestamp.  Any
			// agent-originated EventBus callback (message, decision, room
			// create, room join) writes through &lastActivity under mu.
			mu.Lock()
			last := *lastActivity
			mu.Unlock()

			// Settle only when ALL of:
			//   - minimum wait has passed (avoid premature exit before
			//     the agent even starts thinking),
			//   - settle delay elapsed since last observed agent activity,
			//   - no agent is in-flight (LLM call still running).
			// The in-flight check is the key fix: it prevents settling
			// during the 12-22s LLM generation window where no events fire
			// but the agent is actively working.
			if time.Now().After(minWaitDeadline) &&
				time.Since(last) > settleDelay &&
				!r.anyAgentInFlight() {
				return
			}
		}
	}
}

// dedupMessagesByID removes nil entries and duplicate messages (by ID) from
// the live-captured slice.  Messages with an empty ID are always kept (no
// dedup possible when ID is absent).
//
// DSN_35 refactor: this replaces the old mergeAgentMessages(live, snapshot)
// helper.  Capture is now fully event-driven — there is no snapshot fallback
// to merge — but we still dedup defensively in case the same message fires
// multiple EventRoomMessage callbacks.
func dedupMessagesByID(msgs []*repository.Message) []*repository.Message {
	seen := make(map[string]bool)
	result := make([]*repository.Message, 0, len(msgs))
	for _, m := range msgs {
		if m == nil {
			continue
		}
		if m.ID != "" && seen[m.ID] {
			continue
		}
		if m.ID != "" {
			seen[m.ID] = true
		}
		result = append(result, m)
	}
	return result
}

// =====================================================================
// Report Generation
// =====================================================================

// maxAgentMessagesPerRun caps the number of agent messages captured per
// repeat to control report volume (DSN_35 report-diagnostics).
const maxAgentMessagesPerRun = 5

// maxAgentMessageChars truncates each agent message's content to this many
// runes (characters) to keep reports compact while preserving enough context
// for diagnosing agent behaviour gaps.
const maxAgentMessageChars = 500

// extractAgentMessages collects agent message content from the trace for
// diagnostic reporting.  Each message's content is truncated to
// maxAgentMessageChars runes, and at most maxAgentMessagesPerRun messages
// are kept.  Returns nil when the trace has no agent messages.
func extractAgentMessages(trace *EvalTrace) []string {
	if trace == nil || len(trace.AgentMessages) == 0 {
		return nil
	}
	msgs := trace.AgentMessages
	if len(msgs) > maxAgentMessagesPerRun {
		msgs = msgs[:maxAgentMessagesPerRun]
	}
	result := make([]string, 0, len(msgs))
	for _, m := range msgs {
		result = append(result, truncateRunes(m.Content, maxAgentMessageChars))
	}
	return result
}

// truncateRunes returns the first maxChars runes of s, appending "..." if
// truncation occurred.  Uses rune-based truncation for correct handling of
// multi-byte text (e.g. Chinese).
func truncateRunes(s string, maxChars int) string {
	runes := []rune(s)
	if len(runes) <= maxChars {
		return s
	}
	return string(runes[:maxChars]) + "..."
}

// writeReports writes JSON and Markdown reports to cfg.ReportDir.
func (r *Runner) writeReports(report *SuiteReport) {
	dir := r.cfg.ReportDir
	if dir == "" {
		// Fallback for configs not created via LoadEvalConfig — resolve
		// relative to repo root to avoid the CWD double-nesting bug.
		root := findRepoRoot()
		dir = filepath.Join(root, "tests", "eval", "report")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		r.logger.Error("create report dir", "dir", dir, "error", err)
		return
	}

	// JSON report.
	jsonPath := filepath.Join(dir, "eval_report.json")
	r.writeJSONReport(jsonPath, report)

	// Markdown report.
	mdPath := filepath.Join(dir, "eval_report.md")
	r.writeMarkdownReport(mdPath, report)

	r.logger.Info("reports written", "json", jsonPath, "markdown", mdPath)
}

func (r *Runner) writeJSONReport(path string, report *SuiteReport) {
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		r.logger.Error("marshal json report", "error", err)
		return
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		r.logger.Error("write json report", "path", path, "error", err)
	}
}

func (r *Runner) writeMarkdownReport(path string, report *SuiteReport) {
	var b strings.Builder

	b.WriteString(fmt.Sprintf("# %s\n\n", report.Suite))
	b.WriteString(fmt.Sprintf("- **Timestamp**: %s\n", report.Timestamp))
	b.WriteString(fmt.Sprintf("- **Provider**: %s\n", report.Provider))
	b.WriteString(fmt.Sprintf("- **Model**: %s\n", report.Model))
	b.WriteString(fmt.Sprintf("- **Summary**: %d/%d passed, %d failed\n\n",
		report.Summary.Passed, report.Summary.TotalCases, report.Summary.Failed))

	// Case x Metric matrix.
	b.WriteString("## Case x Metric Matrix\n\n")
	b.WriteString("| Case | Category | Result |")
	// Collect all unique metric names.
	metricNames := r.collectMetricNames(report)
	for _, mn := range metricNames {
		b.WriteString(fmt.Sprintf(" %s |", mn))
	}
	b.WriteString("\n|")
	for range metricNames {
		b.WriteString(" --- |")
	}
	b.WriteString("\n")

	for _, cr := range report.Cases {
		b.WriteString(fmt.Sprintf("| %s | %s | **%s** |", cr.Name, cr.Category, cr.Result))
		metricMap := make(map[string]MetricReport, len(cr.Metrics))
		for _, mr := range cr.Metrics {
			metricMap[mr.Name] = mr
		}
		for _, mn := range metricNames {
			if mr, exists := metricMap[mn]; exists {
				b.WriteString(fmt.Sprintf(" %s (%.0f%%) |", mr.Result, mr.PassRate*100))
			} else {
				b.WriteString(" — |")
			}
		}
		b.WriteString("\n")
	}

	// Detailed per-case sections.
	b.WriteString("\n## Detailed Results\n\n")
	for _, cr := range report.Cases {
		b.WriteString(fmt.Sprintf("### %s (%s) — **%s**\n\n", cr.Name, cr.Category, cr.Result))
		b.WriteString(fmt.Sprintf("Threshold: %.0f%%  |  Repeats: %d\n\n", cr.Threshold*100, cr.Repeats))
		b.WriteString("| Metric | Passes | Pass Rate | Result |\n")
		b.WriteString("| --- | --- | --- | --- |\n")
		// Sort metrics by name for stable output.
		sortedMetrics := slices.Clone(cr.Metrics)
		slices.SortFunc(sortedMetrics, func(a, b MetricReport) int {
			return strings.Compare(a.Name, b.Name)
		})
		for _, mr := range sortedMetrics {
			b.WriteString(fmt.Sprintf("| %s | %d/%d | %.0f%% | %s |\n",
				mr.Name, mr.Passes, mr.Total, mr.PassRate*100, mr.Result))
		}
		// Show failure reasons.
		hasFailures := false
		for _, mr := range sortedMetrics {
			for _, run := range mr.Runs {
				if !run.Passed {
					if !hasFailures {
						b.WriteString("\n<details><summary>Failure reasons</summary>\n\n")
						hasFailures = true
					}
					b.WriteString(fmt.Sprintf("- **%s**: %s\n", mr.Name, run.Reason))
				}
			}
		}
		if hasFailures {
			b.WriteString("\n</details>\n")
		}

		// Show agent messages per run (diagnostic — helps answer "agent
		// said it would do X but didn't call the tool, or said nothing?").
		if len(cr.Metrics) > 0 {
			runs := cr.Metrics[0].Runs
			hasAgentMsgs := false
			for _, run := range runs {
				if len(run.AgentMessages) > 0 {
					hasAgentMsgs = true
					break
				}
			}
			if hasAgentMsgs {
				b.WriteString("\n<details><summary>Agent messages</summary>\n\n")
				for runIdx, run := range runs {
					if len(run.AgentMessages) == 0 {
						continue
					}
					b.WriteString(fmt.Sprintf("**Run %d:**\n\n", runIdx+1))
					for _, msg := range run.AgentMessages {
						b.WriteString(fmt.Sprintf("> %s\n\n", msg))
					}
				}
				b.WriteString("</details>\n")
			}
		}

		b.WriteString("\n")
	}

	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		r.logger.Error("write markdown report", "path", path, "error", err)
	}
}

// collectMetricNames returns a sorted set of all unique metric names across
// all cases in the report.
func (r *Runner) collectMetricNames(report *SuiteReport) []string {
	seen := make(map[string]bool)
	for _, cr := range report.Cases {
		for _, mr := range cr.Metrics {
			seen[mr.Name] = true
		}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
