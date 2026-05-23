---
paths:
  - "internal/**"
  - "cmd/**"
  - "web/src/**"
  - "pkg/**"
---

# Corpit 开发规范

## 架构原则

- 遵循 Clean Architecture：handler → service → repository 三层分离
- `internal/` 下的包按领域边界组织（config, crypto, memory, provider, agent, mcp 等）
- 跨包依赖通过 interface 解耦，禁止直接依赖具体实现
- Fiber HTTP handler 不包含业务逻辑，只做参数校验和响应序列化

## Go 代码规范

- 使用 Go 1.26+ 特性：range over func, log/slog, 泛型
- 错误处理：业务错误使用 `fmt.Errorf("context: %w", err)` 包装，不吞掉 error
- 命名：包名小写单词，接口名 `-er` 后缀，导出符号必须有 godoc 注释
- 零值可用：优先设计零值可用的结构体，减少 `NewXxx()` 工厂函数
- Context 传递：所有跨 goroutine 的调用必须传递 `context.Context`

## 项目特定约束

- Corpit 使用 `claude-agent-sdk-golang` 与 Claude API 交互，provider 层统一封装 anthropic/openai/gemini
- MCP 工具定义在 `internal/mcp/` 下，每个工具一个文件
- 配置使用 Viper，配置文件在 `configs/` 目录
- 日志使用 zerolog + slog 桥接，通过 `slog-zerolog` 统一输出
- 嵌入前端资源使用 `web/embed.go` 的 `//go:embed`

## Git 规范

- Commit message 格式：`type(scope): description`，type 可选 feat/fix/refactor/test/docs/chore
- 每个 commit 保持原子性：一个逻辑变更一个 commit
- 禁止提交 `web/dist/` 目录的构建产物（已有 .gitignore 排除）
