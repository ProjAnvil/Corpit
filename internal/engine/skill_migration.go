package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// syncSkillRegistry is the top-level entry point called from StartWithCorpID
// (DSN_33 §8, dev-phase simplified model). On every boot it performs a full,
// idempotent sync of the skill registry:
//
//  1. Scan sources (per-agent workspace skills/*.md + external
//     ~/.claude/skills/) and upsert the skills table. Workspace private files
//     are KEPT in place as the content source — file_path points at them and
//     corpit_skill_view reads on demand (DSN_33 §8 simplified: source files are
//     never deleted or moved).
//  2. Delete every agent_skills row whose granted_by is system or the legacy
//     migration value, so the grants are rebuilt from scratch. Runtime manual
//     grants (granted_by=<agentID>, produced by corpit_grant_skill /
//     promote_skill) are preserved.
//  3. Re-authorize each agent for the skills it owns as a source
//     (granted_by='system'), without any content-hash comparison — every
//     agent's source skill is granted unconditionally.
//
// Errors are logged but never abort engine startup: a failed sync degrades to
// an empty skill layer rather than refusing to boot. This replaces the former
// production-grade backup/marker/migration-conflict design (§8.1-8.5), which is
// unnecessary in the dev phase where corp data is disposable.
func (e *Engine) syncSkillRegistry(ctx context.Context, corpID string) {
	syncLogger := slog.With("component", "skill_sync")

	if e.SkillRegistry == nil {
		syncLogger.Warn("skill registry not initialized; skipping skill sync")
		return
	}

	// 1. Sync sources → upsert skills table.
	if err := e.SkillRegistry.Sync(ctx, corpID); err != nil {
		syncLogger.Warn("skill registry sync failed",
			"corp_id", corpID, "error", err)
		return
	}

	// 2. Clear old system/migration grants. Runtime manual grants
	// (granted_by=<agentID>) are preserved.
	for _, grantedBy := range []string{"system", "migration"} {
		if err := e.skillRegistryRepo.DeleteGrantsByGrantedBy(ctx, grantedBy); err != nil {
			syncLogger.Warn("clear skill grants failed",
				"corp_id", corpID, "granted_by", grantedBy, "error", err)
			return
		}
	}

	// 3. Re-authorize every agent for its source skills.
	agents, err := e.OrgManager.ListAgents(ctx)
	if err != nil {
		syncLogger.Warn("list agents for skill authorization failed",
			"corp_id", corpID, "error", err)
		return
	}

	for _, ag := range agents {
		e.authorizeAgentSourceSkills(ctx, ag, syncLogger)
	}

	// 4. Role-template default skills: grant every agent the skills its role
	// template declares, as pinned non-detachable rows (DSN_39 §5.2).
	e.applyRoleDefaultSkills(ctx, agents, syncLogger)

	syncLogger.Info("skill registry sync complete",
		"corp_id", corpID, "agents", len(agents))
}

// applyRoleDefaultSkills grants each agent the default skills declared by the
// role template matching its Role (DisplayName == Role, the same convention
// CreateAgent uses for MaxCount enforcement). Grants are pinned
// (granted_by='builtin') and idempotent; an existing explicit row always wins
// untouched, so a manual user attach is never upgraded into a locked default.
// Bundled skills must already be registered (Sync step 3 runs before this).
// Individual failures are logged and skipped, matching sync's philosophy.
func (e *Engine) applyRoleDefaultSkills(
	ctx context.Context, agents []*repository.Agent, logger *slog.Logger,
) {
	templates, err := e.CorpManager.ListRoleTemplates(ctx, e.corpID)
	if err != nil {
		logger.Warn("list role templates for default skills failed", "error", err)
		return
	}
	byRole := make(map[string]*repository.RoleTemplate, len(templates))
	for _, t := range templates {
		byRole[t.DisplayName] = t
	}

	for _, ag := range agents {
		tmpl, ok := byRole[ag.Role]
		if !ok || tmpl.Skills == "" {
			continue
		}
		var names []string
		if err := json.Unmarshal([]byte(tmpl.Skills), &names); err != nil {
			logger.Warn("parse role template skills JSON failed",
				"agent", ag.Name, "template", tmpl.Name, "error", err)
			continue
		}
		for _, name := range names {
			skill, err := e.skillRegistryRepo.GetSkillByName(ctx, name)
			if err != nil {
				logger.Warn("role default skill missing from registry",
					"agent", ag.Name, "skill", name, "error", err)
				continue
			}
			if err := e.skillRegistryRepo.GrantAgentSkillPinned(ctx, ag.ID, skill.ID, "builtin"); err != nil {
				logger.Warn("grant role default skill failed",
					"agent", ag.Name, "skill", name, "error", err)
			}
		}
	}
}

// ReauthorizeAgentSkills re-syncs the skill registry and rebuilds a single
// agent's system (granted_by='system') skill grants from its latest config, so
// that binding or unbinding external skills (or changing workspace skills)
// takes effect immediately without a corp restart.
//
// It mirrors the per-agent slice of syncSkillRegistry:
//  1. Sync sources to register any newly discovered skills (insurance for
//     ~/.claude/skills/ additions).
//  2. Delete only THIS agent's system grants — runtime manual grants
//     (granted_by=<agentID>, produced by corpit_grant_skill / promote_skill)
//     are preserved, and every other agent is left untouched.
//  3. Re-authorize from the agent's current config via
//     authorizeAgentSourceSkills (workspace skills + external_skills).
//
// Individual skill grant failures are logged (not returned), matching
// syncSkillRegistry's non-blocking philosophy. A returned error means the sync,
// grant cleanup, or agent lookup failed; the caller should log it and fall back
// to the next startup syncSkillRegistry.
// Deprecated: DSN_47 §5.3.4 — retained for internal migration use only; do not call from request handlers.
func (e *Engine) ReauthorizeAgentSkills(ctx context.Context, agentID string) error {
	if e.SkillRegistry == nil {
		return fmt.Errorf("skill registry not initialized")
	}
	logger := slog.With("component", "skill_reauthorize", "agent", agentID)

	// Fetch the agent record first so a lookup failure leaves grants untouched
	// (never clear-then-fail).
	ag, err := e.OrgManager.GetAgent(ctx, agentID)
	if err != nil {
		return fmt.Errorf("reauthorize agent skills: get agent %s: %w", agentID, err)
	}

	// 1. Sync to register any newly discovered external/workspace skills.
	if err := e.SkillRegistry.Sync(ctx, e.corpID); err != nil {
		return fmt.Errorf("reauthorize agent skills: sync: %w", err)
	}

	// 2. Clear this agent's old system grants only; manual grants survive.
	if err := e.skillRegistryRepo.DeleteGrantsByAgentAndGrantedBy(ctx, agentID, "system"); err != nil {
		return fmt.Errorf("reauthorize agent skills: clear system grants: %w", err)
	}

	// 3. Re-authorize from the agent's latest config.
	e.authorizeAgentSourceSkills(ctx, ag, logger)
	logger.Info("agent skill grants re-authorized")
	return nil
}

// authorizeAgentSourceSkills grants the agent access (granted_by='system') to
// every skill it contributes as a source: workspace skills/*.md files plus the
// external skills listed in its config. This is a full re-grant with no
// content-hash comparison — each source skill is authorized unconditionally
// (DSN_33 §8 simplified model). GrantAgentSkill is idempotent (INSERT OR
// IGNORE), so re-granting an already-granted skill is a no-op.
func (e *Engine) authorizeAgentSourceSkills(
	ctx context.Context, ag *repository.Agent, logger *slog.Logger,
) {
	// Workspace skills.
	if ag.WorkspaceDir != "" {
		skillFiles, err := e.WorkspaceManager.LoadSkills(ag.WorkspaceDir)
		if err != nil {
			logger.Warn("load workspace skills for authorization failed",
				"agent", ag.Name, "error", err)
		} else {
			for _, sf := range skillFiles {
				if err := e.grantSourceSkill(ctx, ag.ID, sf.Name); err != nil {
					logger.Warn("grant workspace skill failed",
						"agent", ag.Name, "skill", sf.Name, "error", err)
				}
			}
		}
	}

	// External skills configured for this agent.
	if len(ag.Config) > 0 && e.ExternalSkillScanner != nil {
		extSkills := parseExternalSkillNames(ag.Config)
		for _, skillName := range extSkills {
			if err := e.grantSourceSkill(ctx, ag.ID, skillName); err != nil {
				logger.Warn("grant external skill failed",
					"agent", ag.Name, "skill", skillName, "error", err)
			}
		}
	}
}

// grantSourceSkill looks up a skill by name and grants the agent access with
// granted_by='system'. No content-hash comparison is performed: in the
// dev-phase simplified model (DSN_33 §8) every agent's source skill is
// authorized unconditionally.
func (e *Engine) grantSourceSkill(ctx context.Context, agentID, skillName string) error {
	skill, err := e.skillRegistryRepo.GetSkillByName(ctx, skillName)
	if err != nil {
		return fmt.Errorf("skill %q not found in registry: %w", skillName, err)
	}
	return e.skillRegistryRepo.GrantAgentSkill(ctx, agentID, skill.ID, "system")
}

// parseExternalSkillNames extracts the external_skills list from an agent's
// config JSON blob. Returns nil if the config is empty or unparseable.
func parseExternalSkillNames(configJSON string) []string {
	if configJSON == "" {
		return nil
	}
	var raw struct {
		ExternalSkills []string `json:"external_skills"`
	}
	if err := json.Unmarshal([]byte(configJSON), &raw); err != nil {
		return nil
	}
	return raw.ExternalSkills
}
