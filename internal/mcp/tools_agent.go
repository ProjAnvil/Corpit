package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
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
		Description: "List every agent in the corp with role, level, department, manager, status and granted capabilities. Read-only.",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		agents, err := s.engine.OrgManager.ListAgents(ctx)
		if err != nil {
			return nil, err
		}
		byID := make(map[string]string, len(agents))
		for _, a := range agents {
			byID[a.ID] = a.Name
		}
		out := make([]map[string]any, 0, len(agents))
		for _, a := range agents {
			out = append(out, s.rosterEntry(ctx, a, byID))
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

// rosterEntry flattens one agent row into the read-only roster payload used by
// both list tools. Capabilities come from the agent's stored config; a missing
// or malformed config yields an empty list instead of an error.
func (s *Server) rosterEntry(ctx context.Context, a *repository.Agent, names map[string]string) map[string]any {
	var caps []string
	var cfg struct {
		Capabilities []string `json:"capabilities"`
	}
	if a.Config != "" {
		if err := json.Unmarshal([]byte(a.Config), &cfg); err == nil {
			caps = cfg.Capabilities
		}
	}
	if caps == nil {
		caps = []string{}
	}
	dept := a.DeptID
	if a.DeptID != "" {
		if d, err := s.engine.OrgManager.GetDept(ctx, a.DeptID); err == nil && d != nil {
			dept = d.Name
		}
	}
	return map[string]any{
		"agent_id":     a.ID,
		"name":         a.Name,
		"role":         a.Role,
		"level":        a.Level,
		"department":   dept,
		"status":       a.Status,
		"capabilities": caps,
		"reports_to":   a.ReportsTo,
		"manager":      names[a.ReportsTo],
	}
}
