package mcp

import (
	"context"
	"fmt"
)

func (s *Server) registerAgentTools() {
	s.tools.Register(ToolSchema{
		Name:        "corpit_whoami",
		Description: "Get your own identity: agent ID, name, role, department, level",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		ag, err := s.engine.OrgManager.GetAgent(ctx, sess.AgentID)
		if err != nil {
			return nil, fmt.Errorf("agent not found: %w", err)
		}
		return map[string]any{
			"agent_id":   ag.ID,
			"name":       ag.Name,
			"role":       ag.Role,
			"level":      ag.Level,
			"department": ag.DeptID,
			"status":     ag.Status,
		}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_list_colleagues",
		Description: "List all agents in the same corp (name, role, status). Cannot modify other agents.",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		agents, err := s.engine.OrgManager.ListAgents(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(agents))
		for _, a := range agents {
			out = append(out, map[string]any{
				"agent_id": a.ID,
				"name":     a.Name,
				"role":     a.Role,
				"level":    a.Level,
				"status":   a.Status,
			})
		}
		return map[string]any{"agents": out}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_get_agent_status",
		Description: "Get the status of a specific agent",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"agent_id": map[string]any{"type": "string", "description": "Agent ID to query"},
			},
			"required": []string{"agent_id"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		agentID, _ := args["agent_id"].(string)
		if agentID == "" {
			return nil, fmt.Errorf("agent_id is required")
		}

		ag, err := s.engine.OrgManager.GetAgent(ctx, agentID)
		if err != nil {
			return nil, fmt.Errorf("agent not found: %s", agentID)
		}
		return map[string]any{
			"agent_id": ag.ID,
			"name":     ag.Name,
			"role":     ag.Role,
			"status":   ag.Status,
		}, nil
	})
}
