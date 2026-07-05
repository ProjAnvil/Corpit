# DSN 28: Memory 引擎可插拔架构

## 1. 背景与问题

### 1.1 现状

当前 Corpit Memory 系统基于 SQLite + FTS5 全文检索实现：

- **硬编码实现**：`internal/engine/engine.go` 中直接创建 `memory.NewManager(corpDB)`
- **单一检索机制**：仅依赖 FTS5 关键词匹配，无语义理解能力
- **无法切换**：所有 corp 共享同一套 Memory 实现，无法按需选择不同引擎

### 1.2 问题

1. **语义检索缺失**：FTS5 基于关键词，无法理解语义相似性（如"数据库优化"与"DB 性能调优"）
2. **架构僵化**：新增检索引擎需大面积改动 Engine/MCP/API 层
3. **无差异化能力**：不同 corp 无法根据场景选择最适合的记忆引擎

### 1.3 目标

将 Memory 系统重构为可插拔架构，支持：

1. **引擎可选**：创建 corp 时可指定使用的 memory 引擎
2. **语义检索**：优先接入 chromem-go 提供向量检索能力
3. **向后兼容**：未指定引擎时默认使用现有 FTS5，行为完全一致
4. **最小侵入**：对 Engine/MCP/API 调用方透明，不需要修改调用代码

---

## 2. 技术选型：chromem-go

### 2.1 选择依据

在 Go 生态中调研向量检索方案，核心要求：

- ✅ **零 CGO**：与 modernc.org/sqlite 保持一致，纯 Go 实现
- ✅ **嵌入式**：无需外部服务，可单进程部署
- ✅ **零原生依赖**：不依赖运行时下载动态库或 shim

### 2.2 对比分析

| 方案 | CGO 依赖 | 部署模式 | 原生依赖 | 结论 |
|------|---------|---------|---------|------|
| **chromem-go** | ❌ 零 | 嵌入式 | ❌ 无 | ✅ **推荐** |
| sqlite-vec | ✅ 需要 | 嵌入式 | ✅ 原生扩展 | ❌ 破坏零 CGO 约束 |
| libSQL vector | ✅ 需要 | 嵌入式 | ✅ 原生库 | ❌ 破坏零 CGO 约束 |
| DuckDB VSS | ✅ 需要 | 嵌入式 | ✅ 原生库 | ❌ 破坏零 CGO 约束 |
| ChromaDB | ❌ 无 | HTTP 服务 | ⚠️ 下载 shim | ❌ 需外部进程 |
| chroma-go | ❌ 无 | HTTP 模式 | ❌ 无 | ❌ 需外部 ChromaDB |
| chroma-go Persistent | ❌ 无 | 嵌入式 | ⚠️ 运行时下载 shim | ❌ 部署复杂 |

**chromem-go** 是 Go 生态中唯一满足"零 CGO + 嵌入式 + 零原生依赖"的向量库。

### 2.3 参考资料

- GitHub: [philippgille/chromem-go](https://github.com/philippgille/chromem-go)
- 核心特性：纯 Go、可嵌入、支持多种距离算法（余弦、欧氏、点积）
- API 设计：Collection → Document → Embedding，简洁易用

---

## 3. 架构设计

### 3.1 整体架构

```
┌──────────────────────────────────────────────────────────────────┐
│  Engine Layer                                                    │
│  ┌────────────────────────────────────────────────────────────┐ │
│  │  Engine.MemoryManager                                       │ │
│  │  (对外暴露的 *memory.Manager，内部持有 MemoryEngine)          │ │
│  └──────────────────────┬──────────────────────────────────────┘ │
│                         │                                         │
│  ┌──────────────────────▼──────────────────────────────────────┐ │
│  │  MemoryEngineFactory (根据 Corp.Config 选择引擎)             │ │
│  └──────────────────────┬──────────────────────────────────────┘ │
│                         │                                         │
│          ┌──────────────┼──────────────┬──────────────┐          │
│          │              │              │              │          │
│      ┌───▼───┐      ┌───▼───┐     ┌───▼───┐      ┌───▼───┐     │
│      │ FTS5  │      │Chromem│     │Hybrid │      │Future │     │
│      │Engine │      │Engine │     │Engine │      │Plugin │     │
│      └───────┘      └───────┘     └───────┘      └───────┘     │
│                                                                  │
└──────────────────────────────────────────────────────────────────┘
           │              │              │
   ┌───────┴──────────────┴──────────────┴───────┐
   │  Shared Components                          │
   │  ┌─────────────┐  ┌──────────────────────┐ │
   │  │MemoryRepo   │  │ EmbeddingProvider    │ │
   │  │(SQLite CRUD)│  │(向量生成抽象)         │ │
   │  └─────────────┘  └──────────────────────┘ │
   │  ┌─────────────┐                           │
   │  │DecayManager │  (衰减继续作用于SQLite)    │
   │  └─────────────┘                           │
   └─────────────────────────────────────────────┘

MCP/API 层调用统一的 Manager 接口，对引擎切换透明
```

### 3.2 核心接口定义

#### MemoryEngine 接口

```go
// Package: internal/memory/engine.go

package memory

import (
	"context"
	"io"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// MemoryEngine 是记忆引擎的抽象接口，解耦存储和检索机制
type MemoryEngine interface {
	// Store 持久化一条记忆。返回分配的 ID。
	// 引擎实现应至少写入 SQLite（保证权威元数据），可选写入辅助索引。
	Store(ctx context.Context, mem *repository.Memory) (id string, err error)

	// Search 根据 query 检索记忆。
	// query 为空时，返回按 importance 排序的 Top-N。
	// limit 指定最大返回数量。
	Search(ctx context.Context, ownerID, scope, query string, limit int) ([]SearchResult, error)

	// SearchHierarchical 跨层级搜索（agent → dept → corp）。
	// 每层分配配额 perScope = limit / len(scopes)，结果按层合并去重。
	SearchHierarchical(ctx context.Context, agentID, deptID, corpID, query string, limit int) ([]SearchResult, error)

	// Delete 删除指定记忆。引擎应同步清理所有索引（SQLite + 辅助索引）。
	Delete(ctx context.Context, memoryID string) error

	// Close 释放资源（如关闭向量索引文件）。
	io.Closer
}
```

#### EngineConfig 配置结构

```go
// EngineConfig 定义引擎配置（存储在 Corp.Config JSON 字段中）
type EngineConfig struct {
	// Type 指定引擎类型："fts5" | "chromem" | "hybrid"
	Type string `json:"type"`

	// ChromemOptions chromem-go 引擎专用配置
	ChromemOptions *ChromemOptions `json:"chromem_options,omitempty"`

	// HybridOptions 混合引擎专用配置
	HybridOptions *HybridOptions `json:"hybrid_options,omitempty"`
}

type ChromemOptions struct {
	// CollectionName chromem-go 集合名称，默认 "memories"
	CollectionName string `json:"collection_name"`
	// DistanceFunc 距离函数："cosine" | "euclidean" | "dot"，默认 "cosine"
	DistanceFunc string `json:"distance_func"`
	// EmbeddingProvider embedding 提供者："anthropic" | "openai" | "local"
	EmbeddingProvider string `json:"embedding_provider"`
}

type HybridOptions struct {
	// FTS5Weight FTS5 结果权重，0.0-1.0，默认 0.3
	FTS5Weight float64 `json:"fts5_weight"`
	// VectorWeight 向量结果权重，0.0-1.0，默认 0.7
	VectorWeight float64 `json:"vector_weight"`
}
```

#### EmbeddingProvider 接口

```go
// Package: internal/memory/embedding.go

package memory

import "context"

// EmbeddingProvider 生成文本的向量表示
type EmbeddingProvider interface {
	// Embed 将文本转换为向量（[]float32）
	Embed(ctx context.Context, text string) ([]float32, error)

	// Dimensions 返回向量维度
	Dimensions() int
}

// OpenAIEmbedder 使用 OpenAI Embeddings API
type OpenAIEmbedder struct {
	apiKey string
	model  string // 如 "text-embedding-ada-002"
}

// OllamaEmbedder 使用 Ollama 本地 embedding 模型（如 nomic-embed-text）
type OllamaEmbedder struct {
	baseURL string // Ollama 服务地址，默认 "http://localhost:11434"
	model   string // embedding 模型名称，如 "nomic-embed-text"
}

// LocalEmbedder 本地轻量模型（可用 onnxruntime-go + sentence-transformers 导出模型）
type LocalEmbedder struct {
	modelPath string
}
```

**说明**：

- 目前 internal/provider/provider.go 的 `AIProvider` 接口未定义 embedding 能力
- 新增独立的 `EmbeddingProvider` 接口，避免侵入现有 provider 抽象
- **Phase 1 实现 OpenAI**（最成熟的商业 API）
- **Phase 2 实现 Ollama**（本地部署、离线场景、chromem-go 已内置支持）
- 未来可扩展更多本地模型（如 sentence-transformers ONNX）

### 3.3 引擎实现

#### FTS5Engine（现有实现适配）

```go
// Package: internal/memory/engine_fts5.go

package memory

import (
	"context"
	"database/sql"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// FTS5Engine 是现有 SQLite FTS5 实现的引擎适配器
type FTS5Engine struct {
	repo *repository.MemoryRepo
	db   *sql.DB
}

func NewFTS5Engine(db *sql.DB) *FTS5Engine {
	return &FTS5Engine{
		repo: repository.NewMemoryRepo(db),
		db:   db,
	}
}

func (e *FTS5Engine) Store(ctx context.Context, mem *repository.Memory) (string, error) {
	// 直接调用现有 repo.Create
	if err := e.repo.Create(ctx, mem); err != nil {
		return "", err
	}
	return mem.ID, nil
}

func (e *FTS5Engine) Search(ctx context.Context, ownerID, scope, query string, limit int) ([]SearchResult, error) {
	// 复用现有 Manager.Search 逻辑
	if query != "" {
		memories, err := e.repo.Search(ctx, query, ownerID, scope, limit)
		if err != nil {
			// FTS5 失败时回退到 ListByOwner
			memories, _ = e.repo.ListByOwner(ctx, ownerID, scope, limit)
		}
		return toSearchResults(memories), nil
	}
	memories, err := e.repo.ListByOwner(ctx, ownerID, scope, limit)
	if err != nil {
		return nil, err
	}
	return toSearchResults(memories), nil
}

// SearchHierarchical / Delete / Close 实现省略（保持现有逻辑）
```

#### ChromemEngine（新增语义检索）

```go
// Package: internal/memory/engine_chromem.go

package memory

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/philippgille/chromem-go"
)

// ChromemEngine 使用 chromem-go 提供语义检索
type ChromemEngine struct {
	repo       *repository.MemoryRepo
	db         *sql.DB
	collection *chromem.Collection
	embedder   EmbeddingProvider
}

func NewChromemEngine(db *sql.DB, corpID string, opts ChromemOptions, embedder EmbeddingProvider) (*ChromemEngine, error) {
	// 初始化 chromem-go DB（持久化到磁盘）
	dbPath := filepath.Join("data", "corps", corpID, "chromem.db")
	var chromemDB *chromem.DB

	// 尝试从磁盘加载已有索引
	if _, err := os.Stat(dbPath); err == nil {
		chromemDB, err = chromem.NewPersistentDB(dbPath, false)
		if err != nil {
			return nil, fmt.Errorf("load persistent chromem DB: %w", err)
		}
	} else {
		// 首次创建：初始化持久化 DB
		if err := os.MkdirAll(filepath.Dir(dbPath), 0755); err != nil {
			return nil, fmt.Errorf("create chromem dir: %w", err)
		}
		chromemDB, err = chromem.NewPersistentDB(dbPath, true)
		if err != nil {
			return nil, fmt.Errorf("create persistent chromem DB: %w", err)
		}
	}

	collectionName := opts.CollectionName
	if collectionName == "" {
		collectionName = "memories"
	}

	// 创建或获取 Collection
	collection, err := chromemDB.GetOrCreateCollection(collectionName, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("chromem collection: %w", err)
	}

	return &ChromemEngine{
		repo:       repository.NewMemoryRepo(db),
		db:         db,
		collection: collection,
		embedder:   embedder,
	}, nil
}

func (e *ChromemEngine) Store(ctx context.Context, mem *repository.Memory) (string, error) {
	// 1. 写入 SQLite（权威元数据层）
	if err := e.repo.Create(ctx, mem); err != nil {
		return "", err
	}

	// 2. 生成 embedding
	embedding, err := e.embedder.Embed(ctx, mem.Content)
	if err != nil {
		// embedding 失败不阻塞存储，记录日志
		slog.Warn("chromem: embedding generation failed, memory stored but not indexed",
			"memory_id", mem.ID, "error", err)
		return mem.ID, nil
	}

	// 3. 写入 chromem-go 索引
	doc := &chromem.Document{
		ID:        mem.ID,
		Content:   mem.Content,
		Embedding: embedding,
		Metadata: map[string]string{
			"category":   mem.Category,
			"owner_id":   mem.OwnerID,
			"scope":      mem.Scope,
			"importance": fmt.Sprintf("%f", mem.Importance),
		},
	}
	if err := e.collection.AddDocument(ctx, doc); err != nil {
		// 向量索引失败不回滚 SQLite，记录警告
		slog.Warn("chromem: vector index write failed, memory stored but not indexed",
			"memory_id", mem.ID, "error", err)
		return mem.ID, nil
	}

	// 4. 持久化到磁盘（同步写入，保证 Store 返回时已落盘）
	if err := e.collection.Persist(); err != nil {
		slog.Error("chromem: failed to persist collection to disk",
			"memory_id", mem.ID, "error", err)
		// 不返回错误，索引已在内存中，只是落盘失败
	}

	return mem.ID, nil
}

func (e *ChromemEngine) Search(ctx context.Context, ownerID, scope, query string, limit int) ([]SearchResult, error) {
	if query == "" {
		// 无 query 时回退到 SQLite 按 importance 排序
		memories, err := e.repo.ListByOwner(ctx, ownerID, scope, limit)
		if err != nil {
			return nil, err
		}
		return toSearchResults(memories), nil
	}

	// 生成 query embedding
	queryEmbedding, err := e.embedder.Embed(ctx, query)
	if err != nil {
		// embedding 失败时回退到 FTS5
		return e.fallbackToFTS5(ctx, ownerID, scope, query, limit)
	}

	// 向量检索（过滤 owner_id + scope）
	filter := func(meta map[string]string) bool {
		return meta["owner_id"] == ownerID && meta["scope"] == scope
	}

	results, err := e.collection.Query(ctx, queryEmbedding, limit*2, filter, nil)
	if err != nil {
		return e.fallbackToFTS5(ctx, ownerID, scope, query, limit)
	}

	// 从 SQLite 加载完整 Memory（chromem 只存了部分 metadata）
	var searchResults []SearchResult
	for _, res := range results {
		mem, err := e.repo.GetByID(ctx, res.ID)
		if err != nil {
			continue
		}
		searchResults = append(searchResults, SearchResult{
			ID:         mem.ID,
			Category:   mem.Category,
			Content:    mem.Content,
			Importance: mem.Importance,
			Tags:       mem.Tags,
			// Score: res.Similarity, // 可选：返回相似度分数
		})
		if len(searchResults) >= limit {
			break
		}
	}

	return searchResults, nil
}

func (e *ChromemEngine) fallbackToFTS5(ctx context.Context, ownerID, scope, query string, limit int) ([]SearchResult, error) {
	memories, err := e.repo.Search(ctx, query, ownerID, scope, limit)
	if err != nil {
		memories, _ = e.repo.ListByOwner(ctx, ownerID, scope, limit)
	}
	return toSearchResults(memories), nil
}

// Delete / Close 实现省略
```

#### HybridEngine（混合检索）

```go
// Package: internal/memory/engine_hybrid.go

package memory

import (
	"context"
	"sort"
)

// HybridEngine 结合 FTS5 关键词检索和向量语义检索
type HybridEngine struct {
	fts5Engine   *FTS5Engine
	chromemEngine *ChromemEngine
	fts5Weight    float64
	vectorWeight  float64
}

func NewHybridEngine(fts5 *FTS5Engine, chromem *ChromemEngine, opts HybridOptions) *HybridEngine {
	fts5Weight := opts.FTS5Weight
	vectorWeight := opts.VectorWeight
	if fts5Weight == 0 && vectorWeight == 0 {
		fts5Weight = 0.3
		vectorWeight = 0.7
	}
	return &HybridEngine{
		fts5Engine:    fts5,
		chromemEngine: chromem,
		fts5Weight:    fts5Weight,
		vectorWeight:  vectorWeight,
	}
}

func (e *HybridEngine) Store(ctx context.Context, mem *repository.Memory) (string, error) {
	// 同时写入 FTS5（SQLite）和 Chromem（向量索引）
	id, err := e.fts5Engine.Store(ctx, mem)
	if err != nil {
		return "", err
	}
	// chromem 写入失败不阻塞（已在 chromemEngine.Store 中处理）
	if _, err := e.chromemEngine.Store(ctx, mem); err != nil {
		slog.Warn("hybrid: chromem store failed, fallback to FTS5 only",
			"memory_id", id, "error", err)
	}
	return id, nil
}

func (e *HybridEngine) Search(ctx context.Context, ownerID, scope, query string, limit int) ([]SearchResult, error) {
	if query == "" {
		// 无 query 时走 FTS5
		return e.fts5Engine.Search(ctx, ownerID, scope, query, limit)
	}

	// 并发查询 FTS5 和 Chromem（扩大到 limit*2 获取更多候选）
	fts5Results := make([]SearchResult, 0)
	vectorResults := make([]SearchResult, 0)
	var fts5Err, vectorErr error

	done := make(chan struct{})
	go func() {
		defer func() { done <- struct{}{} }()
		select {
		case <-ctx.Done():
			fts5Err = ctx.Err()
			return
		default:
			fts5Results, fts5Err = e.fts5Engine.Search(ctx, ownerID, scope, query, limit*2)
			if fts5Err != nil {
				slog.Warn("hybrid: FTS5 search failed", "query", query, "error", fts5Err)
			}
		}
	}()
	go func() {
		defer func() { done <- struct{}{} }()
		select {
		case <-ctx.Done():
			vectorErr = ctx.Err()
			return
		default:
			vectorResults, vectorErr = e.chromemEngine.Search(ctx, ownerID, scope, query, limit*2)
			if vectorErr != nil {
				slog.Warn("hybrid: chromem search failed", "query", query, "error", vectorErr)
			}
		}
	}()
	<-done
	<-done

	// 如果两路都失败，返回错误
	if fts5Err != nil && vectorErr != nil {
		return nil, fmt.Errorf("hybrid search failed: fts5=%v, vector=%v", fts5Err, vectorErr)
	}

	// 融合结果：Reciprocal Rank Fusion (RRF) 或加权合并
	merged := e.mergeResults(fts5Results, vectorResults, limit)
	return merged, nil
}

func (e *HybridEngine) mergeResults(fts5Results, vectorResults []SearchResult, limit int) []SearchResult {
	// 使用 Reciprocal Rank Fusion (RRF) 算法
	// score = w1/(k+rank_fts5) + w2/(k+rank_vector)
	// k=60 是经验常数
	const k = 60.0
	scoreMap := make(map[string]float64)
	resultMap := make(map[string]SearchResult)

	for i, r := range fts5Results {
		scoreMap[r.ID] += e.fts5Weight / (k + float64(i+1))
		resultMap[r.ID] = r
	}
	for i, r := range vectorResults {
		scoreMap[r.ID] += e.vectorWeight / (k + float64(i+1))
		resultMap[r.ID] = r
	}

	// 按融合分数排序
	type scoredResult struct {
		result SearchResult
		score  float64
	}
	scored := make([]scoredResult, 0, len(scoreMap))
	for id, score := range scoreMap {
		scored = append(scored, scoredResult{result: resultMap[id], score: score})
	}
	sort.Slice(scored, func(i, j int) bool {
		return scored[i].score > scored[j].score
	})

	// 取前 limit 个
	merged := make([]SearchResult, 0, limit)
	for i := 0; i < len(scored) && i < limit; i++ {
		merged = append(merged, scored[i].result)
	}
	return merged
}

// Delete / Close 实现省略
```

### 3.4 Factory 和 Registry

```go
// Package: internal/memory/factory.go

package memory

import (
	"database/sql"
	"encoding/json"
	"fmt"
)

// NewMemoryEngine 根据配置创建引擎实例
func NewMemoryEngine(db *sql.DB, corpID, configJSON string) (MemoryEngine, error) {
	// 解析配置
	var cfg EngineConfig
	if configJSON != "" {
		if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
			return nil, fmt.Errorf("parse engine config: %w", err)
		}
	}

	// 默认使用 FTS5（向后兼容）
	if cfg.Type == "" {
		cfg.Type = "fts5"
	}

	switch cfg.Type {
	case "fts5":
		return NewFTS5Engine(db), nil

	case "chromem":
		// 创建 EmbeddingProvider
		embedder, err := newEmbeddingProvider(cfg.ChromemOptions.EmbeddingProvider)
		if err != nil {
			return nil, fmt.Errorf("create embedder: %w", err)
		}
		opts := ChromemOptions{}
		if cfg.ChromemOptions != nil {
			opts = *cfg.ChromemOptions
		}
		return NewChromemEngine(db, corpID, opts, embedder)

	case "hybrid":
		// 先创建 FTS5 和 Chromem 引擎
		fts5 := NewFTS5Engine(db)
		embedder, err := newEmbeddingProvider(cfg.ChromemOptions.EmbeddingProvider)
		if err != nil {
			return nil, fmt.Errorf("create embedder: %w", err)
		}
		chromemOpts := ChromemOptions{}
		if cfg.ChromemOptions != nil {
			chromemOpts = *cfg.ChromemOptions
		}
		chromem, err := NewChromemEngine(db, corpID, chromemOpts, embedder)
		if err != nil {
			return nil, fmt.Errorf("create chromem engine: %w", err)
		}
		hybridOpts := HybridOptions{}
		if cfg.HybridOptions != nil {
			hybridOpts = *cfg.HybridOptions
		}
		return NewHybridEngine(fts5, chromem, hybridOpts), nil

	default:
		return nil, fmt.Errorf("unknown engine type: %s", cfg.Type)
	}
}

func newEmbeddingProvider(providerType string) (EmbeddingProvider, error) {
	switch providerType {
	case "openai", "":
		// 默认使用 OpenAI（最成熟）
		return NewOpenAIEmbedder("text-embedding-ada-002"), nil
	case "ollama":
		// Phase 2: Ollama 本地部署（chromem-go 内置支持）
		return NewOllamaEmbedder("http://localhost:11434", "nomic-embed-text"), nil
	case "local":
		// TODO: 实现本地 ONNX embedding 模型
		return nil, fmt.Errorf("local ONNX embeddings not yet implemented")
	default:
		return nil, fmt.Errorf("unknown embedding provider: %s", providerType)
	}
}
```

### 3.5 Manager 适配

现有 `*memory.Manager` 保持接口不变，内部持有 `MemoryEngine`：

```go
// Package: internal/memory/manager.go (修改后)

type Manager struct {
	engine MemoryEngine  // 替换原有 repo 字段
	db     *sql.DB
	mu     sync.RWMutex
}

// NewManager 创建记忆管理器（向后兼容版本，默认 FTS5）
func NewManager(db *sql.DB) *Manager {
	return &Manager{
		engine: NewFTS5Engine(db),
		db:     db,
	}
}

// NewManagerWithEngine 使用指定引擎创建管理器
func NewManagerWithEngine(engine MemoryEngine, db *sql.DB) *Manager {
	return &Manager{
		engine: engine,
		db:     db,
	}
}

func (m *Manager) Store(ctx context.Context, ownerID, scope, category, content string, importance float64, tags []string) (*StoreResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	mem := &repository.Memory{
		OwnerID:    ownerID,
		Scope:      scope,
		Category:   category,
		Content:    content,
		Importance: importance,
		Tags:       tags,
	}
	id, err := m.engine.Store(ctx, mem)
	if err != nil {
		return nil, err
	}
	return &StoreResult{ID: id}, nil
}

func (m *Manager) Search(ctx context.Context, ownerID, scope, query string, limit int) ([]SearchResult, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	results, err := m.engine.Search(ctx, ownerID, scope, query, limit)
	if err != nil {
		return nil, err
	}

	// 异步更新 accessed_at（保持现有行为）
	if len(results) > 0 {
		go func() {
			for _, r := range results {
				m.db.ExecContext(context.Background(),
					"UPDATE memories SET accessed_at = CURRENT_TIMESTAMP WHERE id = ?", r.ID)
			}
		}()
	}

	return results, nil
}

// 其他方法（Delete / SearchHierarchical / Reflect）同理适配
```

---

## 4. Corp 创建时引擎选择

### 4.1 配置 JSON Schema

复用现有 `repository.Corp.Config` 字段（string 类型 JSON），示例配置：

```json
{
  "memory_engine": {
    "type": "hybrid",
    "chromem_options": {
      "collection_name": "corp_xyz_memories",
      "distance_func": "cosine",
      "embedding_provider": "openai"
    },
    "hybrid_options": {
      "fts5_weight": 0.3,
      "vector_weight": 0.7
    }
  }
}

// 或使用 Ollama 本地部署（Phase 2，不需要 OpenAI Key）
{
  "memory_engine": {
    "type": "chromem",
    "chromem_options": {
      "collection_name": "corp_xyz_memories",
      "distance_func": "cosine",
      "embedding_provider": "ollama"
    }
  }
}
```

**字段说明**：

- `memory_engine.type`: 引擎类型，可选 `"fts5"` / `"chromem"` / `"hybrid"`
- `chromem_options`: chromem-go 配置（仅当 type 包含 chromem 时生效）
  - `collection_name`: 集合名称，默认 `"memories"`
  - `distance_func`: 距离函数，默认 `"cosine"`
  - `embedding_provider`: embedding 提供者，可选 `"openai"` / `"ollama"`（默认 `"openai"`）
- `hybrid_options`: 混合引擎权重配置
  - `fts5_weight`: FTS5 权重，默认 0.3
  - `vector_weight`: 向量权重，默认 0.7

### 4.2 Engine 初始化改造

**问题**：Engine 在 `NewEngine` 构造阶段尚未绑定到具体 corp（`corpID` 是私有字段，在 `StartWithCorpID` 时才确定），因此无法在构造函数中读取 corp 配置。

**解决方案**：

1. **`NewEngine` 阶段**：给 `Engine.MemoryManager` 一个默认 FTS5 实现兜底
2. **`StartWithCorpID` 阶段**：读取 corp 记录后，根据 `Corp.Config` 重建 MemoryEngine

#### 修改 `internal/engine/engine.go`

**NewEngine（保持现有逻辑）**：

```go
func NewEngine(cfg *config.Config, globalDB, corpDB *sql.DB) *Engine {
	// ... 其他初始化 ...

	// 默认使用 FTS5（向后兼容），真正的 corp 专属引擎在 StartWithCorpID 中接线
	return &Engine{
		// ...
		MemoryManager: memory.NewManager(corpDB), // 默认 FTS5
		// ...
	}
}
```

**StartWithCorpID（新增引擎接线逻辑）**：

```go
func (e *Engine) StartWithCorpID(ctx context.Context, corpID string) error {
	e.logger.Info("starting corp engine", "corp_id", corpID)

	corp, err := e.CorpManager.GetCorp(ctx, corpID)
	if err != nil {
		return fmt.Errorf("get corp %s: %w", corpID, err)
	}
	e.corpID = corp.ID
	e.corpName = corp.Name
	e.corpMission = corp.Mission

	// *** 新增：根据 corp.Config 重建 MemoryEngine ***
	if corp.Config != "" {
		memoryEngine, err := memory.NewMemoryEngine(e.DB, corp.ID, corp.Config)
		if err != nil {
			// 配置解析失败时保持默认 FTS5
			e.logger.Warn("failed to create memory engine from corp config, using default FTS5",
				"corp_id", corp.ID, "error", err)
		} else {
			// 替换 MemoryManager 的内部引擎
			e.MemoryManager = memory.NewManagerWithEngine(memoryEngine, e.DB)
			e.logger.Info("memory engine initialized from corp config",
				"corp_id", corp.ID, "engine_type", "custom")
		}
	}

	// ... 其他启动逻辑（setup log files, ChatRoomManager, etc.）...
}
```

**关键点**：

- `NewEngine` 阶段先用默认 FTS5 兜底，保证 Engine 可以正常构造
- `StartWithCorpID` 中获取 corp 记录后，才解析 `Corp.Config` 并重建 MemoryEngine
- 如果配置解析失败，保持默认 FTS5，不影响 corp 启动（降级到已知工作状态）

### 4.3 CreateCorp 流程

**问题**：直接修改 `CreateCorp` 签名会破坏现有调用方（如 `internal/engine/multicorp_test.go` 中的 `cm.CreateCorp(ctx, "Acme Corp", "World domination")`）。

**解决方案**：保留原签名不变（向后兼容），新增 `CreateCorpWithEngine` 方法。

#### 修改 `internal/engine/multicorp.go`

```go
// CreateCorp 创建新 corp（默认 FTS5 引擎）。
// 保留原签名不变以兼容现有调用方。
func (cm *CorpManager) CreateCorp(ctx context.Context, name, mission string) (*repository.Corp, error) {
	return cm.CreateCorpWithEngine(ctx, name, mission, nil)
}

// CreateCorpWithEngine 创建新 corp，可选传入引擎配置。
// engineConfig 为 nil 时使用默认 FTS5 引擎。
func (cm *CorpManager) CreateCorpWithEngine(ctx context.Context, name, mission string, engineConfig *memory.EngineConfig) (*repository.Corp, error) {
	configJSON := ""
	if engineConfig != nil {
		cfg := map[string]any{"memory_engine": engineConfig}
		data, _ := json.Marshal(cfg)
		configJSON = string(data)
	}

	corp := &repository.Corp{
		Name:    name,
		Mission: mission,
		Config:  configJSON,
	}
	if err := cm.repo.Create(ctx, corp); err != nil {
		return nil, fmt.Errorf("create corp: %w", err)
	}
	// ... 其他初始化逻辑 ...
	return corp, nil
}
```

**使用示例**：

```go
// 现有代码保持不变（默认 FTS5）
corp1, _ := cm.CreateCorp(ctx, "Acme Corp", "World domination")

// 新代码可传入引擎配置
engineConfig := &memory.EngineConfig{
	Type: "chromem",
	ChromemOptions: &memory.ChromemOptions{
		CollectionName:    "acme_memories",
		DistanceFunc:      "cosine",
		EmbeddingProvider: "openai",
	},
}
corp2, _ := cm.CreateCorpWithEngine(ctx, "Beta Inc", "Innovation", engineConfig)
```

---

## 5. 混合检索策略

### 5.1 融合算法

采用 **Reciprocal Rank Fusion (RRF)** 算法：

$$
score(d) = \sum_{r \in R} \frac{w_r}{k + rank_r(d)}
$$

其中：

- $R$ 是参与融合的检索器集合（FTS5、Vector）
- $rank_r(d)$ 是文档 $d$ 在检索器 $r$ 中的排名
- $w_r$ 是检索器 $r$ 的权重
- $k$ 是平滑参数（常用值 60）

### 5.2 权重配置

默认权重：FTS5 = 0.3，Vector = 0.7（语义检索为主）

用户可通过 `Corp.Config` 中的 `hybrid_options` 调整：

```json
{
  "memory_engine": {
    "type": "hybrid",
    "hybrid_options": {
      "fts5_weight": 0.5,
      "vector_weight": 0.5
    }
  }
}
```

### 5.3 去重机制

融合时按 Memory ID 去重：

1. FTS5 和 Vector 结果分别查询 `limit * 2` 条
2. 计算每个唯一 ID 的融合分数
3. 按分数排序后取 Top-N

---

## 6. 衰减机制的统一处理

### 6.1 设计原则

**衰减继续作用于 SQLite 权威元数据层**，向量引擎作为语义检索旁路索引，不参与衰减计算：

- **SQLite memories 表**：存储权威的 `importance` / `accessed_at` / `expires_at`
- **DecayManager**：继续对 SQLite 执行 `DecayAll()` / `Evict()` / `CleanExpired()`
- **向量引擎**：仅作为加速检索的索引，importance 更新和过期清理由 SQLite 驱动

### 6.2 一致性保证

1. **Store 路径**：新记忆先写 SQLite，再写向量索引（向量索引失败不回滚）
2. **Search 路径**：向量检索返回 ID 列表后，从 SQLite 加载完整 Memory（包含最新 importance）
3. **Delete 路径**：同时删除 SQLite 和向量索引
4. **Decay 路径**：DecayManager 仅更新 SQLite，向量索引无需同步（检索时从 SQLite 读取最新权威值）

### 6.3 修复机制

若 SQLite 和向量索引不一致（如向量索引写入失败），提供后台修复工具：

```go
// 扫描 SQLite 中存在但向量索引缺失的记忆，补全索引
func (e *ChromemEngine) Reindex(ctx context.Context, ownerID, scope string) error {
	// 实现细节省略
}
```

---

## 7. 向后兼容性

### 7.1 默认行为

- **未指定引擎**：`Corp.Config` 为空或不包含 `memory_engine` 时，默认使用 FTS5 引擎
- **行为完全一致**：FTS5Engine 是对现有 `memory.Manager` 逻辑的简单适配，不改变任何查询结果

### 7.2 接口兼容

- **MCP 工具**：`corpit_store_memory` / `corpit_search_memory` 仍调用 `Manager.Store/Search`，对引擎切换透明
- **REST API**：所有 `/api/memories` 端点保持不变
- **Engine 层**：`Engine.MemoryManager` 类型仍为 `*memory.Manager`，外部代码无需修改

### 7.3 迁移路径

已有 corp 可通过更新 `Corp.Config` 热切换引擎：

1. 停止 corp 实例
2. 更新数据库：`UPDATE corps SET config = '{"memory_engine":{"type":"chromem"}}' WHERE id = ?`
3. 重启 corp（Engine 初始化时加载新配置）
4. （可选）运行 `Reindex` 工具将现有记忆导入向量索引

**注意**：本次设计**不支持运行时热切换**，引擎在 corp 生命周期内固定。

---

## 8. 影响范围

### 8.1 新增文件

| 文件 | 说明 |
|------|------|
| `internal/memory/engine.go` | MemoryEngine 接口定义 |
| `internal/memory/engine_fts5.go` | FTS5 引擎实现 |
| `internal/memory/engine_chromem.go` | Chromem 引擎实现 |
| `internal/memory/engine_hybrid.go` | 混合引擎实现 |
| `internal/memory/factory.go` | 引擎工厂 |
| `internal/memory/embedding.go` | EmbeddingProvider 接口及实现 |
| `internal/memory/config.go` | EngineConfig 配置结构 |

### 8.2 修改文件

| 文件 | 改动内容 |
|------|----------|
| `internal/memory/manager.go` | 内部持有 `MemoryEngine` 替代直接持有 `repo` |
| `internal/engine/engine.go` | `NewEngine` 中根据 Config 创建 MemoryEngine |
| `internal/engine/multicorp.go` | `CreateCorp` 支持传入引擎配置 |
| `go.mod` | 新增 `github.com/philippgille/chromem-go` 依赖 |

### 8.3 不改动文件

- `internal/mcp/tools_memory.go` - MCP 工具保持不变
- `internal/api/handlers/handlers.go` - REST API 保持不变
- `internal/memory/decay.go` - DecayManager 继续操作 SQLite
- `internal/memory/distill.go` - Distiller 不受影响

---

## 9. 风险与缓解措施

### 9.1 风险清单

| 风险 | 影响 | 缓解措施 |
|------|------|----------|
| **chromem-go 索引写入失败** | 向量检索不可用 | 1. Store 操作先写 SQLite 保证数据不丢；2. 降级到 FTS5 检索；3. 提供 Reindex 修复工具 |
| **embedding API 调用失败** | 向量检索降级 | 1. 捕获异常并 fallback 到 FTS5；2. 增加重试机制；3. 本地缓存 embedding 结果 |
| **向量检索性能问题** | 查询延迟增加 | 1. chromem-go 内置 HNSW 索引；2. 限制检索量（limit*2）；3. 异步预热索引 |
| **SQLite 与向量索引不一致** | 检索结果不完整 | 1. 定期后台扫描对账；2. 提供 Reindex 工具；3. Search 时从 SQLite 加载权威数据 |
| **引擎切换配置错误** | 引擎初始化失败 | 1. 配置解析失败时自动回退到 FTS5；2. 记录详细错误日志；3. 提供配置校验工具 |
| **交叉编译兼容性** | 构建失败 | chromem-go 是纯 Go，**无影响**（已验证） |

### 9.2 降级策略

所有引擎实现均包含 FTS5 fallback 机制：

- `ChromemEngine.Search`：embedding 失败或向量查询失败时自动降级到 FTS5
- `HybridEngine`：任一路径失败时返回另一路径结果

---

## 10. 后续可扩展点

### 10.1 更多引擎实现

- **PostgreSQL pgvector**：企业级向量检索（需外部 DB）
- **Qdrant / Milvus**：专用向量数据库（需外部服务）
- **自研 ANN 索引**：基于 HNSW/IVF 优化性能

### 10.2 Embedding 优化

- **本地模型**：集成 sentence-transformers + onnxruntime-go（离线部署）
- **多语言 embedding**：支持中文优化模型（如 m3e）
- **增量更新**：仅对内容变更的记忆重新生成 embedding

### 10.3 高级检索功能

- **语义聚类**：按主题自动聚类记忆
- **时间感知检索**：结合时间衰减的向量检索
- **多模态记忆**：支持图像、音频的向量化存储

### 10.4 跨引擎迁移工具

- **Export/Import**：支持记忆在不同引擎间导出导入
- **增量同步**：运行时动态切换引擎并增量迁移数据

---

## 11. 实施计划

### Phase 1：基础架构（2 周）

- [ ] 定义 `MemoryEngine` 接口
- [ ] 实现 `FTS5Engine`（现有逻辑适配）
- [ ] 实现 `EngineFactory`
- [ ] 修改 `Manager` 适配引擎接口
- [ ] 更新 `Engine.NewEngine` 加载配置
- [ ] 编写单元测试

### Phase 2：Chromem 引擎（2 周）

- [ ] 定义 `EmbeddingProvider` 接口
- [ ] 实现 `OpenAIEmbedder`
- [ ] 实现 `ChromemEngine`
- [ ] 集成 chromem-go 库
- [ ] 编写集成测试

### Phase 3：混合检索（1 周）

- [ ] 实现 `HybridEngine`
- [ ] 实现 RRF 融合算法
- [ ] 性能基准测试

### Phase 4：工具和文档（1 周）

- [ ] 实现 `Reindex` 修复工具
- [ ] 编写迁移指南
- [ ] 更新 API 文档

---

## 12. 验收标准

### 12.1 功能验收

- [ ] 未指定引擎时，行为与现有系统完全一致
- [ ] chromem 引擎能正确存储和检索记忆
- [ ] 混合引擎融合结果包含 FTS5 和向量结果
- [ ] 引擎切换通过更新 `Corp.Config` 实现
- [ ] MCP 工具和 REST API 无需修改仍可使用

### 12.2 性能验收

- [ ] FTS5 引擎性能无退化
- [ ] Chromem 引擎检索延迟 < 200ms（P99）
- [ ] 混合引擎延迟 < 300ms（P99）

### 12.3 质量验收

- [ ] 单元测试覆盖率 > 80%
- [ ] 集成测试覆盖所有引擎类型
- [ ] 构建流程无 CGO 依赖
- [ ] 交叉编译 Linux/macOS/Windows 成功

---

## 13. 参考资料

- [chromem-go GitHub](https://github.com/philippgille/chromem-go)
- [OpenAI Embeddings API](https://platform.openai.com/docs/guides/embeddings)
- [Reciprocal Rank Fusion Paper](https://plg.uwaterloo.ca/~gvcormac/cormacksigir09-rrf.pdf)
- [DSN_4a_memory_system.md](./DSN_4a_memory_system.md) - 现有 Memory 系统详细设计
- [DSN_2_memory_research.md](./DSN_2_memory_research.md) - 外置 Memory 调研

---

## 附录 A：Config JSON 示例

### A.1 默认 FTS5

```json
{}
```

或显式指定：

```json
{
  "memory_engine": {
    "type": "fts5"
  }
}
```

### A.2 纯向量引擎

```json
{
  "memory_engine": {
    "type": "chromem",
    "chromem_options": {
      "collection_name": "memories",
      "distance_func": "cosine",
      "embedding_provider": "openai"
    }
  }
}
```

### A.3 混合引擎

```json
{
  "memory_engine": {
    "type": "hybrid",
    "chromem_options": {
      "collection_name": "hybrid_memories",
      "distance_func": "cosine",
      "embedding_provider": "openai"
    },
    "hybrid_options": {
      "fts5_weight": 0.4,
      "vector_weight": 0.6
    }
  }
}
```

---

**设计文档完成日期**: 2026-07-04  
**设计者**: corpit-designer  
**状态**: 待审计
