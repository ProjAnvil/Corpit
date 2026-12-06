//go:build eval

package eval

import (
	"fmt"
	"sort"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// =====================================================================
// Tool-Calling Dimension Metrics (event-driven, no DB access)
// =====================================================================

// toolCalledMetric implements side-effect inference for tool invocation
// (DSN_35 §3.4 Q2 ruling).  For "corpit_create_room" it checks whether any
// room-creation event was captured during the run; for "corpit_invite_agent"
// it checks whether any agent-joined event was captured.
//
// DSN_35 refactor: this metric now reads trace.RoomsCreated and
// trace.MembersJoined (populated live from engine.EventRoomCreated /
// engine.EventAgentJoinedRoom subscriptions) instead of querying RoomRepo.
// The assertion layer no longer touches the DB.
type toolCalledMetric struct {
	toolName string
}

// ToolCalledMetric creates a metric that infers whether the named MCP tool
// was invoked by checking observable trace events (v1: no ToolCallRecord).
//
// Supported tool names:
//   - "corpit_create_room": at least one room-creation event captured.
//   - "corpit_invite_agent": at least one agent-joined event captured in the
//     trigger room (trace.RoomID).
func ToolCalledMetric(toolName string) Metric {
	return &toolCalledMetric{toolName: toolName}
}

func (m *toolCalledMetric) Name() string {
	return "tool_called:" + m.toolName
}

func (m *toolCalledMetric) Evaluate(trace *EvalTrace) MetricResult {
	switch m.toolName {
	case "corpit_create_room":
		if len(trace.RoomsCreated) > 0 {
			names := make([]string, 0, len(trace.RoomsCreated))
			for _, r := range trace.RoomsCreated {
				if r != nil {
					names = append(names, fmt.Sprintf("%q@%s", r.Name, r.CreatedAt.Format(timeFmt)))
				}
			}
			return MetricResult{
				Passed: true,
				Reason: fmt.Sprintf("room creation detected as side-effect of %s: %s", m.toolName, strings.Join(names, ", ")),
				Score:  1,
			}
		}
		return MetricResult{
			Passed: false,
			Reason: fmt.Sprintf("no EventRoomCreated captured during run — %s likely not called", m.toolName),
			Score:  0,
		}

	case "corpit_invite_agent":
		// Count members that joined the trigger room (trace.RoomID).  When
		// trace.RoomID is empty (defensive — should not happen in normal
		// runs) fall back to any join event.
		count := 0
		for _, mem := range trace.MembersJoined {
			if trace.RoomID == "" || mem.RoomID == trace.RoomID {
				count++
			}
		}
		if count > 0 {
			return MetricResult{
				Passed: true,
				Reason: fmt.Sprintf("%d agent-joined event(s) in room %s detected as side-effect of %s", count, trace.RoomID, m.toolName),
				Score:  1,
			}
		}
		return MetricResult{
			Passed: false,
			Reason: fmt.Sprintf("no EventAgentJoinedRoom in room %s during run — %s likely not called", trace.RoomID, m.toolName),
			Score:  0,
		}

	default:
		return MetricResult{
			Passed: false,
			Reason: fmt.Sprintf("side-effect inference not implemented for tool %q (v1)", m.toolName),
			Score:  0,
		}
	}
}

// roomExistsMetric checks whether a chatroom with the given name was created
// during the run (by scanning trace.RoomsCreated events).
type roomExistsMetric struct {
	roomName string
}

// RoomExistsMetric creates a metric that passes when a room-creation event
// for roomName was captured during the run.
func RoomExistsMetric(roomName string) Metric {
	return &roomExistsMetric{roomName: roomName}
}

func (m *roomExistsMetric) Name() string {
	return "room_exists:" + m.roomName
}

func (m *roomExistsMetric) Evaluate(trace *EvalTrace) MetricResult {
	for _, r := range trace.RoomsCreated {
		if r != nil && r.Name == m.roomName {
			return MetricResult{
				Passed: true,
				Reason: fmt.Sprintf("room %q created at %s", m.roomName, r.CreatedAt.Format(timeFmt)),
				Score:  1,
			}
		}
	}
	return MetricResult{
		Passed: false,
		Reason: fmt.Sprintf("no EventRoomCreated for room %q captured during run", m.roomName),
		Score:  0,
	}
}

// memberInvitedMetric checks whether a named agent joined a room during the
// run.  If roomName is non-empty the room is resolved by name (for combo
// cases like TC-T4 where the agent creates a new room and invites into it);
// otherwise the trigger room (trace.RoomID) is used.
type memberInvitedMetric struct {
	agentName string
	roomName  string // empty = use trace.RoomID
}

// MemberInvitedMetric creates a metric that passes when an
// EventAgentJoinedRoom for the named agent was captured in the trigger room
// (trace.RoomID).
func MemberInvitedMetric(agentName string) Metric {
	return &memberInvitedMetric{agentName: agentName}
}

// MemberInvitedMetricInRoom creates a metric that passes when an
// EventAgentJoinedRoom for the named agent was captured in the room
// identified by roomName (the room ID is resolved by scanning
// trace.RoomsCreated for a Name match).  Use this when the agent creates a
// new room and invites members into it (e.g. TC-T4).
func MemberInvitedMetricInRoom(agentName, roomName string) Metric {
	return &memberInvitedMetric{agentName: agentName, roomName: roomName}
}

func (m *memberInvitedMetric) Name() string {
	if m.roomName != "" {
		return "member_invited:" + m.agentName + "@" + m.roomName
	}
	return "member_invited:" + m.agentName
}

func (m *memberInvitedMetric) Evaluate(trace *EvalTrace) MetricResult {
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

	// Resolve the room to check.
	roomID := trace.RoomID
	roomLabel := trace.RoomID
	if m.roomName != "" {
		roomID = ""
		roomLabel = m.roomName
		for _, r := range trace.RoomsCreated {
			if r != nil && r.Name == m.roomName {
				roomID = r.ID
				break
			}
		}
		if roomID == "" {
			return MetricResult{
				Passed: false,
				Reason: fmt.Sprintf("no EventRoomCreated for room %q captured — cannot check membership", m.roomName),
				Score:  0,
			}
		}
	}

	for _, mem := range trace.MembersJoined {
		if mem.AgentID == agentID && mem.RoomID == roomID {
			return MetricResult{
				Passed: true,
				Reason: fmt.Sprintf("EventAgentJoinedRoom for %s (%s) in room %s at %s", m.agentName, agentID, roomLabel, mem.At.Format(timeFmt)),
				Score:  1,
			}
		}
	}
	return MetricResult{
		Passed: false,
		Reason: fmt.Sprintf("no EventAgentJoinedRoom for %s (%s) in room %s captured during run", m.agentName, agentID, roomLabel),
		Score:  0,
	}
}

// mentionTargetedMetric checks whether any agent message in the trace
// contains an @mention that resolves to the target agent (via
// engine.ExtractMentions).
type mentionTargetedMetric struct {
	targetAgentName string
}

// MentionTargetedMetric creates a metric that passes when at least one agent
// message in the trace contains an @mention resolving to targetAgentName.
func MentionTargetedMetric(targetAgentName string) Metric {
	return &mentionTargetedMetric{targetAgentName: targetAgentName}
}

func (m *mentionTargetedMetric) Name() string {
	return "mention_targeted:" + m.targetAgentName
}

func (m *mentionTargetedMetric) Evaluate(trace *EvalTrace) MetricResult {
	if trace.Deps == nil || trace.Deps.Registry == nil {
		return MetricResult{Passed: false, Reason: "no deps/registry available", Score: 0}
	}
	targetID, ok := trace.Deps.AgentNameToID[m.targetAgentName]
	if !ok {
		return MetricResult{
			Passed: false,
			Reason: fmt.Sprintf("agent %q not found in registry", m.targetAgentName),
			Score:  0,
		}
	}
	for _, msg := range trace.AgentMessages {
		matches := engine.ExtractMentions(msg.Content, trace.Deps.Registry)
		for _, mm := range matches {
			if mm.AgentID == targetID {
				return MetricResult{
					Passed: true,
					Reason: fmt.Sprintf("agent %s mentioned via @%s in message %s", m.targetAgentName, mm.MatchedBy, msg.ID),
					Score:  1,
					Details: map[string]any{
						"matched_by": mm.MatchedBy,
						"message_id": msg.ID,
					},
				}
			}
		}
	}
	return MetricResult{
		Passed: false,
		Reason: fmt.Sprintf("no @mention resolving to %s found in %d agent message(s)", m.targetAgentName, len(trace.AgentMessages)),
		Score:  0,
	}
}

// mentionEventMetric checks whether an EventAgentMentioned for the target
// agent was captured during the run.
//
// Only agent-originated mention events are counted. The human trigger message
// often contains @mentions (e.g. "@Alice please confirm with @Bob"), which
// produce EventAgentMentioned events with sender_id="human". These are
// filtered out because the metric verifies agent behaviour, not the human
// trigger content.
type mentionEventMetric struct {
	targetAgentName string
}

// MentionEventMetric creates a metric that passes when at least one
// agent-originated EventAgentMentioned event targeting the named agent was
// observed. Events with sender_id="human" are excluded (DSN_35 Bug #2).
func MentionEventMetric(targetAgentName string) Metric {
	return &mentionEventMetric{targetAgentName: targetAgentName}
}

func (m *mentionEventMetric) Name() string {
	return "mention_event:" + m.targetAgentName
}

func (m *mentionEventMetric) Evaluate(trace *EvalTrace) MetricResult {
	if trace.Deps == nil {
		return MetricResult{Passed: false, Reason: "no deps available", Score: 0}
	}
	targetID, ok := trace.Deps.AgentNameToID[m.targetAgentName]
	if !ok {
		return MetricResult{
			Passed: false,
			Reason: fmt.Sprintf("agent %q not found in registry", m.targetAgentName),
			Score:  0,
		}
	}
	var humanSkipped int
	for _, evt := range trace.MentionEvents {
		// Skip human-originated mentions: the human trigger message may
		// contain @mentions that fire EventAgentMentioned with
		// sender_id="human", but the metric must only pass when an agent
		// mentions the target (DSN_35 Bug #2).
		if data, ok := evt.Data.(map[string]string); ok && data["sender_id"] == "human" {
			humanSkipped++
			continue
		}
		if evt.AgentID == targetID {
			return MetricResult{
				Passed: true,
				Reason: fmt.Sprintf("EventAgentMentioned for %s observed (sender=agent)", m.targetAgentName),
				Score:  1,
			}
		}
	}
	return MetricResult{
		Passed: false,
		Reason: fmt.Sprintf("no agent-originated EventAgentMentioned for %s in %d event(s) (%d human-originated skipped)", m.targetAgentName, len(trace.MentionEvents), humanSkipped),
		Score:  0,
	}
}

// =====================================================================
// Decision Dimension Metrics
// =====================================================================

// agentRepliedMetric checks whether the target agent has at least one
// DecisionRecord with FinalAction == "REPLY" during the run.
type agentRepliedMetric struct {
	agentName string
}

// AgentRepliedMetric creates a metric that passes when the named agent has
// at least one REPLY decision record in the trace.
func AgentRepliedMetric(agentName string) Metric {
	return &agentRepliedMetric{agentName: agentName}
}

func (m *agentRepliedMetric) Name() string {
	return "agent_replied:" + m.agentName
}

func (m *agentRepliedMetric) Evaluate(trace *EvalTrace) MetricResult {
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
	for _, rec := range trace.Decisions {
		if rec.AgentID == agentID && rec.FinalAction == "REPLY" {
			return MetricResult{
				Passed: true,
				Reason: fmt.Sprintf("agent %s has FinalAction=REPLY (composite_score=%.3f)", m.agentName, rec.CompositeScore),
				Score:  1,
			}
		}
	}
	// Collect diagnostic info from any decision for this agent.
	var diag []string
	for _, rec := range trace.Decisions {
		if rec.AgentID == agentID {
			diag = append(diag, fmt.Sprintf("FinalAction=%s(decision=%s)", rec.FinalAction, rec.Decision))
		}
	}
	if len(diag) == 0 {
		return MetricResult{
			Passed: false,
			Reason: fmt.Sprintf("agent %s has no decision records in this run", m.agentName),
			Score:  0,
		}
	}
	return MetricResult{
		Passed: false,
		Reason: fmt.Sprintf("agent %s never replied: %s", m.agentName, strings.Join(diag, ", ")),
		Score:  0,
	}
}

// replyContainsKeywordMetric checks whether the target agent's LAST reply
// contains a keyword (case-insensitive substring match). This is a
// keyword-based metric (not an LLM-judge) per DSN_35 §3.4 Q2 ruling: it is
// deterministic, cheap, and does not require an additional LLM call.
type replyContainsKeywordMetric struct {
	agentName string
	keyword   string
}

// ReplyContainsKeyword creates a metric that passes when the named agent's
// last message in the trace contains keyword (case-insensitive substring).
// The "last message" is used because multi-turn cases may produce several
// agent replies; the final reply is the one that should contain the recalled
// information.
func ReplyContainsKeyword(agentName, keyword string) Metric {
	return &replyContainsKeywordMetric{agentName: agentName, keyword: keyword}
}

func (m *replyContainsKeywordMetric) Name() string {
	return "reply_contains:" + m.agentName + ":" + m.keyword
}

func (m *replyContainsKeywordMetric) Evaluate(trace *EvalTrace) MetricResult {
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

	// Find the last message from the target agent.
	var lastMsg *repository.Message
	for _, msg := range trace.AgentMessages {
		if msg.SenderID == agentID {
			lastMsg = msg // messages are in order; keep updating to get last
		}
	}
	if lastMsg == nil {
		return MetricResult{
			Passed: false,
			Reason: fmt.Sprintf("agent %s has no messages in this run", m.agentName),
			Score:  0,
		}
	}

	lowerContent := strings.ToLower(lastMsg.Content)
	lowerKeyword := strings.ToLower(m.keyword)
	if strings.Contains(lowerContent, lowerKeyword) {
		excerpt := truncateForReason(lastMsg.Content, 200)
		return MetricResult{
			Passed: true,
			Reason: fmt.Sprintf("agent %s's last reply contains %q: %q", m.agentName, m.keyword, excerpt),
			Score:  1,
		}
	}
	excerpt := truncateForReason(lastMsg.Content, 200)
	return MetricResult{
		Passed: false,
		Reason: fmt.Sprintf("agent %s's last reply does not contain %q (case-insensitive). Reply: %q", m.agentName, m.keyword, excerpt),
		Score:  0,
	}
}

// truncateForReason shortens a string to maxChars runes for use in metric
// reason strings, appending "..." when truncated.
func truncateForReason(s string, maxChars int) string {
	runes := []rune(s)
	if len(runes) <= maxChars {
		return s
	}
	return string(runes[:maxChars]) + "..."
}

// agentSilentMetric checks whether ALL of the target agent's DecisionRecords
// have FinalAction == "SILENCE" (i.e. the agent never replied).
type agentSilentMetric struct {
	agentName string
}

// AgentSilentMetric creates a metric that passes when the named agent has at
// least one decision record and all of them are SILENCE.
func AgentSilentMetric(agentName string) Metric {
	return &agentSilentMetric{agentName: agentName}
}

func (m *agentSilentMetric) Name() string {
	return "agent_silent:" + m.agentName
}

func (m *agentSilentMetric) Evaluate(trace *EvalTrace) MetricResult {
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
	var records []*repository.DecisionRecord
	for _, rec := range trace.Decisions {
		if rec.AgentID == agentID {
			records = append(records, rec)
		}
	}
	if len(records) == 0 {
		return MetricResult{
			Passed: false,
			Reason: fmt.Sprintf("agent %s has no decision records — cannot confirm silence", m.agentName),
			Score:  0,
		}
	}
	for _, rec := range records {
		if rec.FinalAction != "SILENCE" {
			return MetricResult{
				Passed: false,
				Reason: fmt.Sprintf("agent %s has FinalAction=%s (expected SILENCE, composite_score=%.3f)", m.agentName, rec.FinalAction, rec.CompositeScore),
				Score:  0,
			}
		}
	}
	return MetricResult{
		Passed: true,
		Reason: fmt.Sprintf("agent %s stayed silent across %d decision(s)", m.agentName, len(records)),
		Score:  1,
	}
}

// =====================================================================
// General-Purpose Metric
// =====================================================================

// noErrorMetric passes when the trace has no error (no timeout, no provider
// failure).
type noErrorMetric struct{}

// NoErrorMetric creates a metric that passes when trace.Error is nil.
func NoErrorMetric() Metric {
	return &noErrorMetric{}
}

func (m *noErrorMetric) Name() string {
	return "no_error"
}

func (m *noErrorMetric) Evaluate(trace *EvalTrace) MetricResult {
	if trace.Error != nil {
		return MetricResult{
			Passed: false,
			Reason: fmt.Sprintf("run error: %v", trace.Error),
			Score:  0,
		}
	}
	return MetricResult{
		Passed: true,
		Reason: "no error during run",
		Score:  1,
	}
}

// exactlyOneReplierMetric asserts the anti-diffusion contract for broadcast
// triggers: exactly ONE distinct agent sent a room message during the run.
type exactlyOneReplierMetric struct{}

// ExactlyOneAgentRepliedMetric passes when exactly one distinct agent
// appears in the run's agent messages — the "everyone considered, one
// spoke" shape of a well-gated group chat.
func ExactlyOneAgentRepliedMetric() Metric {
	return &exactlyOneReplierMetric{}
}

func (m *exactlyOneReplierMetric) Name() string {
	return "exactly_one_replier"
}

func (m *exactlyOneReplierMetric) Evaluate(trace *EvalTrace) MetricResult {
	repliers := make(map[string]int)
	for _, msg := range trace.AgentMessages {
		if msg == nil || msg.SenderID == "" {
			continue
		}
		repliers[msg.SenderID]++
	}
	names := make([]string, 0, len(repliers))
	for id, n := range repliers {
		label := id
		if trace.Deps != nil {
			for name, nameID := range trace.Deps.AgentNameToID {
				if nameID == id {
					label = name
					break
				}
			}
		}
		names = append(names, fmt.Sprintf("%s(%d msgs)", label, n))
	}
	sort.Strings(names)
	if len(repliers) == 1 {
		return MetricResult{
			Passed: true,
			Reason: fmt.Sprintf("exactly one replier: %s", names[0]),
			Score:  1,
		}
	}
	return MetricResult{
		Passed: false,
		Reason: fmt.Sprintf("%d distinct repliers (want 1): %v — reply diffusion", len(repliers), names),
		Score:  0,
	}
}

// timeFmt is the timestamp format used in metric reason strings.
const timeFmt = "15:04:05"
