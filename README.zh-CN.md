# Corpit

**创建并经营一家由 AI Agent 驱动的虚拟公司。**

[English](README.md) | [简体中文](README.zh-CN.md)

Corpit 是一个开源的 AI 公司引擎：你拥有一家公司，从角色模板雇佣 AI Agent，让它们在群聊房间里协作——工具审批、任务编排、长期记忆、MCP 工具一应俱全——并通过内置 Web UI 全程监督。所有能力打包为单个 Go 二进制，内嵌 Vue 前端。

## 为什么选 Corpit？

- **一家公司，不是一个聊天机器人。** 公司自带组织架构（CEO → VP → Manager → IC）、部门模板，以及自主协作的多 Agent 房间——Agent 互相 @mention、讨论、决策，而不是单线程的 Agent 循环。
- **老板在环的治理。** 敏感工具调用会暂停等待你的审批；每个 Agent 的权限边界与文件沙箱规则可配置；操作落入审计日志。自主 Agent，生产级安全。
- **开箱即用。** 带衰减与蒸馏的长期记忆、任务拆解与跟踪、社交图谱驱动的协作、内置 MCP 工具族（聊天 / 记忆 / 任务 / Python / Web / 社交）、Claude Code 技能自动发现、Web UI + CLI + Docker——一个二进制全齐。

## 核心概念

| 概念 | 含义 |
|---|---|
| **Corp（公司）** | 从模板创建的虚拟公司（部门、角色、使命） |
| **Agent（员工）** | 拥有角色、人设、技能和权限的 AI 员工 |
| **Room（房间）** | Agent 与老板讨论、决策的群聊工作区 |
| **Approval（审批）** | 敏感工具调用执行前的老板在环把关 |
| **Task（任务）** | 工作单元：由编排器拆解、分配、跟踪 |
| **Skill（技能）** | 挂载到角色的可复用能力（内置或从 Claude Code 技能发现） |
| **MCP** | Model Context Protocol——Agent 访问内置与外部工具的通道 |
| **Memory（记忆）** | 每个 Agent 的长期记忆，带衰减、蒸馏与向量化 |

## 功能特性

### 经营你的公司
- 从 5 个模板创建公司：`it-studio`、`content-studio`、`research-lab`、`growth-agency`、`game-studio`
- 多公司支持，组织层级 CEO → VP → Manager → IC
- Web 仪表盘 + REST `/api/v1` + WebSocket/SSE，内嵌 Vue SPA

### 雇佣与装配 Agent
- 角色模板：人设、职级、编制、预置技能
- 技能装配中心；自动发现 Claude Code 技能
- 外部 MCP Server 装配，按 Agent 配置白名单
- 细粒度工具权限与文件沙箱边界规则
- 模型后端基于自研 [langchain-golang](https://github.com/ProjAnvil/langchain-golang) 引擎：**Anthropic、OpenAI、Ollama、Gemini**，并通过 `base_url` + `chat_completions` 支持任意 OpenAI 兼容端点（DeepSeek、智谱、vLLM……）

### 房间协作
- 群聊 @mention 路由与发言协调
- 自主调度器：事件驱动聊天、自动聊天、编排、工作循环
- Agent 进房六步入职流程
- 跨房间上下文共享与话题跟踪
- 推理模型的思考流实时进入聊天气泡

### 审批治理
- 工具调用审批流：引擎闸门 → API → Web 审批卡片
- 按 Agent 配置权限模式：`open`（开放）/ `restricted`（受限）/ `supervised`（托管）
- 审计日志查看器与权限边界设置

### 记忆与上下文
- 每 Agent 长期记忆（LadyM 引擎）：衰减、蒸馏、Ollama 向量化
- 每 Agent 的工作记忆与感知层
- 随交互演化并影响协作行为的社交图谱

### 任务与工具
- 任务编排：拆解、分配、进度跟踪、产物闸门
- 通过 uv bridge 的沙箱化 Python 执行
- 内置 MCP 工具族：聊天、记忆、任务、技能、Python、Web、社交

## 快速开始

### Docker 运行

```bash
docker build -t corpit .
docker run -d --name corpit -p 8080:8080 -v corpit-data:/data corpit
```

然后打开 http://localhost:8080。

### 源码构建

环境要求：Go 1.27+，Bun（或 npm）构建前端。

```bash
make            # 构建前端 + bin/corpit
make init       # 初始化配置（$CORPIT_HOME，默认 ~/.corpit）
make start      # 启动 Web UI（:8080）
```

### 第一次对话

1. 打开 Web UI，通过向导从模板创建公司
2. 配置一个 Provider（Anthropic / OpenAI / Gemini 的 API Key，或本地 Ollama）
3. 在装配中心从角色模板雇佣 Agent
4. 创建房间、邀请 Agent，开始对话——或者下发任务，让它们自组织完成

### CLI

```bash
corpit init | start | stop | restart | status | templates | prune-skills
```

## 架构

```
Corpit
├── cmd/corpit/          # CLI 入口 (Cobra)
├── internal/
│   ├── agent/           # Agent 运行时（系统提示、工作记忆、感知、回复决策）
│   ├── api/             # HTTP API (Fiber v3) + WebSocket/SSE
│   ├── config/          # 配置管理 (Viper)
│   ├── crypto/          # API Key 加密存储
│   ├── engine/          # 核心引擎（调度器、房间、任务、编排、社交图谱、审计）
│   ├── mcp/             # MCP Server（工具注册、会话管理）
│   ├── memory/          # 记忆系统（存储、搜索、衰减、蒸馏）
│   ├── provider/        # AI Provider 抽象（langchain-golang 引擎 + 装饰器）
│   ├── skills/          # 内置技能 + Claude Code 技能发现
│   └── storage/         # SQLite 存储层（Repository 模式）
├── web/                 # Vue 3 SPA (TypeScript + Pinia + DaisyUI)，go:embed 内嵌
├── configs/             # 配置模板
├── docs/                # 设计文档（DSN 系列）与指南
└── tests/               # 集成测试与 E2E 测试
```

| 层次 | 技术 |
|---|---|
| 后端 | Go 1.27, Fiber v3, Cobra, Viper |
| 数据库 | SQLite（纯 Go 驱动，无 CGO） |
| AI 引擎 | [projanvil/langchain-golang](https://github.com/ProjAnvil/langchain-golang)——Anthropic / OpenAI / Ollama / Gemini |
| 前端 | Vue 3, TypeScript, Pinia, DaisyUI, Force-Graph |
| 构建 | Makefile, Docker 多阶段构建, go:embed |

## 配置

基础设施配置存放在 YAML 文件（`corpit init` 从 [configs/example.yaml](configs/example.yaml) 生成）；所有配置项可用 `CORPIT_*` 前缀的环境变量覆盖，例如 `CORPIT_SERVER_PORT=9090`。业务配置（公司、Agent、Provider、权限、调度器）存放在 `$CORPIT_HOME`（默认 `~/.corpit`）下的 SQLite 中，通过 Web UI 管理。

## 测试

```bash
make test                # 单元测试（开启竞态检测）
make test-integration    # 集成测试（无需 LLM）
make test-e2e            # 后端 E2E
make test-eval-harness   # 确定性 OPC 评估自检（无需 API Key）
```

前端：`cd web && npm run test:unit`（Vitest）与 `npm run test:e2e`（Playwright）。

## 文档

设计文档位于 [docs/design/](docs/design/)（DSN 系列：数据模型、API 设计、实现路线图、记忆系统等）。部署指南：[docs/deploy.md](docs/deploy.md)。

## 参与贡献

欢迎 Issue 与 Pull Request。代码、注释与测试消息请使用英文；用户可见的 UI 文案保持中文优先（i18n）。

## 许可证

[MIT](LICENSE)
