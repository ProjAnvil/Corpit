package engine

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/memory"
)

// CrossRoomContext provides cross-room context injection for agents.
// When an agent enters a new room, it retrieves relevant memories from
// other rooms the agent has participated in, summarises them, and
// injects the summary into the agent's context prompt so the agent can
// reference conclusions and decisions from prior discussions.
type CrossRoomContext struct {
	chatMgr *ChatRoomManager
	memMgr  *memory.Manager
	logger  *slog.Logger
}

// NewCrossRoomContext creates a new CrossRoomContext.
func NewCrossRoomContext(chatMgr *ChatRoomManager, memMgr *memory.Manager) *CrossRoomContext {
	return &CrossRoomContext{
		chatMgr: chatMgr,
		memMgr:  memMgr,
		logger:  slog.With("component", "cross_room_context"),
	}
}

// BuildCrossRoomSummary generates a summary of relevant context from the
// agent's other rooms that may be relevant to the current room's purpose.
//
// It works in three steps:
//  1. Find all rooms the agent is a member of.
//  2. For each other room, retrieve decision and conclusion memories.
//  3. Compile a natural language summary that the agent can use.
func (crc *CrossRoomContext) BuildCrossRoomSummary(ctx context.Context, agentID, currentRoomID string) (string, error) {
	// Step 1: List all rooms the agent is in
	rooms, err := crc.chatMgr.ListRoomsByAgent(ctx, agentID)
	if err != nil {
		return "", fmt.Errorf("list agent rooms: %w", err)
	}

	// Filter out the current room
	var otherRooms []struct {
		id      string
		name    string
		purpose string
	}
	for _, room := range rooms {
		if room.ID == currentRoomID {
			continue
		}
		otherRooms = append(otherRooms, struct {
			id      string
			name    string
			purpose string
		}{room.ID, room.Name, room.Purpose})
	}

	if len(otherRooms) == 0 {
		return "", nil // no other rooms
	}

	// Step 2: Get the current room's purpose for relevance matching
	currentRoom, err := crc.chatMgr.GetRoom(ctx, currentRoomID)
	if err != nil {
		currentRoom = nil
	}

	// Step 3: Build summary from memories related to other rooms
	var sections []string

	for _, room := range otherRooms {
		// Search for memories related to this room
		query := room.name
		if room.purpose != "" {
			query += " " + room.purpose
		}

		memories, err := crc.memMgr.Search(ctx, agentID, memory.ScopeAgent, query, 5)
		if err != nil || len(memories) == 0 {
			continue
		}

		var relevant []string
		for _, m := range memories {
			// Only include high-importance memories (decisions, conclusions, key facts)
			if m.Importance >= 0.5 {
				relevant = append(relevant, fmt.Sprintf("- %s", m.Content))
			}
		}

		if len(relevant) > 0 {
			section := fmt.Sprintf("From room \"%s\"", room.name)
			if room.purpose != "" {
				section += fmt.Sprintf(" (purpose: %s)", room.purpose)
			}
			section += ":\n" + strings.Join(relevant, "\n")
			sections = append(sections, section)
		}
	}

	if len(sections) == 0 {
		return "", nil
	}

	// Step 4: Compile final summary
	var sb strings.Builder
	sb.WriteString("[Cross-Room Context — relevant discussions from your other rooms]\n\n")
	for _, s := range sections {
		sb.WriteString(s)
		sb.WriteString("\n\n")
	}

	// Add guidance about when to use this context
	purposeHint := ""
	if currentRoom != nil && currentRoom.Purpose != "" {
		purposeHint = fmt.Sprintf(" The current room's purpose is: %s.", currentRoom.Purpose)
	}
	fmt.Fprintf(&sb,
		"You may reference these past discussions if they are relevant to the current conversation.%s\n"+
			"Do NOT force references if they are not relevant.", purposeHint)

	return sb.String(), nil
}

// InjectCrossRoomContext builds a cross-room summary and appends it to
// the provided prompt. If no relevant context is found, the prompt is
// returned unchanged.
func (crc *CrossRoomContext) InjectCrossRoomContext(ctx context.Context, agentID, roomID, basePrompt string) string {
	summary, err := crc.BuildCrossRoomSummary(ctx, agentID, roomID)
	if err != nil || summary == "" {
		return basePrompt
	}

	return basePrompt + "\n\n" + summary
}
