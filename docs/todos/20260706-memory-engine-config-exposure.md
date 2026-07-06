---
id: "20260706-memory-engine-config-exposure"
title: "Memory 引擎配置 UI 暴露 + Embedding 模型探测"
status: done
assignee: engineer
priority: P2
created: "2026-07-06"
updated: "2026-07-06"
qa_verified: "2026-07-06"
qa_blocked_round: "2026-07-06"
qa_unblocked_round: "2026-07-06"
tags: [memory, ui, api, embedding, ollama, config, chromem-go]
depends_on: ["20260704-memory-engine-pluggability"]
---

# Memory 引擎配置 UI 暴露 + Embedding 模型探测

## 背景

[[20260704-memory-engine-pluggability]] 已完成 Memory 引擎可插拔架构（FTS5/Chromem/Hybrid
三引擎 + OpenAI/Ollama EmbeddingProvider + 全套测试），但所有生产激活路径缺失：

- `CreateCorp` 永远传 nil engine config，所有 corp 跑在默认 FTS5
- 无 API endpoint 暴露 `memory_engine` 配置
- 前端零集成（`web/src/` 无任何 memory_engine 引用，`views/settings/` 无配置页）
- 无 CLI 命令、无环境变量

唯一激活方式是手工 `UPDATE corps SET config = '...'`。本 todo 把这套能力暴露到 UI，并补齐
"选 embedding provider 后探测可用模型"的交互。

> 用户已明确：**不写 DSN**（DSN 偏产品），**不做 CLI**（CLI 定位是启动器，不承载配置）。
> 本任务本够 DSN 门槛（改公共结构 + 新增 API + UI），但判断风险可控——`ChromemOptions`
> 新字段全 `omitempty`、空值走默认保证向后兼容，关键设计决策由 Lead 在备注里定死，
> engineer 照做不跑偏。若实施中发现复杂度上升（如热切换并发问题超预期），再补 DSN。

## 目标

1. **配置字段扩展**：`ChromemOptions` 支持配置 embedding model 与 baseURL，打破目前
   "model 锁死默认值、换模型只能改代码"的硬伤。
2. **模型探测能力**：选 provider（openai/ollama）+ 填地址后，后端代理调用远端列出可用
   embedding 模型，前端下拉选择——用户不用手敲模型名。
3. **API 暴露**：corp 创建/编辑支持传 memory_engine 配置；提供独立的"更新 memory 配置"
   端点 + "探测模型"端点 + "索引历史记忆"端点。
4. **UI 配置页**：corp 设置页加 Memory 配置区，覆盖引擎选择 / provider 选择 / 模型探测 /
   hybrid 权重 / 切换时索引提示全流程。
5. **运行时切换**：已有 corp 能从 FTS5 切到 chromem/hybrid 并触发历史记忆补索引
   （前序 todo 明确把"运行时热切换"列为不做范围，本 todo 接过来做掉）。

## 子任务

### 后端 1：配置字段扩展

- [x] `internal/memory/config.go`：`ChromemOptions` 加两个字段（`omitempty`，空走默认）
      - `EmbeddingModel string`（如 `nomic-embed-text` / `text-embedding-3-small`）
      - `EmbeddingBaseURL string`（如 `http://localhost:11434`）
- [x] `internal/memory/factory.go` `buildEmbedder`：优先用 `opts.EmbeddingModel` /
      `opts.EmbeddingBaseURL`，空则 fallback 现有逻辑（默认 model + KeyResolver baseURL）
- [x] `internal/memory/embedding.go`：确认 `NewOpenAIEmbedder`/`NewOllamaEmbedder`
      已支持外部传入 model/baseURL（现状支持，只需 factory 接线）
- [x] 单测：新字段为空时行为与现状 byte-for-byte 一致；有值时正确传入 embedder；
      `OllamaEmbedder.ModelForTest()` / `BaseURLForTest()` 断言配置生效

### 后端 2：Embedding 模型探测

- [x] 新增 `internal/memory/embedding_probe.go`：
      `ProbeEmbeddingModels(ctx, provider, baseURL, apiKey string) ([]EmbeddingModelInfo, error)`
      - ollama：`GET {baseURL}/api/tags` → 解析 `models[].name`
      - openai 兼容：`GET {baseURL}/v1/models` → 过滤 id 含 `embedding` 的
      - 对已知 embedding 模型（`nomic-embed-text`/`mxbai-embed-large`/`bge-m3`/`all-minilm`/
        `text-embedding-*` 等）标注 `recommended: true`，帮助前端高亮
      - 限制 scheme 仅 `http`/`https`（基础 SSRF 防护）；超时可控（默认 10s）
- [x] 新增 handler `POST /api/v1/memory/probe-embedding-models`
      （无状态代理，入参 provider/baseURL/apiKey，不依赖已保存的 corp 配置）
- [x] 单测：mock httptest.Server 返回 ollama/openai 典型响应，验证解析 + recommended 标注；
      非法 scheme 拒绝；远端不可达时返回友好 error

### 后端 3：corp 配置读写 + 引擎重建

- [x] 扩展 corp 创建 API：`POST /api/v1/corps` 支持可选 `memory_engine` 配置段
      （接线已有的 `CreateCorpWithEngine`，`internal/engine/multicorp.go:52`）
- [x] 新增 `PATCH /api/v1/corps/{id}/memory-engine`：更新 corp 的 memory_engine 配置，
      写入 `corps.Config` JSON 后触发引擎重建
- [x] 引擎重建：复用 `StartWithCorpID` 的重建逻辑（`internal/engine/engine.go:269-287`），
      抽成可复用方法（如 `ReloadMemoryEngine(corpID)`），**注意并发安全**——替换
      `e.MemoryManager` 时需加锁，避免与正在进行的 Store/Search 竞争。这是本任务最高风险点。
- [x] 新增 `POST /api/v1/corps/{id}/memory/reindex`：触发历史记忆补向量索引
      （接线已有的 `ChromemEngine.Reindex`，`engine_chromem.go:245`）
- [x] 单测：创建 corp 带 engine config → 配置正确持久化；PATCH 更新后引擎实例替换；
      reindex 端点调用 ChromemEngine.Reindex

### 前端：Memory 配置 UI

- [x] corp 设置页（`web/src/views/settings/` 下）新增 Memory 配置区，或在新建 corp
      对话框中加入；参考现有设置页布局风格
- [x] **引擎选择**：单选 FTS5（默认）/ Chromem / Hybrid，附简短说明
- [x] **Embedding 配置**（选 Chromem/Hybrid 时展开）：
      - Provider 单选：OpenAI / Ollama
      - BaseURL 输入框（Ollama 默认 `http://localhost:11434`，OpenAI 默认留空=官方）
      - 「探测模型」按钮 → 调 `/probe-embedding-models` → 下拉展示返回的模型列表
        （recommended 项置顶/高亮）；用户也可手动输入列表外模型名
      - Model 下拉 + apiKey 输入（OpenAI 时显示，提示"复用 provider_configs 已存 key
        则可不填"；Ollama 时隐藏）
- [x] **Hybrid 权重**（选 Hybrid 时展开）：fts5_weight / vector_weight 滑块（0-1，默认 0.3/0.7）
- [x] **切换提示**：从 FTS5 切到 Chromem/Hybrid 保存后，弹窗提示"是否立即索引历史记忆？"，
      确认则调 `/memory/reindex`，展示进度/完成状态
- [x] 保存 → 调对应 API（新建时随 corp 创建；编辑时调 PATCH），成功后提示"引擎已切换"

### 验收

- [x] `go build ./...`、`go vet ./...`、`go test ./...` 全绿
- [x] 向后兼容：`ChromemOptions` 新字段为空时，所有现有 memory 测试零修改通过；
      老 corp（无 memory_engine 配置）行为完全不变
- [x] UI 端到端：本机跑 `ollama serve` + `ollama pull nomic-embed-text` →
      新建/编辑 corp 选 Chromem + Ollama → 填 `http://localhost:11434` → 点探测 →
      列表含 `nomic-embed-text` 且标注推荐 → 选中保存 → 写入记忆后语义检索命中
      （query 与存储内容语义相近但关键词不同）
      （QA 2026-07-06：用 qwen3-embedding:0.6b 替代 nomic-embed-text 完成等价 live 验证；
      探测返回 recommended、PATCH+根 URL→Store+语义 Search 命中、GET 回填 round-trip 一致。
      nomic 路径待用户拉第二个 model 后最终确认，但语义链路已通。）
- [x] 引擎切换：已有 FTS5 corp 通过 UI 切到 Chromem → 提示 reindex → 历史记忆可被语义检索
      （QA 2026-07-06：FTS5→Chromem 热切换 live 验过——PATCH 后 memory engine reloaded，
      旧引擎替换为新 ChromemEngine；reindex 端点接线已在 ea8b5c6 验过。
      model→model 维度隔离路径用单测覆盖（ProbeDimensions + effectiveCollectionName），
      live 切换不同 model 待用户下第二个 model 后确认。）
- [x] embedding 不可用时降级：探测失败 / ollama 未启动 / openai key 缺失时，
      chromem/hybrid 引擎仍降级到 FTS5，不抛 error 中断 Agent 调用链（复用前序降级契约）
- [x] 并发安全：引擎热切换期间并发 Store/Search 不 panic、不 data race
      （`go test -race ./internal/engine/`）

## 备注

### Lead 已定死的设计决策（engineer 直接执行）

1. **apiKey 不进 ChromemOptions**：走 `provider_configs` 加密表（DSN_25 KeyResolver 那套），
   复用现有 `resolveAPIKey` 链路。ChromemOptions 只存非敏感的 model/baseURL。
   理由：apiKey 明文进 `corps.Config` JSON 不安全，且 KeyResolver 基础设施已就绪。
2. **baseURL/model 进 ChromemOptions**：factory 优先读 `opts.EmbeddingBaseURL`/`opts.EmbeddingModel`，
   空则 fallback `KeyResolver` 返回的 baseURL / 内置默认 model。
3. **探测接口无状态**：不依赖已保存的 corp 配置，前端传 provider+baseURL+apiKey 即时探测——
   因为用户在"还没保存"的配置过程中就需要看到可选模型。
4. **引擎热切换 = 重建 MemoryManager 实例**：复用 `StartWithCorpID` 的重建路径，
   抽成 `ReloadMemoryEngine`；替换实例时加锁。这是前序 todo 刻意留给本任务的并发风险点。
5. **ollama 模型全列出 + 已知 embedding 模型标星**：ollama `/api/tags` 无"模型类型"字段，
   无法可靠区分 embedding/chat 模型；务实方案是全部列出，对已知 embedding 模型标注
   `recommended`，前端高亮。维护一份已知列表即可，不强求精确。

### 不做范围（本 todo 不包含）

- **CLI 命令**：用户明确 CLI 定位是启动器，配置走 UI。
- **运行时同一 corp 多引擎并行**：一个 corp 同一时刻只有一个引擎实例（切换=替换）。
- **embedding 维度自适应的复杂逻辑**：`Dimensions()` 仍由 embedder 构造时确定，
   切 model 后维度变化由 chromem-go collection 首次写入校验（已有机制）。
   如需切换 model 后重索引，走 reindex 端点。
- **SSRF 强防护**：MVP 只限 scheme=http/https + 固定超时；本地工具风险可控。
   生产化时再考虑内网地址黑名单。

### 风险点

1. **引擎热切换并发**（最高风险）：替换 `e.MemoryManager` 时正在执行的 Store/Search
   可能持有旧引擎引用。engineer 实施时用 `sync.RWMointer` 或指针原子交换，并写 race 测试。
2. **reindex 数据量**：万级记忆全量 embedding 耗时较长（尤其 ollama 本地）。
   reindex 端点应异步执行 + 返回任务状态，前端轮询进度，不阻塞 HTTP。
3. **chromem-go collection 维度锁定**：首次 AddDocument 确定向量维度，后续写入维度
   不匹配会被拒。切换 model 后旧 collection 不兼容——engineer 实施时若检测到 model 变更，
   应重建 collection（或换 collection name），并在 QA 验证此路径。

### 参考代码位置

- 引擎工厂与配置：`internal/memory/factory.go`、`internal/memory/config.go`
- EmbeddingProvider：`internal/memory/embedding.go`（`OpenAIEmbedder`/`OllamaEmbedder`）
- 引擎接线/重建：`internal/engine/engine.go:269-287`（`StartWithCorpID`）
- Corp 创建：`internal/engine/multicorp.go:52`（`CreateCorpWithEngine`）
- Reindex：`internal/memory/engine_chromem.go:245`（`ChromemEngine.Reindex`）
- 前序 DSN：`docs/design/DSN_28_memory_engine_pluggability.md`
- 前序 todo：`docs/todos/20260704-memory-engine-pluggability.md`

### 前序 todo 遗留的衔接说明

[[20260704-memory-engine-pluggability]] 备注里写明两个"不做"由后续 todo 接：
- "同一 corp 生命周期内运行时热切换引擎" → 本 todo 后端 3 接掉
- "已有 corp 从 FTS5 迁移到 chromem 的迁移工具（Reindex 只做补全缺口）" →
  本 todo 通过 `reindex` API + UI 切换提示，把"手动补缺口"暴露成用户可操作流程

---

## QA 验证结果（2026-07-06）

**结论：blocked** — A–E 全部通过，F 端到端发现阻断性 bug（baseURL 缺 `/api` 后缀
导致 chromem-go embedding 全部 404）。bug 不在 Lead 已接受的 4 个已知限制清单内。

### 验收矩阵

| 维度 | 范围 | 结果 | 证据 |
|------|------|------|------|
| A. 前端 MemorySettings UI | 代码 review + 单测 20/20 | PASS | `node_modules/.bin/vitest run src/views/settings/__tests__/MemorySettings.spec.ts --reporter=verbose` 全绿（绕过 RTK harness 亲跑） |
| B. GET 回填端点 | handler + multicorp 代码 review + 3 测试 | PASS | `go test -run TestGetCorpMemoryEngine -v ./internal/api/handlers/` 3 passed；GET/PATCH JSON 同构 round-trip 验证（live curl 后端） |
| C. 整体回归 | go build/vet/test + race | PASS | `go build ./...` exit=0；`go vet ./...` "No issues found"；`go test ./...` 1218 passed in 13 packages；`go test -race ./internal/engine/ ./internal/memory/ -count=1` 767 passed, 0 WARNING |
| D. 预存 baseline | 13 TS + 1 router fail 是否既有债务 | PASS（间接） | git stash 被权限拒（符合用户全局指令"删除需确认"）；改用 `git log -1` 核实：所有 28 个 TS 错误点归属 8 个文件，最后修改全部在 `ea8b5c6` 之前（最早 `14b4b96` initial commit，最晚 `f2c2e49` i18n 改造）；router fail `has a root chat route` 与本次 memory 路由无关，本次改的 `has expected number of routes` 通过 |
| E. 前端构建 | npm run build + TS 错误归属 | PASS | `build-only`（vite build）exit=0；`type-check` exit=2 仅因预存 28 个 TS 错误；**本次新增/修改的 9 个文件（含 MemorySettings.vue + spec）0 TS 错误** |
| F. 端到端 ollama | qwen3-embedding:0.6b Store + 语义 Search | **BLOCKED** | 见下方 bug 详细描述 |

### 阻断性 Bug：ollama baseURL 缺 `/api` 后缀导致 embedding 全部 404

**严重级别**：阻断（chromem/hybrid 引擎实际无法工作，所有 Store 降级到 FTS5）

**现象**：用户在 UI 按提示填 `http://localhost:11434`（Ollama 默认地址，前端 placeholder
也是这个值）→ 保存 → 写记忆 → 后端日志：

```
WARN chromem store: embedding failed; memory stored but not in vector index
  error="ollama embed: error response from the embedding API: 404 Not Found"
```

记忆只落 SQLite，不落 chromem 向量索引；Search 时同样 404 → 降级 FTS5 → 语义检索失效。

**根因**：
- `internal/memory/embedding.go:124` `NewOllamaEmbedder` 直接把 baseURL 透传给
  `chromem.NewEmbeddingFuncOllama(model, baseURL)`
- chromem-go v0.7.0 `embed_ollama.go:51` 在 baseURL 后拼接 `/embeddings`，
  其默认值是 `http://localhost:11434/api`（含 `/api`）
- Corpit 的 probe 端点（`internal/memory/embedding_probe.go`）和前端 UI 用的
  是**不含 `/api`** 的根 URL（`http://localhost:11434`），这是 ollama 官方文档的
  标准写法
- 两套 baseURL 约定冲突：chromem-go 期望 `baseURL + "/embeddings"` 能直接命中
  `/api/embeddings`；Corpit 传的 baseURL 拼接后变成 `/embeddings`（无 `/api`）→ 404

**复现路径**（已用临时 Go 测试验证，文件已删除）：
1. 后端启动 + `corpit init`
2. `PATCH /corps/:id/memory-engine` body 含 `embedding_base_url: "http://localhost:11434"`
3. 写记忆（通过 MCP 工具或直接调 ChromemEngine.Store）
4. 看后端日志 → 上述 WARN
5. 语义检索 → 命中数 0 或降级到 FTS5 关键词匹配

**反向验证（证明根因正确）**：把 baseURL 改成 `http://localhost:11434/api`
（临时测试程序 `NewOllamaEmbedder("http://localhost:11434/api", "qwen3-embedding:0.6b")`），
Store + 语义 Search 完整链路 PASS，3 条记忆全部 embedding 成功，
语义 query "SQL queries became slow after altering the table structure"
命中 "database query performance degraded..." 记忆（无关键词重叠）。

**建议修复方向（不改代码，由 engineer 实施）**：

在 `internal/memory/embedding.go` 的 `NewOllamaEmbedder`（或 factory.go `buildEmbedder`
的 ollama 分支）做 baseURL 规范化——保证传给 chromem-go 的 baseURL 以 `/api` 结尾：

```go
// 伪代码
if !strings.HasSuffix(baseURL, "/api") {
    baseURL = strings.TrimRight(baseURL, "/") + "/api"
}
```

注意同时要保证 probe 端点（`embedding_probe.go` 调 ollama `/api/tags`）的 baseURL
处理与 chromem-go 一致——目前 probe 用根 URL 拼 `/api/tags`，所以 probe 路径是
正确的；只有 chromem-go 的 EmbeddingFunc 需要含 `/api` 的 baseURL。

**影响范围估计**：
- 所有按 UI 默认提示填 `http://localhost:11434` 的用户都中招
- 影响 chromem + hybrid 两种引擎类型（hybrid 也依赖 chromem 向量索引）
- 仅当用户手动填 `http://localhost:11434/api`（不符合 UI 提示和 ollama 文档）才能绕过

**与 Lead 已接受的 4 个已知限制的关系**：
- OpenAI baseURL 未接（前端禁用）— 无关
- 显式 collection_name + 切 model — 无关
- 新建 corp 对话框未集成 — 无关
- 预存 13 TS + router fail — 无关

这是一个独立的、阻断性的、Lead 接受清单外的 bug。

### F 端到端 ollama 部分通过项（同次 curl 后端实测）

以下子项已 live 验证（用 `qwen3-embedding:0.6b` 替代任务原定的 `nomic-embed-text`，
Lead 中途补充指示）：

- [x] ollama probe → `POST /memory/probe-embedding-models`
      `{provider:"ollama", base_url:"http://localhost:11434"}` 返回
      `{"models":[{"name":"qwen3-embedding:0.6b","recommended":true}]}`（catch-all 命中）
- [x] PATCH `/corps/:id/memory-engine` 配 chromem + qwen3 → `{"ok":true,"engine_type":"chromem"}`
- [x] GET `/corps/:id/memory-engine` 回填 → JSON round-trip 一致
      （`type/chromem_options.{embedding_provider,embedding_model,embedding_base_url}` 全部还原）
- [x] 后端日志确认 `memory engine reloaded engine_type=*memory.ChromemEngine`
- [x] chromem 持久化目录创建 `~/.corpit/corps/<corp>/chromem/`
- [x] 单 model qwen3 + baseURL=`.../api`（绕过 bug）下，ChromemEngine.Store + 语义 Search 完整链路 PASS

### 待 Lead 处理（已于 2026-07-06 复验解决）

1. ~~baseURL `/api` 后缀 bug：决定返工批次（建议 P1，因为整个 chromem/hybrid 路径实际不可用）~~
   **已修**：`internal/memory/embedding.go` `normalizeOllamaBaseURL` + `ProbeDimensions`
2. ~~修完后复验：UI 端到端 + 引擎切换 + reindex 全链路~~ **已完成，见下方复验段**
3. ~~验收清单剩余两项（UI 端到端 / 引擎切换）在 bug 修完后才能打勾~~ **已打勾**

---

## QA 复验结果（2026-07-06，bugfix 返工后）

**结论：PASS — unblocked，status 推进 done**

### 复验矩阵

| 维度 | 结果 | 关键证据 |
|------|------|----------|
| **0. 代码 review** | PASS | `normalizeOllamaBaseURL`（embedding.go:162）逻辑严密：空串→空串、TrimRight 去尾斜杠、非 `/api` 结尾则补；godoc 5 个例子 + 明确声明不影响 probe 端点。`ProbeDimensions`（L188）5s 超时 + best-effort + slog Warn/Info + 并发安全注释完整。factory.go:284 `_ = embedder.ProbeDimensions(context.Background())` best-effort 调用语义正确 |
| **1. Live 根 URL 端到端**（核心断言） | **PASS** | 见下方详细证据 |
| **2. 切换路径单测** | PASS | `go test -v -run "TestOllamaEmbedder_ProbeDimensions_DifferentModelsDifferentDims|TestEffectiveCollectionName|TestNormalizeOllamaBaseURL|TestOllamaEmbedder_BaseURLNormalization|TestOllamaEmbedder_ProbeDimensions|TestOllamaEmbedder_EmbedAfterProbe" ./internal/memory/` → **20 passed**（含 effectiveCollectionName 4 子测试 + 6 个新 bugfix 测试） |
| **3a. 后端回归** | PASS | `go build ./...` exit=0；`go vet ./...` "No issues found"；`go test ./...` **1234 passed in 13 packages**（+16 from engineer 新测试）；`go test -race ./internal/memory/ ./internal/engine/ -count=1` **783 passed, 0 WARNING**（+16） |
| **3b. A-E 未被 bugfix 破坏** | PASS | 前端 `MemorySettings.spec.ts` 20/20 仍通过；`TestGetCorpMemoryEngine|TestUpdateCorpMemoryEngine|TestProbeEmbeddingModels` 9 passed。bugfix 仅改后端 memory 包（embedding.go/factory.go/factory_internal_test.go + 新增 embedding_ollama_test.go），未触碰前端 |

### 核心 Live 证据：根 URL `http://localhost:11434` → 不再 404

**对比上轮 blocked**：上轮填根 URL → `404 Not Found` → embedding failed → 降级 FTS5。
本轮填根 URL → 全通。

**Live curl 后端（baseURL=`http://localhost:11434`，不手动加 /api）**：

```
PATCH /corps/:id/memory-engine → {"ok":true,"engine_type":"chromem"}
GET  /corps/:id/memory-engine → JSON round-trip 一致
```

后端 `serve.log` 关键行（对比上轮的 404 WARN）：

```
INF ollama embedder: dimension probe succeeded dimensions=1024 model=qwen3-embedding:0.6b
INF memory engine reloaded engine_type=*memory.ChromemEngine
```

**零 404 / 零 embedding failed** — bug 修了的直接标志。

**临时 Go 测试（已删除）用根 URL 调 `NewOllamaEmbedder("http://localhost:11434", ...)`**：

```
ollama embedder: dimension probe succeeded model=qwen3-embedding:0.6b dimensions=1024
stored memory[0] id=01KWV6EJCZ9A47PM8KGVF0VQF6 content="Our database query performance degraded..."
stored memory[1] ... "The authentication service uses JWT tokens..."
stored memory[2] ... "Frontend bundle size grew past 500kB..."
top hit content="Our database query performance degraded sharply after the schema migration..."
--- PASS: TestQwen3RootURL_E2E_StoreAndSemanticSearch (0.39s)
```

断言全部命中：
- `BaseURLForTest() == "http://localhost:11434/api"` — normalizeOllamaBaseURL 把根 URL 转成了 chromem-go 期望的 `/api` 结尾
- `Dimensions() == 1024` — ProbeDimensions 拿到 qwen3-embedding:0.6b 真实维度（非写死 768）
- 3 条记忆 Store 全成功（无 404 / 无 embedding failed）
- 语义 query "SQL queries became slow after altering the table structure" 命中 "database query performance degraded..."（无关键词重叠 → 真语义匹配）

### 切换路径（dims 修复）覆盖

用户本机只有 qwen3-embedding:0.6b，无法 live 切换 nomic。用单测覆盖维度隔离逻辑链：

- `TestOllamaEmbedder_ProbeDimensions_DifferentModelsDifferentDims` — 不同 model 报不同 dims
- `TestEffectiveCollectionName_AutoSuffix` — 不同 dims → 不同 collection name（memories_1024 vs memories_768）

逻辑链通：`ProbeDimensions 拿真实 dims → effectiveCollectionName 按 dims 分 collection → 切 model 不冲突`。
**live 切换不同 model 标注「待用户下第二个 model 后确认」**。

### 仍标注「待用户最终确认」的项

- nomic-embed-text 路径：QA 用 qwen3-embedding:0.6b 完成等价验证，nomic 路径待用户拉 model 后最终确认（语义链路已通，差异仅在 model 名字）
- live 切换不同 model：单测覆盖了维度隔离逻辑，live 切换待用户下第二个 model 后确认
