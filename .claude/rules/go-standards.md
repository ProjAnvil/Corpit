---
paths:
  - "**/*.go"
---

# Go 语言标准与最佳实践

## 并发编程

- 使用 `errgroup` 管理并发 goroutine，不用裸 `go` 启动
- 共享状态使用 channel 或 `sync.Mutex`，优先 channel
- Agent 间消息传递使用 channel，不使用共享内存
- Context cancellation 必须被正确传播和检查

## 项目依赖

- HTTP 框架：Fiber v3（`github.com/gofiber/fiber/v3`）
- CLI 框架：Cobra（`github.com/spf13/cobra`）
- 配置：Viper（`github.com/spf13/viper`）
- 数据库：SQLite via `modernc.org/sqlite`（纯 Go，无 CGO）
- ID 生成：ULID（`github.com/oklog/ulid/v2`）
- 日志：zerolog + slog 桥接
- LLM SDK：
  - Claude: `github.com/anthropics/anthropic-sdk-go`
  - OpenAI: `github.com/openai/openai-go/v3`
  - Gemini: `google.golang.org/genai`
- 测试：testify（assert/require/mock）

## 数据库规范

- 使用 database/sql 标准接口 + 纯 Go SQLite 驱动
- Schema 迁移放在 `internal/db/migrations/`
- 查询使用参数化占位符 `?`，禁止字符串拼接 SQL
- 事务粒度最小化，避免长事务持有锁

## 错误处理

- 业务错误定义在 `internal/errors/` 或各自包内
- Sentinel error 使用 `errors.New`，自定义错误类型实现 `error` 接口
- 错误只包装一次，避免嵌套 `fmt.Errorf("a: %w", fmt.Errorf("b: %w", err))`
- 对外 API 返回统一错误格式，不暴露内部实现细节
