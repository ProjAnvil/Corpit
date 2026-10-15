# Corpit — 多 AI Agent 协作框架

Corpit 是一个模拟真实公司运作模式的多 AI Agent 协作框架。通过组织架构、群聊协作、任务编排和独立记忆系统，让多个 AI Agent 自主协作完成复杂任务。

## 核心特性

- **组织架构** — 支持多层级上下级关系 (CEO -> VP -> Manager -> IC)，Agent 按角色分工
- **群聊协作** — Agent 在聊天室中围绕任务自由交互、讨论、决策
- **独立记忆** — 每个 Agent 拥有长期/短期记忆，支持衰减与蒸馏，跨会话保持上下文
- **任务编排** — 自动拆解高层任务、组建团队、分配子任务、跟踪执行进度
- **Agent 引擎** — 全部 Agent 运行于自研 langchain-golang 引擎，模型后端支持 Anthropic / OpenAI / Ollama (DSN_45)
- **MCP 协议** — Agent 通过 MCP Server 自主访问聊天、记忆、任务等能力
- **Web UI** — 内嵌 Vue SPA 前端，实时观察公司运行状态 (REST API + SSE)
- **细粒度权限** — Agent 工具权限、文件沙箱策略可配置
- **社交图谱** — Agent 间关系动态演化，影响协作行为

## 快速开始

### 环境要求

- Go 1.26+
- Node.js 18+ / Bun（前端构建）
- 至少一个 AI Provider 的 API Key（或本地 Ollama）

### 安装

```bash
git clone https://github.com/ProjAnvil/Corpit.git
cd Corpit
```

### 构建与运行

```bash
# 构建前端 + Go 二进制
make build

# 初始化（创建默认公司和 Agent）
make init

# 启动服务
make start
```

服务启动后访问 http://localhost:8080 即可使用 Web UI。

### Docker 部署

```bash
docker compose up -d
```

详见 [部署文档](docs/deploy.md)。

## 架构概览

```
Corpit
├── cmd/corpit/          # CLI 入口 (Cobra)
├── internal/
│   ├── agent/           # Agent 运行时（系统提示、工作循环、记忆工具、参与决策）
│   ├── api/             # HTTP API (Fiber v3) + WebSocket/SSE
│   ├── config/          # 配置管理 (Viper)
│   ├── crypto/          # API Key 加密存储
│   ├── db/              # 数据库迁移
│   ├── engine/          # 核心引擎（调度器、聊天室、任务、编排、社交图谱、审计）
│   ├── mcp/             # MCP Server（工具注册、会话管理）
│   ├── memory/          # 记忆系统（存储、搜索、衰减、蒸馏）
│   ├── provider/        # AI Provider 统一抽象层
│   └── storage/         # SQLite 存储层（Repository 模式）
├── web/                 # Vue 3 前端 (TypeScript + Pinia + DaisyUI)
├── configs/             # 配置文件模板
├── docs/                # 设计文档和 TODO
└── tests/               # 集成测试和 E2E 测试
```

### 技术栈

| 层次 | 技术 |
|------|------|
| 后端 | Go 1.26, Fiber v3, Cobra, Viper |
| 数据库 | SQLite (纯 Go 驱动，无 CGO) |
| AI 引擎 | projanvil/langchain-golang (Anthropic / OpenAI / Ollama partner), OpenAI SDK, Gemini SDK |
| 前端 | Vue 3, TypeScript, Pinia, DaisyUI, Force-Graph |
| 构建 | Makefile, Go embed (前端嵌入) |

## 配置

Corpit 采用极简化配置设计：基础设施配置存放在 YAML 文件中，业务配置（公司、Agent、Provider、权限）存储在数据库中，通过 Web UI 或 CLI 管理。

配置文件模板见 [configs/example.yaml](configs/example.yaml)。

环境变量覆盖：所有配置项可通过 `CORPIT_` 前缀的环境变量覆盖。

## 常用命令

```bash
make build          # 构建
make init           # 初始化
make start          # 启动服务
make stop           # 停止服务
make status         # 查看状态
make test           # 运行单元测试
make test-e2e       # 运行 E2E 测试
make lint           # 代码检查
make clean          # 清理构建产物
```

## 文档

设计文档位于 `docs/design/` 目录，涵盖系统架构、核心模块、API 设计、记忆系统等。

## 许可证

私有项目，未授权禁止使用。
