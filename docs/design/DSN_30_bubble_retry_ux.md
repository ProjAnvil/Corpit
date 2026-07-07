# DSN_30 — Provider 重试契约 + LLM 气泡失败/重试 UX

> 章节：30
> 日期：2026-07-07
> 状态：draft（待 Lead 审计 → engineer）
> 依赖：DSN_3（架构）、DSN_4（核心模块）、DSN_9（Provider 抽象）、DSN_11（API/SSE）、DSN_19（前端）、DSN_25（LangChain Engine）、DSN_27（OrchestrationScheduler）、DSN_29（前端规范）
> 上游：`docs/todos/TODO_20260707-claude-provider-429-resilience.md`（P0 provider 层重试已 done，P1-A delta 重复未修）

---

## 1. 背景

### 1.1 真实案例

用户三次（09:50 / 15:59 / 17:18）报告 Alice（Claude provider）拉群失败：气泡 streaming 出"我来帮您邀请...加载工具..."半截文本后**永久卡住**。后端日志实锤 429 限流：

```
claude query failed: retried 3 times in 53.7s: ... error result: success
```

但**前端完全不知道**——气泡停在半句话不动，没有错误提示，没有重试按钮，用户只能刷新页面或主动按"停止"。

### 1.2 根因（已由 Lead 调查确认）

**Provider 契约层缺位**：
- 重试目前是 **Claude provider 的私有实现**（`internal/provider/claude.go:474` withRetry）。其他 provider（langchain/openai/gemini/ollama）**零重试**（lead grep 确认 `internal/provider/langchain.go` 无 retry 字眼）。
- Provider 接口（`AIProvider.QuerySync` / `StreamingProvider.QueryStream`）不暴露重试状态，调用方（runtime/scheduler）**无法感知**"provider 正在重试"。
- Provider 层不持有 EventBus，无法直接通知前端——这是核心架构跨越点。

**应用层事件缺失**：
- `internal/engine/eventbus.go` 只有 `EventStreamDelta`（"stream.delta"）、`EventStreamEnd`（"stream.end"），**没有 retry/failed/error 事件**。
- scheduler 在 `rt.ChatStream` / `rt.Chat` 失败时只 `logCorp error + return fmt.Errorf(...)`，不发任何 SSE 事件给前端：
  - `internal/engine/event_scheduler.go:587-590`（stream 分支）、`:596-600`（sync 分支）
  - `internal/engine/auto_chat_scheduler.go:462-466`（reply-now，**永远是 one-shot**）、`:530-534`（monologue Deliberate）、`:596-601`（direct stream）、`:631-635`（direct sync）

**前端无失败处理**：
- `web/src/stores/rooms.ts:50` `streamingMessages: Map<message_id, {agentId, roomId, content, thinking}>`
- `:337-368` 只处理 `stream.delta`（累积）和 `stream.end`（删除 entry）
- **没有 stream.error / agent.failed 处理** → 429 失败时 streamingMessages 里的 entry **永远不被清理** → 永久"卡住"
- `web/src/components/StreamingBubble.vue` 只渲染 streaming 成功路径，无失败/重试状态分支

### 1.3 两条失败路径

Lead 强调（且调研印证）：**失败/重试是 stream 与 one-shot 共同的 concern**，必须一并覆盖。

| 路径 | 调用链 | 失败时前端表现 |
|------|--------|--------------|
| **stream** | `scheduler → runtime.ChatStream → provider.QueryStream → withRetry → claude SDK` | 半截文本气泡永久卡住（streamingMessages entry 不清理） |
| **one-shot** | `scheduler → runtime.Chat → provider.QuerySync → withRetry → claude SDK` | thinking 气泡（thinkingAgents Set）被 `publishIdle` defer 清掉，**啥都没有**，用户无从知晓 |

涉及 one-shot 失败的 scheduler 入口（必须全覆盖）：
- `event_scheduler.invokeAgent` sync 分支（`:592-600`）
- `auto_chat_scheduler.evaluateAgent` reply-now（`:460-466`，**永远 one-shot**）
- `auto_chat_scheduler.evaluateAgent` consider monologue（`:530-534`）
- `auto_chat_scheduler.handleDirectReply` sync 分支（`:631-635`）
- `orchestration_scheduler.*`（engineer 实施时 `grep -n "rt\.Chat\|rt\.ChatStream" internal/engine/orchestration*.go` 兜底）

涉及 stream 失败的入口：
- `event_scheduler.invokeAgent` stream 分支（`:584-590`）
- `auto_chat_scheduler.handleDirectReply` stream 分支（`:596-601`）

---

## 2. 目标（SMART）

| # | 目标 | 度量 |
|---|------|------|
| G1 | **Provider 接口契约化重试**：所有 provider 通过 `QueryOptions.OnRetry` 通知重试状态 | provider 层单测断言 OnRetry 被调用 N 次；契约测试覆盖 Claude + LangChain |
| G2 | **LangChain provider 实现重试**：对齐 Claude 的退避策略（3 次 1s/2s/4s ±jitter），重试时机调 OnRetry | langchain 单测：429 → 重试 → 上抛；OnRetry 回调被调用 |
| G3 | LLM 最终失败时前端 200ms 内显示可读错误 + 手动重试按钮 | 手动构造 429 e2e，前端 streamingMessages entry status=failed |
| G4 | 错误分类至少 4 档（rate_limited / max_turns / cancelled / unknown），文案中文化（硬编码到 i18n） | 单测覆盖 4 档分类 |
| G5 | stream 半截气泡失败时保留半截文本（折叠可见）+ 失败条；one-shot 失败时显示失败条 | 组件快照测试 |
| G6 | **手动重试 = 重新发送消息**：触发该 agent 对 trigger 消息重新回复，不新建消息、不继承半截文本 | e2e + DB 校验无新增 user 消息 |
| G7 | 向后兼容：旧前端收到新事件字段不崩、旧行为不回归；非 Claude provider 未加重试前不报错 | 1272 个现有测试全 PASS |
| G8 | 用户主动取消（context_canceled）静默清理，**不显示错误** | 单测断言 cancelled 类别不发 agent.failed |

非目标（明确排除）：
- Claude provider 的重试策略调整（次数/退避），保持 P0 现状（3 次 1s/2s/4s）
- 失败状态持久化到 DB（页面刷新后丢失失败气泡）—— 留 P2
- TODO P1-A 的"mid-stream error_during_execution 重试导致 delta 重复"问题（独立 bug，前端用 message_id 兜底显示，provider 层去重留作 TODO 跟进）

---

## 3. 总体架构（两层）

```
┌─────────────────────────────────────────────────────────────────┐
│  应用层（Application Layer）                                     │
│  ────────────────────────────                                    │
│  • 事件 agent.retry / agent.failed                              │
│  • scheduler 订阅 OnRetry → publish 事件                        │
│  • scheduler 失败分支 → publish agent.failed + ClassifyError    │
│  • 前端状态机（streaming/retrying/failed/cancelled）             │
│  • 手动重试 API（重新发送消息语义）                              │
│  • i18n 硬编码文案                                               │
└─────────────────────────────────────────────────────────────────┘
                              ↕ provider.QueryOptions.OnRetry
┌─────────────────────────────────────────────────────────────────┐
│  Provider 契约层（核心架构改造）                                 │
│  ────────────────────────────                                    │
│  • AIProvider/StreamingProvider 接口契约：重试时调 opts.OnRetry  │
│  • QueryOptions 加 OnRetry RetryCallback 字段                    │
│  • ClassifyError(err) ErrorInfo 导出 API（4 档分类）             │
│  • ClaudeProvider：withRetry 已 P0，补 OnRetry 调用              │
│  • LangChainProvider：新增重试（对齐 Claude 语义 + OnRetry）    │
│  • 其他 provider：契约要求 + P2 兜底                             │
└─────────────────────────────────────────────────────────────────┘
```

**架构原则**：
- **重试是 provider 的内部职责**，调度方（runtime/scheduler）不再关心"这个 provider 会不会重试、重试几次"
- **重试状态通过 opts.OnRetry 单向出口**（provider → 调用方），不引入 provider 对 EventBus 的反向依赖（保持层次清晰）
- **错误分类是 provider 包导出 API**（`ClassifyError`），调用方一次调用拿到分类，前端按 category 本地化

---

## 4. 架构层：Provider 接口改造（核心）

### 4.1 RetryCallback 契约

**位置**：`internal/provider/provider.go`

新增类型：

```go
// RetryCallback reports each retry attempt taken by a provider's internal
// retry logic. Providers that implement retry (Claude, LangChain, future
// OpenAI/Gemini) MUST invoke this callback before each retry sleep, so the
// application layer can surface "retrying N/M" to the user.
//
// Contract:
//   - attempt     : 1-based index of the FAILED attempt that triggered this retry
//   - maxAttempts : total attempt budget (e.g. 3 = 1 initial + 2 retries)
//   - err         : the error that caused the retry (already classified
//                   as retryable by the provider)
//   - willRetry   : true = another attempt will follow after backoff;
//                   false = this is the last attempt (final failure imminent)
//
// Providers MUST call OnRetry exactly once per retry decision. The final
// failure (maxAttempts reached) MUST also trigger a call with willRetry=false
// so the application layer can transition state without inspecting the
// returned error chain.
//
// Nil opts or nil OnRetry = no-op; providers MUST handle nil safely.
type RetryCallback func(attempt, maxAttempts int, err error, willRetry bool)
```

`QueryOptions`（provider.go:42-71）加字段：

```go
type QueryOptions struct {
    // ... existing fields ...

    // OnRetry, if non-nil, is invoked by the provider before each retry
    // attempt. See RetryCallback contract. Read once at the start of
    // QuerySync/QueryStream; do not merge via mergeSafeOpts.
    OnRetry RetryCallback
}
```

`mergeSafeOpts`（claude.go:255-265 / langchain.go 等同类函数）**不合并** OnRetry：OnRetry 是 per-call 状态，不应被安全合并到 provider 构造时的 opts。每个 provider 的 QuerySync/QueryStream 在进入重试循环前显式从入参 opts 提取。

### 4.2 错误分类 ErrorCategory + ClassifyError

**位置**：`internal/provider/errors.go`（新建）

```go
package provider

import (
    "context"
    "errors"
)

// ErrorCategory classifies a provider error for UX-level display.
// Frontend maps each category to a localized message via i18n key
// `chat.error.<category>`.
type ErrorCategory string

const (
    // ErrCatRateLimited: 429 / quota / "service busy". Auto-retryable; manual
    // retry makes sense after the rate window clears.
    ErrCatRateLimited ErrorCategory = "rate_limited"
    // ErrCatMaxTurns: agent exhausted its turn budget (error_max_turns).
    // NOT retryable — retrying the same prompt hits the same limit.
    ErrCatMaxTurns ErrorCategory = "max_turns"
    // ErrCatCancelled: user-initiated cancel (context.Canceled) or think
    // timeout (context.DeadlineExceeded). Silent on the frontend (no error
    // banner, just cleanup).
    ErrCatCancelled ErrorCategory = "cancelled"
    // ErrCatUnknown: unclassifiable (transport error, CLI crash, etc.).
    // Retryable conservatively.
    ErrCatUnknown ErrorCategory = "unknown"
)

// ErrorInfo is the structured classification returned by ClassifyError.
type ErrorInfo struct {
    Category ErrorCategory
    // Message is a stable, English, developer-readable explanation.
    // Frontend localizes via Category; Message is for logs/fallback only.
    Message string
    // Retryable indicates whether a manual retry makes sense.
    Retryable bool
}

// ClassifyError inspects a provider error and returns its category.
//
// Provider-agnostic baseline: checks context.Canceled / DeadlineExceeded first,
// then delegates to Claude-specific classification if the error carries the
// Claude error-result signature. Non-Claude errors fall through to ErrCatUnknown
// (retryable=true) until their providers wire their own subtype detection —
// at which point this function extends (NOT a Classifier interface, YAGNI).
//
// This function MUST be safe to call on the error returned by ANY provider,
// including nil and wrapped errors. It never panics.
func ClassifyError(err error) ErrorInfo {
    if err == nil {
        return ErrorInfo{Category: ErrCatUnknown, Message: "no error", Retryable: false}
    }
    if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
        return ErrorInfo{
            Category:  ErrCatCancelled,
            Message:   "cancelled",
            Retryable: false,
        }
    }
    // Claude-specific: reuse parseClaudeErrorSubtype (already in claude.go,
    // package-private). This is the only provider-specific branch today.
    if subtype := parseClaudeErrorSubtype(err); subtype != "" {
        switch subtype {
        case "error_max_turns":
            return ErrorInfo{
                Category:  ErrCatMaxTurns,
                Message:   "exceeded max turns",
                Retryable: false,
            }
        case "success":
            // Canonical 429 signature: empty errors[] → subtype falls back to "success"
            return ErrorInfo{
                Category:  ErrCatRateLimited,
                Message:   "rate limited (429)",
                Retryable: true,
            }
        }
    }
    // Conservative default for transport errors / CLI crashes / unknown subtypes
    // / non-Claude provider errors. Matches isRetryableClaudeError's "retry
    // unless we can definitively classify as non-transient" stance.
    return ErrorInfo{
        Category:  ErrCatUnknown,
        Message:   err.Error(),
        Retryable: true,
    }
}
```

> **设计 note**：`ClassifyError` 是包级函数而非接口方法。理由：
> 1. 保持 `AIProvider` 接口稳定（OpenAI/Gemini/Ollama 已实现，加方法破坏接口）
> 2. 错误分类是横切关注，集中一个函数比多 provider 各写一份更易维护
> 3. 未来若多 provider 需特化，可演化为 `Classifier` 接口 + 注册表（YAGNI 现在不抽）

### 4.3 ClaudeProvider 改造（已 P0 withRetry，补 OnRetry）

**位置**：`internal/provider/claude.go`

#### 4.3.1 withRetry 签名扩展

```go
// withRetry executes op with exponential backoff (1s/2s/4s ± 20% jitter) when
// isRetryableClaudeError returns true. It performs at most retryMaxAttempts
// total attempts. If all attempts fail, the last error is returned wrapped with
// a "retried N times" annotation (the original error is preserved via %w so
// callers can still errors.As / errors.Is it).
//
// DSN_30: onRetry is invoked before each retry backoff (willRetry=true) and
// once on final exhaustion (willRetry=false). Nil onRetry = no-op.
func withRetry[T any](ctx context.Context, onRetry RetryCallback, op func(context.Context) (T, error)) (T, error) {
    var zero T
    var lastErr error
    start := time.Now()

    for attempt := 1; attempt <= retryMaxAttempts; attempt++ {
        result, err := op(ctx)
        if err == nil {
            return result, nil
        }
        lastErr = err

        if !isRetryableClaudeError(err) {
            // Non-retryable: do NOT call onRetry (no retry happened). The
            // application layer's failed-event handler will run on the
            // returned error via ClassifyError.
            return zero, err
        }
        if attempt == retryMaxAttempts {
            break
        }

        // Notify BEFORE sleeping so the frontend can render "retrying N/M".
        if onRetry != nil {
            onRetry(attempt, retryMaxAttempts, err, true)
        }

        backoff := retryBaseDelay * time.Duration(1<<(attempt-1))
        jitter := time.Duration(float64(backoff) * (rand.Float64()*0.4 - 0.2))
        wait := backoff + jitter

        slog.Warn("claude query retrying after retryable error",
            "attempt", attempt,
            "max_attempts", retryMaxAttempts,
            "backoff", wait.String(),
            "elapsed", time.Since(start).Round(time.Millisecond).String(),
            "error", err.Error(),
        )

        select {
        case <-ctx.Done():
            // ctx-cancel during backoff: surface as cancelled, no more retry.
            // Don't call onRetry here — ClassifyError(ctx.Err()) = cancelled,
            // which the application layer treats as silent cleanup.
            return zero, ctx.Err()
        case <-time.After(wait):
        }
    }

    // Final exhaustion: notify with willRetry=false so the application layer
    // can transition from retrying → failed state without parsing the error.
    if onRetry != nil {
        onRetry(retryMaxAttempts, retryMaxAttempts, lastErr, false)
    }

    return zero, fmt.Errorf("claude query failed: retried %d times in %s: %w",
        retryMaxAttempts, time.Since(start).Round(time.Millisecond), lastErr)
}
```

#### 4.3.2 QuerySync / QueryStream 提取 OnRetry

```go
func (p *ClaudeProvider) QueryStream(ctx context.Context, prompt string, opts *QueryOptions, callback StreamCallback) ([]ProviderMessage, error) {
    // Extract OnRetry once — opts is shadowed by the closure's queryOpts and
    // OnRetry is a per-call invariant (not part of mergeSafeOpts).
    var onRetry RetryCallback
    if opts != nil {
        onRetry = opts.OnRetry
    }
    return withRetry(ctx, onRetry, func(ctx context.Context) ([]ProviderMessage, error) {
        // ... existing body unchanged ...
    })
}
```

`QuerySync` 同理。

#### 4.3.3 兼容性

- withRetry 签名变化是内部 API（package-private），不影响外部
- Claude_retry_test.go 现有 26 用例需要更新调用方（加 nil onRetry 参数）；新加 4 个用例覆盖 OnRetry 回调语义
- P0 提交的现有行为（重试次数、退避、error_max_turns 不重试）**完全不变**

### 4.4 LangChainProvider 新增重试（核心改造）

**位置**：`internal/provider/langchain.go`

**现状**（lead grep 确认）：`QuerySync`（`:169`）和 `QueryStream`（`:199`）**无任何 retry**，错误直接 `fmt.Errorf("langchain query: %w", err)` 上抛。

#### 4.4.1 重试策略（对齐 Claude）

LangChain 的 partner 后端（anthropic/openai/ollama）也会 429（用户实际遇到的"Alice 429"在 langchain-anthropic-partner 同样发生）。重试策略：

```go
// langchain_retry.go (新文件) 或并入 langchain.go

const (
    langchainRetryMaxAttempts = 3                // 1 initial + 2 retries
    langchainRetryBaseDelay   = 1 * time.Second  // 1s, 2s, 4s ±jitter
)

// isRetryableLangChainError classifies a langchain-golang error as retryable.
//
// LangChain partner errors are wrapped langchain-golang errors; the underlying
// HTTP status is often in the error string (langchain-golang doesn't expose a
// typed error yet). Conservative policy:
//   - context.Canceled / DeadlineExceeded → never retry
//   - error string contains "429" / "rate limit" / "too many requests" → retry
//   - error string contains "5xx" / "internal" / "timeout" / "transport" → retry
//   - other → retry conservatively (matches Claude's stance)
//
// Once langchain-golang exposes typed errors we can tighten this; for now
// string matching is the only portable layer.
func isRetryableLangChainError(err error) bool {
    if err == nil {
        return false
    }
    if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
        return false
    }
    msg := strings.ToLower(err.Error())
    // Definitively non-retryable signals (none today — langchain doesn't
    // surface max_turns as an error; recursion limit is enforced internally).
    // Retry everything else.
    _ = msg
    return true
}

// withLangChainRetry mirrors Claude's withRetry but uses langchain's
// isRetryable classifier. Reuses the same backoff (1s/2s/4s ±20% jitter)
// and the same RetryCallback contract for symmetry across providers.
func withLangChainRetry[T any](ctx context.Context, onRetry RetryCallback, op func(context.Context) (T, error)) (T, error) {
    var zero T
    var lastErr error
    start := time.Now()

    for attempt := 1; attempt <= langchainRetryMaxAttempts; attempt++ {
        result, err := op(ctx)
        if err == nil {
            return result, nil
        }
        lastErr = err

        if !isRetryableLangChainError(err) {
            return zero, err
        }
        if attempt == langchainRetryMaxAttempts {
            break
        }

        if onRetry != nil {
            onRetry(attempt, langchainRetryMaxAttempts, err, true)
        }

        backoff := langchainRetryBaseDelay * time.Duration(1<<(attempt-1))
        jitter := time.Duration(float64(backoff) * (rand.Float64()*0.4 - 0.2))
        wait := backoff + jitter

        slog.Warn("langchain query retrying after retryable error",
            "attempt", attempt,
            "max_attempts", langchainRetryMaxAttempts,
            "backoff", wait.String(),
            "elapsed", time.Since(start).Round(time.Millisecond).String(),
            "error", err.Error(),
        )

        select {
        case <-ctx.Done():
            return zero, ctx.Err()
        case <-time.After(wait):
        }
    }

    if onRetry != nil {
        onRetry(langchainRetryMaxAttempts, langchainRetryMaxAttempts, lastErr, false)
    }

    return zero, fmt.Errorf("langchain query failed: retried %d times in %s: %w",
        langchainRetryMaxAttempts, time.Since(start).Round(time.Millisecond), lastErr)
}
```

#### 4.4.2 接入 QuerySync / QueryStream

```go
func (p *LangChainProvider) QuerySync(ctx context.Context, prompt string, opts *QueryOptions) ([]ProviderMessage, error) {
    var onRetry RetryCallback
    if opts != nil {
        onRetry = opts.OnRetry
    }
    return withLangChainRetry(ctx, onRetry, func(ctx context.Context) ([]ProviderMessage, error) {
        agent, err := p.buildAgent()
        if err != nil {
            return nil, err
        }
        out, err := agent.Invoke(ctx, toLangChainMessages(prompt))
        if err != nil {
            return nil, fmt.Errorf("langchain query: %w", err)
        }
        result := fromLangChainMessages(out)
        if isEmptyProviderMessages(result) {
            return nil, fmt.Errorf("langchain query: %s", p.emptyResponseError())
        }
        return result, nil
    })
}

// QueryStream 同理包裹 withLangChainRetry。注意 stream 的特殊性：cb 已发出的
// delta 在重试时不会"撤回"——这是 TODO P1-A 的 mid-stream delta 重复问题。
// 当前实现：retry 时 cb 可能再次发出已发过的 delta，前端用 message_id + attempt
// 计数兜底去重（§5.3.2）。provider 层真正的 delta buffer 留 P2。
func (p *LangChainProvider) QueryStream(ctx context.Context, prompt string, opts *QueryOptions, cb StreamCallback) ([]ProviderMessage, error) {
    var onRetry RetryCallback
    if opts != nil {
        onRetry = opts.OnRetry
    }
    return withLangChainRetry(ctx, onRetry, func(ctx context.Context) ([]ProviderMessage, error) {
        // ... existing QueryStream body unchanged ...
    })
}
```

> **设计决策：复用 vs 复制 withRetry**
>
> 候选 A：把 Claude 的 `withRetry` 提到通用 helper（generic），Claude 和 LangChain 共用
> 候选 B：各 provider 各写一份（如上的 `withLangChainRetry`）
>
> **推荐 B**（独立函数），理由：
> 1. 重试的"可重试判定"是 provider 特定的（`isRetryableClaudeError` vs `isRetryableLangChainError`），共用 helper 反而要传 isRetryable func 参数，泛型 + 函数参数 + closure 嵌套可读性差
> 2. 退避策略可能 provider 特化（langchain-ollama 本地推理可能不需要 429 退避；未来 OpenAI 有不同 quota 语义）
> 3. 各 provider 的 error wrapping 文案不同（"claude query failed" vs "langchain query failed"），共用 helper 反而要在调用方再包一次
> 4. 代码重复 ~30 行，可接受；未来真有 5 个 provider 时再抽 helper（YAGNI）

#### 4.4.3 LangChain max_turns 处理

LangChain 的 `agents.WithAgentRecursionLimit`（langchain.go:154）通过 langchain-golang 内部 enforcement，超限时返回的错误**目前无法可移植地分类为 max_turns**（不同 partner 错误格式不一）。

短期：ClassifyError 对 langchain 错误 fallback 到 `unknown`（retryable=true），UI 显示通用错误。
长期：langchain-golang 暴露 typed error 后扩展 `parseLangChainErrorSubtype`（独立 TODO）。

### 4.5 其他 provider 契约 + 现状

| Provider | 文件 | 当前重试 | DSN_30 改造 |
|----------|------|---------|-------------|
| Claude | `claude.go` | P0 已有 withRetry | 补 OnRetry 调用（§4.3）— **P0** |
| LangChain | `langchain.go` | 零 | 新增 withLangChainRetry + OnRetry（§4.4）— **P0** |
| OpenAI | `openai.go` | 零 | P2：未启用前不阻塞；启用时按 langchain 模板补 |
| Gemini | `gemini.go` | 零 | P2：同上 |
| Ollama | `ollama.go` | 零 | P2：本地推理一般无 429，但网络层 transient error 仍可重试 |

**契约要求（写进 AIProvider godoc）**：

```go
// AIProvider abstracts an LLM backend. Implementations SHOULD implement retry
// for transient errors (429 rate limit, transport errors) with exponential
// backoff, invoking opts.OnRetry before each retry so the application layer
// can surface status to the user. Implementations without retry still function;
// the application layer will treat all errors as final failures.
type AIProvider interface { ... }
```

**未加重试的 provider 在 DSN_30 P0 也能工作**：scheduler 失败分支按 ClassifyError 分类（unknown / retryable=true）发 agent.failed，前端显示通用错误 + 手动重试。后续 provider 各自补重试时只需在内部循环 + 调 opts.OnRetry，**应用层零改动**——这是契约化的核心价值。

### 4.6 Provider 契约测试

`internal/provider/contract_test.go`（新建）：定义 Provider conformance test，每个 provider 注册一组 fixture（mock + 期望重试次数 + 期望 OnRetry 调用序列），共用同一份断言。

```go
// contract_test.go
type retryContract struct {
    name           string
    newProvider    func(t *testing.T, mockFn func(ctx context.Context) error) AIProvider
    retryableErr   error
    nonRetryableErr error
    expectedAttempts int
}

var retryContracts = []retryContract{
    {
        name: "claude",
        newProvider: newMockedClaudeProvider,
        // ... fixture ...
    },
    {
        name: "langchain",
        newProvider: newMockedLangChainProvider,
        // ...
    },
}

func TestProviderRetryContract(t *testing.T) {
    for _, tc := range retryContracts {
        t.Run(tc.name, func(t *testing.T) {
            // 1. inject retryableErr → assert OnRetry called expectedAttempts-1 times
            //    with willRetry=true, then once willRetry=false
            // 2. inject nonRetryableErr → assert OnRetry NOT called
            // 3. inject nil ctx cancel → assert OnRetry NOT called, err = ctx.Err()
        })
    }
}
```

---

## 5. 应用层：事件 + 桥接 + 前端 + API

### 5.1 新事件定义

`internal/engine/eventbus.go`：

```go
const (
    // ... existing ...
    EventAgentRetry   EventType = "agent.retry"   // DSN_30: each provider retry attempt
    EventAgentFailed  EventType = "agent.failed"  // DSN_30: final failure after retries exhausted or non-retryable
)
```

> **方案选型（已论证，方向 C）**：失败/重试用通用 agent.* 事件（stream + one-shot 共用），文本传输保留 stream.delta/end 不变。三个方向 A/B/C 的对比详见附录 D；推荐 C 的核心理由是"失败是 agent 状态，文本是 stream 内容，二者正交"。

**事件 Data 载荷**（用 `map[string]any`，因为含 int/bool 字段；现有 stream.delta/end 的 `map[string]string` 不变）：

```go
// EventAgentRetry Data:
map[string]any{
    "message_id":   string, // 关联 streamingMessages Map key（必填，one-shot 也预生成）
    "attempt":      int,    // 1-based 当前失败的 attempt 编号
    "max_attempts": int,    // 总尝试次数（3）
    "category":     string, // ErrorCategory 值（rate_limited / max_turns / cancelled / unknown）
    "will_retry":   bool,   // 是否还会有下一次 attempt
}

// EventAgentFailed Data:
map[string]any{
    "message_id": string, // 同上
    "category":   string, // ErrorCategory
    "message":    string, // 英文 dev-readable 消息（前端按 category 本地化，不直接展示给用户）
    "retryable":  bool,   // 是否允许手动重试
}
```

**SSE 白名单**（`internal/api/handlers/ws.go:50-74` 硬编码 slice）必须追加：

```go
EventAgentRetry,
EventAgentFailed,
```

否则 SSE handler 不订阅，前端永远收不到。

**序列化**：ws.go:108 `normalizeEventData` 走 default 分支（`map[string]any` 原样透传），无需新增 DTO 转换。

### 5.2 Scheduler 订阅 OnRetry + 失败分支接线

#### 5.2.1 runtime 层透传 OnRetry

`internal/agent/runtime.go`：

```go
// Runtime 加字段
type Runtime struct {
    // ... existing ...
    retryCB provider.RetryCallback // per-call, set by scheduler
}

// SetRetryCallback sets a per-call retry callback. Pass nil to clear.
// Caller (scheduler) must invoke sequentially — Runtime.Chat/ChatStream is
// already serialized by the scheduler's agent-status CAS (invokeAgent:498).
// Not goroutine-safe by design; matches the existing rt.WithCurrentRoom pattern.
func (r *Runtime) SetRetryCallback(cb provider.RetryCallback) {
    r.retryCB = cb
}

// buildQueryOptions constructs per-call provider options. Only OnRetry today;
// future per-call opts (e.g. dynamic MaxTurns) go here too.
func (r *Runtime) buildQueryOptions() *provider.QueryOptions {
    if r.retryCB == nil {
        return nil
    }
    return &provider.QueryOptions{OnRetry: r.retryCB}
}
```

`ChatStream` / `Chat` / `ChatWithDetails` 调 provider 时改用 `r.buildQueryOptions()`（替代当前的 `nil`）。

> **设计 note**：runtime 不直接 publish EventBus。retryCB 是 scheduler 注入的闭包，runtime 只透传。保持 runtime 对 EventBus 的无知（架构层次清晰）。

#### 5.2.2 scheduler 注入 callback + 失败发事件

通用模板（适用于所有 scheduler 失败分支）：

```go
// 步骤 1: 预生成 message ID（stream 路径用作 streamMsgID；one-shot 用作 retryMsgID，仅供前端 Map 关联）
retryMsgID := repository.NewID()
streamMsgID := retryMsgID  // 统一变量名

// 步骤 2: 注入 retry callback（捕获 s.eventBus + s.roomID + agentID + streamMsgID）
rt.SetRetryCallback(func(attempt, max int, err error, willRetry bool) {
    info := provider.ClassifyError(err)
    s.eventBus.Publish(Event{
        Type:    EventAgentRetry,
        RoomID:  s.roomID,
        AgentID: agentID,
        Data: map[string]any{
            "message_id":   streamMsgID,
            "attempt":      attempt,
            "max_attempts": max,
            "category":     string(info.Category),
            "will_retry":   willRetry,
        },
    })
})
defer rt.SetRetryCallback(nil) // 清理，避免泄漏到下次调用

// 步骤 3: 调用 runtime.Chat / ChatStream
response, err := rt.Chat(chatCtx, prompt)

// 步骤 4: 失败时 publish agent.failed
if err != nil {
    info := provider.ClassifyError(err)
    // cancelled 类别静默：不发 agent.failed，让 publishIdle + stream.end 自然清理
    if info.Category == provider.ErrCatCancelled {
        if s.streamOutput {
            s.publishStreamEnd(agentID, streamMsgID, "") // 清理可能的半截 entry
        }
        return fmt.Errorf("agent chat cancelled: %w", err)
    }
    s.eventBus.Publish(Event{
        Type:    EventAgentFailed,
        RoomID:  s.roomID,
        AgentID: agentID,
        Data: map[string]any{
            "message_id": streamMsgID,
            "category":   string(info.Category),
            "message":    info.Message,
            "retryable":  info.Retryable,
        },
    })
    return fmt.Errorf("agent chat: %w", err)
}
```

#### 5.2.3 接线点清单

| 路径 | 文件:行 | stream/one-shot | 备注 |
|------|--------|----------------|------|
| event_scheduler.invokeAgent stream | `event_scheduler.go:584-590` | stream | streamMsgID 已在 `:571` |
| event_scheduler.invokeAgent sync | `event_scheduler.go:592-600` | one-shot | 加预生成 retryMsgID |
| auto_chat_scheduler.evaluateAgent reply-now | `auto_chat_scheduler.go:460-466` | one-shot | generateReply 调 rt.Chat |
| auto_chat_scheduler.evaluateAgent consider | `auto_chat_scheduler.go:530-534` | one-shot | monologue.Deliberate 内部调 provider |
| auto_chat_scheduler.handleDirectReply stream | `auto_chat_scheduler.go:596-601` | stream | streamMsgID 已在 `:595` |
| auto_chat_scheduler.handleDirectReply sync | `auto_chat_scheduler.go:631-635` | one-shot | |
| orchestration_scheduler.* | DSN_27 新加 | both | engineer `grep` 兜底，同模板 |

**monologue Deliberate 特殊性**：consider 分支调 `monologue.Deliberate(ctx, input)`，Deliberate 内部调 provider。**接线选择**：monologue 失败时只发 agent.failed（不展示中间 retry）；retry 在 monologue 内部静默（monologue 是辅助决策，UI 不必展示其 retry）。

#### 5.2.4 one-shot 失败的 thinking 气泡清理

one-shot 失败时 `publishIdle` defer 已把 agent 状态回 idle（`event_scheduler.go:530-542`），前端 `thinkingAgents.delete(agentID)` 被触发，thinking 气泡消失。但用户**完全看不到失败**。

修复：前端在收到 agent.failed 时，**用 message_id 在 streamingMessages 里创建/标记一个 failed entry**（即使没收到任何 stream.delta）。详见 §5.3.3。

### 5.3 前端状态机

#### 5.3.1 streamingMessages 类型扩展

`web/src/stores/rooms.ts:50`：

```ts
type StreamingStatus = 'streaming' | 'retrying' | 'failed' | 'cancelled'

interface StreamingEntry {
  agentId: string
  roomId: string
  content: string
  thinking: string
  status: StreamingStatus
  // retrying 状态字段
  attempt?: number
  maxAttempts?: number
  category?: string  // ErrorCategory
  willRetry?: boolean
  // failed 状态字段
  errorMessage?: string
  retryable?: boolean
}

const streamingMessages = ref<Map<string, StreamingEntry>>(new Map())
```

#### 5.3.2 状态机

```
                  agent.retry                  agent.failed
   stream.delta      ↓                            ↓
   ────────►    [streaming] ──────► [retrying] ──────► [failed]
                  ↑                     │                  │
                  └───── stream.delta ──┘                  │
                  （retrying 收到 delta 表示新 attempt 开始，│
                   前端清空旧 content 重新累积，避免重复）   │
                                                          │ 用户点手动重试
                                                          ↓
                                              [清旧 entry → 新 stream]
```

**关键去重逻辑**：retrying 状态收到 stream.delta 时，前端**清空 content 重新累积**（避免 provider 层 mid-stream 重试导致的 delta 重复，TODO P1-A 的前端兜底）。

#### 5.3.3 rooms.ts 新增事件分支

```ts
// 处理 agent.retry
if (evt.type === 'agent.retry' && currentRoom.value) {
  const rec = asRecord(evt.data)
  if (!rec) return
  const roomId = evt.room_id ?? ''
  if (roomId !== currentRoom.value.id) return
  const messageId = String(rec.message_id ?? '')
  const attempt = Number(rec.attempt ?? 0)
  const maxAttempts = Number(rec.max_attempts ?? 0)
  const category = String(rec.category ?? 'unknown')
  const willRetry = Boolean(rec.will_retry ?? false)

  const existing = streamingMessages.value.get(messageId)
  if (existing) {
    streamingMessages.value.set(messageId, {
      ...existing,
      status: 'retrying',
      attempt,
      maxAttempts,
      category,
      willRetry,
      content: '', // 清空旧 content，下次 stream.delta 重新累积（去重）
    })
  } else {
    // one-shot 路径：从未有过 stream.delta，主动创建 retrying entry
    // 这样 UI 路径完全统一（thinking 气泡 + retrying 状态都在 streamingMessages 里）
    streamingMessages.value.set(messageId, {
      agentId: evt.agent_id ?? '',
      roomId,
      content: '',
      thinking: '',
      status: 'retrying',
      attempt,
      maxAttempts,
      category,
      willRetry,
    })
    if (evt.agent_id) thinkingAgents.value.delete(evt.agent_id)
  }
  waitingForReply.value = false
}

// 处理 agent.failed
if (evt.type === 'agent.failed' && currentRoom.value) {
  const rec = asRecord(evt.data)
  if (!rec) return
  const roomId = evt.room_id ?? ''
  if (roomId !== currentRoom.value.id) return
  const messageId = String(rec.message_id ?? '')
  const category = String(rec.category ?? 'unknown')
  const message = String(rec.message ?? '')
  const retryable = Boolean(rec.retryable ?? false)

  const existing = streamingMessages.value.get(messageId)
  if (existing) {
    // 已有 entry（stream 半截气泡 或 之前 retrying 已建）→ 标 failed，保留 content
    streamingMessages.value.set(messageId, {
      ...existing,
      status: 'failed',
      category,
      errorMessage: message,
      retryable,
    })
  } else {
    // one-shot 失败：从未有过 entry → 创建 failed entry（空气泡 + 失败条）
    streamingMessages.value.set(messageId, {
      agentId: evt.agent_id ?? '',
      roomId,
      content: '',
      thinking: '',
      status: 'failed',
      category,
      errorMessage: message,
      retryable,
    })
  }
  if (evt.agent_id) thinkingAgents.value.delete(evt.agent_id)
  waitingForReply.value = false
}
```

#### 5.3.4 cancelled 类别静默处理

后端 cancelled 不发 agent.failed（§5.2.2），但前端可能已有半截 entry（context cancel 在 stream 中途时）。处理：
- 后端 cancelled 时仍发 `stream.end`（content=""），前端既有逻辑（rooms.ts:369-375）删除 entry → 静默清理
- 不需要新增前端分支

### 5.4 StreamingBubble 组件改造

```vue
<!-- StreamingBubble.vue (改造后) -->
<template>
  <div class="flex gap-2 group">
    <!-- avatar ... -->

    <div class="flex flex-col max-w-[70%]">
      <div class="flex items-center gap-2 mb-0.5">
        <span class="text-xs font-medium text-base-content/50">{{ senderName }}</span>
        <!-- 状态指示器 -->
        <span v-if="entry.status === 'streaming'" class="inline-flex items-center gap-1 text-[10px] text-primary animate-pulse">
          <span class="loading loading-dots loading-xs"></span>
          {{ t('chat.generating') }}
        </span>
        <span v-else-if="entry.status === 'retrying'" class="inline-flex items-center gap-1 text-[10px] text-warning">
          <span class="loading loading-spinner loading-xs"></span>
          {{ t('chat.retrying', { n: entry.attempt, m: entry.maxAttempts }) }}
        </span>
        <span v-else-if="entry.status === 'failed'" class="inline-flex items-center gap-1 text-[10px] text-error">
          <AlertCircle class="w-3 h-3" />
          {{ errorMessageLabel }}
        </span>
      </div>

      <!-- 半截文本折叠区（仅当 content 存在且 status !== streaming） -->
      <details v-if="entry.content && entry.status !== 'streaming'" class="mb-1">
        <summary class="text-[11px] text-base-content/40 cursor-pointer hover:text-base-content/60">
          {{ t('chat.viewPartialContent') }}
        </summary>
        <div class="bg-base-300/30 rounded-xl px-3 py-2 mt-1 text-xs text-base-content/40 whitespace-pre-wrap break-words italic opacity-60">
          <MarkdownRender :content="entry.content" />
        </div>
      </details>

      <!-- 流式内容（streaming / retrying 时显示） -->
      <div v-if="entry.status === 'streaming' || entry.status === 'retrying'"
           class="rounded-2xl rounded-tl-md px-4 py-2 text-sm bg-base-200">
        <MarkdownRender v-if="entry.content" :content="entry.content" ... />
        <span v-else-if="entry.status === 'streaming'" class="loading loading-dots loading-sm text-base-content/30"></span>
        <div v-else class="text-xs text-base-content/50 py-1">
          {{ t('chat.retryingHint') }}
        </div>
      </div>

      <!-- 失败条 + 手动重试按钮（仅 failed） -->
      <div v-if="entry.status === 'failed'"
           class="rounded-2xl rounded-tl-md px-4 py-3 text-sm bg-error/5 border border-error/20">
        <div class="text-error text-xs mb-2">{{ errorMessageLabel }}</div>
        <button
          v-if="entry.retryable"
          class="btn btn-error btn-xs"
          :disabled="retrying"
          @click="onRetry"
        >
          <RefreshCw class="w-3 h-3" />
          {{ t('chat.retryButton') }}
        </button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
const props = defineProps<{ entry: StreamingEntry }>()
const emit = defineEmits<{ retry: [agentId: string] }>()
const { t } = useI18n()
const retrying = ref(false)

const errorMessageLabel = computed(() => {
  if (!props.entry.category) return t('common.error')
  return t(`chat.error.${props.entry.category}`)
})

async function onRetry() {
  if (retrying.value) return
  retrying.value = true
  try {
    emit('retry', props.entry.agentId)
  } finally {
    retrying.value = false
  }
}
</script>
```

### 5.5 ChatPanel 改造

```vue
<StreamingBubble
  v-for="[msgId, entry] in roomsStore.streamingMessages"
  :key="'stream-' + msgId"
  :entry="entry"
  @retry="handleRetry"
/>
```

```ts
async function handleRetry(agentId: string) {
  if (!roomId) return
  await roomsStore.retryAgent(roomId, agentId)
  // 后端返回新 message_id；前端清旧 failed entry 等新 stream.delta
}
```

### 5.6 手动重试 API（"重新发送消息"语义）

#### 5.6.1 用户语义

用户原话："重试我理解为有底层 provider 有接口重试更好，如果没有的话应该我理解就是重新发送消息？"

明确定义：
- **自动重试**：provider 内部（OnRetry 契约），用户不干预，前端展示进度
- **手动重试**（用户点按钮）：**重新触发该 agent 对 trigger 消息的回复**（= 重新发送消息语义），不依赖 provider 自动重试接口

API 设计：让指定 agent 重新回复指定的 trigger 消息。

#### 5.6.2 端点

```
POST /api/v1/rooms/:id/agents/:agent_id/retry
```

请求体（可选）：
```json
{ "trigger_message_id": "01J..." }  // 可选，默认用房间最后一条非该 agent 的消息
```

响应：
```json
{
  "ok": true,
  "message_id": "01J...",         // 新分配的 stream/retry message ID
  "trigger_message_id": "01J..."  // 实际使用的 trigger
}
```

错误码：
- `404` room/agent 不存在
- `409 Conflict` agent 当前非 idle（已在 thinking/streaming/failed-retry-in-progress）
- `422` 房间无可用 trigger 消息（房间为空）

#### 5.6.3 实现层

`internal/engine/engine.go` 加方法：

```go
var (
    ErrAgentBusy        = errors.New("agent is not idle; retry after current work completes")
    ErrNoTriggerMessage = errors.New("no non-self message in room to use as trigger")
)

// RetryAgent re-triggers a single agent's reply for the last non-self message
// in the room. It is the manual-retry entry point for failed bubbles
// (DSN_30 §5.6).
//
// Semantics ("resend message" model):
//   - Does NOT create a new user message — reuses the existing trigger.
//   - Context inheritance is automatic: scheduler's buildContextPrompt reads
//     the room's message history (which is unchanged).
//   - Failed bubble's partial text is NOT continued — a fresh LLM call starts
//     with a new message_id.
//   - Idempotency: returns ErrAgentBusy if the agent is not idle.
//
// triggerMsgID empty → uses the last non-self message in the room.
func (e *Engine) RetryAgent(ctx context.Context, roomID, agentID, triggerMsgID string) (newMsgID, usedTriggerID string, err error) {
    // 1. 校验 room/agent 存在
    // 2. 校验 agent 状态 = idle（registry.Get + GetStatus）
    //    - 非 idle → return ErrAgentBusy
    // 3. 解析 trigger：triggerMsgID 为空 → 取房间最后一条 sender_id != agentID 的消息
    //    - 无可用 trigger → return ErrNoTriggerMessage
    // 4. 分配 newMsgID = repository.NewID()
    // 5. 按 resolveScheduler 路由：
    //    - direct → AutoChatScheduler.RetryAgent(ctx, agentID, trigger, newMsgID)
    //    - group freeform → EventDrivenScheduler.RetryAgent(...)
    //    - orchestration → OrchestrationScheduler.RetryAgent(...)
    // 6. goroutine 内执行（避免阻塞 HTTP）
    // 7. 返回 newMsgID
    ...
}
```

各 scheduler 加 `RetryAgent(ctx, agentID, triggerMsg, newMsgID) error` 方法，内部直接调 invokeAgent / handleDirectReply 等价路径（绕过"由 EventRoomMessage 触发"这一步）。

#### 5.6.4 handler 层

```go
type retryAgentReq struct {
    TriggerMessageID string `json:"trigger_message_id"`
}

func (h *Handler) RetryAgent(c fiber.Ctx) error {
    roomID := c.Params("id")
    agentID := c.Params("agent_id")
    var req retryAgentReq
    _ = c.Bind().Body(&req) // 容忍空 body
    ctx := c.Context()
    newMsgID, usedTrigger, err := h.eng.RetryAgent(ctx, roomID, agentID, req.TriggerMessageID)
    if err != nil {
        switch {
        case errors.Is(err, engine.ErrAgentBusy):
            return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": err.Error()})
        case errors.Is(err, engine.ErrNoTriggerMessage):
            return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{"error": err.Error()})
        default:
            return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
        }
    }
    return c.JSON(fiber.Map{
        "ok":                 true,
        "message_id":         newMsgID,
        "trigger_message_id": usedTrigger,
    })
}
```

路由注册（`internal/api/server.go`）：
```go
api.Post("/rooms/:id/agents/:agent_id/retry", h.RetryAgent)
```

#### 5.6.5 语义边界（明确）

| 问题 | 结论 |
|------|------|
| 重新触发 vs 新建 vs 上下文继承？ | **重新触发**（"resend"）：不新建消息、不修改 trigger；上下文自然继承（scheduler.buildContextPrompt 读房间历史） |
| 与 CancelRoom 的关系？ | 正交。CancelRoom 是"全房取消"，RetryAgent 是"单 agent 重试"。RetryAgent 要求 agent idle，不会与运行中的工作冲突 |
| 与 scheduler 重启的关系？ | 不重启 scheduler。RetryAgent 走 scheduler 的正常 invoke 路径，只是绕过"由 room.message 事件触发"这一步 |
| 失败气泡的半截文本怎么办？ | 前端清旧 entry、用新 message_id 订阅新 stream；半截文本作为折叠"上次失败预览"保留（前端 UI 自治，后端无关） |
| 多 agent 并发？ | 每次只重试一个 agent（按 agent_id）；多个失败气泡由用户分别点重试 |

### 5.7 前端 API client + types

`web/src/api/client.ts`：

```ts
export function retryAgent(
  roomId: string,
  agentId: string,
  triggerMessageId?: string,
): Promise<{ ok: boolean; message_id: string; trigger_message_id: string }> {
  return request(`/rooms/${encodeURIComponent(roomId)}/agents/${encodeURIComponent(agentId)}/retry`, {
    method: 'POST',
    body: JSON.stringify({ trigger_message_id: triggerMessageId }),
  })
}
```

`web/src/types/index.ts`：

```ts
export interface AgentRetryData {
  message_id: string
  attempt: number
  max_attempts: number
  category: 'rate_limited' | 'max_turns' | 'cancelled' | 'unknown'
  will_retry: boolean
}

export interface AgentFailedData {
  message_id: string
  category: 'rate_limited' | 'max_turns' | 'cancelled' | 'unknown'
  message: string
  retryable: boolean
}
```

---

## 6. i18n 文案（硬编码到 chat namespace）

`web/src/i18n/zh-CN.ts` 和 `en-US.ts` 新增 `chat` namespace：

```ts
// zh-CN.ts
chat: {
  generating: '生成中',
  retrying: '重试中 ({n}/{m})',
  retryingHint: 'AI 服务繁忙，正在自动重试...',
  retryButton: '手动重试',
  viewPartialContent: '查看已生成内容',
  cancel: '取消',
  error: {
    rate_limited: 'AI 服务繁忙，请稍后重试',
    max_turns: 'AI 思考超出长度上限，请简化问题或新建对话',
    cancelled: '已取消',
    unknown: '生成失败，请重试',
  },
}

// en-US.ts
chat: {
  generating: 'Generating',
  retrying: 'Retrying ({n}/{m})',
  retryingHint: 'AI service busy, auto-retrying...',
  retryButton: 'Retry',
  viewPartialContent: 'View partial content',
  cancel: 'Cancel',
  error: {
    rate_limited: 'AI service is busy. Please retry later.',
    max_turns: 'AI exceeded its thinking limit. Try simplifying or start a new chat.',
    cancelled: 'Cancelled',
    unknown: 'Generation failed. Please retry.',
  },
}
```

---

## 7. 影响范围

### 7.1 架构层（Provider 改造，P0 核心）

| 文件 | 改动 |
|------|------|
| `internal/provider/provider.go` | 加 RetryCallback 类型；QueryOptions 加 OnRetry 字段；AIProvider godoc 加契约说明 |
| `internal/provider/errors.go` | **新建**：ErrorCategory / ErrorInfo / ClassifyError |
| `internal/provider/claude.go` | withRetry 签名加 onRetry；QuerySync/QueryStream 提取 opts.OnRetry 传给 withRetry |
| `internal/provider/langchain.go` | **新增** withLangChainRetry + isRetryableLangChainError；QuerySync/QueryStream 包裹重试 |
| `internal/provider/claude_retry_test.go` | 补 onRetry 回调断言（每次 attempt + willRetry 语义） |
| `internal/provider/langchain_retry_test.go` | **新建**：对齐 claude_retry_test 的 26 用例（最小子集） |
| `internal/provider/errors_test.go` | **新建**：ClassifyError 4 档 + nil + 非 Claude error |
| `internal/provider/contract_test.go` | **新建**：Provider retry conformance（claude + langchain 共用断言） |

### 7.2 应用层（事件 + scheduler + runtime）

| 文件 | 改动 |
|------|------|
| `internal/agent/runtime.go` | Runtime 加 retryCB 字段 + SetRetryCallback；Chat/ChatStream/ChatWithDetails 用 buildQueryOptions |
| `internal/engine/eventbus.go` | 加 EventAgentRetry / EventAgentFailed 常量 |
| `internal/engine/event_scheduler.go` | invokeAgent stream + sync 分支按 §5.2.2 模板接线 |
| `internal/engine/auto_chat_scheduler.go` | evaluateAgent reply-now + consider + handleDirectReply stream + sync 四个分支接线 |
| `internal/engine/orchestration_scheduler.go` | grep `rt\.Chat\|rt\.ChatStream` 兜底接线 |
| `internal/engine/engine.go` | 加 RetryAgent + ErrAgentBusy/ErrNoTriggerMessage；各 scheduler 加 RetryAgent 方法 |
| `internal/api/handlers/handlers.go` | 加 RetryAgent handler + retryAgentReq |
| `internal/api/handlers/ws.go` | SSE 白名单追加 EventAgentRetry / EventAgentFailed |
| `internal/api/server.go` | 注册 `POST /rooms/:id/agents/:agent_id/retry` |

### 7.3 前端

| 文件 | 改动 |
|------|------|
| `web/src/stores/rooms.ts` | streamingMessages 类型扩展；agent.retry / agent.failed 处理；retryAgent action |
| `web/src/types/index.ts` | 加 AgentRetryData / AgentFailedData |
| `web/src/components/StreamingBubble.vue` | props 从 content/thinking 改为 entry；4 状态渲染 + 半截折叠 + 手动重试按钮 |
| `web/src/components/ChatPanel.vue` | StreamingBubble 绑定 entry；handleRetry |
| `web/src/api/client.ts` | 加 retryAgent 函数 |
| `web/src/i18n/zh-CN.ts` + `en-US.ts` | 加 chat namespace |

---

## 8. 风险与缓解

| 风险 | 严重度 | 缓解 |
|------|-------|------|
| **R1：向后兼容** — 旧前端收到 agent.retry/failed 无分支处理 | 低 | rooms.ts 已有 try/catch（L267）；新事件字段 status 等对旧代码读 undefined 等价于 streaming 行为；现有 1272 个测试不破坏 |
| **R2：mid-stream 重试 delta 重复** — TODO P1-A 未修；langchain 也存在 | 中 | 前端 retrying 状态收到 stream.delta 时清空 content 重新累积（§5.3.2），用户体验上去重；provider 层真正的 delta buffer 留 P2 |
| **R3：并发** — 多 agent 同时失败，事件交错 | 低 | 事件按 agent_id 区分，streamingMessages Map 按 message_id 区分；SetRetryCallback 在 agent CAS 占位后调用（invokeAgent:498），天然串行 |
| **R4：半截气泡处理** — stream 失败时 content 是 partial，是否清空？ | 低 | **保留**（用户能看到失败的"开头"，更好诊断）；用 `<details>` 折叠（§5.4）；手动重试时清旧 entry、新 message_id |
| **R5：手动重试死循环** — 用户反复点重试都失败 | 低 | retryable=false 的类别（max_turns/cancelled）禁用按钮；rate_limited 类别不限次但前端按钮加 500ms debounce |
| **R6：cancel 路径的气泡清理竞态** — cancelled 类别不发 agent.failed，但前端可能已有 entry | 低 | cancelled 时后端仍发 stream.end（content=""），rooms.ts:369-375 既有逻辑删除 entry；测试覆盖 |
| **R7：one-shot 失败时 monologue 路径无 retry 显示** | 低 | §5.2.3：monologue Deliberate 内部 retry 静默，只在最终失败发 agent.failed；不影响主交互 |
| **R8：RetryAgent 与运行中工作冲突** | 中 | engine.RetryAgent 校验 agent 状态 = idle，非 idle 返回 409；前端按钮在 status=failed 时才显示 |
| **R9：SSE 白名单遗漏** — ws.go L50-74 硬编码 slice | 中 | DSN §7.2 明确列出；engineer 实施时单测断言 SSE 转发了 agent.retry/failed |
| **R10：runtime.SetRetryCallback 非 goroutine-safe** | 低 | 与现有 rt.WithCurrentRoom 同模式（per-call 设置）；scheduler 内 agent CAS 已保证 invoke 串行 |
| **R11：langchain isRetryable 字符串匹配脆弱** | 中 | 短期保守策略（默认 retry）避免漏掉可重试错误；长期等 langchain-golang 暴露 typed error 后收紧；测试覆盖 429/rate limit 关键词 |
| **R12：langchain recursion limit（max_turns）无法分类** | 低 | §4.4.3：当前 fallback 到 unknown（retryable=true）；UI 显示通用错误；用户用手动重试可绕过；langchain-golang typed error 后扩展 |
| **R13：OpenAI/Gemini/Ollama 未加重试，体验次于 Claude/langchain** | 低 | §4.5：契约允许，应用层零改动；这些 provider 启用前不阻塞 DSN；启用时按 langchain 模板补，应用层零改动 |

---

## 9. 实施分阶段

### P0（核心：provider 契约 + 让用户看到失败）— 建议拆 3 个 commit

**Commit 1：Provider 契约层**
- `internal/provider/provider.go`：RetryCallback + QueryOptions.OnRetry + AIProvider godoc 契约
- `internal/provider/errors.go`：ErrorCategory / ErrorInfo / ClassifyError
- `internal/provider/claude.go`：withRetry 签名 + QuerySync/QueryStream 提取
- `internal/provider/langchain.go`：withLangChainRetry + isRetryableLangChainError + QuerySync/QueryStream 包裹
- 测试：errors_test / claude_retry_test 扩展 / langchain_retry_test 新建 / contract_test 新建

**Commit 2：应用层事件 + scheduler 接线**
- `internal/agent/runtime.go`：retryCB + SetRetryCallback + buildQueryOptions
- `internal/engine/eventbus.go`：EventAgentRetry / EventAgentFailed
- `internal/engine/event_scheduler.go` + `auto_chat_scheduler.go` + `orchestration_scheduler.go`：失败分支接线
- `internal/api/handlers/ws.go`：SSE 白名单追加
- 测试：runtime_test / event_scheduler_test / auto_chat_scheduler_test

**Commit 3：前端状态机**
- `stores/rooms.ts`：StreamingEntry + agent.retry/failed 处理
- `components/StreamingBubble.vue`：4 状态渲染 + 半截折叠
- `components/ChatPanel.vue`：entry 绑定
- `types/index.ts` + `i18n/zh-CN.ts` + `en-US.ts`
- 测试：rooms.spec / StreamingBubble.spec

### P1（手动重试）

- `internal/engine/engine.go`：RetryAgent + ErrAgentBusy / ErrNoTriggerMessage
- 各 scheduler：RetryAgent(ctx, agentID, triggerMsgID, newMsgID) 方法
- `internal/api/handlers/handlers.go` + `server.go`：RetryAgent handler + 路由
- 前端：`api/client.ts` retryAgent + StreamingBubble 手动重试按钮 + ChatPanel handleRetry

### P2（可选优化，独立 DSN）

- 其他 provider（OpenAI/Gemini/Ollama）补重试（按 langchain 模板）
- 失败状态持久化（DB 表 `failed_bubbles`，刷新页面后还看到失败消息）
- 失败/重试统计指标（Prometheus）
- TODO P1-A provider 层 delta buffer（mid-stream 重试去重）
- langchain typed error 分类（max_turns）
- 退避策略可视化（重试倒计时）

---

## 10. 验收标准

### 10.1 功能验收

- [ ] **Provider 契约**：Claude mock 注入 429，断言 OnRetry 被调用 3 次（attempt=1,2 willRetry=true；attempt=3 willRetry=false）
- [ ] **Provider 契约**：LangChain mock 同上，断言 OnRetry 序列一致
- [ ] **Provider 契约**：error_max_turns（Claude）/ non-retryable（LangChain）→ OnRetry **不**被调用
- [ ] **Provider 契约**：context.Canceled → OnRetry **不**被调用，err = ctx.Err()
- [ ] **错误分类**：4 档全覆盖（rate_limited/max_turns/cancelled/unknown）+ nil 安全
- [ ] **应用层**：e2e mock provider 永远 429，前端显示"重试中 (1/3) → (2/3) → (3/3) → 失败"
- [ ] **应用层**：e2e 第一次 429、第二次成功，前端显示"重试中 (1/3) → 生成中 → 成功"
- [ ] **手动重试**：点击按钮调 `POST /rooms/:id/agents/:agent_id/retry`，新 stream.delta 进入，旧 failed entry 清除
- [ ] **手动重试**：DB 校验无新增 user 消息（"resend"语义）
- [ ] **手动重试**：agent 非 idle 时返回 409
- [ ] **静默取消**：context.Canceled 时**不显示错误**（cancelled 类别静默），气泡自然清理
- [ ] **max_turns**：失败时显示"思考超出上限"+ 手动重试按钮**禁用**
- [ ] **半截气泡**：stream 失败时折叠区可见，含已生成的 partial 文本
- [ ] **LangChain**：429 场景（mock langchain-partner）触发 withLangChainRetry，前端看到重试进度

### 10.2 非功能验收

- [ ] `go build ./...` exit 0
- [ ] `go vet ./...` exit 0
- [ ] `go test -count=1 ./...` 现有 1272 测试全 PASS（无回归）
- [ ] `go test -race ./internal/provider/ ./internal/engine/ ./internal/agent/` 无 race
- [ ] 前端 `pnpm test` / `pnpm typecheck` 全 PASS
- [ ] SSE 白名单单测断言 agent.retry/failed 被转发
- [ ] i18n zh-CN / en-US key 对齐（无遗漏）

### 10.3 评审检查清单（design-review）

- [x] 接口最小化：RetryCallback 一个类型 + OnRetry 一个字段 + ClassifyError 一个函数 + 2 个事件
- [x] 向后兼容：QueryOptions.OnRetry 可选；ClassifyError 是新函数；withRetry 签名变化是 package-private；未加重试的 provider 仍工作
- [x] 错误可观测：每次重试发 agent.retry（含分类），最终失败发 agent.failed（含分类+消息+可重试）
- [x] 测试可验证：provider/runtime/scheduler/handler/store/component 各层都有单测覆盖点 + contract_test 跨 provider 一致性
- [x] 性能可接受：无新增 O(n²) 或无界循环；RetryCallback 闭包开销可忽略
- [x] 一致性：Claude 与 LangChain 共用退避策略与 OnRetry 契约；与 DSN_27 scheduler 工厂一致；与 P0 withRetry 兼容

---

## 附录 A：Provider 接口契约文档

`AIProvider`（internal/provider/provider.go）的 godoc 增补：

```go
// AIProvider abstracts an LLM backend (Claude, OpenAI, Gemini, Ollama, LangChain).
//
// Retry contract (DSN_30):
// Implementations SHOULD implement retry for transient errors (429 rate limit,
// transport errors, 5xx server errors) with exponential backoff. Before each
// retry backoff, implementations MUST invoke opts.OnRetry (if non-nil) with
// the failed attempt number, max attempts, the triggering error, and
// willRetry=true. On final exhaustion (max attempts reached), implementations
// MUST invoke opts.OnRetry with willRetry=false so the application layer can
// transition state without parsing the returned error chain.
//
// Implementations without retry still function; the application layer will
// treat all errors as final failures (no retrying state shown to the user).
//
// Error classification contract (DSN_30):
// Implementations SHOULD ensure their returned errors are classifiable by the
// package-level ClassifyError function. Claude-specific errors are recognized
// via parseClaudeErrorSubtype; other providers fall through to ErrCatUnknown
// (retryable=true) until they wire their own subtype detection.
type AIProvider interface {
    Name() string
    Ping(ctx context.Context) error
    QuerySync(ctx context.Context, prompt string, opts *QueryOptions) ([]ProviderMessage, error)
    SupportsTools() bool
    Close() error
}
```

---

## 附录 B：错误分类决策矩阵

| 错误特征 | ClassifyError 返回 | retryable | 前端 UX |
|---------|-------------------|-----------|--------|
| `errors.Is(err, context.Canceled)` | cancelled | false | 静默清理（不发 agent.failed） |
| `errors.Is(err, context.DeadlineExceeded)` | cancelled | false | 静默清理（think timeout） |
| `parseClaudeErrorSubtype == "error_max_turns"` | max_turns | false | "思考超出上限"，重试按钮禁用 |
| `parseClaudeErrorSubtype == "success"` | rate_limited | true | "AI 服务繁忙"，重试按钮启用 |
| 其他 Claude error-result subtype | unknown | true | 通用错误，重试按钮启用 |
| LangChain 错误（429 字符串匹配等） | unknown | true | 通用错误，重试按钮启用 |
| 非 Claude/LangChain 错误（OpenAI/Gemini/Ollama） | unknown | true | 通用错误，重试按钮启用 |
| nil error | unknown | false | 不应发生（防御性） |

---

## 附录 C：事件时序示例（429 用尽场景）

```
[t=0]   user send message → scheduler.invokeAgent
[t=0.1] rt.SetStatus(thinking) → SSE: agent.thinking
[t=1]   provider attempt 1 → 429
[t=1]   withRetry: isRetryableClaudeError=true, willRetry=true
        → onRetry(1, 3, err, true)
        → SSE: agent.retry {attempt:1, max:3, category:rate_limited, will_retry:true}
        → frontend: streamingMessages[msgID].status = retrying, content 清空
[t=2]   backoff 1s ± jitter
[t=3]   provider attempt 2 → 429
        → onRetry(2, 3, err, true)
        → SSE: agent.retry {attempt:2, max:3, category:rate_limited, will_retry:true}
[t=5]   backoff 2s ± jitter
[t=7]   provider attempt 3 → 429
        → isRetryableClaudeError=true, attempt==max → break
        → onRetry(3, 3, err, false)
        → SSE: agent.retry {attempt:3, max:3, category:rate_limited, will_retry:false}
        → withRetry return error
[t=7]   scheduler: ClassifyError → rate_limited, retryable=true
        → SSE: agent.failed {message_id, category:rate_limited, retryable:true}
        → frontend: streamingMessages[msgID].status = failed
        → publishIdle → SSE: agent.status_change=idle
[t=15]  user clicks "手动重试"
        → POST /rooms/:id/agents/:agent_id/retry
        → engine.RetryAgent → scheduler.RetryAgent
        → 新 streamMsgID = NewID()
        → 前端清旧 failed entry, 新 stream.delta 到来 → 新气泡
```

---

## 附录 D：方案选型 A/B/C 对比（失败事件命名）

> Lead 已倾向 C，本附录给出独立判断的权衡过程。

**方向 A — 完全通用 `agent_reply` 生命周期事件**

把所有 agent 回复抽象成统一 lifecycle：`reply.start` → `reply.delta?` → `reply.retry?` → `reply.end(success|failed|cancelled)`。stream.delta 改名 reply.delta。

- 优点：语义最纯，one-shot/stream 完全对称
- 缺点：
  - 破坏 P0 已稳定的 stream.delta/stream.end 协议（前端 store、组件、types 全要改命名）
  - one-shot 路径没有 delta，强行套 lifecycle 反而引入空事件
  - 违背接口最小化（P0 已交付，没必要回炉）
- **不推荐**

**方向 B — 分开 stream.error + agent.error**

stream 路径失败发 `stream.error`（带 message_id），one-shot 失败发 `agent.error`（带 agent_id）。retry 同样拆 `stream.retry` / `agent.retry`。

- 优点：每个事件语义窄、清晰
- 缺点：
  - 事件类型爆炸（4 个新事件），SSE 白名单、前端 dispatch 都要双分支
  - 前端 UI 复用受阻：stream 失败和 one-shot 失败的 UI 是同一个"红色失败条 + 手动重试按钮"，却被拆成两条事件流
  - retry 状态更是同源（provider 层 OnRetry），却要伪装成两种事件
- **不推荐**

**方向 C — 通用状态事件 + 文本传输保留** （推荐，本 DSN 采用）

新增 2 个通用事件：
- `EventAgentRetry = "agent.retry"`
- `EventAgentFailed = "agent.failed"`

文本传输**完全不变**：`stream.delta` / `stream.end`（stream 专属逐字体验）保持 P0 现状。

**推荐理由**：
1. **协议改动最小**：stream.delta/end 已被前端 store/组件/types 紧耦合，不动它们就避免大范围回归
2. **失败天然是 agent 状态而非 stream 状态**：retry/failed 的语义主体是 agent（"Alice 重试中"），不是某条具体的 stream
3. **UI 复用最大化**：前端"失败条 + 重试按钮"组件在 stream 半截气泡和 one-shot thinking 气泡**两处复用**同一份事件处理代码
4. **覆盖 one-shot 几乎免费**：one-shot 路径只需订阅同两个事件，无额外协议
5. **与 Provider 契约层正交**：OnRetry callback 在 provider 层一次性出口，应用层统一订阅，不区分 stream/one-shot
6. **未来扩展空间**：后续若加 `agent.timeout` / `agent.degraded` 同 namespace 自然延伸

**C 方向的硬伤排查（确认无阻）**：

| 担心点 | 排查结论 |
|--------|---------|
| stream 和 one-shot 的 retry 语义真的可统一吗？ | 可。retry 的本质是"provider 在重试，前端显示等待"。文本是否在累积是独立的 stream.delta 责任，与 retry 状态正交 |
| one-shot 没有 message_id 怎么关联失败气泡？ | scheduler 在 one-shot 路径也预生成 `retryMsgID`（与 streamMsgID 同语义，仅用作前端 streamingMessages Map 的 key），**不发 stream.delta**。详见 §5.2.2 |
| 与现有 stream.end 冲突？ | 不冲突。stream.end 仅在**成功路径**发送；失败路径发 agent.failed 后**不发 stream.end**，前端按 status=failed 处理 |
