package engine

import (
	"context"
	"fmt"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// buildReplyDecideContext assembles a best-effort provider.DecideContext for
// the explicit decide stage (provider.ReplyDecider — the LangChain fixed
// graph) from data the schedulers already load for prompt construction. It
// reuses ChatRoomManager.GetMessages (the same fetch buildContextPrompt
// performs) instead of adding new storage queries.
//
// Best-effort contract: GraphScore stays 0 because the social-graph score only
// exists inside the AutoChat perception layer (which enriches the context
// itself — see AutoChatScheduler.buildReplyDecideContext); TopicSummary and
// Memories stay empty because the event/room schedulers have no topic tracker
// or memory manager wired in. The decide prompt tolerates all of these.
func buildReplyDecideContext(ctx context.Context, chatMgr *ChatRoomManager, registry *AgentRegistry, roomID string, rt *agent.Runtime, limit int) *provider.DecideContext {
	if limit <= 0 {
		limit = 20
	}
	msgs, _ := chatMgr.GetMessages(ctx, roomID, limit)

	dc := &provider.DecideContext{
		AgentName: rt.Profile.Name,
		AgentRole: rt.Profile.Role,
		Persona:   rt.Profile.Personality.Persona,
	}

	for _, m := range msgs {
		if m.Type == repository.MessageTypeSystem {
			dc.ContextMessages = append(dc.ContextMessages, fmt.Sprintf("[SYSTEM] %s", m.Content))
			continue
		}
		senderName := resolveDecideSenderName(ctx, chatMgr, m.SenderID)
		dc.ContextMessages = append(dc.ContextMessages, fmt.Sprintf("[%s] %s", senderName, m.Content))
	}

	// Trigger = the newest message not sent by the deciding agent itself and
	// not a system message (messages are chronological, so scan backwards).
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Type == repository.MessageTypeSystem || m.SenderID == rt.Profile.ID {
			continue
		}
		dc.TriggerMessage = m.Content
		dc.TriggerMessageID = m.ID
		dc.SenderName = resolveDecideSenderName(ctx, chatMgr, m.SenderID)
		// Sender role is best-effort: known for registered agents, empty for
		// humans/observers.
		if senderRt, ok := registry.Get(m.SenderID); ok {
			dc.SenderRole = senderRt.Profile.Role
		}
		break
	}

	return dc
}

// resolveDecideSenderName mirrors the sender-name resolution used by the
// schedulers' buildContextPrompt implementations so the decide prompt sees the
// same names the answer prompt does.
func resolveDecideSenderName(ctx context.Context, chatMgr *ChatRoomManager, senderID string) string {
	if ag, err := chatMgr.agentRepo.GetByID(ctx, senderID); err == nil {
		return ag.Name
	}
	if IsHumanSender(senderID) {
		return "Human (CEO/Observer)"
	}
	return senderID
}
