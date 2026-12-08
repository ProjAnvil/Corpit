package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// decideInvite routes one invite request (possibly a batch) to the room admin.
// The creator of a room administers it, so its own invite call is already the
// decision. A different agent admin produces a reasoned verdict through its
// provider. When no agent admin is configured (the default), the human
// operator receives one ask card for the whole batch. Every failure falls
// closed to the human path, then to a denial.
func (s *Server) decideInvite(
	ctx context.Context,
	roomID, roomName string,
	requesterID, requesterName string,
	targets []*repository.Agent,
	reason, deptName string,
) (approved bool, decidedBy, reasoning string) {
	input := map[string]any{
		"room_id":         roomID,
		"room_name":       roomName,
		"requested_by":    requesterName,
		"requested_by_id": requesterID,
		"target_count":    len(targets),
		"reason":          reason,
	}
	if deptName != "" {
		input["department"] = deptName
	}
	rows := make([]map[string]any, 0, len(targets))
	for _, t := range targets {
		rows = append(rows, map[string]any{
			"agent_id":   t.ID,
			"name":       t.Name,
			"role":       t.Role,
			"level":      t.Level,
			"department": t.DeptID,
		})
	}
	input["targets"] = rows
	// Single-target fields stay for the existing ask card layout.
	if len(targets) == 1 {
		t := targets[0]
		input["target"] = t.Name
		input["target_id"] = t.ID
		input["target_role"] = t.Role
		input["target_level"] = t.Level
	}

	room, err := s.engine.ChatRoomManager.GetRoom(ctx, roomID)
	if err == nil && room.AdminAgentID != "" {
		// Asking the creator to approve its own invite adds a second decision
		// with no new authority, and would put the human back in the loop.
		if room.AdminAgentID == requesterID {
			return true, requesterName, "self-admin: room creator approves its own invite"
		}
		admin, aerr := s.engine.OrgManager.GetAgent(ctx, room.AdminAgentID)
		rt, ok := s.engine.AgentRegistry.Get(room.AdminAgentID)
		if aerr == nil && ok && rt.HasProvider() {
			decisionCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
			defer cancel()
			out, cerr := rt.Chat(decisionCtx, inviteDecisionPrompt(roomName, requesterName, targets, reason, deptName))
			if cerr == nil {
				approved, reasoning = parseInviteDecision(out)
				return approved, admin.Name, reasoning
			}
			s.logger.Warn("agent room admin failed; falling back to human",
				"admin", room.AdminAgentID, "error", cerr)
		}
	}

	if s.engine.ToolApproval == nil {
		return false, "human", "approval service unavailable"
	}
	resp := s.engine.ToolApproval.RequestApprovalBoundary(
		roomID, requesterID, requesterName, "corpit_invite_agent", "", input)
	approved = resp.Decision == engine.DecisionAllow || resp.Decision == engine.DecisionAlwaysAllow
	return approved, "human", resp.Message
}

// recordInviteDecision writes the decision and its reasoning into the room so
// the requester and the admin share one visible audit trail.
func (s *Server) recordInviteDecision(
	ctx context.Context,
	roomID, requesterName string,
	targets []*repository.Agent,
	reason string,
	approved bool,
	decidedBy, reasoning string,
) {
	verdict := "REJECTED"
	if approved {
		verdict = "APPROVED"
	}
	names := make([]string, 0, len(targets))
	for _, t := range targets {
		names = append(names, t.Name)
	}
	text := fmt.Sprintf(
		"Invite request: %s asked to add %d agent(s) [%s] to this room. Reason: %s. Decision by %s: %s. Reasoning: %s",
		requesterName, len(targets), strings.Join(names, ", "), reason, decidedBy, verdict, reasoning)
	if _, err := s.engine.ChatRoomManager.SendMessage(ctx, roomID, "system", text, repository.MessageTypeSystem); err != nil {
		s.logger.Warn("failed to record invite decision", "room", roomID, "error", err)
	}
}

func inviteDecisionPrompt(roomName, requesterName string, targets []*repository.Agent, reason, deptName string) string {
	lines := make([]string, 0, len(targets))
	for _, t := range targets {
		lines = append(lines, fmt.Sprintf("- %s (%s, %s, dept %s)", t.Name, t.Role, t.Level, t.DeptID))
	}
	scope := ""
	if deptName != "" {
		scope = fmt.Sprintf(" Department: %s.", deptName)
	}
	return fmt.Sprintf(
		"You are the admin of room %q. %s requests that %d agent(s) join.%s Reason: %s.\n"+
			"Candidates:\n%s\n"+
			"Decide whether this whole batch is needed for the current work. Consider their roles, the reason, and whether the room already covers these functions.\n"+
			"Reply with ONLY a JSON object, no markdown: {\"decision\":\"approve|reject\",\"reasoning\":\"one short sentence\"}.",
		roomName, requesterName, len(targets), scope, reason, strings.Join(lines, "\n"))
}

// parseInviteDecision accepts a JSON verdict and degrades to keyword
// matching. Anything unclear is rejected.
func parseInviteDecision(out string) (bool, string) {
	text := strings.TrimSpace(out)
	if start := strings.Index(text, "{"); start >= 0 {
		if end := strings.LastIndex(text, "}"); end > start {
			var d struct {
				Decision  string `json:"decision"`
				Reasoning string `json:"reasoning"`
			}
			if err := json.Unmarshal([]byte(text[start:end+1]), &d); err == nil {
				switch strings.ToLower(strings.TrimSpace(d.Decision)) {
				case "approve", "allow", "yes":
					return true, d.Reasoning
				case "reject", "deny", "no":
					return false, d.Reasoning
				}
			}
		}
	}
	lower := strings.ToLower(text)
	if strings.Contains(lower, "approve") && !strings.Contains(lower, "reject") {
		return true, text
	}
	return false, text
}
