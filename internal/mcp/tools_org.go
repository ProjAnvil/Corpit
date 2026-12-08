package mcp

import (
	"context"
	"fmt"
)

// registerOrgTools registers the org-structure read surface.
//
// corpit_org_tree exists because an agent's own prompt only carries its slice of
// the org (manager, direct reports, chain). When it needs the whole shape — to
// find who owns a topic, or to check whether a request belongs to another
// department — it must be able to look it up instead of guessing or doing the
// work itself.
func (s *Server) registerOrgTools() {
	s.tools.Register(ToolSchema{
		Name: "corpit_org_tree",
		Description: "Show the corporate org tree: every agent with role and level, plus your own position — your manager, your direct reports, and your chain of command. " +
			"Use it to decide who to delegate to, or to check where a topic belongs. Read-only.",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}, s.handleOrgTree)
}

// handleOrgTree implements corpit_org_tree.
func (s *Server) handleOrgTree(ctx context.Context, session *Session, _ map[string]any) (any, error) {
	if s.engine == nil {
		return nil, fmt.Errorf("engine not initialized")
	}
	view, err := s.engine.OrgTreeFor(ctx, session.AgentID)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"agent_id":       view.AgentID,
		"name":           view.Name,
		"role":           view.Role,
		"level":          view.Level,
		"manager":        view.Manager,
		"direct_reports": view.DirectReports,
		"chain":          view.Chain,
		"tree":           view.Tree,
	}, nil
}
