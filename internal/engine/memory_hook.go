package engine

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/ProjAnvil/Corpit/internal/memory"
)

// recordEpisodicReply stores a first-person episodic memory for an agent's
// room reply, attributed with chat:/speaker: tags (PROD memory roadmap task A
// P1). It is the shared write hook behind every scheduler's post-reply path
// (RoomScheduler / EventDrivenScheduler / OrchestrationScheduler), so all
// conversational surfaces distill identically.
//
// The trigger message is the latest room message posted before the reply;
// self-triggered turns (the last message is the agent's own) record nothing.
// Failures are logged and swallowed — memory capture must never fail the
// conversation loop.
func recordEpisodicReply(ctx context.Context, memMgr *memory.Manager, chatMgr *ChatRoomManager, logger *slog.Logger, roomID, agentID, reply string) {
	if memMgr == nil || chatMgr == nil {
		return
	}
	msgs, err := chatMgr.GetMessagesUnbounded(ctx, roomID, 1)
	if err != nil || len(msgs) == 0 {
		return
	}
	trigger := msgs[len(msgs)-1]
	if trigger.SenderID == "" || trigger.SenderID == agentID {
		return
	}
	content := fmt.Sprintf("%s said: %s\nI replied: %s", trigger.SenderID, trigger.Content, reply)
	tags := []string{memory.TagPrefixChat + roomID, memory.TagPrefixSpeaker + trigger.SenderID}
	if _, err := memMgr.Store(ctx, agentID, memory.ScopeAgent, "episodic", content, 0.6, tags); err != nil {
		if logger != nil {
			logger.Warn("episodic memory store failed", "agent", agentID, "room", roomID, "error", err)
		}
	}
}
