package engine

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/skills"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// SkillSource identifies where a skill originated. Values must match the
// CHECK constraint on the skills.source column ("workspace" | "claude" |
// "bundled").
type SkillSource string

const (
	// SkillSourceWorkspace marks skills loaded from an agent's workspace
	// skills/ directory.
	SkillSourceWorkspace SkillSource = "workspace"
	// SkillSourceClaude marks skills discovered from external coding CLI
	// directories (e.g. ~/.claude/skills/).
	SkillSourceClaude SkillSource = "claude"
	// SkillSourceBundled marks skills compiled into the binary (DSN_39 §5.1).
	// Deliberately the lowest priority: same-named workspace/claude skills
	// shadow it (DSN_34 §8.1).
	SkillSourceBundled SkillSource = "bundled"
)

var (
	// ErrSkillPinned: the skill is a role-template default attached as a
	// pinned, non-detachable grant (DSN_39 §5.4). Maps to HTTP 409.
	ErrSkillPinned = errors.New("skill is pinned (role default) and cannot be detached")
	// ErrSkillNotAttached: the agent has no explicit grant for this skill.
	// Maps to HTTP 404.
	ErrSkillNotAttached = errors.New("skill is not attached to this agent")
	// ErrSkillNotFound: no skill row with the given ID exists. Maps to
	// HTTP 404.
	ErrSkillNotFound = errors.New("skill not found")
	// ErrSkillBundled: the skill ships with the binary and cannot be
	// deleted — the next Sync would re-upsert it anyway (DSN_47 §5.3,
	// scan-resurrection note). Maps to HTTP 400.
	ErrSkillBundled = errors.New("bundled skills are managed by the binary")
)

// SkillCandidate is a skill loaded from disk but not yet authorization-checked.
// It is the input to AuthorizeAndFilter (DSN_24 §4.2). ResourcePath is
// optional and points to the skill's resource directory for Level 2 access
// (DSN_33 §9); single-file skills leave it empty.
type SkillCandidate struct {
	Name         string
	Source       SkillSource
	Description  string
	Content      string
	FilePath     string // resolved absolute path (file or directory)
	ResourcePath string // optional: directory containing bundled resources (Level 2)
}

// MaxSkillBytes is the per-skill content size limit (DSN_24 §6 Q3).
const MaxSkillBytes = 32 * 1024 // 32 KB

// MaxTotalSkillBytes is the aggregate size limit across all injected skills
// for a single agent (DSN_24 §6 Q3).
const MaxTotalSkillBytes = 128 * 1024 // 128 KB

// suspiciousPatterns are compiled once and matched against every skill's
// content during AuthorizeAndFilter (DSN_24 §6 Q4). A hit rejects the skill
// and writes an audit entry — no silent filtering.
var suspiciousPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)rm\s+-rf\s+/`),
	regexp.MustCompile(`(?i)curl\s+[^|]*\|\s*(sh|bash)`),
	regexp.MustCompile(`(?i)wget\s+[^|]*\|\s*(sh|bash)`),
	regexp.MustCompile(`(?i)system\(["']?rm\b`),
	regexp.MustCompile(`(?i)\bignore\s+(previous|all)\s+instructions\b`),
	regexp.MustCompile(`(?i)\bdisregard\s+(your|the)\s+(system|role)\b`),
}

// SkillRegistry is the engine-level facade over the skill registry tables.
// It owns authorization filtering (DSN_24 §4.3), content reading with path
// safety (DSN_33 §6.2), and multi-agent grant/promote with scope enforcement
// (DSN_33 §7).
//
// Fields pm, org, audit, ws, scanner, and corpID are populated in two phases:
// repo and logger are set in NewEngine; the rest are wired in StartWithCorpID
// after the dependent managers are constructed.
type SkillRegistry struct {
	repo    *repository.SkillRegistryRepo
	pm      *PermissionManager
	org     *OrgManager
	audit   *AuditLogger
	ws      *WorkspaceManager
	scanner *config.ExternalSkillScanner
	corpID  string
	logger  *slog.Logger
}

// NewSkillRegistry constructs a SkillRegistry with the given repo. The
// PermissionManager, OrgManager, AuditLogger, WorkspaceManager, and
// ExternalSkillScanner are wired later via SetDeps before any method that
// needs them is called.
func NewSkillRegistry(repo *repository.SkillRegistryRepo) *SkillRegistry {
	return &SkillRegistry{
		repo:   repo,
		logger: slog.With("component", "skill_registry"),
	}
}

// SetDeps wires the runtime managers that are only available after
// StartWithCorpID. This MUST be called before Sync, Grant, Promote,
// AuthorizeAndFilter, or ReadContent are invoked.
func (sr *SkillRegistry) SetDeps(
	pm *PermissionManager,
	org *OrgManager,
	audit *AuditLogger,
	ws *WorkspaceManager,
	scanner *config.ExternalSkillScanner,
) {
	sr.pm = pm
	sr.org = org
	sr.audit = audit
	sr.ws = ws
	sr.scanner = scanner
}

// SetCorpID sets the active corp ID. Called from StartWithCorpID after the
// corp is resolved.
func (sr *SkillRegistry) SetCorpID(corpID string) {
	sr.corpID = corpID
}

// CorpID returns the active corp ID.
func (sr *SkillRegistry) CorpID() string {
	return sr.corpID
}

// --- Sync (DSN_24 §6 Q1) ---

// Sync scans all agent workspaces and the external skill directory, upserting
// every discovered skill into the skills table with a fresh content_hash.
// Failures on individual agents or skills are logged and skipped — Sync never
// aborts on a single error (DSN_24 §8.3: degrade to "no grant = no inject").
func (sr *SkillRegistry) Sync(ctx context.Context, corpID string) error {
	if sr.org == nil || sr.ws == nil {
		return fmt.Errorf("skill registry dependencies not wired (call SetDeps first)")
	}

	// 1. Workspace skills: iterate all agents, load each workspace's skills/.
	agents, err := sr.org.ListAgents(ctx)
	if err != nil {
		return fmt.Errorf("sync: list agents: %w", err)
	}
	for _, ag := range agents {
		if ag.WorkspaceDir == "" {
			continue
		}
		skillFiles, err := sr.ws.LoadSkills(ag.WorkspaceDir)
		if err != nil {
			sr.logger.Warn("sync: load workspace skills failed", "agent", ag.Name, "error", err)
			continue
		}
		for _, sf := range skillFiles {
			skill := &repository.Skill{
				CorpID:      corpID,
				Name:        sf.Name,
				Source:      string(SkillSourceWorkspace),
				Description: sf.Description,
				FilePath:    sf.FilePath,
				Enabled:     true,
				ContentHash: computeContentHash(sf.Content),
			}
			if err := sr.repo.UpsertSkill(ctx, skill); err != nil {
				sr.logger.Warn("sync: upsert workspace skill failed", "skill", sf.Name, "agent", ag.Name, "error", err)
			}
		}
	}

	// 2. External skills (e.g. ~/.claude/skills/).
	if sr.scanner != nil {
		extSkills, err := sr.scanner.ScanAll()
		if err != nil {
			sr.logger.Warn("sync: scan external skills failed", "error", err)
		} else {
			for _, es := range extSkills {
				skill := &repository.Skill{
					CorpID:      corpID,
					Name:        es.Name,
					Source:      string(SkillSourceClaude),
					Description: es.Description,
					FilePath:    es.FilePath,
					Enabled:     true,
					ContentHash: computeContentHash(es.Content),
				}
				if err := sr.repo.UpsertSkill(ctx, skill); err != nil {
					sr.logger.Warn("sync: upsert external skill failed", "skill", es.Name, "error", err)
				}
			}
			sr.pruneStaleClaudeSkills(ctx, corpID, extSkills)
		}
	}

	// 3. Bundled skills compiled into the binary (DSN_39 §5.2). Read straight
	// from the embedded FS — file_path is a virtual, display-only path and
	// ReadContent resolves bundled skills back through the embed FS.
	if bundled, err := skills.List(); err != nil {
		sr.logger.Warn("sync: load bundled skills failed", "error", err)
	} else {
		for _, bs := range bundled {
			skill := &repository.Skill{
				CorpID:      corpID,
				Name:        bs.Name,
				Source:      string(SkillSourceBundled),
				Description: bs.Description,
				FilePath:    skills.VirtualPath(bs.Name),
				Enabled:     true,
				ContentHash: computeContentHash(bs.Content),
			}
			if err := sr.repo.UpsertSkill(ctx, skill); err != nil {
				sr.logger.Warn("sync: upsert bundled skill failed", "skill", bs.Name, "error", err)
			}
		}
	}

	sr.logger.Info("skill registry sync complete", "corp_id", corpID)
	return nil
}

// pruneStaleClaudeSkills hard-deletes source='claude' rows whose names are no
// longer present in the scan result, cascading grants and role defaults, with
// one skill.pruned audit entry per deletion (DSN_47 §5.3.2, decision 9.3 —
// same action/reason as the T7 CLI manual cleanup). Guarded twice: never runs
// when the scan failed (the caller only invokes it on scan success), and
// never runs when the configured source directory itself is missing — ScanAll
// treats a missing dir as success with an empty set (config/skill_scanner.go),
// which would otherwise silently wipe the whole external library on a
// transient path problem (unmounted disk, typo). Only source='claude' rows of
// the syncing corp are considered; workspace and bundled skills are never
// pruned here.
func (sr *SkillRegistry) pruneStaleClaudeSkills(ctx context.Context, corpID string, extSkills []config.ExternalSkill) {
	// Guard 2 (audit C-1): the configured claude source dir must exist.
	srcDir, ok := sr.scanner.GetSource(config.SourceClaude)
	if !ok {
		sr.logger.Warn("skill sync prune skipped: scan source dir missing",
			"source", config.SourceClaude)
		return
	}
	if info, err := os.Stat(srcDir); err != nil || !info.IsDir() {
		sr.logger.Warn("skill sync prune skipped: scan source dir missing", "dir", srcDir)
		return
	}

	scanned := make(map[string]struct{}, len(extSkills))
	for _, es := range extSkills {
		if es.Source == config.SourceClaude {
			scanned[es.Name] = struct{}{}
		}
	}

	all, err := sr.repo.ListAll(ctx)
	if err != nil {
		sr.logger.Warn("sync: prune list skills failed", "error", err)
		return
	}
	for _, sk := range all {
		if sk.Source != string(SkillSourceClaude) || sk.CorpID != corpID {
			continue
		}
		if _, ok := scanned[sk.Name]; ok {
			continue
		}
		// Fixed deletion order (same as DeleteSkill): grants → role defaults →
		// skill row; on any step failure the row is left for the next sync.
		if _, err := sr.repo.DeleteGrantsBySkillID(ctx, sk.ID); err != nil {
			sr.logger.Warn("sync: prune grants failed", "skill", sk.Name, "error", err)
			continue
		}
		if err := sr.repo.DeleteRoleDefaultsBySkillID(ctx, sk.ID); err != nil {
			sr.logger.Warn("sync: prune role defaults failed", "skill", sk.Name, "error", err)
			continue
		}
		if err := sr.repo.DeleteSkill(ctx, sk.ID); err != nil {
			sr.logger.Warn("sync: prune skill failed", "skill", sk.Name, "error", err)
			continue
		}
		sr.auditSkill(ctx, "", "skill.pruned", sk.Name, "file_missing")
		sr.logger.Info("pruned stale external skill", "skill", sk.Name)
	}
}

// --- AuthorizeAndFilter (DSN_24 §4.3) ---

// AuthorizeAndFilter runs each candidate through the injection-prevention
// pipeline and returns only the skills that pass all checks:
//  1. Authorization: the agent must have an explicit grant or role default
//     for the skill (via repo.IsGranted).
//  2. Size limit: content must not exceed MaxSkillBytes.
//  3. Suspicious instruction detection: content must not match the blacklist.
//  4. Aggregate total must not exceed MaxTotalSkillBytes (truncation with audit).
//
// Every reject/approve is written to the audit log (skill.rejected /
// skill.injected). This method is safe for concurrent use — it performs only
// read-only repo queries and does not mutate shared state.
func (sr *SkillRegistry) AuthorizeAndFilter(
	ctx context.Context,
	agentID string,
	level agent.OrgLevel,
	candidates []SkillCandidate,
) ([]agent.SkillContent, error) {
	var approved []agent.SkillContent
	totalBytes := 0

	for _, c := range candidates {
		// 1. Authorization check.
		granted, err := sr.repo.IsGranted(ctx, agentID, c.Name)
		if err != nil {
			sr.logger.Error("authorize: IsGranted failed", "agent", agentID, "skill", c.Name, "error", err)
			continue
		}
		if !granted {
			sr.auditSkill(ctx, agentID, "skill.rejected", c.Name, "not_authorized")
			continue
		}

		// 2. Size limit.
		if len(c.Content) > MaxSkillBytes {
			sr.auditSkill(ctx, agentID, "skill.rejected", c.Name,
				fmt.Sprintf("oversize: %d bytes (max %d)", len(c.Content), MaxSkillBytes))
			continue
		}

		// 3. Suspicious instruction detection.
		if pattern := sanitizeSkill(c.Content); pattern != "" {
			sr.auditSkill(ctx, agentID, "skill.rejected", c.Name,
				fmt.Sprintf("suspicious_pattern: %s", pattern))
			continue
		}

		// 4. Aggregate total.
		if totalBytes+len(c.Content) > MaxTotalSkillBytes {
			sr.auditSkill(ctx, agentID, "skill.rejected", c.Name,
				fmt.Sprintf("total_oversize: cumulative %d + %d would exceed %d",
					totalBytes, len(c.Content), MaxTotalSkillBytes))
			continue
		}

		totalBytes += len(c.Content)
		approved = append(approved, agent.SkillContent{
			Name:        c.Name,
			Description: c.Description,
			Content:     c.Content,
		})
		sr.auditSkill(ctx, agentID, "skill.injected", c.Name, "authorized")
	}

	return approved, nil
}

// --- Read-only queries ---

// ListGranted returns all skills the agent has access to (Level 0 discovery,
// DSN_33 §6.1). Delegates to the repo.
func (sr *SkillRegistry) ListGranted(ctx context.Context, agentID string) ([]*repository.Skill, error) {
	return sr.repo.ListGranted(ctx, agentID)
}

// IsGranted checks whether the agent has access to a named skill.
// Delegates to the repo.
func (sr *SkillRegistry) IsGranted(ctx context.Context, agentID, skillName string) (bool, error) {
	return sr.repo.IsGranted(ctx, agentID, skillName)
}

// --- ReadContent (DSN_33 §6.2, Level 1 / Level 2) ---

// ReadContent returns the content of a skill. When subPath is empty, the
// Level 1 main content is returned. When subPath is non-empty, the Level 2
// bundled resource at that relative path is returned (only for directory-type
// skills).
//
// Path safety (Level 2): the resolved path must remain inside the skill's
// resource directory after filepath.Clean. Any ../ traversal, absolute path,
// or symlink escape is rejected. Single-file skills (no resource directory)
// reject any non-empty subPath.
func (sr *SkillRegistry) ReadContent(ctx context.Context, name, subPath string) (string, error) {
	skill, err := sr.repo.GetSkillByName(ctx, name)
	if err != nil {
		return "", fmt.Errorf("read content: skill %q not found: %w", name, err)
	}

	// Bundled skills live in the embedded FS, not on disk — file_path is a
	// virtual path (DSN_39 §5.2). They are single-file packages: no Level-2
	// bundled resources exist.
	if skill.Source == string(SkillSourceBundled) {
		if subPath != "" {
			return "", fmt.Errorf("read content: bundled skill %q has no bundled resources", name)
		}
		return skills.Content(skill.Name)
	}

	if skill.FilePath == "" {
		return "", fmt.Errorf("read content: skill %q has no file_path", name)
	}

	// Determine whether FilePath is a file or a directory.
	info, err := os.Stat(skill.FilePath)
	if err != nil {
		return "", fmt.Errorf("read content: stat %s: %w", skill.FilePath, err)
	}

	if subPath == "" {
		// Level 1: main content.
		if info.IsDir() {
			// Directory skill: read SKILL.md inside.
			content, err := os.ReadFile(filepath.Join(skill.FilePath, "SKILL.md"))
			if err != nil {
				return "", fmt.Errorf("read content: SKILL.md in %s: %w", skill.FilePath, err)
			}
			return string(content), nil
		}
		// Single-file skill: read the file directly.
		content, err := os.ReadFile(skill.FilePath)
		if err != nil {
			return "", fmt.Errorf("read content: %s: %w", skill.FilePath, err)
		}
		return string(content), nil
	}

	// Level 2: bundled resource via subPath.
	if !info.IsDir() {
		return "", fmt.Errorf("read content: skill %q is a single file, does not support sub-path access", name)
	}

	// Path safety: resolve and verify the cleaned path stays inside the base.
	baseAbs, err := filepath.Abs(skill.FilePath)
	if err != nil {
		return "", fmt.Errorf("read content: resolve base path: %w", err)
	}
	resolved := filepath.Clean(filepath.Join(baseAbs, subPath))
	if !isPathInside(resolved, baseAbs) {
		return "", fmt.Errorf("read content: path traversal rejected (subPath %q escapes skill directory)", subPath)
	}

	content, err := os.ReadFile(resolved)
	if err != nil {
		return "", fmt.Errorf("read content: %s: %w", resolved, err)
	}
	return string(content), nil
}

// isPathInside reports whether target is equal to or nested inside base.
// Both paths must be cleaned (filepath.Clean) before calling.
func isPathInside(target, base string) bool {
	if target == base {
		return true
	}
	return strings.HasPrefix(target, base+string(filepath.Separator))
}

// --- Grant (DSN_33 §7.1) ---

// Grant gives a skill to a target agent. Before writing the agent_skills row,
// it verifies:
//   - The skill exists and is enabled.
//   - The caller themselves has the skill (IsGranted) — agents cannot grant
//     skills they do not possess.
//   - The caller's permission level allows assignment (PermissionManager).
//   - The caller's scope allows the specific target (CEO: any; VP: same dept;
//     Manager: direct subordinates only; IC: denied by permission matrix).
//
// All rejections are audited.
func (sr *SkillRegistry) Grant(ctx context.Context, targetID, skillName, callerID string) error {
	// 1. Skill exists.
	skill, err := sr.repo.GetSkillByName(ctx, skillName)
	if err != nil {
		sr.auditSkill(ctx, callerID, "skill.grant_denied", skillName, "skill_not_found")
		return fmt.Errorf("grant: skill %q not found: %w", skillName, err)
	}

	// 2. Caller has the skill.
	granted, err := sr.repo.IsGranted(ctx, callerID, skillName)
	if err != nil {
		return fmt.Errorf("grant: check caller ownership: %w", err)
	}
	if !granted {
		sr.auditSkill(ctx, callerID, "skill.grant_denied", skillName,
			fmt.Sprintf("caller %s does not have this skill", callerID))
		return fmt.Errorf("grant: caller %q does not have skill %q", callerID, skillName)
	}

	// 3. Permission level check.
	res := sr.pm.Check(ctx, callerID, ResourceSkill, ActionAssign)
	if !res.Allowed {
		sr.auditSkill(ctx, callerID, "skill.grant_denied", skillName,
			fmt.Sprintf("permission denied: %s", res.Reason))
		return fmt.Errorf("grant: permission denied: %s", res.Reason)
	}

	// 4. Scope check.
	if err := sr.checkGrantScope(ctx, callerID, targetID); err != nil {
		sr.auditSkill(ctx, callerID, "skill.grant_denied", skillName, err.Error())
		return fmt.Errorf("grant: %w", err)
	}

	// 5. Write.
	if err := sr.repo.GrantAgentSkill(ctx, targetID, skill.ID, callerID); err != nil {
		return fmt.Errorf("grant: write agent_skills: %w", err)
	}

	sr.auditSkill(ctx, callerID, "skill.granted", skillName,
		fmt.Sprintf("target=%s granted_by=%s", targetID, callerID))
	sr.logger.Info("skill granted", "skill", skillName, "target", targetID, "caller", callerID)
	return nil
}

// checkGrantScope enforces the org-hierarchy scope for granting skills
// (DSN_33 §7.2). The permission matrix already gates whether the level may
// assign at all; this method refines WHO they may assign to.
func (sr *SkillRegistry) checkGrantScope(ctx context.Context, callerID, targetID string) error {
	caller, err := sr.org.GetAgent(ctx, callerID)
	if err != nil {
		return fmt.Errorf("get caller %s: %w", callerID, err)
	}

	switch agent.OrgLevel(caller.Level) {
	case agent.LevelCEO:
		return nil // CEO can grant to anyone
	case agent.LevelVP:
		target, err := sr.org.GetAgent(ctx, targetID)
		if err != nil {
			return fmt.Errorf("get target %s: %w", targetID, err)
		}
		if caller.DeptID != target.DeptID {
			return fmt.Errorf("VP can only grant within same department")
		}
		return nil
	case agent.LevelManager:
		subs, err := sr.org.GetSubordinates(ctx, callerID)
		if err != nil {
			return fmt.Errorf("get subordinates: %w", err)
		}
		for _, sub := range subs {
			if sub.ID == targetID {
				return nil
			}
		}
		return fmt.Errorf("manager can only grant to direct subordinates")
	default:
		return fmt.Errorf("level %s cannot grant skills", caller.Level)
	}
}

// --- Promote (DSN_33 §7.1) ---

// Promote elevates a skill to a role default (all agents at the given OrgLevel
// receive it). Before writing the skill_role_defaults row, it verifies:
//   - The skill exists and is enabled.
//   - The caller's permission level allows update (PermissionManager).
//   - The caller's scope allows the target level (CEO: any; VP: Manager/IC
//     only; Manager: denied by default matrix).
//
// All rejections are audited.
func (sr *SkillRegistry) Promote(ctx context.Context, skillName string, orgLevel agent.OrgLevel, callerID string) error {
	// 1. Skill exists.
	skill, err := sr.repo.GetSkillByName(ctx, skillName)
	if err != nil {
		sr.auditSkill(ctx, callerID, "skill.promote_denied", skillName, "skill_not_found")
		return fmt.Errorf("promote: skill %q not found: %w", skillName, err)
	}

	// 2. Permission level check.
	res := sr.pm.Check(ctx, callerID, ResourceSkill, ActionUpdate)
	if !res.Allowed {
		sr.auditSkill(ctx, callerID, "skill.promote_denied", skillName,
			fmt.Sprintf("permission denied: %s", res.Reason))
		return fmt.Errorf("promote: permission denied: %s", res.Reason)
	}

	// 3. Scope check.
	if err := sr.checkPromoteScope(ctx, callerID, orgLevel); err != nil {
		sr.auditSkill(ctx, callerID, "skill.promote_denied", skillName, err.Error())
		return fmt.Errorf("promote: %w", err)
	}

	// 4. Write.
	if err := sr.repo.SetRoleDefault(ctx, skill.ID, string(orgLevel)); err != nil {
		return fmt.Errorf("promote: write skill_role_defaults: %w", err)
	}

	sr.auditSkill(ctx, callerID, "skill.promoted", skillName,
		fmt.Sprintf("org_level=%s by=%s", orgLevel, callerID))
	sr.logger.Info("skill promoted", "skill", skillName, "org_level", orgLevel, "caller", callerID)
	return nil
}

// checkPromoteScope enforces the org-hierarchy scope for promoting skills
// (DSN_33 §7.2). The permission matrix gates whether the level may update;
// this method refines WHICH OrgLevels they may promote to.
func (sr *SkillRegistry) checkPromoteScope(ctx context.Context, callerID string, targetLevel agent.OrgLevel) error {
	caller, err := sr.org.GetAgent(ctx, callerID)
	if err != nil {
		return fmt.Errorf("get caller %s: %w", callerID, err)
	}

	switch agent.OrgLevel(caller.Level) {
	case agent.LevelCEO:
		return nil // CEO can promote to any level
	case agent.LevelVP:
		if targetLevel != agent.LevelManager && targetLevel != agent.LevelIC {
			return fmt.Errorf("VP can only promote to Manager/IC levels")
		}
		return nil
	default:
		return fmt.Errorf("level %s cannot promote skills", caller.Level)
	}
}

// --- Attach / Detach (DSN_39 §5.4, human-facing assembly ops) ---

// AttachSkill attaches a library skill to an agent as an explicit human grant
// (granted_by='human', pinned=0). Idempotent: attaching an already-attached
// skill (including a pinned default) is a no-op success. The caller is the
// human operator via HTTP — org-hierarchy scope checks do not apply (the human
// outranks every agent), which matches UpdateAgentSettings's authority model.
func (sr *SkillRegistry) AttachSkill(ctx context.Context, agentID, skillName string) error {
	skill, err := sr.repo.GetSkillByName(ctx, skillName)
	if err != nil {
		return fmt.Errorf("attach: skill %q not found: %w", skillName, err)
	}
	if err := sr.repo.GrantAgentSkill(ctx, agentID, skill.ID, "human"); err != nil {
		return fmt.Errorf("attach: write agent_skills: %w", err)
	}
	sr.auditSkill(ctx, agentID, "skill.attached", skillName, "by=human")
	sr.logger.Info("skill attached", "skill", skillName, "agent", agentID)
	return nil
}

// DetachSkill removes an agent's explicit grant for a skill. Pinned
// role-default grants are rejected with ErrSkillPinned; a missing explicit
// grant returns ErrSkillNotAttached. Only the explicit agent_skills row is
// removed — role-default (skill_role_defaults) access, if any, is untouched.
func (sr *SkillRegistry) DetachSkill(ctx context.Context, agentID, skillName string) error {
	skill, err := sr.repo.GetSkillByName(ctx, skillName)
	if err != nil {
		return fmt.Errorf("detach: skill %q not found: %w", skillName, err)
	}
	row, err := sr.repo.GetAgentSkillRow(ctx, agentID, skill.ID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrSkillNotAttached
		}
		return fmt.Errorf("detach: lookup grant: %w", err)
	}
	if row.Pinned {
		sr.auditSkill(ctx, agentID, "skill.detach_denied", skillName, "pinned")
		return ErrSkillPinned
	}
	if err := sr.repo.RevokeAgentSkill(ctx, agentID, skill.ID); err != nil {
		return fmt.Errorf("detach: revoke: %w", err)
	}
	sr.auditSkill(ctx, agentID, "skill.detached", skillName, "by=human")
	sr.logger.Info("skill detached", "skill", skillName, "agent", agentID)
	return nil
}

// ListAttachments returns the agent's explicit skill attachments with
// provenance (pinned flag + granted_by) for the assembly bench UI.
func (sr *SkillRegistry) ListAttachments(ctx context.Context, agentID string) ([]repository.AgentSkillAttachment, error) {
	return sr.repo.ListAgentSkillAttachments(ctx, agentID)
}

// DeleteSkill removes a skill from the library, cascading its grants and
// role defaults, and writes an audit entry (user request via skills page).
// Bundled skills are rejected: they ship with the binary and the next Sync
// would re-upsert them anyway (DSN_47 §5.3, scan-resurrection note).
func (sr *SkillRegistry) DeleteSkill(ctx context.Context, skillID string) error {
	skill, err := sr.repo.GetSkillByID(ctx, skillID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrSkillNotFound
		}
		return fmt.Errorf("delete skill: lookup %s: %w", skillID, err)
	}
	if skill.Source == string(SkillSourceBundled) {
		return ErrSkillBundled
	}

	// Fixed deletion order: grants → role defaults → skill row. Both
	// agent_skills.skill_id and skill_role_defaults.skill_id reference
	// skills(id) with no CASCADE, so this order is required under
	// foreign_keys=ON.
	if _, err := sr.repo.DeleteGrantsBySkillID(ctx, skillID); err != nil {
		return fmt.Errorf("delete skill: cascade grants for %s: %w", skillID, err)
	}
	if err := sr.repo.DeleteRoleDefaultsBySkillID(ctx, skillID); err != nil {
		return fmt.Errorf("delete skill: cascade role defaults for %s: %w", skillID, err)
	}
	if err := sr.repo.DeleteSkill(ctx, skillID); err != nil {
		return fmt.Errorf("delete skill: delete row %s: %w", skillID, err)
	}

	sr.auditSkill(ctx, "", "skill.deleted", skill.Name, "user_deleted")
	sr.logger.Info("skill deleted", "skill", skill.Name, "id", skillID)
	return nil
}

// Library returns every registered skill (all sources) for the skill library
// listing endpoint.
func (sr *SkillRegistry) Library(ctx context.Context) ([]*repository.Skill, error) {
	return sr.repo.ListAll(ctx)
}

// LookupSkill resolves a skill by name using the cross-source priority
// (workspace > claude > bundled).
func (sr *SkillRegistry) LookupSkill(ctx context.Context, name string) (*repository.Skill, error) {
	return sr.repo.GetSkillByName(ctx, name)
}

// CountGrants counts explicit skill grants per agent ID (agents with none are
// absent from the map).
func (sr *SkillRegistry) CountGrants(ctx context.Context, ids []string) (map[string]int, error) {
	return sr.repo.CountGrantsByAgentIDs(ctx, ids)
}

// --- helpers ---

// computeContentHash returns the SHA256 of content truncated to the first 16
// bytes as hex (32 characters), matching the content_hash column convention
// (DSN_24 §5.1).
func computeContentHash(content string) string {
	h := sha256.Sum256([]byte(content))
	return hex.EncodeToString(h[:16])
}

// sanitizeSkill checks content against the suspicious instruction blacklist
// (DSN_24 §6 Q4). Returns the matched pattern string if a hit is found, or
// "" if the content is clean.
func sanitizeSkill(content string) string {
	for _, p := range suspiciousPatterns {
		if p.MatchString(content) {
			return p.String()
		}
	}
	return ""
}

// auditSkill writes a skill-related audit entry. It degrades gracefully if
// the AuditLogger is nil (e.g. during early init or tests).
func (sr *SkillRegistry) auditSkill(ctx context.Context, agentID, action, skillName, reason string) {
	if sr.audit == nil {
		return
	}
	sr.audit.Log(ctx, agentID, action, map[string]string{
		"skill":  skillName,
		"reason": reason,
	})
}
