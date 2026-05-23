## 9. 数据模型设计 (SQLite)

### 9.1 ER 图（所有功能性配置数据库化）

```
┌─────────────┐     ┌──────────────┐     ┌─────────────────┐
│   corps     │     │ departments  │     │    agents       │
├─────────────┤     ├──────────────┤     ├─────────────────┤
│ id          │◄─┐  │ id           │◄─┐  │ id              │
│ name        │  │  │ corp_id ────►│  │  │ dept_id ───────►│
│ mission     │  │  │ name         │  │  │ name            │
│ created_at  │  │  │ description  │  │  │ role            │
└─────────────┘  │  │ head_agent_id│  │  │ level           │
                 │  └──────────────┘  │  │ reports_to      │
                 │                    │  │ config (JSON)   │
                 │                    │  │ participation   │
                 │                    │  │   _config (JSON)│
                 │                    │  │ status          │
                 │                    │  └──────┬──────────┘
                 │                    │         │
                 │                    │         │
┌─────────────┐  │  ┌──────────────┐  │  ┌──────▼──────┐
│  chatrooms  │  │  │ room_members │  │  │  memories   │
├─────────────┤  │  ├──────────────┤  │  ├─────────────┤
│ id          │◄─┼──│ room_id      │  │  │ id          │
│ corp_id ───►│  │  │ agent_id ───►│──┘  │ scope       │
│ name        │  │  │ joined_at    │     │ owner_id    │
│ purpose     │  │  │ left_at      │     │ category    │
│ task_id     │  │  └──────────────┘     │ content     │
│ room_type   │  │                       │ importance  │
│ phase       │  │  ┌──────────────┐     │ tags (JSON) │
│ status      │  │  │  messages    │     │ created_at  │
│ created_by  │  │  ├──────────────┤     │ accessed_at │
│ created_at  │  │  │ id           │     └─────────────┘
│ archived_at │  │  │ room_id ────►│
└─────────────┘  │  │ sender_id ──►│     ┌─────────────┐
                 │  │ type         │     │   tasks     │
                 │  │ content      │     ├─────────────┤
                 │  │ metadata(JSON│     │ id          │
                 │  │ reply_to     │     │ parent_id   │
                 │  │ created_at   │     │ corp_id ───►│
                 │  └──────────────┘     │ title       │
                 │                       │ description │
                 │  ┌──────────────┐     │ assigned_to │
                 │  │  artifacts   │     │ status      │
                 │  ├──────────────┤     │ room_id     │
                 │  │ id           │     │ created_at  │
                 │  │ task_id      │     │ completed_at│
                 │  │ type         │     └─────────────┘
                 │  │ name         │
                 │  │ content      │     ┌─────────────┐     ┌──────────────────┐
                 │  │ agent_id     │     │ audit_logs  │     │ artifact_versions│
                 │  │ created_at   │     ├─────────────┤     ├──────────────────┤
                 │  └──────────────┘     │ id          │     │ id               │
                 │                       │ corp_id     │     │ artifact_id ────►│
                 └───────────────────────│ agent_id    │     │ version          │
                                         │ action      │     │ content          │
                                         │ detail(JSON)│     │ author_id        │
                                         │ created_at  │     │ comment          │
                                         └─────────────┘     └──────────────────┘
┌───────────────┐
│ providers     │   ┌──────────────────┐  ┌──────────────────┐
├───────────────┤   │ social_edges     │  │ topic_snapshots  │
│ id            │   ├──────────────────┤  ├──────────────────┤
│ name          │   │ id               │  │ id               │
│ type          │   │ from_id          │  │ room_id          │
│ config (JSON) │   │ to_id            │  │ summary          │
│ enabled       │   │ edge_type        │  │ keywords (JSON)  │
│ created_at    │   │ weight           │  │ msg_count        │
└───────────────┘   │ event_count      │  │ created_at       │
                    │ last_update      │  │ updated_at       │
┌─────────────────┐ │ created_at       │  └──────────────────┘
│decision_records │ └──────────────────┘
├─────────────────┤  ┌──────────────────┐  ┌──────────────────┐
│ id              │  │ sandbox_zones    │  │ command_policies │
│ event_id        │  ├──────────────────┤  ├──────────────────┤
│ agent_id        │  │ id               │  │ id               │
│ room_id         │  │ agent_id         │  │ agent_id         │
│ graph_score     │  │ zone_path        │  │ allow_safe       │
│ semantic_score  │  │ permissions      │  │ allow_moderate   │
│ topic_score     │  │ recursive        │  │ allow_dangerous  │
│ composite_score │  │ description      │  │ denied_commands  │
│ decision        │  └──────────────────┘  │ allowed_commands │
│ actions (JSON)  │                        │ allow_outbound   │
│ reasoning       │  ┌──────────────────┐  │ allowed_hosts    │
│ created_at      │  │scheduler_configs │  │ denied_hosts     │
└─────────────────┘  ├──────────────────┤  └──────────────────┘
                    │ id               │
                    │ corp_id          │  ┌──────────────────┐
                    │ max_turns_per_   │  │ user_read_status │
                    │   room           │  ├──────────────────┤
                    │ agent_think_     │  │ room_id          │
                    │   timeout        │  │ user_id          │
                    │ idle_room_       │  │ last_read_at     │
                    │   timeout        │  └──────────────────┘
                    │ default_strategy │
                    │ stream_output    │
                    └──────────────────┘
```

### 9.2 DDL

```sql
-- 公司
CREATE TABLE corps (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    mission     TEXT,
    config      TEXT,  -- JSON: 公司级配置
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- 部门
CREATE TABLE departments (
    id            TEXT PRIMARY KEY,
    corp_id       TEXT NOT NULL REFERENCES corps(id),
    name          TEXT NOT NULL,
    description   TEXT,
    head_agent_id TEXT,
    created_at    DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- Agent
CREATE TABLE agents (
    id            TEXT PRIMARY KEY,
    corp_id       TEXT NOT NULL REFERENCES corps(id),
    dept_id       TEXT REFERENCES departments(id),
    name          TEXT NOT NULL,
    role          TEXT NOT NULL,
    level         TEXT NOT NULL CHECK(level IN ('CEO','VP','Manager','IC')),
    reports_to    TEXT REFERENCES agents(id),
    provider      TEXT NOT NULL DEFAULT 'claude',   -- AI Provider 名称
    model         TEXT NOT NULL,                    -- 模型标识
    workspace_dir TEXT,                             -- Workspace 相对路径
    config        TEXT NOT NULL,   -- JSON: AgentProfile 完整配置
    permissions   TEXT,            -- JSON: 权限覆盖
    participation_config TEXT NOT NULL DEFAULT '{}',  -- JSON: ParticipationConfig 参与决策配置
    status        TEXT NOT NULL DEFAULT 'idle' CHECK(status IN ('idle','thinking','speaking','working','reporting','offline')),
    created_at    DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at    DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- 聊天室
CREATE TABLE chatrooms (
    id          TEXT PRIMARY KEY,
    corp_id     TEXT NOT NULL REFERENCES corps(id),
    name        TEXT NOT NULL,
    purpose     TEXT,
    task_id     TEXT REFERENCES tasks(id),
    room_type   TEXT NOT NULL DEFAULT 'group' CHECK(room_type IN ('group','direct')),
    phase       TEXT NOT NULL DEFAULT 'planning' CHECK(phase IN ('planning','execution','review')),
    status      TEXT NOT NULL DEFAULT 'active' CHECK(status IN ('active','archived')),
    created_by  TEXT NOT NULL,     -- Agent ID 或 "human"
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
    archived_at DATETIME
);

-- 聊天室成员
CREATE TABLE room_members (
    room_id    TEXT NOT NULL REFERENCES chatrooms(id),
    agent_id   TEXT NOT NULL REFERENCES agents(id),
    joined_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
    left_at    DATETIME,
    PRIMARY KEY (room_id, agent_id, joined_at)
);

-- 消息
CREATE TABLE messages (
    id          TEXT PRIMARY KEY,
    room_id     TEXT NOT NULL REFERENCES chatrooms(id),
    sender_id   TEXT NOT NULL,        -- Agent ID 或 "human" 或 "system"
    type        TEXT NOT NULL DEFAULT 'text',
    content     TEXT NOT NULL,
    metadata    TEXT,                   -- JSON
    reply_to    TEXT REFERENCES messages(id),
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX idx_messages_room ON messages(room_id, created_at);
CREATE INDEX idx_messages_sender ON messages(sender_id);

-- 任务
CREATE TABLE tasks (
    id           TEXT PRIMARY KEY,
    parent_id    TEXT REFERENCES tasks(id),
    corp_id      TEXT NOT NULL REFERENCES corps(id),
    title        TEXT NOT NULL,
    description  TEXT,
    assigned_to  TEXT REFERENCES agents(id),
    created_by   TEXT NOT NULL,
    status       TEXT NOT NULL DEFAULT 'created',
    priority     INTEGER DEFAULT 3 CHECK(priority BETWEEN 1 AND 5),
    room_id      TEXT REFERENCES chatrooms(id),
    created_at   DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at   DATETIME DEFAULT CURRENT_TIMESTAMP,
    completed_at DATETIME
);
CREATE INDEX idx_tasks_status ON tasks(status);
CREATE INDEX idx_tasks_assigned ON tasks(assigned_to);

-- 工作产物
CREATE TABLE artifacts (
    id          TEXT PRIMARY KEY,
    task_id     TEXT NOT NULL REFERENCES tasks(id),
    type        TEXT NOT NULL,           -- code/document/design/report
    name        TEXT NOT NULL,
    content     TEXT NOT NULL,
    agent_id    TEXT NOT NULL REFERENCES agents(id),
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- Agent 记忆
CREATE TABLE memories (
    id          TEXT PRIMARY KEY,
    scope       TEXT NOT NULL CHECK(scope IN ('agent','room','department','corp')),
    owner_id    TEXT NOT NULL,
    category    TEXT NOT NULL,            -- fact/experience/preference/skill
    content     TEXT NOT NULL,
    importance  REAL DEFAULT 0.5 CHECK(importance BETWEEN 0.0 AND 1.0),
    tags        TEXT,                     -- JSON array
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
    accessed_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    expires_at  DATETIME
);
CREATE INDEX idx_memories_owner ON memories(owner_id, scope);
CREATE INDEX idx_memories_importance ON memories(importance DESC);

-- 全文检索虚拟表（用于记忆检索）
CREATE VIRTUAL TABLE memories_fts USING fts5(
    content,
    category,
    tags,
    content=memories,
    content_rowid=rowid
);

-- 审计日志
CREATE TABLE audit_logs (
    id          TEXT PRIMARY KEY,
    corp_id     TEXT NOT NULL REFERENCES corps(id),
    agent_id    TEXT,
    action      TEXT NOT NULL,
    detail      TEXT,                     -- JSON
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX idx_audit_corp ON audit_logs(corp_id, created_at);
CREATE INDEX idx_audit_agent ON audit_logs(agent_id, created_at);

-- 权限策略
CREATE TABLE permission_policies (
    id          TEXT PRIMARY KEY,
    agent_id    TEXT NOT NULL REFERENCES agents(id),
    resource    TEXT NOT NULL,            -- tools/files/rooms/tasks/agents/memory/network
    action      TEXT NOT NULL,            -- read/write/execute/create/delete/manage
    effect      TEXT NOT NULL CHECK(effect IN ('allow','deny')),
    conditions  TEXT,                     -- JSON: 条件约束
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX idx_perms_agent ON permission_policies(agent_id);

-- Provider 配置
CREATE TABLE provider_configs (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE,     -- "claude" / "claude-api" / "openai" / "gemini" / "ollama"
    type        TEXT NOT NULL,            -- provider 类型
    config      TEXT NOT NULL,            -- JSON: 连接配置
    enabled     INTEGER NOT NULL DEFAULT 1,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- 产出物版本
CREATE TABLE artifact_versions (
    id          TEXT PRIMARY KEY,
    artifact_id TEXT NOT NULL REFERENCES artifacts(id),
    version     INTEGER NOT NULL,
    content     TEXT NOT NULL,
    author_id   TEXT NOT NULL,
    comment     TEXT,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX idx_artifact_versions ON artifact_versions(artifact_id, version);

-- 产出物评审
CREATE TABLE artifact_reviews (
    id          TEXT PRIMARY KEY,
    artifact_id TEXT NOT NULL REFERENCES artifacts(id),
    version     INTEGER NOT NULL,
    reviewer_id TEXT NOT NULL,
    status      TEXT NOT NULL,            -- pending/approved/rejected
    feedback    TEXT,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX idx_artifact_reviews ON artifact_reviews(artifact_id, version);

-- 调度器配置
CREATE TABLE scheduler_configs (
    id                    TEXT PRIMARY KEY,
    corp_id               TEXT NOT NULL,
    max_turns_per_room    INTEGER NOT NULL DEFAULT 10,
    agent_think_timeout   INTEGER NOT NULL DEFAULT 120,
    idle_room_timeout     INTEGER NOT NULL DEFAULT 300,
    default_strategy      TEXT NOT NULL DEFAULT 'priority_round_robin',
    stream_output         INTEGER NOT NULL DEFAULT 1,
    created_at            DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- 用户已读状态（未读标记）
CREATE TABLE user_read_status (
    room_id     TEXT NOT NULL,
    user_id     TEXT NOT NULL,
    last_read_at DATETIME NOT NULL,
    PRIMARY KEY (room_id, user_id)
);

-- 消息全文检索
CREATE VIRTUAL TABLE messages_fts USING fts5(
    content,
    content=messages,
    content_rowid=rowid
);
-- 触发器同步 messages → messages_fts
CREATE TRIGGER messages_ai AFTER INSERT ON messages BEGIN
    INSERT INTO messages_fts(rowid, content) VALUES (new.rowid, new.content);
END;
CREATE TRIGGER messages_ad AFTER DELETE ON messages BEGIN
    INSERT INTO messages_fts(messages_fts, rowid, content) VALUES('delete', old.rowid, old.content);
END;

-- 社交图谱边
CREATE TABLE social_edges (
    id          TEXT PRIMARY KEY,
    from_id     TEXT NOT NULL,
    to_id       TEXT NOT NULL,
    edge_type   TEXT NOT NULL,            -- INVITED/INVITED_BY/MENTIONED/REPLIED_TO/CO_DISCUSSED/REACTED/IGNORED
    weight      REAL NOT NULL DEFAULT 0,
    event_count INTEGER NOT NULL DEFAULT 1,
    last_update TEXT NOT NULL,
    created_at  TEXT NOT NULL DEFAULT (datetime('now')),
    UNIQUE(from_id, to_id, edge_type)
);
CREATE INDEX idx_social_edges_from ON social_edges(from_id);
CREATE INDEX idx_social_edges_to ON social_edges(to_id);

-- 话题快照
CREATE TABLE topic_snapshots (
    id          TEXT PRIMARY KEY,
    room_id     TEXT NOT NULL,
    summary     TEXT,
    keywords    TEXT,                     -- JSON array
    msg_count   INTEGER NOT NULL DEFAULT 0,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX idx_topic_snapshots_room ON topic_snapshots(room_id);

-- 决策记录（可观测性）
CREATE TABLE decision_records (
    id              TEXT PRIMARY KEY,
    event_id        TEXT,
    agent_id        TEXT NOT NULL,
    room_id         TEXT NOT NULL,
    graph_score     REAL,
    semantic_score  REAL,
    topic_score     REAL,
    composite_score REAL,
    decision        TEXT NOT NULL,        -- REPLY_NOW/CONSIDER/SILENCE
    actions         TEXT,                 -- JSON
    reasoning       TEXT,
    created_at      DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX idx_decision_records_agent ON decision_records(agent_id);
CREATE INDEX idx_decision_records_room ON decision_records(room_id);
CREATE INDEX idx_decision_records_event ON decision_records(event_id);

-- 沙箱可信目录
CREATE TABLE sandbox_zones (
    id          TEXT PRIMARY KEY,
    agent_id    TEXT NOT NULL,
    zone_path   TEXT NOT NULL,
    permissions TEXT NOT NULL,            -- JSON: 允许的操作
    recursive   INTEGER NOT NULL DEFAULT 1,
    description TEXT,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX idx_sandbox_zones_agent ON sandbox_zones(agent_id);

-- 命令执行策略
CREATE TABLE command_policies (
    id                TEXT PRIMARY KEY,
    agent_id          TEXT NOT NULL,
    allow_safe        INTEGER NOT NULL DEFAULT 1,
    allow_moderate    INTEGER NOT NULL DEFAULT 0,
    allow_dangerous   INTEGER NOT NULL DEFAULT 0,
    denied_commands   TEXT,               -- JSON array
    allowed_commands  TEXT,               -- JSON array
    allow_outbound    INTEGER NOT NULL DEFAULT 0,
    allowed_hosts     TEXT,               -- JSON array
    denied_hosts      TEXT,               -- JSON array
    created_at        DATETIME DEFAULT CURRENT_TIMESTAMP
);
```

---

### 9.3 Global DB DDL

```sql
-- 公司索引
CREATE TABLE corps (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE,
    mission     TEXT,
    config      TEXT,                      -- JSON: 公司级配置
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- 角色模板（跨公司共享）
CREATE TABLE role_templates (
    id                    TEXT PRIMARY KEY,
    corp_id               TEXT,
    name                  TEXT NOT NULL,
    display_name          TEXT NOT NULL,
    level                 TEXT NOT NULL,   -- CEO/VP/Manager/IC
    category              TEXT NOT NULL DEFAULT 'engineering',
    max_count             INTEGER NOT NULL DEFAULT 0,
    default_provider      TEXT,
    default_model         TEXT,
    personality           TEXT,            -- JSON: PersonalityConfig
    skills                TEXT,            -- JSON array
    system_prompt_template TEXT,
    created_at            DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- Provider 配置（加密存储）
CREATE TABLE provider_configs (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE,
    type        TEXT NOT NULL,
    config      TEXT NOT NULL,             -- JSON: 含加密 API Key
    enabled     INTEGER NOT NULL DEFAULT 1,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- 加密密钥
CREATE TABLE encryption_keys (
    id          TEXT PRIMARY KEY,
    public_key  TEXT NOT NULL,             -- PEM 格式 RSA 公钥
    private_key TEXT NOT NULL,             -- PEM 格式 RSA 私钥
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);
```

---

