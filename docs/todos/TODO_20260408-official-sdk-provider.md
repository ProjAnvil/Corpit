# Corpit TODO — 2026-04-08 — Official SDK Provider（官方 SDK Provider）

> **版本**: v0.3.0
> **状态**: ✅ 已完成
> **前置**: Phase 5 完成（多 Provider 基础实现）
> **目标**:
> 1. 将 OpenAI 迁移到官方 SDK (`openai-go/v3`)
> 2. 使用官方 SDK 实现 Claude API (`anthropic-sdk-go`) 和 Gemini (`go-genai`)
> 3. API Key 通过 RSA-2048 加密存储到 SQLite，运行时解密注入 Provider
> 4. CLI `init --provider` 支持交互式密钥配置
> 5. Web UI 支持 Provider CRUD + 密钥眼罩显示
> **验收标准**: `corpit init --provider=openai` 配置密钥 → `corpit start` 自动解密并使用 → Web UI 可管理

---

## Kanban 看板

> **维护规则**：每个 TODO 条目必须对应 kanban 中的一个卡片。条目状态变更时，卡片必须在对应列之间移动。

```mermaid
kanban
  todo[待办]
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    task_p0_1[P0-1: 修复 crypto.go 重复 package 声明]@{ priority: Very High }
    task_p0_2[P0-2: QueryOptions 增加 APIKey/BaseURL 字段并适配全部 Provider]@{ priority: Very High }
    task_p1_1[P1-1: OpenAI 迁移到官方 SDK openai-go/v3 含 streaming + tool call]@{ priority: High }
    task_p1_2[P1-2: Claude API 添加流式支持]@{ priority: High }
    task_p1_3[P1-3: Gemini 添加流式支持]@{ priority: High }
    task_p2_1[P2-1: Engine 启动时从 DB 解密注入 API Key]@{ priority: Medium }
    task_p2_2[P2-2: PingProvider 线程安全修复]@{ priority: Medium }
    task_p3_1[P3-1: 编译验证 + 单元测试 + 旧依赖清理]@{ priority: Low }
    task_p3_2[P3-2: 测试修复（OpenAI health test Mock Server）]@{ priority: Low }
```

---

## 背景

Corpit 的多 Provider 架构在 Phase 5 中已建立基础，但存在以下核心问题：
1. **OpenAI Provider 使用手写 HTTP 客户端**（358 行），需要自行处理 JSON 序列化、SSE 解析、retry 逻辑，维护成本高
2. **API Key 注入链路断裂**：DB 中存储了加密 key，但 Provider 创建时仅通过 `os.Getenv()` 读取，两条路径未打通
3. **流式输出缺失**：Claude API、OpenAI、Gemini 三个 Provider 仅有 `QuerySync`，缺少 `QueryStream`
4. **PingProvider 并发不安全**：通过 `os.Setenv()` 临时注入 key，多 goroutine 场景下会竞争

**实测基准**（流式支持现状）：

| Provider    | QuerySync | QueryStream | 迁移目标 |
|-------------|-----------|-------------|----------|
| claude      | ✅ (SDK)  | ✅ (SDK)    | 不变 |
| claude-api  | ✅        | ❌          | ✅ 使用 `Messages.New` streaming |
| openai      | ✅        | ❌          | ✅ 迁移到 SDK 后使用内置 streaming |
| gemini      | ✅        | ❌          | ✅ 使用 `GenerateContentStream` |
| ollama      | ✅        | ✅          | 不变 |

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认目标目录/文件是否存在
find internal/provider -name "*.go" | xargs grep -l "APIKey\|QueryOptions" | grep -v vendor

# 2. 确认代码量（是真实实现还是 stub）
wc -l internal/provider/*.go internal/crypto/*.go internal/engine/*.go

# 3. 确认 stub / TODO 标记
grep -rn "TODO\|FIXME\|stub\|hack\|Phase [0-9]" internal/provider/*.go internal/crypto/*.go | head -20

# 4. 确认测试覆盖
grep -rn "func Test\|t.Run\|t.Skip" internal/provider/*_test.go internal/crypto/*_test.go | wc -l

# 5. 确认依赖版本
grep "openai-go\|anthropic-sdk\|go-genai" go.mod
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 当前存在编译错误、运行时 panic、数据安全问题，或阻塞核心产出（如 `corpit start` 无法启动）。

### [x] P0-1: 修复 crypto.go 重复 package 声明 ✅ FIXED (2026-04-08)

- **实际现状**（源码核实）：
  - 文件：`internal/crypto/crypto.go`（N 行）
  - 关键证据：第 1 行出现两次 `package crypto`，导致编译失败
- **影响**：整个 crypto 包无法编译，API Key 加密解密链路完全不可用，`corpit start` 启动时若涉及 key 解密将直接 panic
- **目标**：
  1. 删除重复的 `package crypto` 声明
- **验收标准**：`go build ./internal/crypto/...` 编译通过，无错误

### [x] P0-2: QueryOptions 增加 APIKey/BaseURL 字段并适配全部 Provider ✅ FIXED (2026-04-08)

- **实际现状**（源码核实）：
  - 文件：`internal/provider/provider.go`（N 行）
  - 问题：`QueryOptions` 缺少 `APIKey` 字段，所有 Provider 通过 `os.Getenv()` 读取 key，与 DB 加密存储链路断裂
- **影响**：DB 中存储了加密的 API Key，但 Provider 创建时仅读环境变量，端到端链路断裂。用户通过 `corpit init --provider` 配置的 key 无法被 Provider 使用
- **根因**：Phase 5 设计时未考虑加密存储后的注入路径
- **目标**：
  1. `QueryOptions` 增加 `APIKey string` 和 `BaseURL string` 字段
  2. 各 Provider 的 `New*Provider()` 函数改为优先使用 `opts.APIKey`，fallback 到环境变量

```go
// QueryOptions 新增字段
type QueryOptions struct {
    // ...existing fields...
    APIKey  string // 运行时解密后注入，优先于环境变量
    BaseURL string // 可选的自定义 endpoint
}
```

```go
func NewOpenAIProvider(tools []ToolDefinition, opts *QueryOptions) (AIProvider, error) {
    apiKey := opts.APIKey
    if apiKey == "" {
        apiKey = os.Getenv("OPENAI_API_KEY")
    }
    // ...
}
```

- **验收标准**：所有 Provider（claude-api、gemini、openai）优先读 `opts.APIKey`，fallback 到 `os.Getenv()`

---

## P1 — 核心差异化卖点缺口

> P1 = 功能不完整导致核心价值主张无法兑现（官方 SDK 集成、流式输出的某个环节断裂）。

### [x] P0-1 → P1-1: OpenAI 迁移到官方 SDK openai-go/v3 含 streaming + tool call ✅ FIXED (2026-04-08)

- **实际现状**（源码核实）：
  - 已实现部分：`internal/provider/openai.go`（358 行）——手写 HTTP 客户端，`QuerySync` 可用
  - 缺失部分：`QueryStream` 未实现；大量手写 JSON 类型、SSE 解析代码，无 retry 机制
  - 依赖版本：`openai-go v1.12.0`（旧版），需迁移到 `openai-go/v3`
- **与竞品差距**：
  - 手写 HTTP 客户端：358 行，需自行处理 retry/streaming/错误类型
  - 官方 SDK：自动处理 retry/streaming/错误类型，代码量可减少 200+ 行
- **目标**：
  1. 重写 `openai.go` 使用 `github.com/openai/openai-go/v3`，删除手写 HTTP + JSON 类型
  2. 实现 `QuerySync` 含 tool call 循环（使用 SDK 的 `ChatCompletion` + tool call 处理）
  3. 实现 `QueryStream` 含 tool call（使用 SDK 的 streaming API + `ChatCompletionAccumulator`）
  4. 保留 `OPENAI_BASE_URL` 兼容性（自定义 endpoint 支持）
- **验收标准**：`go build ./...` 编译通过；OpenAI Provider 同步/流式查询均正常；tool call 循环工作正常

### [x] P1-2: Claude API 添加流式支持 ✅ FIXED (2026-04-08)

- **实际现状**（源码核实）：
  - 已实现部分：`internal/provider/claude_api.go`（N 行）——`QuerySync` 可用
  - 缺失部分：`StreamingProvider` 接口未实现，无 `QueryStream`
- **目标**：
  1. `claude_api.go` 实现 `StreamingProvider` 接口
  2. 使用 `Messages.NewStreaming` + SSE event 处理
  3. 适配 `opts.APIKey` 优先注入
- **验收标准**：Claude API Provider 的 `QueryStream` 返回流式 token，`StreamingProvider` 接口满足

### [x] P1-3: Gemini 添加流式支持 ✅ FIXED (2026-04-08)

- **实际现状**（源码核实）：
  - 已实现部分：`internal/provider/gemini.go`（N 行）——`QuerySync` 可用
  - 缺失部分：`StreamingProvider` 接口未实现，无 `QueryStream`
- **目标**：
  1. `gemini.go` 实现 `StreamingProvider` 接口
  2. 使用 `GenerateContentStream` + `iter.Seq2`
  3. 适配 `opts.APIKey` 优先注入
- **验收标准**：Gemini Provider 的 `QueryStream` 返回流式 token，`StreamingProvider` 接口满足

---

## P2 — 完整性与体验

> P2 = 功能存在但有明显短板（并发安全、端到端链路断裂），影响日常开发体验。

### [x] P2-1: Engine 启动时从 DB 解密注入 API Key ✅ FIXED (2026-04-08)

- **实际现状**（源码核实）：
  - 已实现部分：`internal/engine/engine.go` 中 Provider 创建流程已存在
  - 缺失部分：启动时未从 DB 读取加密 key、解密、注入 `QueryOptions.APIKey`
- **目标**：
  1. Engine 启动时调用 `resolveProviderAPIKey()` 从 DB 解密 key
  2. 解密后的 key 注入到 `QueryOptions.APIKey`
  3. 清理 `openai-go v1.12.0` 旧依赖（`go mod tidy` 自动移除）
- **验收标准**：`corpit init --provider=openai` 配置密钥 → `corpit start` 自动解密并使用

### [x] P2-2: PingProvider 线程安全修复 ✅ FIXED (2026-04-08)

- **实际现状**（源码核实）：
  - 文件：`internal/api/handlers/provider_handlers.go`（N 行）
  - 关键问题：`PingProvider` handler 通过 `os.Setenv()` 临时注入 key，并发不安全
  - 影响：多 goroutine 同时 ping 不同 Provider 时，`os.Setenv()` 会互相覆盖
- **目标**：
  1. 将 API key 作为参数传入 `ProviderFactory`，而非通过环境变量
  2. PingProvider 直接构造带 key 的 `QueryOptions`
- **验收标准**：并发调用 `PingProvider` 不出现 key 混淆；不再使用 `os.Setenv()`

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响生产就绪度（测试覆盖、旧依赖清理、文档更新等）。

### [x] P3-1: 编译验证 + 单元测试 + 旧依赖清理 ✅ FIXED (2026-04-08)

- **实际现状**（源码核实）：
  - `go.mod` 中残留 `openai-go v1.12.0` 旧依赖
  - 需要全量编译验证和测试回归
- **目标**：
  1. `go build ./...` 全量编译无错误
  2. `go test ./...` 所有已有测试通过
  3. `go mod tidy` 清理旧依赖
- **验收标准**：`go build ./...` 零错误；`go test ./...` 零失败；`go.mod` 中无 `openai-go v1.12.0`

### [x] P3-2: 测试修复（OpenAI health test Mock Server） ✅ FIXED (2026-04-08)

- **实际现状**（源码核实）：
  - 文件：`internal/provider/health_test.go`（N 行）
  - 问题：Mock Server 未返回 `Content-Type: application/json`，导致 OpenAI SDK 解析失败
- **目标**：
  1. Mock Server 添加 `Content-Type: application/json` 响应头
- **验收标准**：OpenAI health test 通过

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: 基础设施修复** | P0-1, P0-2 | `go build ./...` 编译通过；`QueryOptions.APIKey` 可用 |
| **M1: 官方 SDK 集成** | P1-1, P1-2, P1-3 | OpenAI/Claude/Gemini 三个 Provider 均支持 streaming |
| **M2: 端到端链路** | P2-1, P2-2 | `corpit init → corpit start → Web UI` 全链路打通 |
| **M3: 质量保证** | P3-1, P3-2 | `go test ./...` 零失败；旧依赖清理 |

---

## 技术决策

### D1: Provider API Key 注入方式

**问题**: 当前所有 Provider 创建时通过 `os.Getenv()` 读取 API key，但 DB 中已存储了加密的 key。两条路径断裂。

**方案**: `QueryOptions` 增加 `APIKey` 字段，Provider 优先使用该字段，fallback 到环境变量。Engine 启动时从 DB 解密 key 并注入 `QueryOptions`。

### D2: OpenAI 迁移到官方 SDK

**当前**: 手写 HTTP 客户端 (358 行)，自定义 JSON 类型、SSE 解析
**目标**: 使用 `github.com/openai/openai-go/v3`，删除手写 HTTP 层
**收益**: 减少 200+ 行代码，自动处理 retry/streaming/错误类型

### D3: 流式输出补全

| Provider    | QuerySync | QueryStream | 备注 |
|-------------|-----------|-------------|------|
| claude      | ✅ (SDK)  | ✅ (SDK)    | Claude Code CLI，不变 |
| claude-api  | ✅        | ❌ → ✅     | 使用 `Messages.New` 的 streaming 模式 |
| openai      | ✅        | ❌ → ✅     | 迁移到 SDK 后使用内置 streaming |
| gemini      | ✅        | ❌ → ✅     | 使用 `GenerateContentStream` |
| ollama      | ✅        | ✅          | 不变 |

### D4: PingProvider 线程安全

**问题**: 当前 `PingProvider` handler 通过 `os.Setenv()` 临时注入 key，并发不安全。
**方案**: 将 API key 作为参数传入 `ProviderFactory`，而非通过环境变量。PingProvider 直接构造带 key 的 `QueryOptions`。

---

## 附：关键文件索引

| 文件 | 说明 | 变更类型 | 状态 |
|------|------|----------|------|
| `internal/crypto/crypto.go` | 删除重复 package 声明 | FIX | ✅ 完整 |
| `internal/provider/provider.go` | `QueryOptions` 增加 `APIKey`/`BaseURL` | MODIFY | ✅ 完整 |
| `internal/provider/openai.go` | 迁移到 `openai-go/v3`，完整 streaming + tool call | REWRITE | ✅ 完整 |
| `internal/provider/claude_api.go` | 添加 `QueryStream`，适配 `opts.APIKey` | MODIFY | ✅ 完整 |
| `internal/provider/gemini.go` | 添加 `QueryStream`，适配 `opts.APIKey` | MODIFY | ✅ 完整 |
| `internal/provider/health_test.go` | Mock Server 返回 `Content-Type: application/json` | FIX | ✅ 完整 |
| `internal/engine/engine.go` | `resolveProviderAPIKey()` 启动时解密注入 | MODIFY | ✅ 完整 |
| `internal/api/handlers/provider_handlers.go` | PingProvider 线程安全，移除 `os.Setenv` | FIX | ✅ 完整 |
| `go.mod` / `go.sum` | `go mod tidy` 移除 `openai-go v1.12.0` | CLEANUP | ✅ 完整 |

---

## 状态约定

| 标记 | 含义 |
|------|------|
| `[ ]` | 未开始 |
| `[~]` | 部分完成（主体实现存在，但有已知缺口） |
| `[v]` | 待验证（实现完成，等待验证验收标准） |
| `[x]` | 完成，附 ✅ FIXED (YYYY-MM-DD) |
| ⚠️ | 存在代码，但质量/完整性不达标 |
| ❌ | 完全未实现 / 纯 stub |
| ✅ | 完整实现，已有测试覆盖 |

**条目状态描述规范**：
- 必须说明**文件路径**和**行数**（代码量是判断"是否真实实现"的最快依据）
- 必须区分"**已实现部分**"和"**缺失部分**"，不要笼统说"未实现"
- 验收标准必须**可测量**（测试名、命令输出），不写"功能正常"
