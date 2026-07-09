package mcp

import (
	"context"
	"fmt"

	"github.com/ProjAnvil/Corpit/internal/agent"
)

// registerSkillTools registers the four DSN_33 skill tools that implement
// progressive disclosure (corpit_skills_list / corpit_skill_view) and
// multi-agent authorization distribution (corpit_grant_skill /
// corpit_promote_skill).
//
// Layering note (DSN_33 §7): SkillRegistry.Grant and SkillRegistry.Promote
// already enforce PermissionManager.Check + org-hierarchy scope internally
// (defense-in-depth from Batch 1). The tool layer therefore does NOT repeat
// those checks — it only performs the IsGranted(caller) precondition for
// grant (so the caller gets a clear "you do not have this skill" message
// before the deeper permission/scope logic runs). Re-checking at the tool
// layer would split the authorization logic across two places and risk
// divergence.
func (s *Server) registerSkillTools() {
	s.registerSkillsList()
	s.registerSkillView()
	s.registerGrantSkill()
	s.registerPromoteSkill()
}

// registerSkillsList registers corpit_skills_list — the Level 0 discovery
// tool. Returns only name + description for each skill the agent is
// authorized to use. Content is intentionally excluded (served on demand by
// corpit_skill_view).
func (s *Server) registerSkillsList() {
	s.tools.Register(ToolSchema{
		Name:        "corpit_skills_list",
		Description: "List all skills available to you (name + short description only). Call corpit_skill_view to load full instructions for a specific skill when your current task needs it.",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		if s.engine == nil || s.engine.SkillRegistry == nil {
			return nil, fmt.Errorf("skill registry not initialized")
		}
		approved, err := s.engine.SkillRegistry.ListGranted(ctx, sess.AgentID)
		if err != nil {
			return nil, fmt.Errorf("list granted skills: %w", err)
		}
		out := make([]map[string]any, 0, len(approved))
		for _, sk := range approved {
			out = append(out, map[string]any{
				"name":        sk.Name,
				"description": sk.Description,
			})
		}
		return map[string]any{"skills": out}, nil
	})
}

// registerSkillView registers corpit_skill_view — the Level 1/2 activation
// and execution tool. Level 1 (path empty) returns the skill's main content.
// Level 2 (path set) returns a bundled reference/script/asset file. Path
// traversal is rejected inside SkillRegistry.ReadContent.
func (s *Server) registerSkillView() {
	s.tools.Register(ToolSchema{
		Name:        "corpit_skill_view",
		Description: "Load the full instructions of a skill you have access to. Optionally pass a sub-path to read a specific reference/script/asset file bundled with the skill.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]any{
					"type":        "string",
					"description": "Skill name, as returned by corpit_skills_list",
				},
				"path": map[string]any{
					"type":        "string",
					"description": "Optional relative path to a bundled reference/script/asset file (Level 2). Omit to get the skill's main SKILL.md content (Level 1).",
				},
			},
			"required": []string{"name"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		if s.engine == nil || s.engine.SkillRegistry == nil {
			return nil, fmt.Errorf("skill registry not initialized")
		}
		name, _ := args["name"].(string)
		if name == "" {
			return nil, fmt.Errorf("name is required")
		}
		subPath, _ := args["path"].(string)

		// Authorization check: the caller must have the skill granted.
		granted, err := s.engine.SkillRegistry.IsGranted(ctx, sess.AgentID, name)
		if err != nil {
			return nil, fmt.Errorf("check skill authorization: %w", err)
		}
		if !granted {
			return nil, fmt.Errorf("skill not found or not authorized: %s", name)
		}

		content, err := s.engine.SkillRegistry.ReadContent(ctx, name, subPath)
		if err != nil {
			return nil, err
		}
		return map[string]any{"name": name, "content": content}, nil
	})
}

// registerGrantSkill registers corpit_grant_skill — grants a skill the caller
// already holds to a colleague. The IsGranted(caller) precondition is checked
// at the tool layer for a clear error message; Grant then re-checks
// ownership + PermissionManager.Check + scope internally.
func (s *Server) registerGrantSkill() {
	s.tools.Register(ToolSchema{
		Name:        "corpit_grant_skill",
		Description: "Grant a skill you have to a colleague. You can only grant skills you yourself currently have access to.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"skill_name": map[string]any{
					"type":        "string",
					"description": "Name of the skill to grant (must be one you currently have)",
				},
				"target_agent_id": map[string]any{
					"type":        "string",
					"description": "Agent ID of the colleague to grant the skill to",
				},
			},
			"required": []string{"skill_name", "target_agent_id"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		if s.engine == nil || s.engine.SkillRegistry == nil {
			return nil, fmt.Errorf("skill registry not initialized")
		}
		skillName, _ := args["skill_name"].(string)
		if skillName == "" {
			return nil, fmt.Errorf("skill_name is required")
		}
		targetID, _ := args["target_agent_id"].(string)
		if targetID == "" {
			return nil, fmt.Errorf("target_agent_id is required")
		}

		// Precondition: the caller must themselves hold the skill.
		granted, err := s.engine.SkillRegistry.IsGranted(ctx, sess.AgentID, skillName)
		if err != nil {
			return nil, fmt.Errorf("check caller skill ownership: %w", err)
		}
		if !granted {
			return nil, fmt.Errorf("you do not have access to skill %q, cannot grant it", skillName)
		}

		// Grant internally checks: skill exists, caller ownership (again),
		// PermissionManager.Check(ResourceSkill, ActionAssign), and scope.
		if err := s.engine.SkillRegistry.Grant(ctx, targetID, skillName, sess.AgentID); err != nil {
			return nil, err
		}
		return map[string]any{
			"granted":         true,
			"skill_name":      skillName,
			"target_agent_id": targetID,
			"granted_by":      sess.AgentID,
		}, nil
	})
}

// registerPromoteSkill registers corpit_promote_skill — elevates a skill to a
// role default so all agents at the given OrgLevel receive it. Promote
// internally checks PermissionManager.Check(ResourceSkill, ActionUpdate) and
// scope; the tool layer does not duplicate those checks.
func (s *Server) registerPromoteSkill() {
	s.tools.Register(ToolSchema{
		Name:        "corpit_promote_skill",
		Description: "Promote a registered skill to a role default so all agents at the given org level receive it. Requires VP or CEO permission by default.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"skill_name": map[string]any{
					"type":        "string",
					"description": "Name of the registered skill to promote",
				},
				"org_level": map[string]any{
					"type":        "string",
					"description": "Org level to set as default recipient: CEO, VP, Manager, or IC",
					"enum":        []string{"CEO", "VP", "Manager", "IC"},
				},
			},
			"required": []string{"skill_name", "org_level"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		if s.engine == nil || s.engine.SkillRegistry == nil {
			return nil, fmt.Errorf("skill registry not initialized")
		}
		skillName, _ := args["skill_name"].(string)
		if skillName == "" {
			return nil, fmt.Errorf("skill_name is required")
		}
		orgLevelStr, _ := args["org_level"].(string)
		orgLevel, ok := parseOrgLevel(orgLevelStr)
		if !ok {
			return nil, fmt.Errorf("invalid org_level %q: must be one of CEO, VP, Manager, IC", orgLevelStr)
		}

		// Promote internally checks: skill exists, PermissionManager.Check
		// (ResourceSkill, ActionUpdate), and scope (CEO: any level; VP:
		// Manager/IC only; Manager/IC: denied by default matrix).
		if err := s.engine.SkillRegistry.Promote(ctx, skillName, orgLevel, sess.AgentID); err != nil {
			return nil, err
		}
		return map[string]any{
			"promoted":    true,
			"skill_name":  skillName,
			"org_level":   orgLevelStr,
			"promoted_by": sess.AgentID,
		}, nil
	})
}

// parseOrgLevel converts a string to agent.OrgLevel, returning ok=false for
// unrecognized values. Used by corpit_promote_skill to validate the org_level
// argument before forwarding it to SkillRegistry.Promote.
func parseOrgLevel(s string) (agent.OrgLevel, bool) {
	switch s {
	case "CEO":
		return agent.LevelCEO, true
	case "VP":
		return agent.LevelVP, true
	case "Manager":
		return agent.LevelManager, true
	case "IC":
		return agent.LevelIC, true
	default:
		return "", false
	}
}
