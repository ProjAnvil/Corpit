---
name: implementation
description: |
  代码实施 skill。基于设计方案执行 Go 后端和 Vue 前端的编码实现。
  当需要编写新功能、修改现有代码、实现 MCP 工具或开发 Agent 逻辑时使用此 skill。
  遵循 Corpit 项目的开发规范和 Go 标准，确保代码质量和测试覆盖。
---

# 代码实施 (Implementation)

## 概述

基于设计文档执行代码实现，覆盖 Go 后端和 Vue 前端。

## 实施流程

### 1. 准备阶段

- 从 todo 文件读取设计方案和验收标准
- 确认需要修改/新建的文件列表
- 检查依赖关系（go.mod, package.json）

### 2. 后端实施 (Go)

**新增功能的文件组织**：
```
internal/<domain>/
├── model.go       # 数据模型
├── service.go     # 业务逻辑
├── handler.go     # HTTP handler（如需）
├── repository.go  # 数据访问（如需）
├── xxx_test.go    # 单元测试
└── testutil_test.go  # 测试辅助（如需）
```

**编码检查清单**：
- [ ] 接口定义在接口使用者一侧
- [ ] 错误使用 `%w` 包装，不丢失上下文
- [ ] 日志使用 `slog` 包，不使用 `fmt.Println`
- [ ] Context 从调用方传入，不在内部创建
- [ ] 并发操作使用 `errgroup` 或 channel 管理
- [ ] 测试文件同步编写，覆盖率达标

### 3. 前端实施 (Vue)

**文件组织**：
```
web/src/
├── components/   # 通用组件
├── views/        # 页面视图
├── composables/  # 组合式函数
├── stores/       # Pinia store（如使用）
└── types/        # TypeScript 类型定义
```

### 4. MCP 工具实施

MCP 工具实现模板：
```go
// internal/mcp/tool_xxx.go

type XxxInput struct {
    Field1 string `json:"field1" jsonschema:"required,description=..."`
}

type XxxOutput struct {
    Result string `json:"result"`
}

func HandleXxx(ctx context.Context, input XxxInput) (*XxxOutput, error) {
    // 实现逻辑
}
```

### 5. 自测验证

- 运行 `make test` 确保所有单元测试通过
- 运行 `go vet ./...` 检查代码规范
- 运行 `make test-web` 检查前端测试（如涉及）
- 新增代码的测试覆盖率 >= 80%

### 6. 更新 Todo

- 更新子任务 checklist
- 更新 `status: review`
- 更新 `updated` 日期
