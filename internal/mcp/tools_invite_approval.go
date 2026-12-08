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

// decideInvite routes an invite request to the room admin. An agent admin
// produces a reasoned decision through its provider; when no agent admin is
// configured (the default), the human operator receives the ask card. Every
// failure falls closed to the human path, then to a denial.
func (s *Server) decideInvite(
	ctx context.Context,
	roomID, roomName string,
	requesterID, requesterName string,
	target *repository.Agent,
	reason string,
) (approved bool, decidedBy, reasoning string) {
	input := map[string]any{
		"room_id":         roomID,
		"room_name":       roomName,
		"requested_by":    requesterName,
		"requested_by_id": requesterID,
		"target":          target.Name,
		"target_id":       target.ID,
		"target_role":     target.Role,
		"target_level":    target.Level,
		"reason":          reason,
	}

	room, err := s.engine.ChatRoomManager.GetRoom(ctx, roomID)
	if err == nil && room.AdminAgentID != "" {
		admin, aerr := s.engine.OrgManager.GetAgent(ctx, room.AdminAgentID)
		rt, ok := s.engine.AgentRegistry.Get(room.AdminAgentID)
		if aerr == nil && ok && rt.HasProvider() {
			decisionCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
			defer cancel()
			out, cerr := rt.Chat(decisionCtx, inviteDecisionPrompt(roomName, requesterName, target, reason))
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
	target *repository.Agent,
	reason string,
	approved bool,
	decidedBy, reasoning string,
) {
	verdict := "REJECTED"
	if approved {
		verdict = "APPROVED"
	}
	text := fmt.Sprintf(
		"Invite request: %s asked to add %s (%s, %s) to this room. Reason: %s. Decision by %s: %s. Reasoning: %s",
		requesterName, target.Name, target.Role, target.Level, reason, decidedBy, verdict, reasoning)
	if _, err := s.engine.ChatRoomManager.SendMessage(ctx, roomID, "system", text, repository.MessageTypeSystem); err != nil {
		s.logger.Warn("failed to record invite decision", "room", roomID, "error", err)
	}
}

func inviteDecisionPrompt(roomName, requesterName string, target *repository.Agent, reason string) string {
	return fmt.Sprintf(
		"You are the admin of room %q. %s requests that %s (%s, %s) joins. Reason: %s.\n"+
			"Decide whether this agent is needed for the current work. Consider its role, the requester's reason, and whether the room already covers that function.\n"+
			"Reply with ONLY a JSON object, no markdown: {\"decision\":\"approve|reject\",\"reasoning\":\"one short sentence\"}.",
		roomName, requesterName, target.Name, target.Role, target.Level, reason)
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
