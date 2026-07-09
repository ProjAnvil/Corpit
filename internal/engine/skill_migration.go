package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ProjAnvil/Corpit/internal/config"
)

// skillCleanupMarkerVersion is the version written into the marker file.
// Increment if the marker schema changes; old markers with a lower version
// should be re-processed (the marker check compares version).
const skillCleanupMarkerVersion = 1

// skillCleanupMarker is the JSON payload of the .skills_workspace_cleaned
// marker file (DSN_33 §8.2). Its mere existence signals that the one-time
// cleanup has already run and should not be repeated.
type skillCleanupMarker struct {
	MigratedAt time.Time `json:"migrated_at"`
	Version    int       `json:"version"`
}

// skillMigrationBackupDir is the subdirectory name under the corp root that
// holds the permanent backup of pre-migration skill files (DSN_33 §8.3).
const skillMigrationBackupDir = ".skills_migration_backup"

// skillCleanupMarkerFile is the marker filename under the corp root.
const skillCleanupMarkerFile = ".skills_workspace_cleaned"

// runSkillMigration is the top-level entry point called from StartWithCorpID
// (DSN_33 §8.2). It runs migrateSkillRegistry unconditionally (idempotent),
// then checks the marker and runs cleanupLegacySkillFiles only if the marker
// is absent. Errors are logged but never abort the engine start — a failed
// migration degrades to the old file-system loading path (§8.4 fallback),
// which is strictly better than refusing to boot.
func (e *Engine) runSkillMigration(ctx context.Context, corpID string) {
	migrateLogger := slog.With("component", "skill_migration")

	if err := e.migrateSkillRegistry(ctx, corpID); err != nil {
		migrateLogger.Warn("skill registry migration failed; skills will load from workspace fallback",
			"corp_id", corpID, "error", err)
		// Do not return — bootAgent's §8.4 fallback still works.
	}

	if e.skillCleanupMarkerExists() {
		migrateLogger.Info("skill workspace cleanup marker exists; skipping cleanup",
			"corp_id", corpID)
		return
	}

	if err := e.cleanupLegacySkillFiles(ctx, corpID); err != nil {
		migrateLogger.Warn("legacy skill file cleanup encountered errors",
			"corp_id", corpID, "error", err)
	}

	if err := e.writeSkillCleanupMarker(); err != nil {
		migrateLogger.Warn("failed to write skill cleanup marker; cleanup may re-run on next boot",
			"corp_id", corpID, "error", err)
	}
}

// migrateSkillRegistry implements DSN_24 §8.2: register all workspace and
// external skills in the skills table, then grant each agent default access
// to the skills it originally owned.
//
// Registration is delegated to SkillRegistry.Sync (upsert with content_hash).
// Default authorization grants each agent access to their own workspace
// skills and their configured external skills, but ONLY when the agent's file
// content hash matches the registry's authoritative hash — skills whose
// content diverged (migration conflicts per §8.4) are intentionally NOT
// granted so the agent's custom version is preserved via the §8.4 fallback
// path instead of being silently replaced by the authoritative version.
//
// This function is idempotent: Sync uses ON CONFLICT DO UPDATE and
// GrantAgentSkill uses INSERT OR IGNORE, so repeated invocations are safe.
func (e *Engine) migrateSkillRegistry(ctx context.Context, corpID string) error {
	if e.SkillRegistry == nil {
		return fmt.Errorf("migrate: skill registry not initialized")
	}

	// 1. Register all skills (workspace + external) into the skills table.
	if err := e.SkillRegistry.Sync(ctx, corpID); err != nil {
		return fmt.Errorf("migrate: sync skills: %w", err)
	}

	// 2. Default authorization: grant each agent their own skills.
	agents, err := e.OrgManager.ListAgents(ctx)
	if err != nil {
		return fmt.Errorf("migrate: list agents: %w", err)
	}

	for _, ag := range agents {
		// Workspace skills.
		if ag.WorkspaceDir != "" {
			skillFiles, err := e.WorkspaceManager.LoadSkills(ag.WorkspaceDir)
			if err != nil {
				e.logger.Warn("migrate: load workspace skills failed",
					"agent", ag.Name, "error", err)
				continue
			}
			for _, sf := range skillFiles {
				if err := e.grantIfHashMatches(ctx, ag.ID, sf.Name, sf.Content); err != nil {
					e.logger.Warn("migrate: grant workspace skill failed",
						"agent", ag.Name, "skill", sf.Name, "error", err)
				}
			}
		}

		// External skills configured for this agent.
		if len(ag.Config) > 0 && e.ExternalSkillScanner != nil {
			extSkills := parseExternalSkillNames(ag.Config)
			for _, skillName := range extSkills {
				content, err := e.ExternalSkillScanner.GetSkillContent(skillName, config.SourceClaude)
				if err != nil || content == "" {
					continue
				}
				if err := e.grantIfHashMatches(ctx, ag.ID, skillName, content); err != nil {
					e.logger.Warn("migrate: grant external skill failed",
						"agent", ag.Name, "skill", skillName, "error", err)
				}
			}
		}
	}

	e.logger.Info("skill registry migration complete", "corp_id", corpID, "agents", len(agents))
	return nil
}

// grantIfHashMatches looks up the skill by name, compares the provided
// content hash against the registry's stored hash, and grants the agent
// access only if they match. A hash mismatch indicates a migration conflict
// (§8.4) — the agent's custom version is left un-granted so it is preserved
// via the bootAgent fallback path rather than silently overwritten.
func (e *Engine) grantIfHashMatches(ctx context.Context, agentID, skillName, content string) error {
	skill, err := e.skillRegistryRepo.GetSkillByName(ctx, skillName)
	if err != nil {
		return fmt.Errorf("skill %q not found in registry: %w", skillName, err)
	}
	fileHash := computeContentHash(content)
	if fileHash != skill.ContentHash {
		// Migration conflict: do NOT grant. The agent's custom file stays
		// in the workspace and is loaded via the §8.4 fallback.
		return nil
	}
	return e.skillRegistryRepo.GrantAgentSkill(ctx, agentID, skill.ID, "migration")
}

// cleanupLegacySkillFiles removes per-agent workspace skill files that have
// been successfully migrated into the registry (DSN_33 §8.2-8.5).
//
// For each agent's skills/*.md file:
//   - hash match (file content == registry authoritative hash):
//     backup to .skills_migration_backup/{agent}/{file} → update the skills
//     table file_path to the backup location → delete the original.
//   - hash mismatch (migration conflict): leave the file in place, write an
//     audit entry. The agent keeps using it via the §8.4 fallback.
//   - I/O error: leave the file in place, write an audit entry, continue to
//     the next file.
//
// The backup directory is permanent (never auto-cleaned) — it is the only
// rollback path (DSN_33 §8.3). file_path is repointed to the backup so
// corpit_skill_view can still read content after the workspace copy is gone.
//
// Path safety: agent names and file names are sanitized via filepath.Base
// before being joined into the backup path, preventing ../ traversal.
func (e *Engine) cleanupLegacySkillFiles(ctx context.Context, corpID string) error {
	if e.corpName == "" {
		return fmt.Errorf("cleanup: corp name not set")
	}

	corpDir := config.CorpDir(e.corpName)
	backupRoot := filepath.Join(corpDir, skillMigrationBackupDir)

	agents, err := e.OrgManager.ListAgents(ctx)
	if err != nil {
		return fmt.Errorf("cleanup: list agents: %w", err)
	}

	for _, ag := range agents {
		if ag.WorkspaceDir == "" {
			continue
		}

		// Sanitize agent name for the backup subdirectory (path safety).
		agentDirName := filepath.Base(ag.Name)
		agentBackupDir := filepath.Join(backupRoot, agentDirName)

		skillsDir := filepath.Join(ag.WorkspaceDir, "skills")
		entries, err := os.ReadDir(skillsDir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			e.auditMigration(ctx, ag.Name, "skill.migration_error", map[string]string{
				"reason": fmt.Sprintf("read skills dir: %v", err),
			})
			continue
		}

		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
				continue
			}
			e.cleanupSkillFile(ctx, ag.ID, ag.Name, skillsDir, agentBackupDir, entry.Name())
		}
	}

	e.logger.Info("legacy skill file cleanup complete", "corp_id", corpID)
	return nil
}

// cleanupSkillFile processes a single workspace .md file through the
// hash-compare → backup → delete pipeline (DSN_33 §8.5). It never panics and
// never aborts the surrounding loop — every failure writes an audit entry
// and returns so the caller can continue with the next file.
func (e *Engine) cleanupSkillFile(
	ctx context.Context,
	agentID, agentName, skillsDir, agentBackupDir, fileName string,
) {
	filePath := filepath.Join(skillsDir, fileName)

	// Read + parse the file to get the parsed Content (body only, without
	// frontmatter) so the hash matches what Sync computed.
	sf, err := parseSkillFile(filePath)
	if err != nil {
		e.auditMigration(ctx, agentName, "skill.migration_error", map[string]string{
			"skill": fileName, "file": filePath,
			"reason": fmt.Sprintf("parse skill file: %v", err),
		})
		return
	}

	skillName := sf.Name
	if skillName == "" {
		skillName = strings.TrimSuffix(fileName, ".md")
	}

	fileHash := computeContentHash(sf.Content)
	dbHash, err := e.skillRegistryRepo.GetContentHash(ctx, skillName)
	if err != nil {
		e.auditMigration(ctx, agentName, "skill.migration_error", map[string]string{
			"skill": skillName, "file": filePath,
			"reason": fmt.Sprintf("get content hash from DB: %v", err),
		})
		return
	}

	if fileHash != dbHash {
		// Hash conflict: do NOT delete (DSN_33 §8.4).
		e.auditMigration(ctx, agentName, "skill.migration_conflict", map[string]string{
			"skill":         skillName,
			"file":          filePath,
			"file_hash":     fileHash,
			"registry_hash": dbHash,
			"reason":        "content hash mismatch — agent's custom version preserved, manual resolution needed",
		})
		e.logger.Warn("skill migration conflict: hash mismatch, keeping original file",
			"agent", agentName, "skill", skillName, "file", fileName)
		return
	}

	// --- Hash matches: backup → repoint file_path → delete original ---

	// Sanitize the filename to prevent path traversal in the backup path.
	safeFileName := filepath.Base(fileName)
	backupPath := filepath.Join(agentBackupDir, safeFileName)

	// Ensure the backup directory exists.
	if err := os.MkdirAll(agentBackupDir, 0o755); err != nil {
		e.auditMigration(ctx, agentName, "skill.migration_error", map[string]string{
			"skill": skillName, "file": filePath,
			"reason": fmt.Sprintf("create backup dir: %v", err),
		})
		return
	}

	// Read the raw file bytes for backup (preserve exactly as-is).
	rawContent, err := os.ReadFile(filePath)
	if err != nil {
		e.auditMigration(ctx, agentName, "skill.migration_error", map[string]string{
			"skill": skillName, "file": filePath,
			"reason": fmt.Sprintf("read original file: %v", err),
		})
		return
	}

	// Write backup copy (permanent — DSN_33 §8.3).
	if err := os.WriteFile(backupPath, rawContent, 0o644); err != nil {
		e.auditMigration(ctx, agentName, "skill.migration_error", map[string]string{
			"skill": skillName, "file": filePath,
			"reason": fmt.Sprintf("write backup file: %v", err),
		})
		return
	}

	// Repoint file_path to the backup so ReadContent still works after the
	// workspace copy is deleted. Without this, corpit_skill_view would fail
	// because the old file_path points to a deleted file.
	if err := e.skillRegistryRepo.UpdateFilePath(ctx, skillName, backupPath); err != nil {
		e.auditMigration(ctx, agentName, "skill.migration_error", map[string]string{
			"skill": skillName, "file": filePath,
			"reason": fmt.Sprintf("update file_path: %v", err),
		})
		return
	}

	// Delete the original workspace file.
	if err := os.Remove(filePath); err != nil {
		e.auditMigration(ctx, agentName, "skill.migration_error", map[string]string{
			"skill": skillName, "file": filePath,
			"reason": fmt.Sprintf("delete original file: %v", err),
		})
		return
	}

	e.logger.Info("skill file migrated to backup and removed from workspace",
		"agent", agentName, "skill", skillName, "backup", backupPath)
}

// --- Marker file ---

// skillCleanupMarkerPath returns the absolute path to the corp's marker file.
func (e *Engine) skillCleanupMarkerPath() string {
	return filepath.Join(config.CorpDir(e.corpName), skillCleanupMarkerFile)
}

// skillCleanupMarkerExists returns true if the marker file exists and its
// version is >= skillCleanupMarkerVersion (so a schema bump forces re-run).
func (e *Engine) skillCleanupMarkerExists() bool {
	data, err := os.ReadFile(e.skillCleanupMarkerPath())
	if err != nil {
		return false
	}
	var marker skillCleanupMarker
	if err := json.Unmarshal(data, &marker); err != nil {
		return false
	}
	return marker.Version >= skillCleanupMarkerVersion
}

// writeSkillCleanupMarker writes the marker file so the one-time cleanup is
// not repeated on subsequent boots.
func (e *Engine) writeSkillCleanupMarker() error {
	marker := skillCleanupMarker{
		MigratedAt: time.Now().UTC(),
		Version:    skillCleanupMarkerVersion,
	}
	data, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal cleanup marker: %w", err)
	}
	path := e.skillCleanupMarkerPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create marker dir: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write cleanup marker: %w", err)
	}
	return nil
}

// --- helpers ---

// auditMigration writes a migration-related audit entry via the engine's
// AuditLogger. Degrades gracefully if AuditLogger is nil.
func (e *Engine) auditMigration(ctx context.Context, agentName, action string, detail map[string]string) {
	if e.AuditLogger == nil {
		return
	}
	e.AuditLogger.Log(ctx, agentName, action, detail)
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
