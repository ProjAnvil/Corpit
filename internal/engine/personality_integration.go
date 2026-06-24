package engine

import (
	"context"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/memory"
)

// memorySearcherAdapter adapts memory.Manager to the agent.MemorySearcher interface.
type memorySearcherAdapter struct {
	mgr *memory.Manager
}

// SearchMemories searches memories for the given scope and scope ID.
func (a *memorySearcherAdapter) SearchMemories(ctx context.Context, scope, scopeID, query string, limit int) ([]agent.MemorySnippet, error) {
	results, err := a.mgr.Search(ctx, scopeID, memory.ScopeAgent, query, limit)
	if err != nil {
		return nil, err
	}

	snippets := make([]agent.MemorySnippet, len(results))
	for i, r := range results {
		snippets[i] = agent.MemorySnippet{
			Category:   r.Category,
			Content:    r.Content,
			Importance: r.Importance,
		}
	}
	return snippets, nil
}

// ComputeDynamicPersonality calculates and returns the DynamicOffsets for
// the given agent based on its social graph relationships and memory history.
// Returns nil if computation is not possible (missing data sources).
func (e *Engine) ComputeDynamicPersonality(ctx context.Context, agentID string) *agent.DynamicOffsets {
	if e.SocialGraph == nil || e.MemoryManager == nil {
		return nil
	}

	graph := e.SocialGraph
	memAdapter := &memorySearcherAdapter{mgr: e.MemoryManager}

	dp := agent.NewDynamicPersonality(graph, memAdapter)

	// Get room members for context
	var memberIDs []string
	if e.ChatRoomManager != nil {
		rooms, err := e.ChatRoomManager.ListRoomsByAgent(ctx, agentID)
		if err == nil && len(rooms) > 0 {
			// Collect unique members from all rooms the agent is in
			seen := make(map[string]bool)
			seen[agentID] = true
			for _, room := range rooms {
				members, err := e.ChatRoomManager.ListMembers(ctx, room.ID)
				if err != nil {
					continue
				}
				for _, m := range members {
					if !seen[m.AgentID] {
						seen[m.AgentID] = true
						memberIDs = append(memberIDs, m.AgentID)
					}
				}
			}
		}
	}

	offsets, err := dp.ComputeOffsets(ctx, agentID, memberIDs)
	if err != nil {
		return nil
	}
	return offsets
}
