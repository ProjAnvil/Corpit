# DSN 38: LadyM 记忆框架接入方案

> 调研对象：[ProjAnvil/LadyM](https://github.com/ProjAnvil/LadyM)（v0.5.2，脑启发六层记忆框架，纯 Go 单二进制、零 CGO）
> 状态：**P0 实施完成（2026-08-26）；v0.4.0→v0.5.2 升级完成（2026-08-27）；P1 主体完成（2026-08-27）**——openai 类 LLM 路由 + IndexWorkspace 接线 + 跨聊天记忆 P1（PROD roadmap 任务 A）已落地；TC-M1 live eval 待有 .env provider 环境时执行（离线默认 SKIP，by design）
> **v2 修订（产品裁决）**：LadyM 不是可选引擎之一，而是 Corpit 记忆的**事实标准（de facto standard）**——所有 corp 默认且唯一推荐的记忆引擎；**取消一切"降级到 FTS5"的容错设计**，初始化失败必须 fail-fast 暴露，不允许静默退回关键词检索。
> **v3 修订（产品裁决）**：项目仍在开发阶段，**不做向后兼容、不做存量迁移**。旧引擎（fts5/chromem/hybrid）直接移除或废弃，既有记忆数据不保留。
> **勘注（2026-10-15，DSN_44 期间裁决）**：v3 的"旧引擎类型 fail-fast 挡启动"对存量 corp 过于严苛——真实库仍带着 `{"type":"hybrid"}` 段，`make start` 永远起不来，只能手工改库。改为**启动自愈**：`ReloadMemoryEngine` 检测到 fts5/chromem/hybrid 段时告警并以 LadyM 重建（chromem 的向量参数 `embedding_provider/model/base_url` 映射到 LadyMOptions 同名字段，ollama/openai 之外的 provider 落 hashing 默认），治愈后重写该段保证只发生一次；**未知类型仍 fail-fast**（真正的配置损坏不应被静默吞掉）。数据不迁移的立场不变（LadyM 重建索引即恢复检索，提示语保留 reindex 建议）。
>
> **实施记录（P0，2026-08-26）**：改动面与 §3.4 预估一致并全部落地——`engine_ladym.go`（五方法 + Reindexer + corpit_id↔LadyM id 映射 + tag 过滤检索）/ `config.go`（EngineTypeLadyM + LadyMOptions）/ `factory.go`（无条件 LadyM、fail-fast、`NewMemoryEngineWithDeps` 签名改为返回 error）/ 删除 `engine_fts5.go`/`engine_chromem.go`/`engine_hybrid.go` 及全部旧引擎测试 / `manager.go`（NewManager 变为 nil-engine 占位，engine 未挂载时 Store/Search/Delete 明确报错）/ `engine.go` StartWithCorpID 无条件构建 LadyM 且 error 上抛 / `multicorp.go` 默认 type=ladym / API handler 适配 / `paths.go` LadyMDBPath / 前端设置页改为 LadyM 参数表单（移除引擎下拉）。实施期三项关键发现与决策：
> 1. **LadyM 原生 hashing tokenizer 不支持 CJK**（`[A-Za-z0-9_]+` 正则）——中文查询会 tokenize 成空集、相似度恒 0。Corpit 实现了 CJK-aware hashing embedder（拉丁词 + CJK bigram 的 bag-of-tokens 哈希向量，`ladym_cjk_embedding.go`），经 ModelRouting 注入，保持离线零配置，中文召回有 DSN_37 等价回归测试保障。
> 2. **embedding 经 Corpit 侧 adapter 注入**（复用 KeyResolver 加密 key 治理，而非 LadyM 的 env var 间接）；LLM P0 仅支持 none/ollama，openai 类路由留 P1（LadyM 的 `LLMAPIKey` 明文路径被禁用）。
> 3. **sqlite v1.48→v1.56 升级（LadyM 依赖拉动）使 FTS5 对含 `-` 等语法字符的裸查询报 "no such column"**——repo 层新增 `ftsMatchExpr`（特殊字符 token 短语化，`fts_query.go`），messages/memories 三个 MATCH 调用点统一接入，顺带关闭了 FTS5 查询语法注入面。
> 验收：`go build ./...` ✅、`go test ./...` 全绿（唯二失败为 provider 包两个 Spike 测试与 router 前端测试，经 baseline worktree 验证均为**改动前即存在的环境性既有失败**，与本 DSN 无关）、`-race` 关键路径（manager swap / engine reload）✅、前端 MemorySettings spec 17/17 ✅、e2e/integration tag 编译运行 ✅。
>
> **升级记录（v0.4.0 → v0.5.2，2026-08-27）**：go.mod `LadyM v0.5.2` + `langchain-golang v0.6.0→v0.6.2`（v0.5.0 拉动；Go 1.26 已满足其 tiktoken v0.8.1 要求）。Corpit 使用的 API（NewEngine/NewEngineWithModels/Remember/Recall/RecordEvent/Forget/IterMemories）v0.5.x 全部兼容，零适配。**关键决策：P0 实施发现 1 被上游根治——v0.5.1 起 LadyM 原生支持 CJK 分词**（gse jieba 词典可选下载，零词典时 Han 逐字 + `features()` 附加邻接 bigram），且带符号 blake2b 特征哈希优于自研 FNV 计数哈希，故**移除 P0 自建的 `ladym_cjk_embedding.go`**，hashing 路径回归 LadyM 原生 provider（`factory.go` buildLadyMEmbedder hashing 分支返回 nil）。中文召回回归测试（ChineseSearch/MixedChineseEnglishSearch/SearchHierarchical_Chinese）在原生 tokenizer 下全部通过，DSN_37 语义不回归。上游新能力待接入：v0.5.1 CJK 词典（可后续暴露为配置，`zh` 全量 8.2MB 下载，sha256 校验 + 热切换）、v0.5.2 `Consolidate(since)` backlog 有界扫描（consolidated_at 戳，LLM 接通后 P1 消费）、v0.5.0 reasoning_effort/JSON mode（openai 类 LLM 路由 P1 顺带）。**存量数据注意（v3 裁决下可接受）**：旧 ladym.db 中 P0 自研哈希向量与新原生向量不相容（维度同为 256 不会触发 dim 检查），升级后需删除 `~/.corpit/corps/*/ladym.db` 并 `POST /corps/:id/memory/reindex` 重建；SQLite `memories` 权威表不受影响。验收：`go build` ✅、`go test ./...` 仅 provider Spike ×2 既有失败、memory+engine `-race` ✅。
>
> **P1 实施记录（2026-08-27）**：
> 1. **openai 类 LLM 路由**：`factory.go buildLadyMLLM` 经 KeyResolver 从加密 provider_configs 解析 key，langchain `openaipartner.ChatModel`（默认 gpt-4o-mini，llm_model/llm_base_url 可覆盖）经 `providers.WrapChatModel` 注入 ModelRouting 五个认知操作（consolidate/proceduralize/attention gate/L5/L6，单模型全操作）；`cfg.LLMProvider` 保持 none，LadyM 的 LLMAPIKey env 路径全程禁用。`NewLadyMEngine` 签名增加 `llm providers.LLMProvider` 参数（唯一调用方为工厂）。注意：**注入 LLM 后 Remember 写路径会真调 attention gate**——LLM 不可达时 Store 报错上抛（fail-fast 语义延续）。前端 LadyMLLMProvider 类型与设置页增加 openai 选项。
> 2. **IndexWorkspace 接线**：`index_workspace=true` 时异步对 `CorpWorkspaceDir(corpName)` 跑 `eng.IndexCode(root, false, corpID, nil)`（best-effort，失败仅 log；LadyM 跨进程 flock 防并发索引）；目录缺失跳过并记录。
> 3. **跨聊天记忆 P1**（详见 PROD_memory_roadmap_2026h2 任务 A）：chat:/speaker: 归因 tags 全写入面（AutoChat + Room/EventDriven/Orchestration/Coordinator 公共 hook `recordEpisodicReply`）、SearchHierarchical 四层（agent→room→dept→corp）、MemorySelector room 检索路径、MCP `corpit_search_memory` room_id 参数。

---

## 1. 背景与问题

### 1.1 LadyM 是什么

LadyM 是一个脑启发的多层记忆框架，核心特征：

- **六层记忆模型**：L0 Working / L1 Episodic / L2 Semantic（事实 + 代码符号融合存储）/ L3 Procedural / L4 Associative，外加 System 2 离线 worker 提取的 L5 Mental Model / L6 Forward Intent，带 `supersedes` 演化链
- **代码库 RAG 与事实记忆同一层**：L2 用纯 Go tree-sitter（gotreesitter）索引代码符号，与普通事实统一打分检索——这是它区别于 mem0/Zep/Letta 的独特定位
- **认知操作**：`encode / consolidate / proceduralize / recall / link / forget / reflect / decay`，读路径纯启发式（recall 不调 LLM），ACT-R 激活函数排序 + 基础水平遗忘
- **纯 Go、零 CGO**：modernc.org/sqlite + 进程内暴力余弦向量索引，单静态二进制——与 Corpit 的技术约束（DSN_28 §2.1 零 CGO、嵌入式）完全一致
- **四种接入面调同一引擎**：MCP server（9 个工具）、Go SDK（`ladym.NewEngine`）、HTTP REST（`ladym serve --http`，0.4.0 新增，含 Basic auth）、CLI

### 1.2 Corpit 现状（接点盘点）

Corpit Memory 子系统已是可插拔架构（DSN_28），关键事实：

- **`memory.MemoryEngine` Strategy 接口**（`internal/memory/engine.go:19`）：`Store / Search / SearchHierarchical / Delete / Close`，契约明确要求 **SQLite `memories` 表保持权威**，引擎自带索引为辅助层
- **工厂 + 热插拔**：`factory.go` 按 per-corp `memory_engine` JSON 配置选型（fts5/chromem/hybrid），`Manager.ReplaceEngine` 原子热切换，`PATCH /corps/:id/memory-engine` API + `ReloadMemoryEngine` 接线齐全
- **消费面**：boot-time top-5 注入（engine.go:573）、per-turn MemorySelector（DSN_36）、InnerMonologue 双路检索、MCP 工具（remember/recall/forget/reflect）、post-reply episodic 写入 + 每 20 条触发 LLM 蒸馏（Distiller）、小时级 DecayAll
- **语义缺口**：现有 chromem/hybrid 只是"向量索引"，没有代码符号索引、没有层级固化（consolidate）、没有联想图谱、没有 playbook 沉淀——这些正是 LadyM 的增量价值

### 1.3 问题与定位（v2 裁决）

**LadyM 是 Corpit 记忆子系统的事实标准，而非"可插拔选项之一"。** 具体含义：

1. **唯一引擎**：LadyM 是唯一的 memory 引擎。开发阶段不做兼容——fts5/chromem/hybrid 的引擎实现直接移除，不做存量数据迁移，既有记忆随新版本上线自然作废。
2. **无降级方案**：LadyM 初始化失败 = corp 启动失败（fail-fast 报错给操作员），**禁止** never-fail 工厂静默退回 FTS5——静默降级会让 corp 在操作员不知情时丢失语义召回与认知固化能力，比直接报错更危险。
3. **召回权威在 LadyM**：记忆的"真相"分两层——关系元数据（owner/scope/category/timestamps）仍以 SQLite `memories` 表为准（Decay/Distiller/MCP/API 等全部消费方依赖它）；**召回质量与认知演化（固化、衰减排序、联想、代码符号）以 LadyM 为准**。

技术问题因此收敛为：如何把 LadyM 作为标准引擎接入，同时不破坏"SQLite 元数据权威"这一既有不变式。

---

## 2. 方案对比

| 方案 | 做法 | 优点 | 缺点 |
|------|------|------|------|
| **A. Go SDK 进程内引擎**（选定） | 新增 `LadyMEngine` 实现 `MemoryEngine`，内部持有 `ladym.Engine`（per-corp 一个 LadyM SQLite 文件） | 零新进程、零 CGO、完全符合 DSN_28 选型约束；自动复用热切换/API 全链路；行为与现有引擎同构 | Go 模块依赖耦合（`github.com/ProjAnvil/LadyM`）；LadyM 升级需升 go.mod |
| B. HTTP sidecar 引擎 | `LadyMEngine` 走 `client/golang` SDK 调 `ladym serve --http` | 进程隔离；可共享 Postgres 企业部署；多 corpit 实例共享记忆 | 引入运维复杂度（起服务、auth、网络故障域）；违背"单二进制本地优先"的 Corpit 默认部署形态 |
| C. MCP 挂载 | 把 LadyM 的 MCP server 挂给 agent | 零 corpit 代码 | Corpit 没有 MCP **client**（只有 server）；只能经 Claude provider 原生 MCP 支持，其他 4 个 provider 失效；权限/审计/owner 强制（tools_memory.go:50）全部绕过——**否决** |

**结论：选定方案 A**（`LadyMEngine` 内部抽象一个最小 client 接口，B 的 HTTP 实现留作企业部署后补）。

---

## 3. 方案 A 设计：LadyMEngine

### 3.1 接口映射

`MemoryEngine` 五方法 → LadyM 调用：

| MemoryEngine | LadyM | 说明 |
|---|---|---|
| `Store(ctx, mem)` | `eng.Remember(content, layer, type, tags, ...)` | **先写 SQLite 权威行（由 Manager 完成）**，再写 LadyM；tags 编码 `owner:{ownerID}`、`scope:{scope}`、`category:{category}` + 原 tags；episodic 类别额外走 `eng.RecordEvent(agent, action, ...)` 喂 L1 → System 2 固化管线 |
| `Search(ctx, ownerID, scope, query, limit)` | `eng.Recall(query, workspace, topK*2, ...)` 后按 tags 过滤 owner/scope | LadyM 的 workspace 做 corp 级隔离，owner/scope 用 tag 过滤实现（放大 topK 再过滤，补偿过滤损耗） |
| `SearchHierarchical` | 一次 `Recall` + 按 scope tag 分层排序 | LadyM 激活函数已做重要性排序，复用现有 merge 逻辑 |
| `Delete(ctx, id)` | `eng.Forget(id)` | LadyM id 存进 SQLite 行的 tags 或独立映射列（见 §3.3） |
| `Close()` | `eng.Close()` | — |

实现 `Reindexer`：遍历 SQLite `memories` 表 backfill 进 LadyM（幂等，按 corpit memory id 去重），免费获得 `POST /corps/:id/memory/reindex` 回填能力。

### 3.2 配置

`config.go` 新增。**注意默认值变化：LadyM 是唯一引擎**，`NewMemoryEngine(WithDeps)` 无条件返回 LadyMEngine；旧引擎类型与配置结构整体移除：

```go
EngineTypeLadyM EngineType = "ladym" // 默认引擎（事实标准）

type LadyMOptions struct {
    DBPath          string // 默认 ~/.corpit/corps/{corpName}/ladym.db（沿用 paths.go 惯例）
    Embedding       string // hashing(默认,零配置) / openai / ollama
    EmbeddingModel  string
    EmbeddingBaseURL string
    LLMProvider     string // none(默认) / openai / ...，供 consolidate/System 2 使用
    LLMModel        string
    IndexWorkspace  bool   // 是否对 agent workspace 目录跑 IndexCode（代码记忆）
}
```

API key 复用现有 `APIKeyResolver`（factory.go:19，从加密的 `provider_configs` 取），与 ChromemOptions 同一套密钥治理，**不在 EngineConfig 存明文**。

### 3.3 关键设计决策

1. **SQLite 元数据权威保持，召回权威归 LadyM**。Store 路径由 `Manager` 先落 `memories` 表（owner/scope/category/timestamps 的关系真相，Decay/Distiller/MCP/API 全部依赖它），引擎再同步进 LadyM；但**所有召回路径（boot 注入、MemorySelector、Monologue、MCP recall、分层检索）一律走 LadyM**，FTS5 不再是任何召回路径的参与者。
2. **fail-fast，禁止降级（v2 裁决）**。LadyMEngine 初始化失败（DB 打不开、embedding 配置错误）→ 工厂返回 error，corp 启动失败并给出明确修复指引（缺 key 时命名 env var + 配置命令，对齐 LadyM 自身的 `ConfigError` 风格）。`factory.go` 现有的 "misconfiguration → slog.Warn → FTS5" 惯例**不适用于 LadyM**——它是标准而非备选。配套的工厂签名调整：`NewMemoryEngineWithDeps` 对 LadyM 分支返回 `(MemoryEngine, error)`，调用方（`StartWithCorpID`/`ReloadMemoryEngine`）向上传播。LadyM 默认 `hashing` embedding + `llm.provider="none"` 保证零配置可初始化、测试离线 hermetic，所以 fail-fast 不影响开箱体验——失败只会在操作员显式配置了不可达的外部 provider 时发生，这正是应该暴露的错误。
3. **不做兼容与迁移（v3 裁决）**。项目仍在开发阶段，没有需要保护的生产数据：旧引擎实现（`engine_fts5.go`/`engine_chromem.go`/`engine_hybrid.go` 及 `ChromemOptions`/`HybridOptions` 配置）**直接删除**，不做存量 backfill 迁移，既有 corp 的记忆数据随升级作废（`memories` 表随库重建或保留但不再被召回路径读取）。`memory_engine` 配置字段本身可以简化——既然只有一个引擎，per-corp 配置退化为纯粹的 `LadyMOptions` 参数面。
4. **双重衰减去冲突**。Corpit 的 `DecayManager` 作用于 SQLite 权威层，LadyM 自带 ACT-R decay 作用于其内部激活分。两者正交（一个删/降权威行，一个只影响 LadyM 排序分），但 LadyMEngine 应在 corpit 侧 Delete 时同步 Forget，避免 LadyM 召回已被 corpit 衰减清除的记忆。**不做** LadyM decay 结果的反向同步。
5. **蒸馏双轨**。Corpit 的 `Distiller`（LLM fact extraction）与 LadyM 的 `consolidate`（L1→L2 ADD/UPDATE/DELETE/NOOP）功能重叠。v1 保守处理：episodic 写入同时 `RecordEvent`，由 LadyM worker 在其内部做固化；corpit Distiller 保持不变（它写的是 SQLite 权威层，LadyM 经 Store 路径同步受益）。合并留二期评估。
6. **代码记忆是独有增量**。`IndexWorkspace=true` 时，对每个 agent 的 workspace 目录跑 `eng.IndexCode`（增量、跳过未变文件），让 recall 能命中代码符号（签名/调用图）——这是现有三个引擎都没有的能力，也是 LadyM 成为事实标准的核心理由。触发时机：engine 启动一次 + 手动 reindex（v1）。
7. **workspace 映射**。一个 corp 一个 LadyM `workspace`（= corpID），`LADYM_WORKSPACE` 语义与 corpit corp 隔离模型（DSN_15）对齐；多 corp 天然隔离。

### 3.4 改动面预估

| 文件 | 改动 |
|---|---|
| `internal/memory/engine_ladym.go` | 新增，~300 行，仿 `engine_chromem.go` 结构 |
| `internal/memory/engine_fts5.go` / `engine_chromem.go` / `engine_hybrid.go` | **删除**（FTS5 检索保留在 repo 层作 `memories` 表内部实现，不作为引擎） |
| `internal/memory/config.go` | `EngineTypeLadyM` + `LadyMOptions`；移除 `ChromemOptions`/`HybridOptions` 及引擎选型字段 |
| `internal/memory/factory.go` | 大幅简化：无条件构建 LadyMEngine，失败返回 error（fail-fast） |
| `internal/engine/engine.go` / `multicorp.go` | 工厂 error 向上传播；移除引擎选型/reload 中的旧分支 |
| `go.mod` | `github.com/ProjAnvil/LadyM` 依赖 |
| `internal/config/paths.go` | `LadyMDBPath(corpName)` |
| 前端 memory-engine 设置页 | 引擎选择下拉移除，改为 LadyM 参数（embedding/LLM provider）表单 |
| 测试 | `engine_ladym_test.go`（默认 hashing embedding，离线可跑）+ fail-fast 路径测试；删除旧引擎测试 |

Engine/Manager/MCP/调度器/Decay/Distiller **零改动**——这正是 DSN_28 可插拔架构的兑现。

---

## 4. 风险与开放问题

1. ~~**LadyM API 稳定性**~~（已核实）：v0.4.0 实测 `Remember` 返回完整 Memory（tags/metadata 保留，attention gate drop 时带 `gated=dropped` metadata 且不落库）；`Recall(query, workspace, topK, layers, types, minSimilarity)` 无 tag 过滤参数但内部自带 3x over-fetch，客户端 tag 过滤方案成立；`Forget(id)` 按 LadyM id 删除；storage 层有独立并发测试 + WAL 默认开。**遗留**：attention gate 1h 去重窗口会让近重复内容不进 LadyM 索引（SQLite 权威行不受影响，属预期行为）。
2. **fail-fast 的爆炸半径**：LadyM 升级为默认引擎后，其初始化失败会阻断 corp 启动。缓解：默认 `hashing`+`none` 配置下初始化无网络依赖，理论失败面只剩磁盘/权限问题；升级 LadyM 依赖版本前必须跑全量 memory 测试。
3. ~~**依赖体量**~~（已落地）：gotreesitter + modernc.org/sqlite v1.56 进入依赖树，构建通过；**副作用**：sqlite v1.56 对 FTS5 查询语法更严格（见头部实施记录第 3 条，repo 层已修）。
4. ~~**Go 版本**~~（已核实）：LadyM 要求 go 1.26.4，本机工具链满足，go.mod 已随 `go get` 升至 1.26.4。
5. **import 路径**：LadyM v0.4.0 依赖 `projanvil/langchain-golang v0.5.0`（Corpit 用 v0.6.0，MVS 取高版本，编译通过无冲突）。P1 的 ModelRouting 复用（让 LadyM 直接用 corpit 已配置的 LLM）可行性成立。
6. **过滤式召回质量**：topK 放大（引擎侧 4x + LadyM 内部 3x）+ tag 后过滤在记忆量大时的召回率损耗，需要 eval（可复用 DSN_35 的 TC-M1 模式做 LadyM vs 现状基线对比）。LadyM 成为标准后，该 eval 是验收门槛而非可选项（P1）。
7. **（实施新增）hashing embedding 的语义强度有限**：CJK/拉丁 bag-of-tokens 哈希向量是字面重叠相似度，非真正语义。零配置保底可用；语义质量需求走 ollama/openai embedding 配置。P1 eval 应包含 hashing vs 真 embedding 的对比档位。

## 5. 实施分期

- **P0（本期，已完成 2026-08-26）**：方案 A 骨架——LadyMEngine 五方法 + 配置 + 工厂 fail-fast 简化 + **旧引擎（chromem/hybrid 及引擎选型面）整体删除** + 单测 + 前端设置页改造；默认 `hashing`（Corpit CJK-aware 版）+`none` 零配置可用；`IndexWorkspace=false` 默认关闭。实施偏离与追加见头部实施记录（CJK embedder / embedding 注入路径 / FTS5 查询安全化）。
- **P1**：`IndexWorkspace` 代码记忆接线 + eval 验收（TC-M1 模式，LadyM vs 切换前基线，含 hashing vs 真 embedding 档位）；`ModelRouting` 复用 corpit LLM 配置（openai 类 LLM provider 接线）。
- **P2**：HTTP sidecar 变体（企业部署）；Distiller/consolidate 双轨合并评估；L5/L6 mental model 在 prompt 层的利用（如 boot 注入 corp 级 mental model）。
