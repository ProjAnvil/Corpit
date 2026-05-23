---
paths:
  - "**/*_test.go"
  - "tests/**"
  - "web/src/**/*.test.ts"
  - "web/src/**/*.spec.ts"
---

# Corpit 测试规范

## Go 测试

### 组织结构

- 单元测试与源文件同目录：`foo.go` → `foo_test.go`（同包白盒测试）
- 集成测试放在 `tests/integration/`，使用 `_test` 后缀的独立包
- 测试辅助函数放在 `tests/integration/helpers.go`
- Mock/Stub 放在各自包内的 `testutil_test.go`

### 测试命名

```
Test<功能>_<场景>_<预期结果>
例：TestMemoryManager_Search_ReturnsRankedResults
例：TestConfig_Load_InvalidYAML_ReturnsError
```

### 覆盖率目标

- 行覆盖率 >= 80%
- 分支覆盖率 >= 70%
- 关键路径（agent 通信、MCP 工具、memory 管理）覆盖率 >= 90%

### 测试风格

- 使用 `testify/assert` 和 `testify/require`：初始化失败用 require，断言用 assert
- Table-driven tests 优先：用 `t.Run` 组织子用例
- 每个测试函数遵循 AAA 模式：Arrange → Act → Assert
- 测试间不共享可变状态，使用 `t.Parallel()` 标记无依赖测试

### 集成测试

- 集成测试使用 `tests/integration/testenv.go` 搭建测试环境
- 需要 LLM API 调用的测试标记 `//go:build integration`，通过 `make test-integration` 运行
- Mock provider 优先使用接口 mock，避免真实 API 调用

## Vue 前端测试

- 使用 Vitest（配置在 `web/vitest.config.ts`）
- 组件测试使用 Vue Test Utils
- 测试文件与源文件同目录，命名为 `*.test.ts` 或 `*.spec.ts`

## 运行测试

```bash
make test              # 单元测试
make test-integration  # 集成测试（需 API key）
make test-coverage     # 覆盖率报告
make test-web          # 前端测试
```
