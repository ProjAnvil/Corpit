package mcp

import (
	"context"
	"fmt"

	"github.com/ProjAnvil/Corpit/internal/memory"
)

func (s *Server) registerMemoryTools() {
	s.tools.Register(ToolSchema{
		Name:        "corpit_store_memory",
		Description: "Store a memory entry. The owner is always the calling agent (cannot store for others).",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"category":   map[string]any{"type": "string", "description": "Category (e.g. decision, insight, observation)"},
				"content":    map[string]any{"type": "string", "description": "Memory content"},
				"importance": map[string]any{"type": "number", "description": "Importance 0.0-1.0 (default 0.5)"},
				"tags":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Tags for the memory"},
			},
			"required": []string{"content"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		content, _ := args["content"].(string)
		category, _ := args["category"].(string)
		if content == "" {
			return nil, fmt.Errorf("content is required")
		}
		if category == "" {
			category = "general"
		}
		importance := 0.5
		if imp, ok := args["importance"].(float64); ok {
			importance = imp
		}
		var tags []string
		if rawTags, ok := args["tags"].([]any); ok {
			for _, t := range rawTags {
				if s, ok := t.(string); ok {
					tags = append(tags, s)
				}
			}
		}

		if s.engine.MemoryManager == nil {
			return nil, fmt.Errorf("memory manager not available")
		}

		// Force owner to be the calling agent
		result, err := s.engine.MemoryManager.Store(ctx, sess.AgentID, memory.ScopeAgent, category, content, importance, tags)
		if err != nil {
			return nil, err
		}
		return map[string]any{"memory_id": result.ID}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_search_memory",
		Description: "Search your own memories by keyword. Optionally pass room_id to search the room's shared memories instead of your own.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":   map[string]any{"type": "string", "description": "Search query"},
				"limit":   map[string]any{"type": "number", "description": "Max results (default 10)"},
				"room_id": map[string]any{"type": "string", "description": "Optional: search this room's shared memories (scope=room) instead of your own"},
			},
			"required": []string{"query"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		query, _ := args["query"].(string)
		if query == "" {
			return nil, fmt.Errorf("query is required")
		}
		limit := 10
		if l, ok := args["limit"].(float64); ok && l > 0 {
			limit = int(l)
		}
		if limit > 50 {
			limit = 50
		}
		roomID, _ := args["room_id"].(string)

		if s.engine.MemoryManager == nil {
			return nil, fmt.Errorf("memory manager not available")
		}

		// Default scope is the calling agent; room_id switches to the room's
		// shared memory pool (visible to every room member).
		ownerID, scope := sess.AgentID, memory.ScopeAgent
		if roomID != "" {
			ownerID, scope = roomID, memory.ScopeRoom
		}
		results, err := s.engine.MemoryManager.Search(ctx, ownerID, scope, query, limit)
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(results))
		for _, r := range results {
			out = append(out, map[string]any{
				"id":         r.ID,
				"category":   r.Category,
				"content":    r.Content,
				"importance": r.Importance,
				"tags":       r.Tags,
			})
		}
		return map[string]any{"results": out}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_recall_memory",
		Description: "Reflect on a topic using your stored memories (AI-assisted recall)",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"topic": map[string]any{"type": "string", "description": "Topic to reflect on"},
			},
			"required": []string{"topic"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		topic, _ := args["topic"].(string)
		if topic == "" {
			return nil, fmt.Errorf("topic is required")
		}

		if s.engine.MemoryManager == nil {
			return nil, fmt.Errorf("memory manager not available")
		}

		reflection, err := s.engine.MemoryManager.Reflect(ctx, sess.AgentID, memory.ScopeAgent, topic)
		if err != nil {
			return nil, err
		}
		return map[string]any{"reflection": reflection}, nil
	})
}
