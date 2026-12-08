package engine

import (
	"context"
	"fmt"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// org_reporting.go owns the org-tree read path: the prompt layer injected at
// boot and the corpit_org_tree tool call both go through ReportingLineFor, so
// what an agent reads at boot and what it can query later never disagree.

// ReportingLineFor resolves an agent's position in the org tree: manager,
// direct reports, full chain of command and department purpose.
//
// Every lookup is best-effort: a missing manager or department yields an empty
// field rather than a failed boot. A broken tree must not stop an agent from
// working — but it is visible in the prompt as "None", which is itself the
// signal an operator needs.
func (e *Engine) ReportingLineFor(ctx context.Context, agentID string) (*agent.ReportingLine, error) {
	if e.OrgManager == nil {
		return nil, fmt.Errorf("org manager not initialized")
	}
	self, err := e.OrgManager.GetAgent(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("load agent %s: %w", agentID, err)
	}

	line := &agent.ReportingLine{}

	if self.DeptID != "" {
		if dept, err := e.OrgManager.GetDept(ctx, self.DeptID); err == nil && dept != nil {
			line.DeptDescription = dept.Description
		}
	}

	// Chain is nearest-first and includes the agent itself at [0]; the manager
	// is [1]. Stop at the top instead of inventing a self-referential edge.
	if chain, err := e.OrgManager.GetReportingChain(ctx, agentID); err == nil {
		for i, ag := range chain {
			if i == 0 {
				continue // self
			}
			info := toColleagueInfo(ag)
			line.Chain = append(line.Chain, info)
		}
		if len(line.Chain) > 0 {
			mgr := line.Chain[0]
			line.Manager = &mgr
		}
	}

	if subs, err := e.OrgManager.GetSubordinates(ctx, agentID); err == nil {
		for _, ag := range subs {
			line.DirectReports = append(line.DirectReports, toColleagueInfo(ag))
		}
	}

	return line, nil
}

// toColleagueInfo flattens an agent row into the prompt-facing identity type.
func toColleagueInfo(ag *repository.Agent) agent.ColleagueInfo {
	return agent.ColleagueInfo{
		Name:       ag.Name,
		Role:       ag.Role,
		Department: ag.DeptID,
		Level:      agent.OrgLevel(ag.Level),
	}
}

// OrgTreeView is the payload of the corpit_org_tree tool: the agent's own
// position plus the rendered corporate tree. Both are returned because the
// useful question is never "what is the tree" alone — it is "where am I in it,
// and who can I delegate to".
type OrgTreeView struct {
	AgentID       string   `json:"agent_id"`
	Name          string   `json:"name"`
	Role          string   `json:"role"`
	Level         string   `json:"level"`
	Manager       string   `json:"manager,omitempty"`
	DirectReports []string `json:"direct_reports,omitempty"`
	Chain         []string `json:"chain,omitempty"`
	Tree          string   `json:"tree"`
}

// OrgTreeFor builds the corpit_org_tree response for one agent.
func (e *Engine) OrgTreeFor(ctx context.Context, agentID string) (*OrgTreeView, error) {
	self, err := e.OrgManager.GetAgent(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("load agent %s: %w", agentID, err)
	}
	line, err := e.ReportingLineFor(ctx, agentID)
	if err != nil {
		return nil, err
	}
	nodes, err := e.OrgManager.BuildOrgTree(ctx)
	if err != nil {
		return nil, fmt.Errorf("build org tree: %w", err)
	}

	view := &OrgTreeView{
		AgentID: agentID,
		Name:    self.Name,
		Role:    self.Role,
		Level:   self.Level,
		Tree:    strings.TrimRight(RenderOrgTree(nodes, ""), "\n"),
	}
	if line.Manager != nil {
		view.Manager = fmt.Sprintf("%s (%s, %s)", line.Manager.Name, line.Manager.Role, line.Manager.Level)
	}
	for _, d := range line.DirectReports {
		view.DirectReports = append(view.DirectReports, fmt.Sprintf("%s (%s, %s)", d.Name, d.Role, d.Level))
	}
	for _, c := range line.Chain {
		view.Chain = append(view.Chain, c.Name)
	}
	return view, nil
}
