# 公司文件夹隔离与 Claude 配置自动发现

详见 [PLAN_8_corp_isolation_claude_discover.md](../plan/PLAN_8_corp_isolation_claude_discover.md)

- 每个公司在 `~/.corpit/corps/{公司名}/` 拥有独立目录，一个文件夹即代表一个公司。
- 每个 Agent 在 `agents/` 子目录下以 Agent 名字命名的子文件夹作为专属配置目录（技能、记忆等）。
- 每个 Corp 拥有 `workspace/` 共享沙箱目录，作为所有 Agent 的工作目录（CWD），Agent 创建的工程和文件都在此目录下。
- Init 时自动检测 `~/.claude/settings.json`，如存在有效 API 配置，可一键复用为公司 AI Provider。
- 文件系统布局：`~/.corpit/corps/{CorpName}/agents/{AgentName}/skills|memory|output|inbox/`。

# Per-Corp 数据库隔离与 Memory 增强

## 10.1 Per-Corp 数据库

**设计原则**：通用模板数据存放在全局 DB，Corp 私有数据存放在各自的 Corp 目录下。

```
~/.corpit/
├── corp.yaml                 # 基础设施配置
├── corpit.db              # 全局 DB（role_templates, provider_configs, corps 索引）
└── corps/
    ├── Corpit IT/
    │   ├── corp.db           # Corp 私有 DB（agents, memories, tasks, chatrooms, ...）
    │   ├── logs/
    │   ├── agents/           # Agent 配置与资料目录
    │   │   ├── Alice Chen/
    │   │   │   ├── .agent.yaml
    │   │   │   ├── skills/
    │   │   │   ├── memory/   # Agent 记忆 Markdown 文件（与 DB 同步）
    │   │   │   │   └── memories.md
    │   │   │   ├── output/
    │   │   │   └── inbox/
    │   │   └── Bob Wu/
    │   │       └── ...
    │   └── workspace/        # Corp 共享沙箱工作目录（Agent 的 CWD）
    │       ├── project-a/    # Agent 创建的工程目录
    │       └── analysis/     # Agent 创建的分析目录
    └── Another Corp/
        ├── corp.db           # 独立的 Corp DB
        ├── agents/
        ├── workspace/
        └── ...
```

**目录说明**：
- `agents/` — 存放各 Agent 的配置、技能文件和记忆。每个 Agent 一个子目录。
- `workspace/` — Corp 级别的沙箱工作目录。所有 Agent 的工作目录（CWD）指向此处，Agent 创建的工程、文件等都在这个目录下。这是整个 Corp 的隔离沙箱环境。

**全局 DB 包含**：`corps`（索引）、`role_templates`、`provider_configs`、`schema_version`
**Corp DB 包含**：`agents`、`departments`、`tasks`、`chatrooms`、`messages`、`memories`、`artifacts`、`audit_logs`、`permission_policies`、`room_members`、`scheduler_configs`

## 10.2 Agent Memory 文件同步

Agent 的记忆除了存储在 Corp DB 的 `memories` 表中，还会同步到 Agent workspace 的 `memory/memories.md` 文件中，便于人类可读和调试。

## 10.3 Memory 增强

- **记忆衰减**：DecayManager 集成到 Engine，定期衰减未使用记忆的 importance
- **记忆驱逐**：每次 Store 后自动检查容量，超限自动驱逐低重要性记忆
- **System Prompt 注入**：Agent 启动时自动将 Top-N 高权重记忆注入 system prompt
- **AccessedAt 更新**：Search/Recall 命中记忆时自动更新 accessed_at
- **过期清理**：定期清理 expires_at 已到期的记忆

