package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/decision"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"gopkg.in/yaml.v3"
)

// CorpManager handles multi-corp operations on the same database.
type CorpManager struct {
	db               *sql.DB
	repo             *repository.CorpRepo
	roleTemplateRepo *repository.RoleTemplateRepo
	logger           *slog.Logger
}

// NewCorpManager creates a multi-corp manager.
func NewCorpManager(db *sql.DB) *CorpManager {
	return &CorpManager{
		db:               db,
		repo:             repository.NewCorpRepo(db),
		roleTemplateRepo: repository.NewRoleTemplateRepo(db),
		logger:           slog.With("component", "corp_manager"),
	}
}

// CreateCorp creates a new corp with the default LadyM memory engine options
// (no persisted engine segment — the factory applies LadyM defaults).
//
// This signature is preserved for backward compatibility: existing callers
// (tests, CLI seeds, ImportCorp) keep working without modification. The method
// is now a thin delegate to CreateCorpWithEngine with a nil engine config.
func (cm *CorpManager) CreateCorp(ctx context.Context, name, mission string) (*repository.Corp, error) {
	return cm.CreateCorpWithEngine(ctx, name, mission, nil)
}

// CreateCorpWithEngine creates a new corp and optionally persists a memory
// engine configuration into Corp.Config.
//
// When engineConfig is nil the corp is created with an empty Config string,
// which the engine factory later interprets as "LadyM with defaults". When
// engineConfig is non-nil it is JSON-encoded under the "memory_engine" key
// (the canonical shape consumed by memory.NewMemoryEngineWithDeps) and stored
// in Corp.Config.
func (cm *CorpManager) CreateCorpWithEngine(ctx context.Context, name, mission string, engineConfig *memory.EngineConfig) (*repository.Corp, error) {
	return cm.CreateCorpWithTemplate(ctx, "", name, mission, engineConfig)
}

// CreateCorpWithTemplate creates a corp pinned to a named corp template.
//
// TemplateID lands on the corp row, and SyncRoleTemplates reads it on every
// later boot to decide which role set belongs to this company. An empty id
// defers to the template registry's default, so existing callers keep their
// behaviour.
func (cm *CorpManager) CreateCorpWithTemplate(ctx context.Context, templateID, name, mission string, engineConfig *memory.EngineConfig) (*repository.Corp, error) {
	configJSON := ""
	if engineConfig != nil {
		wrapped := struct {
			MemoryEngine *memory.EngineConfig `json:"memory_engine"`
		}{MemoryEngine: engineConfig}
		data, err := json.Marshal(wrapped)
		if err != nil {
			return nil, fmt.Errorf("marshal engine config: %w", err)
		}
		configJSON = string(data)
	}

	corp := &repository.Corp{
		Name:       name,
		Mission:    mission,
		TemplateID: templateID,
		Config:     configJSON,
	}
	if err := cm.repo.Create(ctx, corp); err != nil {
		return nil, fmt.Errorf("create corp: %w", err)
	}
	// Ensure corp directories (agents/, workspace/, logs/)
	if err := config.EnsureCorpDirs(name); err != nil {
		cm.logger.Warn("failed to create corp directories", "name", name, "error", err)
	}
	cm.logger.Info("corp created", "id", corp.ID, "name", name, "has_engine_config", engineConfig != nil)
	return corp, nil
}

// CreateCorpRecord persists a pre-built Corp record and sets up its directory structure.
func (cm *CorpManager) CreateCorpRecord(ctx context.Context, corp *repository.Corp) error {
	if err := cm.repo.Create(ctx, corp); err != nil {
		return err
	}
	// Ensure corp directories (agents/, workspace/, logs/)
	if err := config.EnsureCorpDirs(corp.Name); err != nil {
		cm.logger.Warn("failed to create corp directories", "name", corp.Name, "error", err)
	}
	return nil
}

// GetCorpMemoryEngine reads the corp's persisted memory_engine configuration.
//
// Returns a non-nil *memory.EngineConfig always — when the corp has no
// memory_engine segment (legacy corps, empty Config), the returned config
// has Type="ladym" so callers can hand it directly to clients that expect a
// concrete engine type. This keeps the API response shape stable; the factory
// itself accepts an empty type as LadyM-with-defaults.
//
// Mirrors UpdateCorpMemoryEngine so the API layer has a symmetric read/write
// pair on the same JSON shape.
func (cm *CorpManager) GetCorpMemoryEngine(ctx context.Context, corpID string) (*memory.EngineConfig, error) {
	corp, err := cm.repo.GetByID(ctx, corpID)
	if err != nil {
		return nil, fmt.Errorf("get corp for memory engine read: %w", err)
	}

	cfg, ok := memory.ParseEngineConfigJSON(corp.Config)
	if !ok || cfg.Type == "" {
		// No persisted config — return the canonical default so the API
		// response is always a concrete engine type.
		return &memory.EngineConfig{Type: string(memory.EngineTypeLadyM)}, nil
	}
	return &cfg, nil
}

// UpdateCorpMemoryEngine persists a new memory_engine configuration into the
// corp's Config JSON column. The caller is expected to trigger an engine
// reload (Engine.ReloadMemoryEngine) afterwards so the running engine picks
// up the new config.
//
// The engineConfig is JSON-encoded under the "memory_engine" key (the same
// canonical shape consumed by memory.NewMemoryEngineWithDeps). When
// engineConfig is nil the corp's Config is cleared (reverting to LadyM
// defaults).
// updateConfigSegment merges a single top-level key into the corp's Config
// JSON column, preserving every other segment (DSN_44 §4.2). remove=true
// deletes the key. An unparsable existing Config is treated as empty — the
// segments are the only documented citizens of that column.
func (cm *CorpManager) updateConfigSegment(ctx context.Context, corpID, key string, value any, remove bool) error {
	corp, err := cm.repo.GetByID(ctx, corpID)
	if err != nil {
		return fmt.Errorf("get corp for config segment update: %w", err)
	}

	segments := map[string]json.RawMessage{}
	if corp.Config != "" {
		if err := json.Unmarshal([]byte(corp.Config), &segments); err != nil {
			segments = map[string]json.RawMessage{}
		}
	}
	if remove {
		delete(segments, key)
	} else {
		data, err := json.Marshal(value)
		if err != nil {
			return fmt.Errorf("marshal config segment %s: %w", key, err)
		}
		segments[key] = data
	}

	out, err := json.Marshal(segments)
	if err != nil {
		return fmt.Errorf("marshal corp config: %w", err)
	}
	corp.Config = string(out)

	if err := cm.repo.Update(ctx, corp); err != nil {
		return fmt.Errorf("update corp config: %w", err)
	}
	return nil
}

func (cm *CorpManager) UpdateCorpMemoryEngine(ctx context.Context, corpID string, engineConfig *memory.EngineConfig) error {
	// DSN_44: segment-merge write. This used to replace Corp.Config with a
	// blob containing only memory_engine — harmless while it was the sole
	// segment owner, but it would silently wipe the decision_engine segment
	// added by DSN_44. nil still reverts to LadyM defaults (segment removed).
	if err := cm.updateConfigSegment(ctx, corpID, "memory_engine", engineConfig, engineConfig == nil); err != nil {
		return fmt.Errorf("update corp memory engine: %w", err)
	}
	cm.logger.Info("corp memory engine config updated", "corp_id", corpID,
		"has_config", engineConfig != nil)
	return nil
}

// GetCorpDecisionEngine reads the corp's persisted decision_engine segment
// (DSN_44 §4.2). Always returns a non-nil config — corps without the segment
// (legacy, builtin) get Type="builtin" so API responses stay concrete.
func (cm *CorpManager) GetCorpDecisionEngine(ctx context.Context, corpID string) (*decision.EngineConfig, error) {
	corp, err := cm.repo.GetByID(ctx, corpID)
	if err != nil {
		return nil, fmt.Errorf("get corp for decision engine read: %w", err)
	}
	if seg, ok := decision.ParseSegment(corp.Config); ok {
		return seg, nil
	}
	return &decision.EngineConfig{Type: decision.TypeBuiltin}, nil
}

// UpdateCorpDecisionEngine persists the decision_engine segment. The caller
// is expected to hot-swap the live engine (Engine.SetDecisionEngine)
// afterwards. nil removes the segment (builtin).
func (cm *CorpManager) UpdateCorpDecisionEngine(ctx context.Context, corpID string, cfg *decision.EngineConfig) error {
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("validate decision engine config: %w", err)
	}
	if err := cm.updateConfigSegment(ctx, corpID, "decision_engine", cfg, cfg == nil); err != nil {
		return fmt.Errorf("update corp decision engine: %w", err)
	}
	cm.logger.Info("corp decision engine config updated", "corp_id", corpID,
		"type", cfg.Normalized().Type)
	return nil
}

// SeedRoleTemplates upserts role templates for a corp.
// New templates are inserted; existing ones (matched by name) are updated.
func (cm *CorpManager) SeedRoleTemplates(ctx context.Context, templates []repository.RoleTemplate) error {
	for i := range templates {
		if err := cm.roleTemplateRepo.Upsert(ctx, &templates[i]); err != nil {
			return fmt.Errorf("upsert role template %s: %w", templates[i].Name, err)
		}
	}
	return nil
}

// ListRoleTemplates returns all role templates for a given corp.
func (cm *CorpManager) ListRoleTemplates(ctx context.Context, corpID string) ([]*repository.RoleTemplate, error) {
	return cm.roleTemplateRepo.ListByCorpID(ctx, corpID)
}

// ListCorps returns all corps.
func (cm *CorpManager) ListCorps(ctx context.Context) ([]*repository.Corp, error) {
	return cm.repo.List(ctx)
}

// GetCorp returns a single corp.
func (cm *CorpManager) GetCorp(ctx context.Context, id string) (*repository.Corp, error) {
	return cm.repo.GetByID(ctx, id)
}

// DeleteCorp removes a corp and all associated data.
func (cm *CorpManager) DeleteCorp(ctx context.Context, corpID string) error {
	tx, err := cm.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Delete in dependency order (children before parents).
	// permission_policies → via agent_id
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM permission_policies WHERE agent_id IN (
			SELECT id FROM agents WHERE corp_id = ?)`, corpID); err != nil {
		return fmt.Errorf("delete permission_policies: %w", err)
	}
	// artifact_reviews → via artifact_id → artifacts → tasks → corp_id
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM artifact_reviews WHERE artifact_id IN (
			SELECT a.id FROM artifacts a JOIN tasks t ON a.task_id = t.id WHERE t.corp_id = ?)`, corpID); err != nil {
		// Table may not exist if migration v2 hasn't run — ignore.
		_ = err
	}
	// artifact_versions → similar
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM artifact_versions WHERE artifact_id IN (
			SELECT a.id FROM artifacts a JOIN tasks t ON a.task_id = t.id WHERE t.corp_id = ?)`, corpID); err != nil {
		_ = err
	}
	// room_members → via room_id → chatrooms → corp_id
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM room_members WHERE room_id IN (
			SELECT id FROM chatrooms WHERE corp_id = ?)`, corpID); err != nil {
		return fmt.Errorf("delete room_members: %w", err)
	}
	// messages → via room_id → chatrooms → corp_id
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM messages WHERE room_id IN (
			SELECT id FROM chatrooms WHERE corp_id = ?)`, corpID); err != nil {
		return fmt.Errorf("delete messages: %w", err)
	}
	// artifacts → via task_id → tasks → corp_id
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM artifacts WHERE task_id IN (
			SELECT id FROM tasks WHERE corp_id = ?)`, corpID); err != nil {
		return fmt.Errorf("delete artifacts: %w", err)
	}

	// Tables with direct corp_id.
	directTables := []string{"audit_logs", "chatrooms", "tasks", "agents", "departments"}
	for _, table := range directTables {
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("DELETE FROM %s WHERE corp_id = ?", table), corpID); err != nil {
			return fmt.Errorf("delete %s: %w", table, err)
		}
	}

	if _, err := tx.ExecContext(ctx, "DELETE FROM corps WHERE id = ?", corpID); err != nil {
		return fmt.Errorf("delete corp: %w", err)
	}

	cm.logger.Info("corp deleted", "id", corpID)
	return tx.Commit()
}

// CorpExport holds all data needed to reconstruct a corp.
type CorpExport struct {
	Name        string                    `yaml:"name"`
	Mission     string                    `yaml:"mission"`
	Departments []config.DepartmentConfig `yaml:"departments"`
}

// ExportCorp serializes a corp's configuration to YAML.
func (cm *CorpManager) ExportCorp(ctx context.Context, corpID string) ([]byte, error) {
	corp, err := cm.repo.GetByID(ctx, corpID)
	if err != nil {
		return nil, fmt.Errorf("get corp: %w", err)
	}

	deptRepo := repository.NewDeptRepo(cm.db)
	agentRepo := repository.NewAgentRepo(cm.db)

	depts, err := deptRepo.ListByCorpID(ctx, corpID)
	if err != nil {
		return nil, fmt.Errorf("list departments: %w", err)
	}

	export := CorpExport{
		Name:    corp.Name,
		Mission: corp.Mission,
	}

	for _, d := range depts {
		deptCfg := config.DepartmentConfig{
			Name:        d.Name,
			Description: d.Description,
		}

		agents, err := agentRepo.FindByDepartment(ctx, d.ID)
		if err == nil {
			for _, a := range agents {
				deptCfg.Agents = append(deptCfg.Agents, config.AgentConfig{
					Name:     a.Name,
					Role:     a.Role,
					Level:    a.Level,
					Provider: a.Provider,
					Model:    a.Model,
				})
			}
		}
		export.Departments = append(export.Departments, deptCfg)
	}

	return yaml.Marshal(export)
}

// ImportCorp creates a corp from a YAML export.
func (cm *CorpManager) ImportCorp(ctx context.Context, data []byte) (*repository.Corp, error) {
	var export CorpExport
	if err := yaml.Unmarshal(data, &export); err != nil {
		return nil, fmt.Errorf("parse export: %w", err)
	}

	corp, err := cm.CreateCorp(ctx, export.Name, export.Mission)
	if err != nil {
		return nil, err
	}

	deptRepo := repository.NewDeptRepo(cm.db)
	agentRepo := repository.NewAgentRepo(cm.db)

	for _, dc := range export.Departments {
		dept := &repository.Department{
			CorpID:      corp.ID,
			Name:        dc.Name,
			Description: dc.Description,
		}
		if err := deptRepo.Create(ctx, dept); err != nil {
			return corp, fmt.Errorf("create department %s: %w", dc.Name, err)
		}

		for _, ac := range dc.Agents {
			a := &repository.Agent{
				CorpID:   corp.ID,
				DeptID:   dept.ID,
				Name:     ac.Name,
				Role:     ac.Role,
				Level:    ac.Level,
				Provider: ac.Provider,
				Model:    ac.Model,
				Status:   "idle",
			}
			if err := agentRepo.Create(ctx, a); err != nil {
				return corp, fmt.Errorf("create agent %s: %w", ac.Name, err)
			}
		}
	}

	cm.logger.Info("corp imported", "id", corp.ID, "name", export.Name)
	return corp, nil
}
