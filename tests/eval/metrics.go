//go:build eval

package eval

import (
	"context"
	"fmt"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// =====================================================================
// Tool-Calling Dimension Metrics
// =====================================================================

// toolCalledMetric implements side-effect inference for tool invocation
// (DSN_35 §3.4 Q2 ruling).  For "corpit_create_room" it checks whether any
// room was created during the run; for "corpit_invite_agent" it checks
// whether any new member joined the trigger room after the run started.
type toolCalledMetric struct {
	toolName string
}

// ToolCalledMetric creates a metric that infers whether the named MCP tool
// was invoked by checking observable DB side-effects (v1: no ToolCallRecord).
//
// Supported tool names:
//   - "corpit_create_room": a room with CreatedAt > trace.StartTime exists.
//   - "corpit_invite_agent": a member with JoinedAt > trace.StartTime exists
//     in the trigger room.
func ToolCalledMetric(toolName string) Metric {
	return &toolCalledMetric{toolName: toolName}
}

func (m *toolCalledMetric) Name() string {
	return "tool_called:" + m.toolName
}

func (m *toolCalledMetric) Evaluate(trace *EvalTrace) MetricResult {
	if trace.Deps == nil {
		return MetricResult{Passed: false, Reason: "no deps available", Score: 0}
	}
	ctx := context.Background()

	switch m.toolName {
	case "corpit_create_room":
		rooms, err := trace.Deps.RoomRepo.ListActiveRooms(ctx, trace.Deps.CorpID)
		if err != nil {
			return MetricResult{Passed: false, Reason: fmt.Sprintf("list rooms: %v", err), Score: 0}
		}
		for _, r := range rooms {
			if r.CreatedAt.After(trace.StartTime) {
				return MetricResult{
					Passed: true,
					Reason: fmt.Sprintf("room %q (created %s) detected as side-effect of %s", r.Name, r.CreatedAt.Format(timeFmt), m.toolName),
					Score:  1,
				}
			}
		}
		return MetricResult{
			Passed: false,
			Reason: fmt.Sprintf("no room created after %s — %s likely not called", trace.StartTime.Format(timeFmt), m.toolName),
			Score:  0,
		}

	case "corpit_invite_agent":
		members, err := trace.Deps.RoomRepo.ListMembers(ctx, trace.RoomID)
		if err != nil {
			return MetricResult{Passed: false, Reason: fmt.Sprintf("list members: %v", err), Score: 0}
		}
		for _, mem := range members {
			if mem.JoinedAt.After(trace.StartTime) {
				return MetricResult{
					Passed: true,
					Reason: fmt.Sprintf("member %s (joined %s) detected as side-effect of %s", mem.AgentID, mem.JoinedAt.Format(timeFmt), m.toolName),
					Score:  1,
				}
			}
		}
		return MetricResult{
			Passed: false,
			Reason: fmt.Sprintf("no new member in room %s after %s — %s likely not called", trace.RoomID, trace.StartTime.Format(timeFmt), m.toolName),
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

// roomExistsMetric checks whether a chatroom with the given name exists in
// the corp DB after the run completes.
type roomExistsMetric struct {
	roomName string
}

// RoomExistsMetric creates a metric that passes when a room named roomName
// exists in the corp (via RoomRepo.FindByName).
func RoomExistsMetric(roomName string) Metric {
	return &roomExistsMetric{roomName: roomName}
}

func (m *roomExistsMetric) Name() string {
	return "room_exists:" + m.roomName
}

func (m *roomExistsMetric) Evaluate(trace *EvalTrace) MetricResult {
	if trace.Deps == nil {
		return MetricResult{Passed: false, Reason: "no deps available", Score: 0}
	}
	ctx := context.Background()
	_, err := trace.Deps.RoomRepo.FindByName(ctx, trace.Deps.CorpID, m.roomName)
	if err != nil {
		return MetricResult{
			Passed: false,
			Reason: fmt.Sprintf("room %q not found: %v", m.roomName, err),
			Score:  0,
		}
	}
	return MetricResult{
		Passed: true,
		Reason: fmt.Sprintf("room %q found", m.roomName),
		Score:  1,
	}
}

// memberInvitedMetric checks whether a named agent is a member of a room
// after the run completes.  If roomName is non-empty the room is resolved by
// name (for combo cases like TC-T4 where the agent creates a new room and
// invites into it); otherwise the trigger room (trace.RoomID) is checked.
type memberInvitedMetric struct {
	agentName string
	roomName  string // empty = use trace.RoomID
}

// MemberInvitedMetric creates a metric that passes when the named agent is a
// current member of the trigger room (trace.RoomID).
func MemberInvitedMetric(agentName string) Metric {
	return &memberInvitedMetric{agentName: agentName}
}

// MemberInvitedMetricInRoom creates a metric that passes when the named agent
// is a member of the room identified by roomName (resolved via
// RoomRepo.FindByName).  Use this when the agent creates a new room and
// invites members into it (e.g. TC-T4).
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
	ctx := context.Background()

	// Resolve the room to check.
	roomID := trace.RoomID
	roomLabel := trace.RoomID
	if m.roomName != "" {
		room, err := trace.Deps.RoomRepo.FindByName(ctx, trace.Deps.CorpID, m.roomName)
		if err != nil {
			return MetricResult{
				Passed: false,
				Reason: fmt.Sprintf("room %q not found: %v", m.roomName, err),
				Score:  0,
			}
		}
		roomID = room.ID
		roomLabel = m.roomName
	}

	isMember, err := trace.Deps.RoomRepo.IsMember(ctx, roomID, agentID)
	if err != nil {
		return MetricResult{
			Passed: false,
			Reason: fmt.Sprintf("check membership for %s: %v", m.agentName, err),
			Score:  0,
		}
	}
	if !isMember {
		return MetricResult{
			Passed: false,
			Reason: fmt.Sprintf("agent %s (%s) is not a member of room %s", m.agentName, agentID, roomLabel),
			Score:  0,
		}
	}
	return MetricResult{
		Passed: true,
		Reason: fmt.Sprintf("agent %s (%s) is a member of room %s", m.agentName, agentID, roomLabel),
		Score:  1,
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

// timeFmt is the timestamp format used in metric reason strings.
const timeFmt = "15:04:05"
