package engine

import (
	"context"
	"fmt"
	"strings"
	"time"

	ctxasm "github.com/ProjAnvil/Corpit/internal/agent/context"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// roomContextCompactLimit caps how many messages /compact folds into one
// summary. It matches the widest context-assembler fetch limit used by the
// schedulers, so the summary covers everything an agent could have seen.
const roomContextCompactLimit = 200

// roomContextOfflineSummaryChars bounds the extractive fallback summary when
// no LLM provider is available. Keeps the injected system message small.
const roomContextOfflineSummaryChars = 4000

// roomContextSummaryTimeout bounds the /compact LLM call so an unreachable
// provider cannot wedge the HTTP request. On timeout the command degrades to
// the offline extractive summary and still clears the raw history.
const roomContextSummaryTimeout = 3 * time.Second

const roomContextSummaryPrefix = "[Conversation context summary]\n"

// RoomContextResult describes what a /clear or /compact command changed.
type RoomContextResult struct {
	Action            string
	BoundaryMessageID string
	MessagesCompacted int
	SummaryPresent    bool
}

// ApplyRoomContext applies a room-wide context command for every agent.
//
//   - clear:   move the boundary to the newest message and drop the summary.
//   - compact: fold the current context window into a summary, then move the
//     boundary to the newest message so the summary becomes the shared
//     starting context for subsequent turns.
//
// Both commands only write room_context_state. Persisted messages stay in the
// chat log; GetMessagesUnbounded still serves the full history to the UI.
func (e *Engine) ApplyRoomContext(ctx context.Context, roomID, action string) (*RoomContextResult, error) {
	if action != "clear" && action != "compact" {
		return nil, fmt.Errorf("unknown context action %q; expected clear or compact", action)
	}
	if e.ChatRoomManager == nil || e.roomContextRepo == nil {
		return nil, fmt.Errorf("room context store not initialized")
	}
	room, err := e.ChatRoomManager.GetRoom(ctx, roomID)
	if err != nil || room == nil {
		return nil, fmt.Errorf("room %s: not found", roomID)
	}

	raw, err := e.ChatRoomManager.GetMessagesUnbounded(ctx, roomID, roomContextCompactLimit)
	if err != nil {
		return nil, fmt.Errorf("read room history: %w", err)
	}
	boundary := ""
	if len(raw) > 0 {
		boundary = raw[len(raw)-1].ID
	}

	summary := ""
	compacted := 0
	if action == "compact" {
		history, previous := e.contextWindowToCompact(ctx, roomID, raw)
		compacted = len(history)
		switch {
		case len(history) > 0:
			summary = e.summarizeRoomContext(ctx, history)
		case previous != nil:
			// No new messages since the last command; keep the stored summary.
			summary = previous.Summary
		}
	}

	state := &repository.RoomContextState{
		RoomID:            roomID,
		BoundaryMessageID: boundary,
		Summary:           summary,
		UpdatedAt:         time.Now(),
	}
	if err := e.roomContextRepo.Upsert(ctx, state); err != nil {
		return nil, err
	}
	e.EventBus.Publish(Event{
		Type:   EventRoomContextChanged,
		RoomID: roomID,
		Data:   map[string]string{"room_id": roomID, "action": action},
	})
	return &RoomContextResult{
		Action:            action,
		BoundaryMessageID: boundary,
		MessagesCompacted: compacted,
		SummaryPresent:    summary != "",
	}, nil
}

// contextWindowToCompact builds the material to fold: messages after the
// previous boundary plus that boundary's summary. Without a previous
// boundary the whole fetched history is used.
func (e *Engine) contextWindowToCompact(ctx context.Context, roomID string, raw []*repository.Message) ([]*repository.Message, *repository.RoomContextState) {
	previous, err := e.roomContextRepo.Get(ctx, roomID)
	if err != nil || previous == nil || previous.BoundaryMessageID == "" {
		return raw, previous
	}
	window, err := e.messageRepo.ListByRoomSince(ctx, roomID, previous.BoundaryMessageID, roomContextCompactLimit)
	if err != nil {
		return raw, previous
	}
	if previous.Summary != "" {
		window = append([]*repository.Message{{
			ID:        "context-summary:" + roomID,
			RoomID:    roomID,
			SenderID:  "system",
			Type:      repository.MessageTypeSystem,
			Content:   roomContextSummaryPrefix + previous.Summary,
			CreatedAt: previous.UpdatedAt,
		}}, window...)
	}
	return window, previous
}

// summarizeRoomContext asks one agent's LLM provider to fold the window into
// a summary. When no provider is reachable it degrades to a bounded
// extractive summary so /compact still clears the raw history.
func (e *Engine) summarizeRoomContext(ctx context.Context, history []*repository.Message) string {
	var prov provider.AIProvider
	if e.AgentRegistry != nil {
		for _, rt := range e.AgentRegistry.List() {
			if rt.HasProvider() {
				prov = rt.GetProvider()
				break
			}
		}
	}
	if prov != nil {
		summaryCtx, cancel := context.WithTimeout(ctx, roomContextSummaryTimeout)
		defer cancel()
		summary, err := ctxasm.SummarizeMessages(summaryCtx, prov, history)
		if err == nil && strings.TrimSpace(summary) != "" {
			return strings.TrimSpace(summary)
		}
		if e.logger != nil {
			e.logger.Warn("room context LLM summary unavailable; using extractive fallback",
				"error", err)
		}
	}
	return offlineRoomContextSummary(history)
}

// offlineRoomContextSummary concatenates a bounded window of message text.
func offlineRoomContextSummary(history []*repository.Message) string {
	var sb strings.Builder
	for _, msg := range history {
		if msg == nil {
			continue
		}
		content := strings.TrimSpace(msg.Content)
		if content == "" {
			continue
		}
		line := fmt.Sprintf("[%s] %s\n", msg.SenderID, content)
		if sb.Len()+len(line) > roomContextOfflineSummaryChars {
			break
		}
		sb.WriteString(line)
	}
	return strings.TrimSpace(sb.String())
}
