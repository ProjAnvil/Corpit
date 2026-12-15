package storage

import (
	"database/sql"
	"fmt"
	"log/slog"
)

// Migration represents a single schema migration.
type Migration struct {
	Version int
	SQL     string
}

// migrations holds all versioned DDL statements (full schema — used for single-DB mode & tests).
var migrations = []Migration{
	{Version: 1, SQL: ddlV1},
	{Version: 2, SQL: ddlV2},
	{Version: 3, SQL: ddlV3},
	{Version: 4, SQL: ddlCorpV5},                     // reuse corpV5 for single-DB mode
	{Version: 5, SQL: ddlCorpV6},                     // social graph + topic snapshots
	{Version: 6, SQL: ddlCorpV7},                     // decision records
	{Version: 7, SQL: ddlCorpV8},                     // sandbox permission system
	{Version: 8, SQL: ddlCorpV9},                     // room type (group/direct)
	{Version: 9, SQL: ddlCorpV10},                    // stream output toggle
	{Version: 10, SQL: ddlV11},                       // role template category + max_count
	{Version: 11, SQL: ddlCorpV11},                   // orchestration mode + config (chatrooms)
	{Version: 12, SQL: ddlCorpV12},                   // decision_records reason + selected_by
	{Version: 13, SQL: ddlGlobalV4},                  // app_settings (DSN_32 §4.5.2)
	{Version: 14, SQL: ddlCorpV13},                   // skills registry (DSN_24/DSN_33)
	{Version: 15, SQL: ddlMemoriesFTSTrigramRebuild}, // DSN_37: trigram tokenizer rebuild
	{Version: 16, SQL: ddlCorpV14},                   // corp default agent backend + langchain partner
	{Version: 17, SQL: ddlCorpV15},                   // task expected_artifacts (Stop acceptance hook)
	{Version: 18, SQL: ddlCorpV16},                   // bundled skill source + agent_skills.pinned (DSN_39)
	{Version: 19, SQL: ddlCorpV17},                   // mcp_services registry (DSN_40)
	{Version: 20, SQL: ddlCorpV18},                   // decision_records engine audit columns (DSN_44)
	{Version: 21, SQL: ddlCorpV19},                   // DSN_45: retire claude_sdk / claude / claude-api
	{Version: 22, SQL: ddlV21b},                      // DSN_47: retire legacy claude default_provider in role_templates
	{Version: 23, SQL: ddlGlobalV6},                  // DSN_47: strip retired model key from provider_configs.config
	{Version: 24, SQL: ddlCorpV20b},                  // DSN_47: scheduler_configs.skill_scan_source (persisted skill scan dir)
	{Version: 25, SQL: ddlGlobalV7},                  // corp templates: corps.template_id
	{Version: 26, SQL: ddlCorpV21},                   // task_runs: background work-cycle attempts
	{Version: 27, SQL: ddlCorpV22},                   // task_steps: assignee's published plan
	{Version: 28, SQL: ddlCorpV23},                   // P1b: step results + task archiving
	{Version: 29, SQL: ddlGlobalV8},                  // role_templates.capabilities (capability-based grants)
	{Version: 30, SQL: ddlCorpV24},                   // chatrooms.admin_agent_id (room admin approval)
	{Version: 31, SQL: ddlCorpV25},                   // decision_records.thinking_text (decide-stage reasoning)
	{Version: 32, SQL: ddlCorpV26},                   // drop chatrooms.phase + scheduler_configs.default_strategy
	{Version: 33, SQL: ddlCorpV27},                   // room_context_state: /clear and /compact boundary
	{Version: 34, SQL: ddlCorpV28},                   // idempotency_records: MCP bridge result cache (DSN_55 §4.3)
}

// globalMigrations holds DDL for the global database (shared across all corps).
var globalMigrations = []Migration{
	{Version: 1, SQL: ddlGlobalV1},
	{Version: 2, SQL: ddlGlobalV2},
	{Version: 3, SQL: ddlGlobalV3},
	{Version: 4, SQL: ddlGlobalV4}, // app_settings (DSN_32 §4.5.2)
	{Version: 5, SQL: ddlV21b},     // DSN_47: retire legacy claude default_provider in role_templates
	{Version: 6, SQL: ddlGlobalV6}, // DSN_47: strip retired model key from provider_configs.config
	{Version: 7, SQL: ddlGlobalV7}, // corp templates: corps.template_id
	{Version: 8, SQL: ddlGlobalV8}, // role_templates.capabilities
}
var corpMigrations = []Migration{
	{Version: 1, SQL: ddlCorpV1},
	{Version: 2, SQL: ddlCorpV2},
	{Version: 3, SQL: ddlCorpV3},
	{Version: 4, SQL: ddlCorpV4},
	{Version: 5, SQL: ddlCorpV5},
	{Version: 6, SQL: ddlCorpV6},
	{Version: 7, SQL: ddlCorpV7},
	{Version: 8, SQL: ddlCorpV8},
	{Version: 9, SQL: ddlCorpV9},
	{Version: 10, SQL: ddlCorpV10},
	{Version: 11, SQL: ddlCorpV11},                   // orchestration mode + config (chatrooms)
	{Version: 12, SQL: ddlCorpV12},                   // decision_records reason + selected_by
	{Version: 13, SQL: ddlCorpV13},                   // skills registry (DSN_24/DSN_33)
	{Version: 14, SQL: ddlMemoriesFTSTrigramRebuild}, // DSN_37: trigram tokenizer rebuild
	{Version: 15, SQL: ddlCorpV14},                   // corp default agent backend + langchain partner
	{Version: 16, SQL: ddlCorpV15},                   // task expected_artifacts (Stop acceptance hook)
	{Version: 17, SQL: ddlCorpV16},                   // bundled skill source + agent_skills.pinned (DSN_39)
	{Version: 18, SQL: ddlCorpV17},                   // mcp_services registry (DSN_40)
	{Version: 19, SQL: ddlCorpV18},                   // decision_records engine audit columns (DSN_44)
	{Version: 20, SQL: ddlCorpV19},                   // DSN_45: retire claude_sdk / claude / claude-api
	{Version: 21, SQL: ddlCorpV20b},                  // DSN_47: scheduler_configs.skill_scan_source (persisted skill scan dir)
	{Version: 22, SQL: ddlCorpV21},                   // task_runs: background work-cycle attempts
	{Version: 23, SQL: ddlCorpV22},                   // task_steps: assignee's published plan
	{Version: 24, SQL: ddlCorpV23},                   // P1b: step results + task archiving
	{Version: 25, SQL: ddlCorpV24},                   // chatrooms.admin_agent_id (room admin approval)
	{Version: 26, SQL: ddlCorpV25},                   // decision_records.thinking_text (decide-stage reasoning)
	{Version: 27, SQL: ddlCorpV26},                   // drop chatrooms.phase + scheduler_configs.default_strategy
	{Version: 28, SQL: ddlCorpV27},                   // room_context_state: /clear and /compact boundary
	{Version: 29, SQL: ddlCorpV28},                   // ddlCorpV28: idempotency_records (DSN_55 §4.3); V28 was taken by ddlCorpV27
}

// Migrate applies all pending migrations (full schema — single DB mode, used by tests).
func Migrate(db *sql.DB) error {
	return applyMigrations(db, migrations)
}

// MigrateGlobal applies migrations for the global database (shared data).
func MigrateGlobal(db *sql.DB) error {
	return applyMigrations(db, globalMigrations)
}

// MigrateCorp applies migrations for a per-corp database.
func MigrateCorp(db *sql.DB) error {
	return applyMigrations(db, corpMigrations)
}

func applyMigrations(db *sql.DB, migs []Migration) error {
	// Create the schema_version table if not exists.
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_version (
		version INTEGER PRIMARY KEY,
		applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
	)`); err != nil {
		return fmt.Errorf("create schema_version: %w", err)
	}

	current, err := currentVersion(db)
	if err != nil {
		return err
	}

	for _, m := range migs {
		if m.Version <= current {
			continue
		}
		slog.Info("applying migration", "version", m.Version)
		if _, err := db.Exec(m.SQL); err != nil {
			return fmt.Errorf("migration v%d: %w", m.Version, err)
		}
		if _, err := db.Exec("INSERT INTO schema_version (version) VALUES (?)", m.Version); err != nil {
			return fmt.Errorf("record migration v%d: %w", m.Version, err)
		}
	}
	return nil
}

func currentVersion(db *sql.DB) (int, error) {
	var v int
	err := db.QueryRow("SELECT COALESCE(MAX(version), 0) FROM schema_version").Scan(&v)
	if err != nil {
		return 0, fmt.Errorf("query schema version: %w", err)
	}
	return v, nil
}

const ddlV1 = `
-- Corps
CREATE TABLE IF NOT EXISTS corps (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    mission     TEXT,
    config      TEXT,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- Departments
CREATE TABLE IF NOT EXISTS departments (
    id            TEXT PRIMARY KEY,
    corp_id       TEXT NOT NULL REFERENCES corps(id),
    name          TEXT NOT NULL,
    description   TEXT,
    head_agent_id TEXT,
    created_at    DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- Agents
CREATE TABLE IF NOT EXISTS agents (
    id            TEXT PRIMARY KEY,
    corp_id       TEXT NOT NULL REFERENCES corps(id),
    dept_id       TEXT REFERENCES departments(id),
    name          TEXT NOT NULL,
    role          TEXT NOT NULL,
    level         TEXT NOT NULL CHECK(level IN ('CEO','VP','Manager','IC')),
    reports_to    TEXT REFERENCES agents(id),
    provider      TEXT NOT NULL DEFAULT 'langchain',
    model         TEXT NOT NULL,
    workspace_dir TEXT,
    config        TEXT NOT NULL,
    permissions   TEXT,
    status        TEXT NOT NULL DEFAULT 'idle' CHECK(status IN ('idle','thinking','speaking','working','reporting','offline')),
    created_at    DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at    DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- Tasks
CREATE TABLE IF NOT EXISTS tasks (
    id           TEXT PRIMARY KEY,
    parent_id    TEXT REFERENCES tasks(id),
    corp_id      TEXT NOT NULL REFERENCES corps(id),
    title        TEXT NOT NULL,
    description  TEXT,
    assigned_to  TEXT REFERENCES agents(id),
    created_by   TEXT NOT NULL,
    status       TEXT NOT NULL DEFAULT 'created',
    priority     INTEGER DEFAULT 3 CHECK(priority BETWEEN 1 AND 5),
    room_id      TEXT,
    created_at   DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at   DATETIME DEFAULT CURRENT_TIMESTAMP,
    completed_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks(status);
CREATE INDEX IF NOT EXISTS idx_tasks_assigned ON tasks(assigned_to);

-- Chatrooms
CREATE TABLE IF NOT EXISTS chatrooms (
    id          TEXT PRIMARY KEY,
    corp_id     TEXT NOT NULL REFERENCES corps(id),
    name        TEXT NOT NULL,
    purpose     TEXT,
    task_id     TEXT REFERENCES tasks(id),
    phase       TEXT NOT NULL DEFAULT 'planning' CHECK(phase IN ('planning','execution','review')),
    status      TEXT NOT NULL DEFAULT 'active' CHECK(status IN ('active','archived')),
    created_by  TEXT NOT NULL,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
    archived_at DATETIME
);

-- Messages
CREATE TABLE IF NOT EXISTS messages (
    id          TEXT PRIMARY KEY,
    room_id     TEXT NOT NULL REFERENCES chatrooms(id),
    sender_id   TEXT NOT NULL,
    type        TEXT NOT NULL DEFAULT 'text',
    content     TEXT NOT NULL,
    metadata    TEXT,
    reply_to    TEXT REFERENCES messages(id),
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_messages_room ON messages(room_id, created_at);
CREATE INDEX IF NOT EXISTS idx_messages_sender ON messages(sender_id);

-- Room members
CREATE TABLE IF NOT EXISTS room_members (
    room_id    TEXT NOT NULL REFERENCES chatrooms(id),
    agent_id   TEXT NOT NULL REFERENCES agents(id),
    joined_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
    left_at    DATETIME,
    PRIMARY KEY (room_id, agent_id, joined_at)
);

-- Artifacts
CREATE TABLE IF NOT EXISTS artifacts (
    id          TEXT PRIMARY KEY,
    task_id     TEXT NOT NULL REFERENCES tasks(id),
    type        TEXT NOT NULL,
    name        TEXT NOT NULL,
    content     TEXT NOT NULL,
    agent_id    TEXT NOT NULL REFERENCES agents(id),
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- Memories
CREATE TABLE IF NOT EXISTS memories (
    id          TEXT PRIMARY KEY,
    scope       TEXT NOT NULL CHECK(scope IN ('agent','room','department','corp')),
    owner_id    TEXT NOT NULL,
    category    TEXT NOT NULL,
    content     TEXT NOT NULL,
    importance  REAL DEFAULT 0.5 CHECK(importance BETWEEN 0.0 AND 1.0),
    tags        TEXT,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
    accessed_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    expires_at  DATETIME
);
CREATE INDEX IF NOT EXISTS idx_memories_owner ON memories(owner_id, scope);
CREATE INDEX IF NOT EXISTS idx_memories_importance ON memories(importance DESC);

-- FTS5 for memory search (DSN_37: trigram tokenizer for CJK support)
CREATE VIRTUAL TABLE IF NOT EXISTS memories_fts USING fts5(
    content,
    category,
    tags,
    content=memories,
    content_rowid=rowid,
    tokenize='trigram'
);

-- Triggers to keep FTS in sync
CREATE TRIGGER IF NOT EXISTS memories_ai AFTER INSERT ON memories BEGIN
    INSERT INTO memories_fts(rowid, content, category, tags) VALUES (new.rowid, new.content, new.category, new.tags);
END;
CREATE TRIGGER IF NOT EXISTS memories_ad AFTER DELETE ON memories BEGIN
    INSERT INTO memories_fts(memories_fts, rowid, content, category, tags) VALUES ('delete', old.rowid, old.content, old.category, old.tags);
END;
CREATE TRIGGER IF NOT EXISTS memories_au AFTER UPDATE ON memories BEGIN
    INSERT INTO memories_fts(memories_fts, rowid, content, category, tags) VALUES ('delete', old.rowid, old.content, old.category, old.tags);
    INSERT INTO memories_fts(rowid, content, category, tags) VALUES (new.rowid, new.content, new.category, new.tags);
END;

-- Audit logs
CREATE TABLE IF NOT EXISTS audit_logs (
    id          TEXT PRIMARY KEY,
    corp_id     TEXT NOT NULL REFERENCES corps(id),
    agent_id    TEXT,
    action      TEXT NOT NULL,
    detail      TEXT,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_audit_corp ON audit_logs(corp_id, created_at);
CREATE INDEX IF NOT EXISTS idx_audit_agent ON audit_logs(agent_id, created_at);

-- Permission policies
CREATE TABLE IF NOT EXISTS permission_policies (
    id          TEXT PRIMARY KEY,
    agent_id    TEXT NOT NULL REFERENCES agents(id),
    resource    TEXT NOT NULL,
    action      TEXT NOT NULL,
    effect      TEXT NOT NULL CHECK(effect IN ('allow','deny')),
    conditions  TEXT,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_perms_agent ON permission_policies(agent_id);

-- Provider configs
CREATE TABLE IF NOT EXISTS provider_configs (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE,
    type        TEXT NOT NULL,
    config      TEXT NOT NULL,
    enabled     INTEGER NOT NULL DEFAULT 1,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
`

const ddlV2 = `
-- Artifact versions
CREATE TABLE IF NOT EXISTS artifact_versions (
    id          TEXT PRIMARY KEY,
    artifact_id TEXT NOT NULL REFERENCES artifacts(id),
    version     INTEGER NOT NULL,
    content     TEXT NOT NULL,
    author_id   TEXT NOT NULL REFERENCES agents(id),
    comment     TEXT,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_artifact_versions ON artifact_versions(artifact_id, version);

-- Artifact reviews
CREATE TABLE IF NOT EXISTS artifact_reviews (
    id          TEXT PRIMARY KEY,
    artifact_id TEXT NOT NULL REFERENCES artifacts(id),
    version     INTEGER NOT NULL,
    reviewer_id TEXT NOT NULL REFERENCES agents(id),
    status      TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','approved','rejected')),
    feedback    TEXT,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_artifact_reviews ON artifact_reviews(artifact_id, version);
`

const ddlV3 = `
-- Role templates
CREATE TABLE IF NOT EXISTS role_templates (
    id                     TEXT PRIMARY KEY,
    corp_id                TEXT NOT NULL REFERENCES corps(id),
    name                   TEXT NOT NULL,
    display_name           TEXT NOT NULL,
    level                  TEXT NOT NULL,
    default_provider       TEXT NOT NULL DEFAULT 'langchain',
    default_model          TEXT NOT NULL DEFAULT 'claude-sonnet-4-5',
    personality            TEXT,
    skills                 TEXT,
    system_prompt_template TEXT,
    created_at             DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(corp_id, name)
);

-- Scheduler configs
CREATE TABLE IF NOT EXISTS scheduler_configs (
    id                  TEXT PRIMARY KEY,
    corp_id             TEXT NOT NULL REFERENCES corps(id),
    max_turns_per_room  INTEGER NOT NULL DEFAULT 50,
    agent_think_timeout TEXT NOT NULL DEFAULT '120s',
    idle_room_timeout   TEXT NOT NULL DEFAULT '30m',
    default_strategy    TEXT NOT NULL DEFAULT 'round-robin',
    created_at          DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(corp_id)
);
`

// ============================================================
// Global DB DDL — shared data across all corps
// ============================================================

const ddlGlobalV1 = `
-- Corps index (global registry of all corps)
CREATE TABLE IF NOT EXISTS corps (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    mission     TEXT,
    config      TEXT,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- Role templates (shared across corps)
CREATE TABLE IF NOT EXISTS role_templates (
    id                     TEXT PRIMARY KEY,
    corp_id                TEXT NOT NULL,
    name                   TEXT NOT NULL,
    display_name           TEXT NOT NULL,
    level                  TEXT NOT NULL,
    default_provider       TEXT NOT NULL DEFAULT 'langchain',
    default_model          TEXT NOT NULL DEFAULT 'claude-sonnet-4-5',
    personality            TEXT,
    skills                 TEXT,
    system_prompt_template TEXT,
    created_at             DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(corp_id, name)
);

-- Provider configs (shared)
CREATE TABLE IF NOT EXISTS provider_configs (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE,
    type        TEXT NOT NULL,
    config      TEXT NOT NULL,
    enabled     INTEGER NOT NULL DEFAULT 1,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
`

// ============================================================
// Corp DB DDL — per-corp private data
// ============================================================

const ddlCorpV1 = `
-- Departments
CREATE TABLE IF NOT EXISTS departments (
    id            TEXT PRIMARY KEY,
    corp_id       TEXT NOT NULL,
    name          TEXT NOT NULL,
    description   TEXT,
    head_agent_id TEXT,
    created_at    DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- Agents
CREATE TABLE IF NOT EXISTS agents (
    id            TEXT PRIMARY KEY,
    corp_id       TEXT NOT NULL,
    dept_id       TEXT REFERENCES departments(id),
    name          TEXT NOT NULL,
    role          TEXT NOT NULL,
    level         TEXT NOT NULL CHECK(level IN ('CEO','VP','Manager','IC')),
    reports_to    TEXT REFERENCES agents(id),
    provider      TEXT NOT NULL DEFAULT 'langchain',
    model         TEXT NOT NULL,
    workspace_dir TEXT,
    config        TEXT NOT NULL,
    permissions   TEXT,
    status        TEXT NOT NULL DEFAULT 'idle' CHECK(status IN ('idle','thinking','speaking','working','reporting','offline')),
    created_at    DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at    DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- Tasks
CREATE TABLE IF NOT EXISTS tasks (
    id           TEXT PRIMARY KEY,
    parent_id    TEXT REFERENCES tasks(id),
    corp_id      TEXT NOT NULL,
    title        TEXT NOT NULL,
    description  TEXT,
    assigned_to  TEXT REFERENCES agents(id),
    created_by   TEXT NOT NULL,
    status       TEXT NOT NULL DEFAULT 'created',
    priority     INTEGER DEFAULT 3 CHECK(priority BETWEEN 1 AND 5),
    room_id      TEXT,
    created_at   DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at   DATETIME DEFAULT CURRENT_TIMESTAMP,
    completed_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks(status);
CREATE INDEX IF NOT EXISTS idx_tasks_assigned ON tasks(assigned_to);

-- Chatrooms
CREATE TABLE IF NOT EXISTS chatrooms (
    id          TEXT PRIMARY KEY,
    corp_id     TEXT NOT NULL,
    name        TEXT NOT NULL,
    purpose     TEXT,
    task_id     TEXT REFERENCES tasks(id),
    phase       TEXT NOT NULL DEFAULT 'planning' CHECK(phase IN ('planning','execution','review')),
    status      TEXT NOT NULL DEFAULT 'active' CHECK(status IN ('active','archived')),
    created_by  TEXT NOT NULL,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
    archived_at DATETIME
);

-- Messages
CREATE TABLE IF NOT EXISTS messages (
    id          TEXT PRIMARY KEY,
    room_id     TEXT NOT NULL REFERENCES chatrooms(id),
    sender_id   TEXT NOT NULL,
    type        TEXT NOT NULL DEFAULT 'text',
    content     TEXT NOT NULL,
    metadata    TEXT,
    reply_to    TEXT REFERENCES messages(id),
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_messages_room ON messages(room_id, created_at);
CREATE INDEX IF NOT EXISTS idx_messages_sender ON messages(sender_id);

-- Room members
CREATE TABLE IF NOT EXISTS room_members (
    room_id    TEXT NOT NULL REFERENCES chatrooms(id),
    agent_id   TEXT NOT NULL REFERENCES agents(id),
    joined_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
    left_at    DATETIME,
    PRIMARY KEY (room_id, agent_id, joined_at)
);

-- Artifacts
CREATE TABLE IF NOT EXISTS artifacts (
    id          TEXT PRIMARY KEY,
    task_id     TEXT NOT NULL REFERENCES tasks(id),
    type        TEXT NOT NULL,
    name        TEXT NOT NULL,
    content     TEXT NOT NULL,
    agent_id    TEXT NOT NULL REFERENCES agents(id),
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- Memories
CREATE TABLE IF NOT EXISTS memories (
    id          TEXT PRIMARY KEY,
    scope       TEXT NOT NULL CHECK(scope IN ('agent','room','department','corp')),
    owner_id    TEXT NOT NULL,
    category    TEXT NOT NULL,
    content     TEXT NOT NULL,
    importance  REAL DEFAULT 0.5 CHECK(importance BETWEEN 0.0 AND 1.0),
    tags        TEXT,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
    accessed_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    expires_at  DATETIME
);
CREATE INDEX IF NOT EXISTS idx_memories_owner ON memories(owner_id, scope);
CREATE INDEX IF NOT EXISTS idx_memories_importance ON memories(importance DESC);

-- FTS5 for memory search (DSN_37: trigram tokenizer for CJK support)
CREATE VIRTUAL TABLE IF NOT EXISTS memories_fts USING fts5(
    content,
    category,
    tags,
    content=memories,
    content_rowid=rowid,
    tokenize='trigram'
);

-- Triggers to keep FTS in sync
CREATE TRIGGER IF NOT EXISTS memories_ai AFTER INSERT ON memories BEGIN
    INSERT INTO memories_fts(rowid, content, category, tags) VALUES (new.rowid, new.content, new.category, new.tags);
END;
CREATE TRIGGER IF NOT EXISTS memories_ad AFTER DELETE ON memories BEGIN
    INSERT INTO memories_fts(memories_fts, rowid, content, category, tags) VALUES ('delete', old.rowid, old.content, old.category, old.tags);
END;
CREATE TRIGGER IF NOT EXISTS memories_au AFTER UPDATE ON memories BEGIN
    INSERT INTO memories_fts(memories_fts, rowid, content, category, tags) VALUES ('delete', old.rowid, old.content, old.category, old.tags);
    INSERT INTO memories_fts(rowid, content, category, tags) VALUES (new.rowid, new.content, new.category, new.tags);
END;

-- Audit logs
CREATE TABLE IF NOT EXISTS audit_logs (
    id          TEXT PRIMARY KEY,
    corp_id     TEXT NOT NULL,
    agent_id    TEXT,
    action      TEXT NOT NULL,
    detail      TEXT,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_audit_corp ON audit_logs(corp_id, created_at);
CREATE INDEX IF NOT EXISTS idx_audit_agent ON audit_logs(agent_id, created_at);

-- Permission policies
CREATE TABLE IF NOT EXISTS permission_policies (
    id          TEXT PRIMARY KEY,
    agent_id    TEXT NOT NULL REFERENCES agents(id),
    resource    TEXT NOT NULL,
    action      TEXT NOT NULL,
    effect      TEXT NOT NULL CHECK(effect IN ('allow','deny')),
    conditions  TEXT,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_perms_agent ON permission_policies(agent_id);

-- Scheduler configs
CREATE TABLE IF NOT EXISTS scheduler_configs (
    id                  TEXT PRIMARY KEY,
    corp_id             TEXT NOT NULL,
    max_turns_per_room  INTEGER NOT NULL DEFAULT 50,
    agent_think_timeout TEXT NOT NULL DEFAULT '120s',
    idle_room_timeout   TEXT NOT NULL DEFAULT '30m',
    default_strategy    TEXT NOT NULL DEFAULT 'round-robin',
    created_at          DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(corp_id)
);
`

const ddlCorpV2 = `
-- Artifact versions
CREATE TABLE IF NOT EXISTS artifact_versions (
    id          TEXT PRIMARY KEY,
    artifact_id TEXT NOT NULL REFERENCES artifacts(id),
    version     INTEGER NOT NULL,
    content     TEXT NOT NULL,
    author_id   TEXT NOT NULL REFERENCES agents(id),
    comment     TEXT,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_artifact_versions ON artifact_versions(artifact_id, version);

-- Artifact reviews
CREATE TABLE IF NOT EXISTS artifact_reviews (
    id          TEXT PRIMARY KEY,
    artifact_id TEXT NOT NULL REFERENCES artifacts(id),
    version     INTEGER NOT NULL,
    reviewer_id TEXT NOT NULL REFERENCES agents(id),
    status      TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','approved','rejected')),
    feedback    TEXT,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_artifact_reviews ON artifact_reviews(artifact_id, version);
`

const ddlCorpV3 = `
-- This is intentionally empty: role templates and scheduler configs
-- are already handled in corp v1. Kept for version parity with the
-- single-DB migration sequence.
`

const ddlCorpV4 = `
-- Phase column already exists in ddlCorpV1.
-- This migration kept for version parity; no schema changes needed.
SELECT 1;
`

const ddlCorpV5 = `
-- User read status per room (tracks last-read timestamp for unread badges).
CREATE TABLE IF NOT EXISTS user_read_status (
    room_id     TEXT NOT NULL REFERENCES chatrooms(id),
    user_id     TEXT NOT NULL,
    last_read_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (room_id, user_id)
);

-- FTS5 for message search
CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(
    content,
    content=messages,
    content_rowid=rowid
);

-- Triggers to keep message FTS in sync
CREATE TRIGGER IF NOT EXISTS messages_fts_ai AFTER INSERT ON messages BEGIN
    INSERT INTO messages_fts(rowid, content) VALUES (new.rowid, new.content);
END;
CREATE TRIGGER IF NOT EXISTS messages_fts_ad AFTER DELETE ON messages BEGIN
    INSERT INTO messages_fts(messages_fts, rowid, content) VALUES ('delete', old.rowid, old.content);
END;
CREATE TRIGGER IF NOT EXISTS messages_fts_au AFTER UPDATE ON messages BEGIN
    INSERT INTO messages_fts(messages_fts, rowid, content) VALUES ('delete', old.rowid, old.content);
    INSERT INTO messages_fts(rowid, content) VALUES (new.rowid, new.content);
END;

-- Backfill FTS for existing messages
INSERT INTO messages_fts(rowid, content) SELECT rowid, content FROM messages;
`

const ddlCorpV6 = `
-- social_edges: social relationship graph
CREATE TABLE IF NOT EXISTS social_edges (
    id          TEXT PRIMARY KEY,
    from_id     TEXT NOT NULL,
    to_id       TEXT NOT NULL,
    edge_type   TEXT NOT NULL,
    weight      REAL NOT NULL DEFAULT 0,
    event_count INTEGER NOT NULL DEFAULT 1,
    last_update TEXT NOT NULL,
    created_at  TEXT NOT NULL DEFAULT (datetime('now')),
    UNIQUE(from_id, to_id, edge_type)
);
CREATE INDEX IF NOT EXISTS idx_social_edges_from ON social_edges(from_id);
CREATE INDEX IF NOT EXISTS idx_social_edges_to   ON social_edges(to_id);

-- topic_snapshots: topic snapshot (one per room, UNIQUE on room_id for upsert)
CREATE TABLE IF NOT EXISTS topic_snapshots (
    id          TEXT PRIMARY KEY,
    room_id     TEXT NOT NULL UNIQUE,
    summary     TEXT NOT NULL DEFAULT '',
    keywords    TEXT NOT NULL DEFAULT '[]',
    msg_count   INTEGER NOT NULL DEFAULT 0,
    created_at  TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at  TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX IF NOT EXISTS idx_topic_snapshots_room ON topic_snapshots(room_id);

-- Add participation_config column to agents table
ALTER TABLE agents ADD COLUMN participation_config TEXT NOT NULL DEFAULT '{}';
`

const ddlCorpV7 = `
-- decision_records: perception decision records (observability)
CREATE TABLE IF NOT EXISTS decision_records (
    id               TEXT PRIMARY KEY,
    event_id         TEXT NOT NULL,
    agent_id         TEXT NOT NULL,
    room_id          TEXT NOT NULL,
    graph_score      REAL NOT NULL DEFAULT 0,
    semantic_score   REAL NOT NULL DEFAULT 0,
    topic_score      REAL NOT NULL DEFAULT 0,
    composite_score  REAL NOT NULL DEFAULT 0,
    decision         TEXT NOT NULL,
    monologue_action TEXT NOT NULL DEFAULT '',
    final_action     TEXT NOT NULL,
    reasoning        TEXT NOT NULL DEFAULT '',
    created_at       TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX IF NOT EXISTS idx_decision_records_agent ON decision_records(agent_id);
CREATE INDEX IF NOT EXISTS idx_decision_records_room  ON decision_records(room_id);
CREATE INDEX IF NOT EXISTS idx_decision_records_event ON decision_records(event_id);
`

const ddlCorpV8 = `
-- sandbox_zones: trusted directory zones per agent
CREATE TABLE IF NOT EXISTS sandbox_zones (
    id          TEXT PRIMARY KEY,
    agent_id    TEXT NOT NULL,
    zone_path   TEXT NOT NULL,
    permissions INTEGER NOT NULL DEFAULT 3,
    recursive   INTEGER NOT NULL DEFAULT 1,
    description TEXT,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(agent_id, zone_path)
);
CREATE INDEX IF NOT EXISTS idx_sandbox_zones_agent ON sandbox_zones(agent_id);

-- command_policies: per-agent command execution and network policies
CREATE TABLE IF NOT EXISTS command_policies (
    id              TEXT PRIMARY KEY,
    agent_id        TEXT NOT NULL UNIQUE,
    allow_safe      INTEGER NOT NULL DEFAULT 1,
    allow_moderate  INTEGER NOT NULL DEFAULT 1,
    allow_dangerous INTEGER NOT NULL DEFAULT 0,
    denied_commands  TEXT DEFAULT '',
    allowed_commands TEXT DEFAULT '',
    allow_outbound  INTEGER NOT NULL DEFAULT 0,
    allowed_hosts   TEXT DEFAULT '',
    denied_hosts    TEXT DEFAULT '',
    created_at      DATETIME DEFAULT CURRENT_TIMESTAMP
);
`

const ddlCorpV9 = `
-- Add room_type to distinguish group chats from direct (1-on-1) conversations.
ALTER TABLE chatrooms ADD COLUMN room_type TEXT NOT NULL DEFAULT 'group';

-- Back-fill existing DM rooms created via FindOrCreateDM (name convention "dm:*")
-- or frontend convention (purpose starts with "direct:").
UPDATE chatrooms SET room_type = 'direct' WHERE name LIKE 'dm:%' OR purpose LIKE 'direct:%';
`

const ddlCorpV10 = `
-- Add stream_output toggle to scheduler_configs (1 = streaming, 0 = whole-output).
ALTER TABLE scheduler_configs ADD COLUMN stream_output INTEGER NOT NULL DEFAULT 1;
`

// ddlV11 adds category and max_count to role_templates (single-DB mode).
const ddlV11 = `
ALTER TABLE role_templates ADD COLUMN category TEXT NOT NULL DEFAULT 'engineering';
ALTER TABLE role_templates ADD COLUMN max_count INTEGER NOT NULL DEFAULT 0;
`

// ddlGlobalV2 adds category and max_count to role_templates (global DB mode).
const ddlGlobalV2 = `
ALTER TABLE role_templates ADD COLUMN category TEXT NOT NULL DEFAULT 'engineering';
ALTER TABLE role_templates ADD COLUMN max_count INTEGER NOT NULL DEFAULT 0;
`

// ddlGlobalV3 adds the encryption_keys table for API key encryption.
const ddlGlobalV3 = `
CREATE TABLE IF NOT EXISTS encryption_keys (
    id          TEXT PRIMARY KEY,
    public_key  TEXT NOT NULL,
    private_key TEXT NOT NULL,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
`

// ddlGlobalV4 adds the app_settings table (DSN_32 §4.5.2). Key/value store for
// global application preferences that can be edited at runtime via the
// management API (currently: uv.binary_path — the user-configured uv binary
// path). Uses CREATE TABLE IF NOT EXISTS so the migration is idempotent and
// does not disturb existing data on re-runs.
const ddlGlobalV4 = `
CREATE TABLE IF NOT EXISTS app_settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
`

// ddlCorpV11 adds orchestration_mode and orchestration_config to chatrooms (DSN_27).
// Existing rooms are all backfilled to freeform (NOT NULL DEFAULT 'freeform' covers them automatically).
const ddlCorpV11 = `
-- Add orchestration mode + config to chatrooms (DSN_27 Phase 1).
ALTER TABLE chatrooms ADD COLUMN orchestration_mode TEXT NOT NULL DEFAULT 'freeform';
ALTER TABLE chatrooms ADD COLUMN orchestration_config TEXT NOT NULL DEFAULT '';
`

// ddlCorpV12 adds reason and selected_by to decision_records (DSN_27 Phase 1).
const ddlCorpV12 = `
-- Add reason + selected_by audit fields to decision_records (DSN_27 Phase 1).
ALTER TABLE decision_records ADD COLUMN reason TEXT NOT NULL DEFAULT '';
ALTER TABLE decision_records ADD COLUMN selected_by TEXT NOT NULL DEFAULT '';
`

// ddlCorpV13 creates the skill registry tables (DSN_24 §5.1-5.3 / DSN_33).
// Three tables: skills (master registry), agent_skills (per-agent grants),
// skill_role_defaults (per-OrgLevel defaults). The skills.file_path column
// may point to either a .md file (single-file skill) or a directory containing
// SKILL.md + bundled references (DSN_33 §9) — this is a semantic convention,
// not a DDL change.
const ddlCorpV13 = `
-- skills: skill master registry (DSN_24 §5.1)
CREATE TABLE IF NOT EXISTS skills (
    id           TEXT PRIMARY KEY,
    corp_id      TEXT NOT NULL,
    name         TEXT NOT NULL,
    source       TEXT NOT NULL CHECK(source IN ('workspace','claude')),
    description  TEXT NOT NULL DEFAULT '',
    file_path    TEXT,
    enabled      INTEGER NOT NULL DEFAULT 1,
    content_hash TEXT,
    created_at   DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at   DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(corp_id, name, source)
);
CREATE INDEX IF NOT EXISTS idx_skills_source ON skills(source);

-- agent_skills: agent <-> skill authorization mapping (DSN_24 §5.2)
CREATE TABLE IF NOT EXISTS agent_skills (
    id         TEXT PRIMARY KEY,
    agent_id   TEXT NOT NULL REFERENCES agents(id),
    skill_id   TEXT NOT NULL REFERENCES skills(id),
    granted_by TEXT NOT NULL DEFAULT 'system',
    granted_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(agent_id, skill_id)
);
CREATE INDEX IF NOT EXISTS idx_agent_skills_agent ON agent_skills(agent_id);
CREATE INDEX IF NOT EXISTS idx_agent_skills_skill ON agent_skills(skill_id);

-- skill_role_defaults: per-OrgLevel default grants (DSN_24 §5.3)
CREATE TABLE IF NOT EXISTS skill_role_defaults (
    id        TEXT PRIMARY KEY,
    skill_id  TEXT NOT NULL REFERENCES skills(id),
    org_level TEXT NOT NULL CHECK(org_level IN ('CEO','VP','Manager','IC')),
    UNIQUE(skill_id, org_level)
);
`

// ddlCorpV14 adds the corp-level default agent backend + langchain partner to
// scheduler_configs. Both columns carry NOT NULL DEFAULTs so existing DBs
// migrate cleanly to the compiled-in defaults (claude_sdk / anthropic) without
// a backfill — same pattern as the stream_output toggle (ddlCorpV10).
const ddlCorpV14 = `
-- Corp-level default agent backend (claude_sdk | langchain) and the default
-- langchain partner used when agents boot without an explicit provider.
ALTER TABLE scheduler_configs ADD COLUMN agent_backend TEXT NOT NULL DEFAULT 'claude_sdk';
ALTER TABLE scheduler_configs ADD COLUMN langchain_partner TEXT NOT NULL DEFAULT 'anthropic';
`

// ddlCorpV15 adds expected_artifacts to tasks — the deliverable paths a
// task must produce, checked by the Stop-hook artifact validator when the
// agent claims completion (harness ②: trust the file system, not self-reporting). Stored as a
// JSON array of paths relative to the agent's working scope.
const ddlCorpV15 = `
ALTER TABLE tasks ADD COLUMN expected_artifacts TEXT NOT NULL DEFAULT '[]';
`

// ddlCorpV16 extends the skills.source CHECK to allow 'bundled' (DSN_34 §10 /
// DSN_39 §4) and adds agent_skills.pinned — the non-detachable flag for role
// default skills. SQLite cannot ALTER a CHECK constraint, so skills is rebuilt
// with the standard rename→create→copy→drop dance. Three verified traps
// (driver behavior confirmed by schema probe, see DSN_39 §4):
//   - legacy_alter_table=ON around RENAME: reference rewriting on RENAME is
//     governed by this pragma (NOT by foreign_keys) — without it, the child
//     FK clauses in agent_skills/skill_role_defaults get rewritten to point at
//     the soon-to-be-dropped renamed table, and every later INSERT fails with
//     "no such table: main.skills_old_v13".
//   - foreign_keys=OFF guards DROP TABLE: with FK on, DROP runs an implicit
//     DELETE FROM that trips the child-row check on DBs with existing grants.
//     The trailing ON restores the per-connection DSN default (both Open and
//     OpenMemory enable it).
//   - the source index is created AFTER dropping the old table: RENAME carries
//     indexes along, so an earlier CREATE INDEX IF NOT EXISTS would silently
//     skip (the name still lives on the renamed table) and then vanish with it.
//
// The copy lists columns explicitly (never SELECT *) to survive column drift.
const ddlCorpV16 = `
PRAGMA foreign_keys=OFF;
PRAGMA legacy_alter_table=ON;
ALTER TABLE skills RENAME TO skills_old_v13;
CREATE TABLE skills (
    id           TEXT PRIMARY KEY,
    corp_id      TEXT NOT NULL,
    name         TEXT NOT NULL,
    source       TEXT NOT NULL CHECK(source IN ('workspace','claude','bundled')),
    description  TEXT NOT NULL DEFAULT '',
    file_path    TEXT,
    enabled      INTEGER NOT NULL DEFAULT 1,
    content_hash TEXT,
    created_at   DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at   DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(corp_id, name, source)
);
INSERT INTO skills (id, corp_id, name, source, description, file_path, enabled, content_hash, created_at, updated_at)
SELECT id, corp_id, name, source, description, file_path, enabled, content_hash, created_at, updated_at FROM skills_old_v13;
DROP TABLE skills_old_v13;
PRAGMA legacy_alter_table=OFF;
PRAGMA foreign_keys=ON;
CREATE INDEX IF NOT EXISTS idx_skills_source ON skills(source);
ALTER TABLE agent_skills ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0;
`

// ddlCorpV17 creates the mcp_services corp table (DSN_40 §4.1): user-managed
// external MCP servers assembled onto agents. name doubles as the MCP server
// key (mcp__<name>__<tool>) and is constrained to the open-spec skill charset
// by the API layer. env/headers blobs may hold secrets — they are stored
// encrypted by the caller (engine codec) and never leave the backend in
// plaintext (DTOs expose only *_configured booleans).
const ddlCorpV17 = `
CREATE TABLE IF NOT EXISTS mcp_services (
    id         TEXT PRIMARY KEY,
    corp_id    TEXT NOT NULL,
    name       TEXT NOT NULL,
    transport  TEXT NOT NULL CHECK(transport IN ('stdio','sse','http')),
    command    TEXT NOT NULL DEFAULT '',
    args       TEXT NOT NULL DEFAULT '[]',
    env        TEXT,
    url        TEXT NOT NULL DEFAULT '',
    headers    TEXT,
    enabled    INTEGER NOT NULL DEFAULT 1,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(corp_id, name)
);
CREATE INDEX IF NOT EXISTS idx_mcp_services_corp ON mcp_services(corp_id);
`

// ddlCorpV18 extends decision_records with the decision-engine audit columns
// (DSN_44 §4.6): which engine judged the CONSIDER zone, its noul probability,
// the run mode at judgment time, and the engine call latency. Old rows carry
// zero values (engine=” means the legacy paths — same backward-compatibility
// convention as the reason/selected_by columns in ddlCorpV12).
const ddlCorpV18 = `
ALTER TABLE decision_records ADD COLUMN engine TEXT NOT NULL DEFAULT '';
ALTER TABLE decision_records ADD COLUMN engine_probability REAL NOT NULL DEFAULT 0;
ALTER TABLE decision_records ADD COLUMN engine_mode TEXT NOT NULL DEFAULT '';
ALTER TABLE decision_records ADD COLUMN engine_latency_ms INTEGER NOT NULL DEFAULT 0;
`

// ddlCorpV19 retires the Claude Agent SDK (DSN_45). Corpit now runs only on
// projanvil's langchain-golang engine, so every stored reference to the old
// engines is repointed at startup-upgrade time:
//
//   - scheduler_configs.agent_backend 'claude_sdk' → 'langchain'. The column
//     DEFAULT stays 'claude_sdk' for databases created before this migration
//     (SQLite bakes the default into the CREATE TABLE), which is why the row
//     UPDATE is required rather than relying on the default alone.
//   - agents.provider 'claude' (SDK subprocess) and 'claude-api' (direct
//     Anthropic HTTP) → 'langchain'. Agents keep whatever partner their
//     config JSON already declares; a missing "partner" is repaired by
//     engine.healClaudeProviderConfigs, which also re-types the stored
//     credential rows.
//
// Idempotent: both UPDATEs are no-ops once no matching rows remain.
const ddlCorpV19 = `
UPDATE scheduler_configs SET agent_backend = 'langchain' WHERE agent_backend = 'claude_sdk';
UPDATE agents SET provider = 'langchain' WHERE provider IN ('claude', 'claude-api');
`

// ddlCorpV20b adds scheduler_configs.skill_scan_source — the persisted
// external skill scan directory (DSN_47 §9.4, T32). Set by the
// ScanExternalSkills handler when the operator scans a custom path; injected
// back into the scanner at StartWithCorpID so the path survives restarts.
// Empty string means "use the default ~/.claude/skills". Registered as corp
// V21 and single-DB V24 (constant follows the first-landed-version-minus-one
// naming convention; the "b" suffix avoids clashing with the ddlCorpV20
// numbering already consumed by ddlCorpV19's registration). The global DB has
// no scheduler_configs table and needs no migration.
const ddlCorpV20b = `
ALTER TABLE scheduler_configs ADD COLUMN skill_scan_source TEXT NOT NULL DEFAULT '';
`

// ddlCorpV21 adds task_runs — one row per background work cycle on a task.
// A run is written as 'running' when the cycle claims the task and closed as
// succeeded / failed / interrupted when it ends, carrying the agent's report
// or the error. It is the durable record pollers read (GET /tasks/:id, the
// corpit_get_task_result tool) and the anchor of crash recovery: a fresh
// process has no live cycles, so every 'running' row it finds is an orphan.
// The partial unique index allows at most one running attempt per task — the
// claim that keeps two cycles from working the same task.
// Registered as corp V22 and single-DB V26; the global DB has no tasks table.
const ddlCorpV21 = `
CREATE TABLE IF NOT EXISTS task_runs (
    id          TEXT PRIMARY KEY,
    task_id     TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    agent_id    TEXT NOT NULL,
    status      TEXT NOT NULL DEFAULT 'running' CHECK(status IN ('running','succeeded','failed','interrupted')),
    report      TEXT NOT NULL DEFAULT '',
    error       TEXT NOT NULL DEFAULT '',
    started_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    finished_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_task_runs_task ON task_runs(task_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_task_runs_one_running ON task_runs(task_id) WHERE status = 'running';
`

// ddlCorpV22 adds task_steps — the assignee's published plan for a task.
// Rows are written by the corpit_update_plan tool call itself (the call is
// the persistence; there is no separate sync step) and replaced wholesale on
// each call. Registered as corp V23 and single-DB V27.
const ddlCorpV22 = `
CREATE TABLE IF NOT EXISTS task_steps (
    id         TEXT PRIMARY KEY,
    task_id    TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    run_id     TEXT NOT NULL DEFAULT '',
    idx        INTEGER NOT NULL,
    title      TEXT NOT NULL,
    status     TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','in_progress','done')),
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_task_steps_task ON task_steps(task_id);
`

// ddlCorpV23 (P1b) adds task_steps.result — the outcome text of a done step,
// injected into the work prompt when a task resumes — and tasks.archived_at —
// the human-only soft archive (NULL = active; archived tasks leave the board
// but keep steps, runs and audit). Registered as corp V24 and single-DB V28.
const ddlCorpV23 = `
ALTER TABLE task_steps ADD COLUMN result TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN archived_at DATETIME;
`

// ddlCorpV24 adds the room admin. An empty value means the human operator is
// the admin: invite requests go to the human ask card. A non-empty agent ID
// routes the request to that agent for a reasoned decision instead.
// Registered as corp V25 and full-schema V30.
const ddlCorpV24 = `
ALTER TABLE chatrooms ADD COLUMN admin_agent_id TEXT NOT NULL DEFAULT '';
`

// ddlCorpV25 stores the free-form reasoning the model produced in the
// explicit decide stage (provider.ReplyDecision.Thinking). The thinking page
// reads it as the agent's thought process; old rows keep an empty string.
//
// The second statement adds an index for the created_at DESC, id DESC order
// the decision list uses. Without it the list sorts the whole table on every
// page load.
//
// decision_records lives in the corp database, so this belongs to the corp
// chain (V26) and the full-schema chain (V31) — never to the global chain.
const ddlCorpV25 = `
ALTER TABLE decision_records ADD COLUMN thinking_text TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_decision_records_created ON decision_records(created_at DESC, id DESC);
`

// ddlCorpV26 removes two pieces of machine state that product never used.
//
// chatrooms.phase drove a planning/execution/review lifecycle that an internal
// timer advanced on its own (8 messages or 30 minutes, whichever came first)
// and that switched the room between round-robin and mention-only dispatch.
// Rooms are conversation containers, not task state machines: the phase column
// is gone and a group room now dispatches every human message to every member,
// with the decide stage deciding who actually speaks.
//
// scheduler_configs.default_strategy held "round-robin" and had no reader.
const ddlCorpV26 = `
ALTER TABLE chatrooms DROP COLUMN phase;
ALTER TABLE scheduler_configs DROP COLUMN default_strategy;
`

// ddlCorpV27 persists the room context boundary used by /clear and /compact.
//
// boundary_message_id is the newest message already accounted for by the
// context state. Every agent's next assembled context reads only messages
// strictly after it. summary is the folded history produced by /compact and
// injected as a synthetic system message at the head of that window.
// Neither command deletes rows from messages: the chat history stays intact.
const ddlCorpV27 = `
CREATE TABLE IF NOT EXISTS room_context_state (
    room_id              TEXT PRIMARY KEY,
    boundary_message_id  TEXT NOT NULL DEFAULT '',
    summary              TEXT NOT NULL DEFAULT '',
    updated_at           TEXT NOT NULL
);
`

// ddlCorpV28 adds idempotency_records — the result cache for MCP tool side
// effects (DSN_55 §4.3). The key is agent_id + tool + sha256(canonical_args)
// + turn_id, so a retried call replays the recorded result instead of running
// the tool a second time. Status is a claim lifecycle: in_flight is written
// before execution, then finished as done (with result JSON) or failed (with
// the error text). DeleteExpired implements the TTL cleanup; there is no
// automatic expiry policy in this round.
//
// Registered as corp V29 and full-schema V34 (the corp V28 slot was already
// taken by ddlCorpV27); the global DB has no need for corp-side records.
const ddlCorpV28 = `
CREATE TABLE IF NOT EXISTS idempotency_records (
    idempotency_key TEXT PRIMARY KEY,
    status          TEXT NOT NULL CHECK(status IN ('in_flight','done','failed')),
    result          TEXT NOT NULL DEFAULT '',
    error           TEXT NOT NULL DEFAULT '',
    created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    finished_at     DATETIME
);
CREATE INDEX IF NOT EXISTS idx_idempotency_created ON idempotency_records(created_at);
`

// ddlGlobalV8 adds the capability grant set to role templates.
//
// Capabilities replace job titles as the authorization unit: a tool is exposed
// only when its owning capability is granted, so an executive position that
// lacks exec.shell cannot emit a shell call at all. The column starts empty;
// SyncRoleTemplates fills it on the next boot from the template YAML, and
// PatchAgentDefaults re-derives every agent's tool surface from it.
//
// role_templates lives in the global database, so this belongs to the global
// chain (V8) and the full-schema chain (V29).
const ddlGlobalV8 = `
ALTER TABLE role_templates ADD COLUMN capabilities TEXT NOT NULL DEFAULT '';
`

// ddlGlobalV7 records which corp template a company was seeded from.
// SyncRoleTemplates reads it to decide which role set to sync, so that a game
// studio stops inheriting the IT studio's engineers on every restart.
//
// corps lives in the global database, so this belongs to the global chain
// (V7) and the full-schema chain (V25) — never to the per-corp chain, which
// has no corps table. Every corp predating the template registry was seeded
// with the IT studio org shape, so the default pins them to it-studio.
const ddlGlobalV7 = `
ALTER TABLE corps ADD COLUMN template_id TEXT NOT NULL DEFAULT 'it-studio';
`

// ddlV21b retires the legacy "claude"/"claude-api" default_provider values in
// role_templates (DSN_47 §5.2.6). agents.provider was already fixed by
// ddlCorpV19 (corp V20 / single V21). Registered as single V22 and global V5 —
// the corp DB has no role_templates table and needs no migration.
const ddlV21b = `
UPDATE role_templates SET default_provider='langchain' WHERE default_provider IN ('claude','claude-api');
`

// ddlGlobalV6 strips the retired "model" key from provider_configs.config
// (DSN_47 §5.2.1, decision 9.2: provider profiles carry credentials only).
// Rows whose config lacks the key — or is not valid JSON — are left
// untouched. Registered as single V23 and global V6; the corp DB has no
// provider_configs table and needs no migration.
const ddlGlobalV6 = `
UPDATE provider_configs
SET config = json_remove(config, '$.model')
WHERE json_valid(config) AND json_type(config, '$.model') IS NOT NULL;
`

// ddlMemoriesFTSTrigramRebuild rebuilds the memories_fts virtual table with
// the trigram tokenizer to fix CJK substring search (DSN_37).
//
// SQLite FTS5 tokenizer is fixed at CREATE VIRTUAL TABLE time and cannot be
// altered in place. This migration drops the old unicode61-based FTS table and
// recreates it with tokenize='trigram', then backfills from the authoritative
// memories table and restores sync triggers.
//
// Idempotent: safe for fresh DBs (ddlV1/ddlCorpV1 already use trigram; this
// rebuilds to the same tokenizer) and existing DBs (unicode61 → trigram). The
// DROP IF EXISTS guards make it safe to re-run.
//
// Backfill column order MUST match the INSERT column list and the sync
// triggers: (rowid, content, category, tags). An earlier draft swapped category
// and tags — FTS5 external-content backfill binds by position, so such a swap
// silently corrupts the category/tags index columns.
const ddlMemoriesFTSTrigramRebuild = `
-- 1. Drop old triggers (they reference the old FTS table)
DROP TRIGGER IF EXISTS memories_ai;
DROP TRIGGER IF EXISTS memories_ad;
DROP TRIGGER IF EXISTS memories_au;

-- 2. Drop old FTS table (unicode61 tokenizer)
DROP TABLE IF EXISTS memories_fts;

-- 3. Create new FTS table with trigram tokenizer
CREATE VIRTUAL TABLE memories_fts USING fts5(
    content,
    category,
    tags,
    content=memories,
    content_rowid=rowid,
    tokenize='trigram'
);

-- 4. Recreate sync triggers (identical to ddlV1/ddlCorpV1 originals)
CREATE TRIGGER memories_ai AFTER INSERT ON memories BEGIN
    INSERT INTO memories_fts(rowid, content, category, tags)
    VALUES (new.rowid, new.content, new.category, new.tags);
END;
CREATE TRIGGER memories_ad AFTER DELETE ON memories BEGIN
    INSERT INTO memories_fts(memories_fts, rowid, content, category, tags)
    VALUES ('delete', old.rowid, old.content, old.category, old.tags);
END;
CREATE TRIGGER memories_au AFTER UPDATE ON memories BEGIN
    INSERT INTO memories_fts(memories_fts, rowid, content, category, tags)
    VALUES ('delete', old.rowid, old.content, old.category, old.tags);
    INSERT INTO memories_fts(rowid, content, category, tags)
    VALUES (new.rowid, new.content, new.category, new.tags);
END;

-- 5. Backfill FTS index from authoritative memories table.
-- Column order MUST match the INSERT column list (rowid, content, category, tags).
-- COALESCE(tags, '') handles possible NULL tags values.
INSERT INTO memories_fts(rowid, content, category, tags)
SELECT rowid, content, category, COALESCE(tags, '') FROM memories;
`
