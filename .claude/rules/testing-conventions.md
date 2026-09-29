---
paths:
  - "**/*_test.go"
  - "tests/**"
  - "web/src/**/*.test.ts"
  - "web/src/**/*.spec.ts"
  - "web/e2e/**"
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

- 单元/组件测试使用 Vitest（配置在 `web/vitest.config.ts`）
- 组件测试使用 Vue Test Utils
- 测试文件与源文件同目录，命名为 `*.test.ts` 或 `*.spec.ts`

### 前端 E2E 测试（Playwright）

- 位于 `web/e2e/`（vitest.config 已排除该目录），配置在 `web/playwright.config.ts`
- 架构：真实浏览器 + vite dev server，后端 API 在 `page.route` 网络层 mock
  （fixture 层 `web/e2e/fixtures.ts`，标准世界数据 + 可变 World 对象）
- SSE 流式测试走真实连接：vite.config.ts 的 `e2eSSEServer` 插件（`CORPIT_E2E=1`
  门控）把 `/api/v1/ws` 变成常驻 SSE，测试用 `emitSSE()` 推送
  agent.thinking / stream.delta / stream.end / room.message 事件
- 定位器规范：优先 `getByRole` / `getByText`（语义定位）；侧栏与主区同名文本
  用 `getByRole('main')` / `getByRole('complementary')` 消歧；消息正文断言用
  `{ exact: true }` 避免与侧栏预览碰撞
- goto 后立刻点击前先断言路由视图就绪（如「选择一位成员」），避免 router
  初始导航未完成的竞态
- 注意：route mock 是 JSON 序列化——浏览器侧 store 的变更（如 unread_count
  自增）不会回流到 Node 侧 world 对象，断言应以页面 UI 为准

## 运行测试

```bash
make test              # Go 单元测试
make test-integration  # Go 集成测试（需 API key）
make test-e2e          # Go 后端 E2E（tests/e2e，不走 UI）
cd web && bun run test:unit --run   # 前端单元/组件测试
cd web && bun run test:e2e          # 前端 E2E（Playwright，自动起 dev server）
```
