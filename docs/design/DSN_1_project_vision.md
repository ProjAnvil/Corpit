## 1. 项目愿景

### 1.1 核心概念

Corpit 是一个 **多 AI Agent 协作框架**，模拟真实公司运作模式：

- **公司 (Corp)**：顶层组织单元，定义公司使命和战略目标
- **部门 (Department)**：按职能划分的组织单元（工程部、产品部、市场部…）
- **员工 (Agent)**：每个 Agent 拥有独立角色、技能、记忆和行为模式
- **聊天室 (ChatRoom)**：围绕具体任务组建的群聊空间，Agent 可动态加入/退出
- **任务 (Task)**：人类下达的工作内容，可被拆解、分配、追踪

### 1.2 关键特性

| 特性 | 描述 |
|------|------|
| 🏢 组织架构 | 支持多层级上下级关系 (CEO → VP → Manager → IC) |
| 💬 群聊协作 | Agent 在聊天室中围绕任务自由交互、讨论、决策 |
| 🧠 独立记忆 | 每个 Agent 拥有自己的长期/短期记忆，支持衰减与蒸馏 |
| 📊 全面可观测 | 所有聊天记录、工作内容、产出物均通过 SQLite 存储并可查 |
| 🌐 Web UI | 内嵌 Vue SPA 前端，通过 REST API + SSE 实时观察公司运行状态 |
| 📂 Agent Workspace | 每个 Agent 拥有独立工作目录，自动加载技能文件 |
| 🔐 细粒度权限 | Agent 工具权限、文件访问权限、沙箱策略可配置 |
| 🔌 多 Provider | 支持 Claude (CLI SDK)、Claude-API (HTTP SDK)、OpenAI、Gemini、Ollama (本地模型) |
| 🤖 MCP Server | Agent 通过 MCP 协议自主访问聊天、记忆、任务等能力 |

### 1.3 用户场景

```
人类（God 视角）
    │
    ├── 创建公司 → corpit init --name "Acme AI"
    │                 → 自动 Seed 默认组织架构与四角色 Agent
    │
    ├── 启动服务 → corpit start
    │                 → 后台启动 Engine + API + 嵌入式 Web UI
    │
    ├── Web UI 交互 ──→  http://localhost:8080
    │                      ├── Chat     → 查看/创建聊天室，观察 Agent 实时讨论
    │                      ├── Agents   → 管理 Agent 列表，编辑角色/Provider/设置
    │                      ├── Tasks    → 创建任务 "开发一个 Todo App"
    │                      └── Settings → 管理 Provider 配置/外部技能/组织架构
    │
    ├── CLI 管理 ──→  corpit status (查看公司概览)
    │                  corpit stop   (停止服务)
    │                  corpit restart (重启服务)
    │
    └── 观察 ──→ Web UI 实时展示 (SSE 事件流)
                    ├── CEO 拆解任务给 VP
                    ├── VP 组建聊天室拉入相关 Agent
                    ├── Agents 在聊天室讨论方案
                    ├── 各 Agent 独立执行子任务
                    └── Manager 汇总并向上汇报
```

---

