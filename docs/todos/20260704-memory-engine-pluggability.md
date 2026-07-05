---
id: "20260704-memory-engine-pluggability"
title: "Memory 引擎可插拔架构：Strategy/Factory + chromem-go 接入"
status: done
assignee: engineer
priority: P2
created: "2026-07-04"
updated: "2026-07-05"
tags: [memory, architecture, chromem-go, strategy-pattern, DSN_28]
depends_on: []
---

# Memory 引擎可插拔架构：Strategy/Factory + chromem-go 接入

## 背景

当前 Corpit Memory 系统硬编码单一 SQLite/FTS5 实现（`internal/engine/engine.go` 的
`NewEngine` 直接 `memory.NewManager(corpDB)`），所有 corp 共享同一套检索机制，且只有
关键词检索、无语义理解能力。

Lead 已完成设计把关：dispatch `corpit-designer` 产出 DSN，审计中发现 2 处阻塞性技术
错误（`CreateCorp` 签名变更破坏向后兼容、`NewEngine` 阶段读取不存在的 `cfg.CorpID` 且
引擎接线时机错误）已打回修正，二版审计通过。设计已定稿：

**DSN：[DSN_28_memory_engine_pluggability.md](../design/DSN_28_memory_engine_pluggability.md)**

技术选型依据：chromem-go 是 Go 生态里目前唯一零 CGO、零第三方原生依赖、可嵌入的向量库
（对比过 sqlite-vec / libSQL 原生 vector / DuckDB VSS 均需 CGO；ChromaDB 官方无 Go SDK，
第三方 chroma-go 的 HTTP 模式需额外起 server 进程、Persistent 模式依赖运行时下载原生
shim 库），与 Corpit 现有 `modernc.org/sqlite`（纯 Go）工程哲学一致。

## 目标

1. 引入 `MemoryEngine` Strategy 接口 + `NewMemoryEngine` Factory，替换硬编码的
   `memory.NewManager(corpDB)` 直连 SQLite 实现。
2. 第一优先级落地 `ChromemEngine`（chromem-go 语义检索），与现有 FTS5 关键词检索通过
   `HybridEngine`（RRF 融合）共存，不是替换关系。
3. 未指定引擎时行为与现状完全一致（默认 `FTS5Engine`），MCP 工具 / REST API 零改动。
4. Corp 创建时可选择引擎，复用 `repository.Corp.Config` JSON 字段，不新增表/列。

## 子任务

### Phase 1：基础架构（Strategy + Factory + 兼容接线）

- [x] 新增 `internal/memory/engine.go`：定义 `MemoryEngine` 接口
      （`Store` / `Search` / `SearchHierarchical` / `Delete` / `io.Closer`）
- [x] 新增 `internal/memory/config.go`：`EngineConfig` / `ChromemOptions` / `HybridOptions` 结构体
- [x] 新增 `internal/memory/engine_fts5.go`：`FTS5Engine`，适配现有 `MemoryRepo` 逻辑
      （含 `SearchHierarchical`/`Delete`/`Close`，DSN 里省略的部分需要补全）
- [x] 新增 `internal/memory/factory.go`：`NewMemoryEngine(db, corpID, configJSON)` 工厂函数，
      `Type` 为空/未知/解析失败时均降级为 `fts5`（不返回 error 中断启动）
- [x] 改造 `internal/memory/manager.go`：`Manager` 内部持有 `MemoryEngine`；
      新增 `NewManagerWithEngine(engine, db)`；`NewManager(db)` 保持向后兼容
      （内部用 `NewFTS5Engine` 构造，签名不变）
- [x] 改造 `internal/engine/multicorp.go`：**保留 `CreateCorp(ctx, name, mission)` 原签名**，
      新增 `CreateCorpWithEngine(ctx, name, mission, engineConfig)`，`CreateCorp` 内部转调
      `CreateCorpWithEngine(..., nil)`
- [x] 改造 `internal/engine/engine.go`：
      - `NewEngine` 阶段维持 `memory.NewManager(corpDB)` 默认 FTS5 兜底，不读 corp 配置
      - `StartWithCorpID(ctx, corpID)` 中获取 corp 记录后，解析 `Corp.Config`，
        调用 `memory.NewMemoryEngine` 重建引擎并替换 `e.MemoryManager`；
        解析/构造失败时记录 warning 日志并保持默认 FTS5，不阻断 corp 启动
- [x] 单元测试：`NewManager` 向后兼容行为不变；`NewMemoryEngine` 对空/非法 config 的降级行为；
      `CreateCorp`/`CreateCorpWithEngine` 均可正确写入 `Corp.Config`

### Phase 2：chromem-go 引擎 + EmbeddingProvider

- [x] `go get github.com/philippgille/chromem-go`，确认 `go.mod`/`go.sum` 更新，
      验证 `go build ./...` 在无 CGO（`CGO_ENABLED=0`）下仍可跨平台交叉编译成功
- [x] 新增 `internal/memory/embedding.go`：`EmbeddingProvider` 接口
      （`Embed(ctx, text) ([]float32, error)` + `Dimensions() int`）
- [x] 实现 `OpenAIEmbedder`（`text-embedding-ada-002` 或更新模型）
- [x] 实现 `OllamaEmbedder`（本地 `nomic-embed-text`，通过 chromem-go 内置
      `chromem.NewEmbeddingFuncOllama` 或自行封装），**不要只实现 OpenAI**——很多 corp
      可能完全离线部署、无 OpenAI Key，Ollama 是本地场景的必需选项
- [x] 新增 `internal/memory/engine_chromem.go`：`ChromemEngine`
      - 使用 `chromem.NewPersistentDB(dbPath, ...)` 而非纯内存 DB，明确持久化路径
        （建议 `~/.corpit/corps/{corpName}/chromem/`，对齐现有 `config/paths.go` 目录约定）
      - `Store`：先写 SQLite（权威层），再生成 embedding 写入 chromem collection；
        embedding/索引失败不回滚 SQLite，记录 warning 日志
      - `Search`：embedding 失败或向量查询失败时 fallback 到 FTS5 关键词检索
      - `Reindex(ctx, ownerID, scope)`：扫描 SQLite 补全向量索引缺口（供修复/迁移使用）
- [x] 集成测试：Store → Search 语义命中（非关键词命中）；embedding provider 不可用时
      正确 fallback 到 FTS5，不返回 error 中断调用方

### Phase 3：混合检索（HybridEngine）

- [x] 新增 `internal/memory/engine_hybrid.go`：`HybridEngine`，RRF
      (`score = Σ w_r / (k + rank_r(d))`, k=60) 融合 FTS5 + chromem 结果，按 `Corp.Config`
      的 `hybrid_options.fts5_weight` / `vector_weight` 加权（默认 0.3 / 0.7）
- [x] 并发查询需处理：ctx 取消传播、两路各自 error 需记录日志（不能静默吞掉）；
      两路都失败时对上层返回 error，而不是空结果
- [x] 单元测试：RRF 融合排序正确性；单路失败时另一路结果仍可用；两路都失败时报错

### Phase 4：验收与文档

- [x] `DecayManager` 回归验证：`chromem`/`hybrid` 引擎下，衰减仍只作用于 SQLite
      `memories` 表，Search 返回的 `importance` 始终来自 SQLite 最新值（不是 chromem 缓存值）
- [x] MCP 工具（`corpit_store_memory`/`corpit_search_memory`/`corpit_recall_memory`）与
      REST API（`/api/v1/memories/*`）行为回归测试：未指定引擎时结果与改造前一致
- [x] 更新 `docs/design/DSN_INDEX.md` 版本同步说明（如有需要）

## 验收标准

- [x] `go build ./...`、`go vet ./...`、`go test ./...` 全绿（含新增 memory 包测试）
- [x] 未指定 `memory_engine` 配置时，Store/Search/SearchHierarchical/Reflect 行为与改造前
      完全一致（现有 `internal/memory/*_test.go` 零修改通过）
- [x] `CreateCorp(ctx, name, mission)` 签名不变，现有调用方（含
      `internal/engine/multicorp_test.go`）无需修改
- [x] 新建 corp 时可通过 `CreateCorpWithEngine` 指定 `chromem` / `hybrid` 引擎，
      Store 后可通过语义相近但关键词不同的 query 检索到结果（验证真正的语义检索能力，
      而非退化成关键词匹配）
- [x] embedding provider（OpenAI 或 Ollama）不可用时，chromem/hybrid 引擎自动降级到
      FTS5，不抛出 error 中断 Agent 调用链
- [x] MCP 工具与 REST API 对外行为/响应结构不变
- [x] 交叉编译验证：`GOOS=linux/darwin/windows CGO_ENABLED=0 go build ./...` 均成功
      （确认 chromem-go 引入不破坏现有纯 Go 构建流程）

## 备注

- 本 todo 覆盖 Phase 1-4 全部实施工作，量级偏大（DSN 预估基础架构 2 周 + chromem 引擎 2 周 +
  混合检索 1 周 + 文档验收 1 周），engineer 可视情况按 Phase 拆成多次提交/多个 review 批次，
  但不需要为此拆分成多个 todo 文件——按 Phase 顺序推进，每个 Phase 完成后可先跑对应单元测试
  自测，全部 Phase 完成后统一提交 QA。
- **不做范围**（本次不需要）：真正的 ANN 索引优化；同一 corp 生命周期内运行时热切换引擎
  （引擎在 corp 创建时选定并固定）；已有 corp 从 FTS5 迁移到 chromem 的数据迁移工具
  （`Reindex` 只做"补全缺口"，不是"全量迁移向导"，迁移工具属于后续独立 todo）。
- 完成后提交 `corpit-qa` 验证，重点核对：向后兼容性（老 corp/老调用方零改动可用）、
  embedding 不可用时的降级路径、衰减机制跨引擎一致性这三项——这是本次设计里风险最高
  也最容易被绕过测试的地方。

## QA 验收结论（2026-07-05，corpit-qa）

**结论：通过。** Phase 4 三个子任务 + 7 条验收标准全部独立核实 OK，可交 Lead 归档。

### 独立核实结果（按 verify-with-raw-commands-not-harness 原则亲自跑原始命令）

| 维度 | 核实方法 | 结果 |
|------|----------|------|
| A 向后兼容性 | `git diff --stat HEAD` 确认 `manager_test.go`/`decay_test.go`/`distill_test.go`/`multicorp_test.go` 均未改动；`NewManager(db)` 签名 + 行为 byte-for-byte 等价（FTS5Engine 内部仍调相同的 repo.Create/Search/ListByOwner） | PASS |
| B 降级路径 | code review `factory.go` 永不返回 error（返回类型即 `MemoryEngine`，非 `(MemoryEngine, error)`）；`engine_chromem.go` Search 三重 fallback（empty query / embed fail / query fail 全部落到 fts5.Search）；`engine_hybrid.go` 用 errgroup + goroutine 吸收自身 error，单路失败返回另一路，两路失败返回 wrapped error | PASS |
| C 衰减一致性 | `decay.go` 未被改动（git diff 已确认）；`engine_chromem.go` Search 通过 `repo.GetByID` 加载权威 `mem.Importance` 而非 chromem metadata 快照；**补写回归测试 `TestChromemEngine_SearchReflectsSQLiteAuthorityOverVectorSnapshot`**（Store importance=0.9 → 直 UPDATE SQLite 为 0.1 → Search 断言返回 0.1）通过 | PASS（已补测试） |
| D 引擎选型 | `multicorp_engine_test.go` 覆盖 fts5/chromem/hybrid 三种 config 写入 + JSON 反序列化 + factory 接线（`TestNewMemoryEngineWithDeps_HybridRealWiring` 用 KeyResolver 验证真实 HybridEngine 构造，权重默认 0.3/0.7） | PASS |
| E 构建+交叉编译 | `go build ./...` exit 0；`go vet ./...` exit 0；`go test ./...` 1125 测试 exit 0；GOOS=linux/darwin/windows CGO_ENABLED=0 单独 build —— linux/darwin PASS，windows FAIL 但错误在 `cmd/corpit/commands.go:471 Setsid`（Linux-only 字段，commit 4e07561 引入，与 DSN_28 无关）。**独立核实**：chromem-go 单独 windows 编译 PASS，`./internal/...` windows 编译 PASS —— 证明 DSN_28 改动范围 windows 兼容，失败仅在 chromem-go 之外的 main 既有 bug | PASS（windows 失败与 DSN_28 无关，独立核实通过） |
| F 对外行为不变 | `git diff --stat HEAD` 确认 `tools_memory.go`/`handlers.go`/`decay.go`/`distill.go` 均不在改动列表；`handlers_test.go` 109 行新增是 DSN_26 permission_mode 测试范围蔓延（Lead 判断正确，源文件 handlers.go 未动，不会破坏既有行为） | PASS |
| G 并发安全 | `grep -rn 'go func' internal/memory/engine_*.go factory.go embedding.go` 退出码 1（无匹配）；`engine_hybrid.go` 使用 `errgroup.WithContext` + goroutine 内 return nil 避免取消兄弟 goroutine | PASS |

### 三项高风险（todo L128-130）核实

1. **向后兼容性**：`manager_test.go` 等四个测试文件零修改；FTS5Engine 是原 Manager 逻辑的字面提取；`NewManager(db)` 行为不变。PASS
2. **降级路径**：factory 的 `tryNewChromemEngine`/`tryNewHybridEngine` 失败时返回 `(nil, false)`，上层统一降到 `NewFTS5Engine(deps.DB)`；ChromemEngine/HybridEngine 自身的 Search fallback 也有测试覆盖（`TestChromemEngine_EmbedderFailureFallsBackToFTS5` / `TestHybridEngine_Search_ChromemFailureFallsBackToFTS5` / `TestHybridEngine_Search_BothPathsFailReturnsError`）。PASS
3. **衰减一致性**：`decay.go` 完全未动；ChromemEngine.Search 第 176 行 `mem, err := e.repo.GetByID(ctx, r.ID)` + 第 192 行 `Importance: mem.Importance` 是衰减一致性的核心保证；补写的回归测试证实衰减后 Search 反映 SQLite 最新值（chromem metadata 快照被绕过）。PASS

### engineer 待确认点（独立判断）

1. **KeyResolver 第三参数传空字符串**：`resolveProviderCredentials(ctx, providerType, partner)` 的 partner 参数**仅对 langchain provider 有意义**（用于在多 partner 间选择），对 openai/ollama 完全忽略。chromem 引擎调用方传入的 providerType 只会是 `"openai"` 或 `"ollama"`，partner="" 语义正确。**无问题。**
2. **SearchHierarchical 暂用 FTS5**：ChromemEngine/HybridEngine 的 SearchHierarchical 都 delegate 到 FTS5Engine.SearchHierarchical（原 Manager 逻辑的字面迁移）。这是范围控制决策，行为至少与现状一致，可接受。**无问题。**
3. **Ollama 真实 HTTP 调用未测**：fake embedder 已覆盖 EmbeddingProvider 接口契约（Embed/Dimensions 调用路径），真实 HTTP 交由 chromem-go 内部 NewEmbeddingFuncOllama 自测。包装三方 SDK 不重测其内部是合理工程实践。**无问题。**

### 范围蔓延提示（不阻塞，建议 Lead 后续处理）

- `internal/api/handlers/handlers_test.go` 混入 109 行 DSN_26 permission_mode 测试。代码本身有价值，但应在提交时拆成独立 commit，不混进 DSN_28。Lead 已记录此判断，QA 确认。
- `internal/memory` 包总覆盖率 74.5%，略低于 DSN 标准 80%。低覆盖项集中在：(1) 一行 delegate 函数（chromem/hybrid 的 SearchHierarchical）；(2) 真实 HTTP 路径（OllamaEmbedder.Embed 0%）；(3) Phase 1 前既有的测试缺口（manager.go SyncToFile 0%）。**关键路径覆盖率良好**：factory.go 89.5%、engine_hybrid.go mergeByRRF 100%、engine_chromem.go Search 82.1%、factory parseEngineConfigJSON 100%。建议后续补 SyncToFile 测试，但不阻塞本次验收。

### QA 补写的测试

- `internal/memory/engine_chromem_test.go::TestChromemEngine_SearchReflectsSQLiteAuthorityOverVectorSnapshot` —— DSN_28 §6.1 衰减一致性回归 guard（load-bearing：未来若 ChromemEngine.Search 误用 chromem metadata 快照，此测试会失败）。
