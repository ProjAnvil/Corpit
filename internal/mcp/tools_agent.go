package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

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
		Name:        "corpit_list_departments",
		Description: "List the departments in this corp. Returns department_type (a stable key), name and description. Call this first, then pass department_type to corpit_list_colleagues to see the people in one department. Read-only.",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		depts, err := s.engine.OrgManager.ListDepts(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(depts))
		for _, d := range depts {
			out = append(out, map[string]any{
				"department_type": d.ID,
				"name":            d.Name,
				"description":     d.Description,
				"head_agent_id":   d.HeadAgentID,
			})
		}
		return map[string]any{"departments": out, "total": len(out)}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_list_colleagues",
		Description: "List the agents in ONE department with role, level, department, manager, status and granted capabilities. Pass department_type from corpit_list_departments; an exact department name also works. Read-only, and never returns the whole corp.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"department_type": map[string]any{"type": "string", "description": "Department type (ID) from corpit_list_departments. An exact department name is also accepted."},
			},
			"required": []string{"department_type"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		raw, _ := args["department_type"].(string)
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return nil, fmt.Errorf("department_type is required: call corpit_list_departments first")
		}
		dept, err := s.resolveDepartmentType(ctx, raw)
		if err != nil {
			return nil, err
		}
		agents, err := s.engine.OrgManager.ListAgentsByDept(ctx, dept.ID)
		if err != nil {
			return nil, err
		}
		names := s.managerNames(ctx, agents)
		out := make([]map[string]any, 0, len(agents))
		for _, a := range agents {
			out = append(out, s.rosterEntry(ctx, a, names))
		}
		return map[string]any{
			"department_type": dept.ID,
			"department":      dept.Name,
			"agents":          out,
			"total":           len(out),
		}, nil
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

// resolveDepartmentType matches a department_type (ID) or an exact department
// name. Resolution stays inside ListDepts, which is corp-scoped, so an agent
// cannot read another corp's roster by guessing a department ID.
func (s *Server) resolveDepartmentType(ctx context.Context, raw string) (*repository.Department, error) {
	depts, err := s.engine.OrgManager.ListDepts(ctx)
	if err != nil {
		return nil, err
	}
	var byID, byName *repository.Department
	nameMatches := 0
	for _, d := range depts {
		if d.ID == raw {
			byID = d
		}
		if strings.EqualFold(d.Name, raw) {
			byName = d
			nameMatches++
		}
	}
	if byID != nil {
		return byID, nil
	}
	if nameMatches > 1 {
		return nil, fmt.Errorf("department name %q is ambiguous; use department_type from corpit_list_departments", raw)
	}
	if byName != nil {
		return byName, nil
	}
	return nil, fmt.Errorf("unknown department_type %q: call corpit_list_departments", raw)
}

// managerNames resolves only the manager IDs referenced by this department's
// rows. A full-corp ListAgents scan here would undo the department scoping.
func (s *Server) managerNames(ctx context.Context, agents []*repository.Agent) map[string]string {
	names := make(map[string]string)
	for _, a := range agents {
		if a.ReportsTo == "" {
			continue
		}
		if _, ok := names[a.ReportsTo]; ok {
			continue
		}
		m, err := s.engine.OrgManager.GetAgent(ctx, a.ReportsTo)
		if err == nil && m != nil {
			names[a.ReportsTo] = m.Name
		}
	}
	return names
}
