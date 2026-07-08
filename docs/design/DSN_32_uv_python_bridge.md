# DSN_32 — UV Python Bridge：零依赖 Python 能力扩展机制

> | 字段 | 值 |
> |---|---|
> | 类型 | 系统设计 (DSN) |
> | 状态 | **Lead 审计通过（有条件）——待用户最终确认后可进入实施** |
> | 日期 | 2026-07-08 |
> | 设计者 | corpit-designer（初稿因子任务调度工具网络故障中断于 §5，由 Lead 补全 §6-10 并修正一处技术错误；§4.4-4.6/§6.5/§11/§12 由 corpit-designer 第二轮追加） |
> | 前置 DSN | DSN_6（Agent Workspace 与技能系统）/ DSN_8、DSN_26（Sandbox 权限）/ DSN_15（Corp 隔离）/ DSN_14（配置极简化） |
> | 参考 | astral-sh/uv 官方文档、PEP 723 |

> **Lead 审计说明**：本文档 §0-5 由 `corpit-designer` 产出，§6-10 因原生成过程中断由 Lead 补全。审计中发现并修正一处技术错误——设计草稿将 uv 版本号写成 `0.5.13` 且下载 URL 带了多余的 `v` 前缀（uv 的 GitHub release tag 实际无 `v` 前缀），已核实并改为验证过的当前稳定版本 `0.11.28`、去掉错误前缀。其余方向（架构选型、白名单安全边界、Sandbox 关系定位）审计通过。

> **补充修订记录（2026-07-08 第二轮，corpit-designer）**：本次为追加修订，不是重写。新增「Corp 操作员管理面」（前端设置页 + REST API + UvManager 扩展），与已有「Agent 执行面」（MCP 工具 + PEP 723）解耦。修改章节清单：
> - **§0 TL;DR**：新增第 7 点（管理面定位）；修正第 4 点遗留的版本号 `v0.5.13` → `0.11.28`（与 §4.2.1 已审计修正一致）。
> - **§2 非目标**：新增 N6-N8（脚本消费持久环境、环境导出/导入、多 Python 版本切换）。
> - **§3 目标**：新增 G7-G9（前端管理面 UI、后端 REST API、UvManager 扩展）；修正 G1 遗留的版本号。
> - **§4.3 路径约定**：新增 `CorpUvEnvDir()` / `CorpUvEnvPython()`。
> - **§4.4 UvManager 扩展（新增）**：三档路径解析、OS 探测、持久环境生命周期、pip 子命令封装。
> - **§4.5 持久 Python 环境与包管理（新增）**：per-corp 结论论证、安装同步/异步结论、并发串行化。
> - **§6.5 管理面安全与 Sandbox 关系（新增）**：管理面不经过 Agent sandbox、供应链风险提示与审计。
> - **§7 影响范围**：新增管理面相关文件。
> - **§8 验证步骤**：新增步骤 8-14（管理面验证）。
> - **§9 风险**：新增管理面相关风险行。
> - **§10 未来扩展**：新增持久环境消费脚本路径、--report 富反馈、异步安装任务。
> - **§11 前端管理面 UI（新增）**：组件结构、路由、菜单项、交互流程。
> - **§12 管理面 REST API（新增）**：完整路由清单、DTO 契约、UvManager 方法签名。
>
> 未删除任何已有章节段落。仅修正了 §0/§3 中遗留的版本号笔误（与 Lead 已审计修正的 §4.2.1 对齐）。

> **第四轮：实施偏离回写（Lead 验收阶段，2026-07-08）**：后端 engineer 完成 DSN_32 实施并通过验收（`go build ./...` exit 0、`internal/uvbridge` 包测试全绿）。实施中产生 6 个工程偏离决策需要回写文档，让设计与实现一致，避免未来引用误导。本次以替换/追加为主，不删除已有设计段落。改动清单：
> - **偏离 1（包路径，必修）**：UvManager 实际落地在 `internal/uvbridge/`（独立包），不是 DSN 原写的 `internal/mcp/uv_manager.go`。**原因**：`internal/mcp` 已 `import internal/engine`（mcp.Server 持有 `*engine.Engine`），若 `internal/engine` 反向 `import internal/mcp`（原 §4.4.5 `Engine.UvManager *mcp.UvManager`）会形成 Go import cycle。解法：UvManager 移到独立包 `internal/uvbridge`，engine 和 mcp 单向依赖 uvbridge。这与 §4.1 架构图本就把 UvManager 标为「共享基础设施」（独立于执行面/管理面的底层抽象）一致。全文 `internal/mcp/uv_manager.go` → `internal/uvbridge/uv_manager.go`；`mcp.NewUvManager()`/`*mcp.UvManager` → `uvbridge.NewUvManager()`/`*uvbridge.UvManager`。
> - **偏离 2（字段类型用接口 engine.UvBridge）**：实现里 `Engine.UvManager` 字段类型不是具体 `*uvbridge.UvManager`，而是定义在 `internal/engine` 的接口 `engine.UvBridge`（10 个方法签名），目的是让 handler 层测试能注入 stub mock、避免真实 `uv venv/pip` 操作。`*uvbridge.UvManager` 隐式实现该接口；`NewEngine` 仍赋具体单例。这不违背「共享单例」约束——仍是 Engine 持有的实例、handler 不 New、`pipOpsMu` 仍是实例字段。详见 §4.4.5。
> - **偏离 3（GetCorpName 不存在，注意项 5 已核实）**：`CorpManager.GetCorpName(ctx, corpID)` **不存在**。等价 API 是 `CorpManager.GetCorp(ctx, corpID) (*repository.Corp, error)`，handler 用 `corp.Name` 读 corpName，封装在 `resolveCorpName(ctx, corpID)` 辅助函数。§12.2「实施前核实」备注改为「已核实」并记录结论；handler 示例代码的 `GetCorpName` 调用替换为 `resolveCorpName`。
> - **偏离 4（审计日志用 h.logger 而非 h.eng.Logger）**：`engine.Engine` 无导出的 `Logger` 字段（logger 私有）。实现改用 handler 自己的 `*slog.Logger`（`h.logger`），封装在 `logPipEvent` 辅助，与现有 handler（如 `memory_engine_handlers`）一致。§12.2 handler 示例的 `h.eng.Logger.Info(...)` 改为 `h.logger.Info(...)`（或注明经 `logPipEvent` 辅助）。
> - **偏离 5（skill 文件位置）**：DSN_24 Skill Registry 未实施，现状是 DSN_6 workspace-skill 模式（手动放 agent workspace）。skill 模板内容实际落在 `docs/skills/python-bridge.md`（项目文档区，作为参考模板），文件末尾附挂载说明。§5/§7.1/§7.2 相应更新。
> - **端点缺口（销毁环境 → future）**：§11.1 设计了「销毁环境」按钮，但 §12 路由表漏了对应端点。**Lead 决策：本期不补，标 future**——用户需求"删除"指删包（PipUninstall，已实现），销毁整个环境非硬需求。§11.1 标注「future（本期未实现）」；§10 加一条 future 扩展点；§12 路由表加一行 future 路由。
>
> 未删除任何已有章节段落。偏离 3 的 `GetCorpName` → `resolveCorpName` 属于代码示例更新。

> **第三轮微调（2026-07-08，Lead 审计返工）**：针对 Lead 审计指出的 2 个必修设计缺陷 + 3 个注意项做定向微调，不重写。改动清单：
> - **必修项 1（共享单例）**：§4.4.4 补「锁必须基于共享单例」说明 + §4.4.5 补 Engine 接线（`Engine.UvManager` 字段）；§12.2 所有 handler 的 `mcp.NewUvManager()` 改为 `h.eng.UvManager`（Engine 持有的共享单例），修复 per-corp 互斥锁每请求新建导致串行化失效的 bug。
> - **必修项 2（只读无副作用）**：选**方案 A**，§4.4.1 `ResolveUvBinary` 签名新增 `allowDownload bool` 参数，`false` 时 tier3 只 `os.Stat` 不下载；§12.2 只读操作（GetUvStatus/DetectSystemUv/GetPythonEnvStatus/ListPythonPackages）一律 `allowDownload=false`，写操作（CreatePythonEnv/PipInstall/PipUninstall）用 `true`。执行面 `corpit_run_python_script` 的下载能力不受影响（§4.2.1 `RunScript` 仍调 `GetOrInstallUv`）。
> - **注意项 3**：§4.4.4 `corpLock` 统一为导出 `CorpLock(corpName string) func()`，与 §12.2 handler 跨包调用一致。
> - **注意项 4**：§4.4.3 `parsePipList` 增加分隔线跳过；§9.2 风险表补充"单测需用真实 uv 0.11.28 输出样本覆盖"。
> - **注意项 5**：§12.2 开头加「实施前核实」备注，提示 engineer 核实 `CorpManager.GetCorpName(ctx, corpID)` 是否存在/签名匹配。
>
> 未删除任何已有章节段落。

---

## 0. TL;DR（给 Lead 审计的核心结论）

1. **定位**：验证"MCP 工具 + Skill"扩展机制的首个试点，不是为了一次性交付 OCR/Web Search/Screenshot/PDF 全套能力，而是**跑通从 Go 到 Python 生态的桥接链路**。此外，第二轮追加「Corp 操作员管理面」——让操作员通过前端设置页配置 uv 路径、管理 corp 专用 Python 环境（包装卸），与 Agent 执行面解耦。
2. **架构选择**："Go 直接 shell out 执行 `uv run` 一次性脚本"，而非"Python 独立 MCP Server 常驻进程"——最简单路径优先，子进程分离留作未来演进。
3. **安全边界**：**只允许调用 `internal/mcp/pyscripts/` 下预置脚本，拒绝 Agent 传任意 Python 代码字符串执行**。这是本设计 Agent 执行面的最高优先级安全约束。管理面包安装属操作员运维行为，不适用白名单约束（详见 §6.5）。
4. **uv 管理**：运行时懒下载到 `~/.corpit/bin/uv`（不打包进编译产物），pin 固定版本（0.11.28），下载失败给出镜像源/代理配置提示。路径解析三档优先级：用户显式指定 > OS 探测（PATH 上的 uv）> Corpit 自下载。
5. **Sandbox 纳管钩子**：新工具归入 DSN_26 的"工作成果级危险"类别（执行外部进程 + 可能网络下载），未来 `SandboxEnforcer.EvaluateTool` 接入时可通过命令分级 + 网络策略约束。**管理面 API 由操作员经 Web 调用，不经过 Agent sandbox 路径**（详见 §6.5）。
6. **验证脚本**：内置 `fetch_url_text.py`（基于 `httpx` 获取 URL 内容并返回纯文本）作为最小验证载体，跑通 PEP 723 依赖声明 → uv 自动安装 → 结构化 JSON 返回的完整链路。
7. **管理面（第二轮追加）**：持久 Python 环境 per-corp 存放在 `~/.corpit/corps/{corp}/uv-env/`；uv 路径配置存全局 DB `app_settings` 表（全局资产，不随 corp 切换）；包安装同步等待（300s 超时），per-corp 互斥锁串行化写操作。

---

## 1. 背景

### 1.1 Corpit 的能力扩展路径

Corpit 的 Agent 能力扩展有两条路径：

1. **MCP 工具**：Go 实现，注册在 `ToolRegistry`，handler 签名 `func(ctx, session, args map[string]any) (any, error)`，直接注入 Agent runtime。
2. **Skill 文件**：Markdown 提示词，存放在 `agents/{name}/skills/*.md`，启动时拼接进 system prompt。

Go 原生工具适合系统级能力（查询 DB、操作文件、调度其他 Agent），但对于需要 Python 生态支持的场景（OCR、PDF 解析、复杂数据处理、特定领域库），从零用 Go 重写成本高、维护负担重。

### 1.2 为什么选择 uv

| 需求 | uv 的能力 | 对比其他方案 |
|---|---|---|
| 零配置执行 Python 脚本 | `uv run script.py` 自动下载 Python 运行时 + 创建隔离环境 | venv/virtualenv 需要用户预装 Python，conda 下载体积大 |
| 依赖管理 | 支持 PEP 723 inline metadata，脚本头部声明依赖即可 | pip/poetry 需要单独的 requirements.txt 或 pyproject.toml |
| 跨平台二进制 | 官方为 macOS/Windows/Linux x86_64/aarch64 提供预编译 release | Python 本身需要平台特定安装包 |
| 供应链安全 | 每个 release asset 有官方 SHA256 checksum + GitHub Artifact Attestation | curl\|sh 脚本可审查性差 |
| 社区成熟度 | 87k+ star，astral-sh 官方维护（同团队开发 ruff） | 新项目（uv 2023 年推出）但团队信誉高 |

### 1.3 本次设计的定位

**不是为了一次性做完 OCR/Web Search/Screenshot/PDF 全套能力**。本 DSN 聚焦于**验证扩展机制本身**：

- uv 生命周期管理能否在 Corpit 中可靠落地？
- Go → uv → Python 脚本 → 结构化结果的完整链路能否跑通？
- 预置脚本白名单机制能否在安全性和可扩展性之间取得平衡？
- 这套机制能否被 Sandbox 权限系统纳管（即使当前 Evaluate 未接入执行路径）？

一旦机制验证通过，OCR/Search/PDF 等具体能力可以作为**独立 DSN** 在这套桥接基础上叠加。

### 1.4 管理面需求（第二轮追加）

上述 §1.1-1.3 是 Agent 执行面（MCP 工具 + PEP 723 临时环境）。Corp 操作员还需要一个管理面：

1. **uv 路径配置**：前端设置页能显式指定 uv 二进制路径，或一键自动探测系统已安装的 uv（PATH 上的 uv）。
2. **持久 Python 环境管理**：前端能管理「corpit 专用 uv 环境」的 Python 包（list / install / uninstall），作为未来脚本执行的持久环境基础。

管理面与执行面解耦：管理面 API 属操作员权限域，不暴露给 Agent MCP 工具，不破坏 §6.1「禁止任意代码执行」红线。

---

## 2. 非目标（明确排除）

| # | 排除项 | 理由 |
|---|---|---|
| N1 | OCR/Web Search/Screenshot/PDF 具体能力实现 | 本期只跑通桥接链路，具体能力是后续独立 DSN |
| N2 | Python 独立 MCP Server 常驻进程架构 | 先验证最简"一次性 shell out"模式，子进程分离留作演进 |
| N3 | Chrome/Chromium 或任何浏览器相关内容 | 与本设计无关（若需要 screenshot 能力，另起 DSN） |
| N4 | uv 自动升级机制 | 只做首次安装 + pin 固定版本，升级是运维演进问题 |
| N5 | 将 uv 打包进 Corpit 编译产物 | uv 本身 ~30MB，违背"单一 Go 二进制分发"原则；保持运行时懒下载 |
| N6 | 脚本消费持久环境 | 本期 `corpit_run_python_script` 仍走 PEP 723 临时环境。持久环境本期只做管理面 CRUD，脚本如何消费持久环境作为 future 扩展点（§10） |
| N7 | 持久环境导出/导入（requirements.txt 导入导出） | 本期不做环境快照，未来可加 `uv pip freeze > requirements.txt` 导出 |
| N8 | 多 Python 版本切换 | uv venv 默认用最新可用 Python，本期不暴露版本选择 UI |

---

## 3. 目标（SMART）

| # | 目标 | 验收方式 |
|---|---|---|
| G1 | Corpit 启动时检测 `~/.corpit/bin/uv`，若不存在则根据平台/架构下载 0.11.28 release asset，校验 SHA256 checksum，解压并 chmod+x | 单测：mock HTTP 返回 asset + checksum，验证下载、校验、解压、权限设置流程 |
| G2 | 新增 MCP 工具 `corpit_run_python_script`，接受 `{script_name: string, args?: object}`，限定 `script_name` 必须在 `internal/mcp/pyscripts/` 白名单内 | 单测：传非白名单 script_name → 返回错误；传白名单 script_name → 调用 uv run |
| G3 | 工具执行 `uv run --script internal/mcp/pyscripts/{script_name}.py {json_args}`，返回 `{stdout: string, stderr: string, exit_code: int, result?: object}` | 集成测：执行预置脚本 fetch_url_text.py，验证 stdout 解析、JSON 结果反序列化、错误处理 |
| G4 | 内置验证脚本 `fetch_url_text.py`（PEP 723 依赖 httpx），输入 `{url: string}`，输出 `{content: string, status_code: int}` | 手动测：`uv run fetch_url_text.py --url https://example.com` 返回 HTML 纯文本 |
| G5 | 新增 Skill 文件模板 `skills/python-bridge.md`，说明工具使用场景、限制、预置脚本列表 | code review 确认 skill 文件存在且描述清晰 |
| G6 | 在 DSN_26 的绝对禁区/工作成果级危险分类体系中，明确 `corpit_run_python_script` 的风险等级 + 未来 Evaluate 接入时的纳管钩子 | DSN 文档 §7 明确分类，§9 给出 future-proof 设计 |
| G7 | 前端设置页新增分项组件 `PythonBridgeSettings.vue`，提供三块 UI：(a) uv 路径配置（显式输入 + 自动探测切换 + 展示探测到的系统 uv 及版本）、(b) corp 选择器 + 持久环境状态（存在/不存在 + 创建按钮）、(c) 包列表（搜索过滤 + 安装/卸载操作） | 手动测：设置页能看到新分项，能配置 uv 路径，能看到系统 uv 版本，能为选定 corp 创建环境并装卸包 |
| G8 | 后端 REST API 支撑管理面：GET uv 探测/配置、PUT uv 路径配置、POST uv 探测、POST 创建持久环境、GET 环境状态、GET 包列表、POST 安装包、DELETE 卸载包 | 单测 + 手动测：API 路由可达，DTO 契约正确，pip 操作成功/失败路径均覆盖 |
| G9 | UvManager 扩展：三档路径解析（显式 > OS 探测 > Corpit 自下载）、OS 探测（exec.LookPath + uv --version）、持久环境生命周期（创建/存在检查）、uv pip 子命令封装（shell out + stdout 解析为结构化 JSON） | 单测：mock exec.Command 覆盖路径解析三档、pip list 输出解析、install/uninstall exit code 处理 |

---

## 4. 架构设计

### 4.1 整体架构图

```mermaid
sequenceDiagram
    participant Agent as Agent (Claude)
    participant MCP as MCP Tool Handler
    participant UVM as UvManager
    participant Sandbox as SandboxEnforcer
    participant FS as File System

    Agent->>MCP: corpit_run_python_script({script_name: "fetch_url_text", args: {...}})
    MCP->>Sandbox: PreToolUse hook (if enabled)
    Sandbox-->>MCP: Allow/Deny/Audit
    
    alt Denied by Sandbox
        MCP-->>Agent: Error: operation denied
    else Allowed
        MCP->>UVM: GetOrInstallUv()
        UVM->>FS: Check ~/.corpit/bin/uv exists?
        
        alt uv not found
            UVM->>UVM: detectPlatform() → asset_name
            UVM->>HTTP: Download uv-{version}-{platform}.tar.gz
            UVM->>HTTP: Download .sha256 checksum
            UVM->>UVM: Verify checksum
            UVM->>FS: Extract to ~/.corpit/bin/uv
            UVM->>FS: chmod +x uv
        end
        
        UVM-->>MCP: uv binary path
        
        MCP->>MCP: Validate script_name in whitelist
        MCP->>MCP: Serialize args to JSON
        MCP->>UVM: RunScript(script_name, json_args)
        
        UVM->>FS: uv run --script pyscripts/{script_name}.py {json_args}
        Note over FS: uv reads PEP 723 metadata,<br/>auto-installs dependencies,<br/>executes Python script
        
        FS-->>UVM: stdout + stderr + exit_code
        UVM->>UVM: Parse JSON from stdout
        UVM-->>MCP: {stdout, stderr, exit_code, result}
        MCP-->>Agent: Tool result
    end
```

**管理面架构图（第二轮追加）**：

```mermaid
graph LR
    subgraph "管理面 (Corp 操作员)"
        UI["前端设置页<br/>PythonBridgeSettings.vue"]
        API["REST API<br/>/api/v1/settings/uv<br/>/api/v1/corps/:id/python-env"]
    end

    subgraph "执行面 (Agent)"
        MCP["MCP 工具<br/>corpit_run_python_script"]
    end

    subgraph "共享基础设施"
        UVM["UvManager<br/>internal/uvbridge/uv_manager.go"]
        APPDB["全局 DB<br/>app_settings 表"]
        CORPFS["Corp 文件系统<br/>~/.corpit/corps/{corp}/uv-env/"]
    end

    UI -->|HTTP| API
    API -->|调用| UVM
    API -->|读写 uv 路径| APPDB
    UVM -->|uv venv / uv pip| CORPFS
    MCP -->|uv run --script| UVM
```

**关键设计原则**：管理面（REST API）与执行面（MCP 工具）共享 `UvManager` 作为底层 uv 操作抽象，但管理面 API 不暴露给 Agent、不经过 Sandbox 权限路径。

### 4.2 核心组件

#### 4.2.1 UvManager（新增）

路径：`internal/uvbridge/uv_manager.go`（第四轮偏离 1：从原设计的 `internal/mcp/uv_manager.go` 移到独立包 `internal/uvbridge`，避免 `internal/mcp` ↔ `internal/engine` 的 import cycle——`internal/mcp` 已依赖 `internal/engine`，engine 不能反向依赖 mcp。详见头部第四轮修订说明偏离 1）

```go
package uvbridge

import (
    "context"
    "crypto/sha256"
    "encoding/hex"
    "fmt"
    "io"
    "net/http"
    "os"
    "os/exec"
    "path/filepath"
    "runtime"
)

const (
    uvVersion      = "0.11.28"  // Pin 固定版本（Lead 已核实为 2026-07-08 时点的 uv 最新稳定版）
    uvBaseURL      = "https://github.com/astral-sh/uv/releases/download"
    uvBinaryName   = "uv"
)

type UvManager struct {
    binDir      string  // ~/.corpit/bin
    uvPath      string  // ~/.corpit/bin/uv
    httpClient  *http.Client
}

func NewUvManager() *UvManager {
    homeDir, _ := os.UserHomeDir()
    binDir := filepath.Join(homeDir, ".corpit", "bin")
    return &UvManager{
        binDir:     binDir,
        uvPath:     filepath.Join(binDir, uvBinaryName),
        httpClient: &http.Client{Timeout: 5 * time.Minute},
    }
}

// GetOrInstallUv 确保 uv 可用，首次需要时下载
func (um *UvManager) GetOrInstallUv(ctx context.Context) (string, error) {
    if _, err := os.Stat(um.uvPath); err == nil {
        return um.uvPath, nil  // Already installed
    }
    
    return um.installUv(ctx)
}

// installUv 下载、校验、解压、安装 uv
func (um *UvManager) installUv(ctx context.Context) (string, error) {
    assetName, err := um.detectPlatformAsset()
    if err != nil {
        return "", fmt.Errorf("unsupported platform: %w", err)
    }
    
    // 注意：uv 的 release tag 不带 "v" 前缀（不同于很多 Rust 项目的惯例），
    // 已经过 Lead 核实：https://github.com/astral-sh/uv/releases/tag/0.11.28
    downloadURL := fmt.Sprintf("%s/%s/%s", uvBaseURL, uvVersion, assetName)
    checksumURL := downloadURL + ".sha256"
    
    // 1. 下载 asset
    assetPath := filepath.Join(um.binDir, assetName)
    if err := um.downloadFile(ctx, downloadURL, assetPath); err != nil {
        return "", fmt.Errorf("download uv failed: %w (hint: check network or configure proxy)", err)
    }
    
    // 2. 下载并校验 checksum
    expectedChecksum, err := um.downloadChecksum(ctx, checksumURL)
    if err != nil {
        return "", fmt.Errorf("download checksum failed: %w", err)
    }
    
    if err := um.verifyChecksum(assetPath, expectedChecksum); err != nil {
        os.Remove(assetPath)
        return "", fmt.Errorf("checksum verification failed: %w", err)
    }
    
    // 3. 解压（tar.gz 或 zip）
    if err := um.extractArchive(assetPath); err != nil {
        os.Remove(assetPath)
        return "", fmt.Errorf("extract failed: %w", err)
    }
    
    // 4. chmod +x (Unix-like)
    if runtime.GOOS != "windows" {
        if err := os.Chmod(um.uvPath, 0755); err != nil {
            return "", fmt.Errorf("chmod failed: %w", err)
        }
    }
    
    os.Remove(assetPath)  // Cleanup downloaded archive
    return um.uvPath, nil
}

// detectPlatformAsset 根据 GOOS/GOARCH 返回 release asset 名称
func (um *UvManager) detectPlatformAsset() (string, error) {
    var target string
    switch runtime.GOOS {
    case "darwin":
        if runtime.GOARCH == "arm64" {
            target = "aarch64-apple-darwin"
        } else {
            target = "x86_64-apple-darwin"
        }
    case "linux":
        if runtime.GOARCH == "arm64" {
            target = "aarch64-unknown-linux-gnu"
        } else {
            target = "x86_64-unknown-linux-gnu"
        }
    case "windows":
        if runtime.GOARCH == "arm64" {
            target = "aarch64-pc-windows-msvc"
        } else {
            target = "x86_64-pc-windows-msvc"
        }
        return fmt.Sprintf("uv-%s.zip", target), nil
    default:
        return "", fmt.Errorf("unsupported OS: %s", runtime.GOOS)
    }
    return fmt.Sprintf("uv-%s.tar.gz", target), nil
}

// RunScript 执行预置 Python 脚本
func (um *UvManager) RunScript(ctx context.Context, scriptName string, argsJSON string) (*ScriptResult, error) {
    uvPath, err := um.GetOrInstallUv(ctx)
    if err != nil {
        return nil, err
    }
    
    scriptPath := filepath.Join("internal", "mcp", "pyscripts", scriptName+".py")
    if _, err := os.Stat(scriptPath); err != nil {
        return nil, fmt.Errorf("script not found: %s", scriptName)
    }
    
    // uv run --script <path> -- --json-args '<json>'
    cmd := exec.CommandContext(ctx, uvPath, "run", scriptPath, "--json-args", argsJSON)
    
    var stdout, stderr bytes.Buffer
    cmd.Stdout = &stdout
    cmd.Stderr = &stderr
    
    err = cmd.Run()
    exitCode := 0
    if exitErr, ok := err.(*exec.ExitError); ok {
        exitCode = exitErr.ExitCode()
    }
    
    result := &ScriptResult{
        Stdout:   stdout.String(),
        Stderr:   stderr.String(),
        ExitCode: exitCode,
    }
    
    // 尝试从 stdout 解析 JSON 结果（脚本约定输出结构化 JSON）
    if exitCode == 0 && stdout.Len() > 0 {
        var parsed map[string]any
        if json.Unmarshal(stdout.Bytes(), &parsed) == nil {
            result.Result = parsed
        }
    }
    
    return result, nil
}

type ScriptResult struct {
    Stdout   string         `json:"stdout"`
    Stderr   string         `json:"stderr"`
    ExitCode int            `json:"exit_code"`
    Result   map[string]any `json:"result,omitempty"`  // 解析后的 JSON 输出
}

// 辅助函数：downloadFile, downloadChecksum, verifyChecksum, extractArchive
// （实现略，标准 HTTP download + crypto/sha256 + archive/tar|zip）
```

**关键点**：
- `GetOrInstallUv` 幂等：多次调用只下载一次。
- 下载失败时给出人类可读的网络诊断提示（hint: check network or configure proxy）。
- Pin `uvVersion = "0.11.28"`（本期不做动态升级，运维成熟后可演进；升级前必须重新核实该版本 release 是否仍在，因为 uv 无 LTS 承诺）。
- **第二轮修订**：`RunScript` 中的 uv 路径获取应升级为调用 `ResolveUvBinary`（§4.4 三档解析），`GetOrInstallUv` 保留为第三档 fallback 实现。此修订向后兼容——`GetOrInstallUv` 签名不变，`ResolveUvBinary` 内部在第一档/第二档未命中时调用它。

#### 4.2.2 MCP 工具注册（新增）

路径：`internal/mcp/tools_python.go`

```go
package mcp

import (
    "context"
    "encoding/json"
    "fmt"
)

var scriptWhitelist = map[string]bool{
    "fetch_url_text": true,
    // 未来新增预置脚本在此注册
}

func (s *Server) registerPythonTools() {
    s.tools.Register(ToolSchema{
        Name:        "corpit_run_python_script",
        Description: "Execute a pre-registered Python script with uv runtime. Only whitelisted scripts are allowed.",
        InputSchema: map[string]any{
            "type": "object",
            "properties": map[string]any{
                "script_name": map[string]any{
                    "type":        "string",
                    "description": "Name of the pre-registered script (without .py extension)",
                    "enum":        getScriptWhitelistEnum(),
                },
                "args": map[string]any{
                    "type":        "object",
                    "description": "Arguments to pass to the script as JSON",
                },
            },
            "required": []string{"script_name"],
        },
    }, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
        scriptName, _ := args["script_name"].(string)
        if scriptName == "" {
            return nil, fmt.Errorf("script_name is required")
        }
        
        // 安全边界：只允许白名单内的脚本
        if !scriptWhitelist[scriptName] {
            return nil, fmt.Errorf("script not whitelisted: %s", scriptName)
        }
        
        scriptArgs := args["args"]
        if scriptArgs == nil {
            scriptArgs = map[string]any{}
        }
        
        argsJSON, err := json.Marshal(scriptArgs)
        if err != nil {
            return nil, fmt.Errorf("invalid args: %w", err)
        }

        // 第四轮偏离 1+2 连带更新：UvManager 已移到 internal/uvbridge 包；
        // 执行面不再 NewUvManager()，而是复用 Engine 持有的共享单例
        // s.engine.UvManager（类型 engine.UvBridge 接口）。这与 §4.4.5 的
        // 共享单例约束一致——pipOpsMu 是实例字段，per-corp 锁要求全局唯一实例。
        result, err := s.engine.UvManager.RunScript(ctx, scriptName, string(argsJSON))
        if err != nil {
            return nil, fmt.Errorf("script execution failed: %w", err)
        }
        
        return result, nil
    })
}

func getScriptWhitelistEnum() []string {
    keys := make([]string, 0, len(scriptWhitelist))
    for k := range scriptWhitelist {
        keys = append(keys, k)
    }
    return keys
}
```

**关键点**：
- **白名单机制**：`scriptWhitelist` 是 Go 代码级别的硬编码白名单，新增脚本必须修改 Go 代码重新编译，防止 Agent 通过参数注入执行任意脚本。
- **enum 约束**：MCP schema 的 `script_name` 字段声明 `enum` 为白名单列表，让 LLM 知道哪些脚本可用。
- **参数序列化**：args 对象序列化为 JSON 字符串传递给 Python 脚本（脚本通过 `--json-args` 解析）。

#### 4.2.3 验证脚本：fetch_url_text.py

路径：`internal/mcp/pyscripts/fetch_url_text.py`

```python
#!/usr/bin/env python3
# /// script
# requires-python = ">=3.10"
# dependencies = [
#     "httpx",
# ]
# ///
"""
Fetch URL content and return plain text.

Usage:
    uv run fetch_url_text.py --json-args '{"url": "https://example.com"}'

Output (JSON to stdout):
    {"content": "...", "status_code": 200, "error": null}
"""

import argparse
import json
import sys
import httpx


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--json-args", required=True, help="JSON-encoded arguments")
    args = parser.parse_args()
    
    try:
        params = json.loads(args.json_args)
        url = params.get("url")
        if not url:
            raise ValueError("url is required in args")
        
        # Fetch URL with httpx (handles redirects, timeouts)
        response = httpx.get(url, timeout=30.0, follow_redirects=True)
        
        # Extract plain text (simplified: just .text, could use beautifulsoup for HTML stripping)
        content = response.text
        
        result = {
            "content": content,
            "status_code": response.status_code,
            "error": None,
        }
        
        # Output JSON to stdout
        print(json.dumps(result, ensure_ascii=False))
        sys.exit(0)
        
    except Exception as e:
        result = {
            "content": None,
            "status_code": None,
            "error": str(e),
        }
        print(json.dumps(result, ensure_ascii=False))
        sys.exit(1)


if __name__ == "__main__":
    main()
```

**关键点**：
- **PEP 723 头部**：`# /// script` 块声明 Python 版本 + 依赖 `httpx`，uv 自动安装。
- **输入/输出约定**：通过 `--json-args` 接收 JSON 参数，输出结构化 JSON 到 stdout（`{"content", "status_code", "error"}`）。
- **超时控制**：`timeout=30.0`（Go 侧也应设置 context timeout，双层防护）。
- **错误处理**：异常捕获后输出 `{"error": "..."}` 并 `exit(1)`，不会抛未捕获异常导致 uv 崩溃。

### 4.3 新增路径约定

在 `internal/config/paths.go` 新增：

```go
// BinDir returns the directory for Corpit-managed binaries (~/.corpit/bin).
// Used for runtime-downloaded tools like uv.
func BinDir() string {
    return filepath.Join(HomeDir(), "bin")
}

// UvPath returns the full path to the uv binary (~/.corpit/bin/uv).
func UvPath() string {
    binName := "uv"
    if runtime.GOOS == "windows" {
        binName = "uv.exe"
    }
    return filepath.Join(BinDir(), binName)
}

// PyscriptsDir returns the directory for pre-registered Python scripts
// (internal/mcp/pyscripts, relative to project root during development,
// or embedded in binary in production via go:embed).
func PyscriptsDir() string {
    // 开发期：返回相对路径 internal/mcp/pyscripts
    // 生产期：可通过 go:embed 嵌入或保持相对路径（取决于部署策略）
    return filepath.Join("internal", "mcp", "pyscripts")
}

// CorpUvEnvDir returns the uv-managed persistent Python environment directory
// for a specific corp (~/.corpit/corps/{corpName}/uv-env/).
//
// This directory hosts a uv-created virtual environment that the Corp operator
// can manage (install/uninstall packages) via the management API. It follows
// the DSN_15 per-corp isolation principle: each corp gets its own isolated
// package set, and deleting a corp cleans up its environment.
func CorpUvEnvDir(corpName string) string {
    return filepath.Join(CorpDir(corpName), "uv-env")
}

// CorpUvEnvPython returns the path to the Python interpreter inside the corp's
// persistent uv environment. Used as the --python argument for uv pip commands.
//
// Layout differs by OS:
//   Unix-like:  {env}/bin/python
//   Windows:    {env}\Scripts\python.exe
func CorpUvEnvPython(corpName string) string {
    if runtime.GOOS == "windows" {
        return filepath.Join(CorpUvEnvDir(corpName), "Scripts", "python.exe")
    }
    return filepath.Join(CorpUvEnvDir(corpName), "bin", "python")
}
```

### 4.4 UvManager 扩展（第二轮追加）

**设计目标 G9**：UvManager 从"只管 Agent 执行面的 uv run"扩展为"同时服务管理面的路径解析 + 持久环境 + pip 操作"。

#### 4.4.1 三档路径解析

```go
// UvBinaryResolution holds the result of uv binary path resolution.
// Returned by ResolveUvBinary for both management API display and
// internal pip/venv operations.
type UvBinaryResolution struct {
    Source       string            `json:"source"`          // "explicit" | "system" | "corpit-managed" | "not-found"
    Path         string            `json:"path"`            // resolved binary path (empty if not-found)
    Version      string            `json:"version"`         // `uv --version` output (empty if not-found)
    ExplicitPath string            `json:"explicit_path"`   // user-configured path from app_settings (may be empty)
    SystemUv     *SystemUvDetection `json:"system_uv"`      // OS detection result (always populated for display)
}

// SystemUvDetection is the result of searching for uv on the system PATH.
type SystemUvDetection struct {
    Found   bool   `json:"found"`
    Path    string `json:"path,omitempty"`
    Version string `json:"version,omitempty"`
}

// ResolveUvBinary resolves the uv binary path using three-tier priority:
//   1. User-configured explicit path (from app_settings DB key "uv.binary_path")
//   2. OS-detected uv on PATH (exec.LookPath("uv"))
//   3. Corpit-managed (~/.corpit/bin/uv):
//        - allowDownload=true  → download via GetOrInstallUv if missing (used by write ops)
//        - allowDownload=false → os.Stat only, return source="not-found" if missing (read-only)
//
// allowDownload=false MUST be used by read-only operations (GetUvStatus,
// DetectSystemUv, GetPythonEnvStatus, ListPythonPackages) so that merely
// viewing the settings page never triggers a ~30MB download. Write operations
// (CreatePersistentEnv, PipInstall, PipUninstall) pass allowDownload=true.
//
// NOTE: This split only affects the MANAGEMENT API path. The Agent EXECUTION
// surface (corpit_run_python_script → UvManager.RunScript, §4.2.1) still calls
// GetOrInstallUv directly and retains download capability — do NOT change
// RunScript's behavior based on this parameter.
//
// explicitPath is read by the caller from app_settings and passed in,
// keeping UvManager decoupled from the settings repository.
func (um *UvManager) ResolveUvBinary(ctx context.Context, explicitPath string, allowDownload bool) (*UvBinaryResolution, error) {
    // Always detect system uv for display purposes (even if explicit takes priority)
    sysUv := um.DetectSystemUv()

    // Tier 1: Explicit user configuration
    if explicitPath != "" {
        if info, err := os.Stat(explicitPath); err == nil && !info.IsDir() {
            version := um.getUvVersion(ctx, explicitPath)
            return &UvBinaryResolution{
                Source:       "explicit",
                Path:         explicitPath,
                Version:      version,
                ExplicitPath: explicitPath,
                SystemUv:     sysUv,
            }, nil
        }
        // Explicit path set but invalid — fall through to other tiers
    }

    // Tier 2: System uv on PATH
    if sysUv.Found {
        return &UvBinaryResolution{
            Source:       "system",
            Path:         sysUv.Path,
            Version:      sysUv.Version,
            ExplicitPath: explicitPath,
            SystemUv:     sysUv,
        }, nil
    }

    // Tier 3: Corpit-managed (~/.corpit/bin/uv)
    // Read-only path: only os.Stat, NEVER download.
    if !allowDownload {
        if info, err := os.Stat(um.uvPath); err == nil && !info.IsDir() {
            version := um.getUvVersion(ctx, um.uvPath)
            return &UvBinaryResolution{
                Source:       "corpit-managed",
                Path:         um.uvPath,
                Version:      version,
                ExplicitPath: explicitPath,
                SystemUv:     sysUv,
            }, nil
        }
        return &UvBinaryResolution{
            Source:       "not-found",
            ExplicitPath: explicitPath,
            SystemUv:     sysUv,
        }, nil // not-found is NOT an error for read-only resolution
    }
    // Write path: download if missing
    corpitPath, err := um.GetOrInstallUv(ctx)
    if err == nil {
        version := um.getUvVersion(ctx, corpitPath)
        return &UvBinaryResolution{
            Source:       "corpit-managed",
            Path:         corpitPath,
            Version:      version,
            ExplicitPath: explicitPath,
            SystemUv:     sysUv,
        }, nil
    }

    // Not found anywhere
    return &UvBinaryResolution{
        Source:       "not-found",
        ExplicitPath: explicitPath,
        SystemUv:     sysUv,
    }, fmt.Errorf("uv binary not available: %w", err)
}

// DetectSystemUv searches for uv on PATH using exec.LookPath.
// Does NOT trigger any download. Safe to call repeatedly.
func (um *UvManager) DetectSystemUv() *SystemUvDetection {
    path, err := exec.LookPath("uv")
    if err != nil {
        return &SystemUvDetection{Found: false}
    }
    // Best-effort version check; if it fails, still report found
    version := um.getUvVersion(context.Background(), path)
    return &SystemUvDetection{
        Found:   true,
        Path:    path,
        Version: version,
    }
}

// getUvVersion runs `uv --version` and returns the trimmed output.
// Returns empty string on any error (non-fatal).
func (um *UvManager) getUvVersion(ctx context.Context, uvPath string) string {
    cmd := exec.CommandContext(ctx, uvPath, "--version")
    output, err := cmd.Output()
    if err != nil {
        return ""
    }
    return strings.TrimSpace(string(output))
}
```

#### 4.4.2 持久环境生命周期

```go
// CreatePersistentEnv creates a uv virtual environment at the corp's uv-env path.
// Equivalent to: uv venv ~/.corpit/corps/{corp}/uv-env/
//
// uv automatically downloads a compatible Python runtime if none is available
// locally (uv manages its own Python downloads in its cache).
func (um *UvManager) CreatePersistentEnv(ctx context.Context, uvPath, corpName string) error {
    envDir := config.CorpUvEnvDir(corpName)
    // Ensure parent dir exists
    if err := os.MkdirAll(filepath.Dir(envDir), 0o755); err != nil {
        return fmt.Errorf("create env parent dir: %w", err)
    }

    cmd := exec.CommandContext(ctx, uvPath, "venv", envDir)
    output, err := cmd.CombinedOutput()
    if err != nil {
        return fmt.Errorf("uv venv failed: %w\n%s", err, string(output))
    }
    return nil
}

// PersistentEnvExists checks if the corp's persistent environment has been created.
func (um *UvManager) PersistentEnvExists(corpName string) bool {
    pythonPath := config.CorpUvEnvPython(corpName)
    _, err := os.Stat(pythonPath)
    return err == nil
}
```

#### 4.4.3 uv pip 子命令封装

```go
// PipPackage represents an installed Python package in the persistent environment.
type PipPackage struct {
    Name    string `json:"name"`
    Version string `json:"version"`
}

// PipList lists installed packages in the corp's persistent environment.
// Runs: uv pip list --python {env_python} --format columns
// Parses the two-column (Package, Version) table output.
func (um *UvManager) PipList(ctx context.Context, uvPath, corpName string) ([]PipPackage, error) {
    if !um.PersistentEnvExists(corpName) {
        return nil, ErrEnvNotInitialized
    }

    pythonPath := config.CorpUvEnvPython(corpName)
    cmd := exec.CommandContext(ctx, uvPath, "pip", "list", "--python", pythonPath)
    output, err := cmd.Output()
    if err != nil {
        return nil, fmt.Errorf("uv pip list failed: %w", err)
    }
    return parsePipList(string(output)), nil
}

// parsePipList parses uv pip list table output into structured PipPackage slice.
// Input format:
//   Package         Version
//   --------------- -------
//   httpx           0.27.0
//   ...
func parsePipList(stdout string) []PipPackage {
    lines := strings.Split(strings.TrimSpace(stdout), "\n")
    var packages []PipPackage
    for _, line := range lines {
        fields := strings.Fields(line)
        if len(fields) < 2 {
            continue
        }
        // Skip header line "Package Version"
        if strings.EqualFold(fields[0], "Package") {
            continue
        }
        // Skip separator line like "--------------- -------" (uv 0.11.28 output)
        if strings.HasPrefix(fields[0], "-") {
            continue
        }
        packages = append(packages, PipPackage{
            Name:    fields[0],
            Version: fields[1],
        })
    }
    return packages
}

// PipInstall installs one or more packages into the corp's persistent environment.
// Runs: uv pip install {packages...} --python {env_python}
//
// Uses exit code for success/failure determination. stderr is captured for
// error messages. The caller should acquire the per-corp lock before calling
// to serialize concurrent writes to the same venv.
func (um *UvManager) PipInstall(ctx context.Context, uvPath, corpName string, packages []string) error {
    if !um.PersistentEnvExists(corpName) {
        return ErrEnvNotInitialized
    }
    if len(packages) == 0 {
        return fmt.Errorf("no packages specified")
    }

    pythonPath := config.CorpUvEnvPython(corpName)
    args := append([]string{"pip", "install"}, packages...)
    args = append(args, "--python", pythonPath)

    cmd := exec.CommandContext(ctx, uvPath, args...)
    var stderr bytes.Buffer
    cmd.Stderr = &stderr
    if err := cmd.Run(); err != nil {
        return fmt.Errorf("uv pip install failed: %w\n%s", err, stderr.String())
    }
    return nil
}

// PipUninstall removes a package from the corp's persistent environment.
// Runs: uv pip uninstall {package} --python {env_python}
func (um *UvManager) PipUninstall(ctx context.Context, uvPath, corpName, packageName string) error {
    if !um.PersistentEnvExists(corpName) {
        return ErrEnvNotInitialized
    }

    pythonPath := config.CorpUvEnvPython(corpName)
    cmd := exec.CommandContext(ctx, uvPath, "pip", "uninstall", packageName, "--python", pythonPath)
    var stderr bytes.Buffer
    cmd.Stderr = &stderr
    if err := cmd.Run(); err != nil {
        return fmt.Errorf("uv pip uninstall failed: %w\n%s", err, stderr.String())
    }
    return nil
}
```

#### 4.4.4 并发串行化

> **重要**：`pipOpsMu` 是 UvManager 的实例字段，**锁只在同一个 UvManager 实例上才生效**。
> 因此 UvManager 必须是进程级共享单例（见 §4.4.5 Engine 接线），handler 禁止每请求
> `uvbridge.NewUvManager()`——否则每个请求持有独立的 sync.Map，per-corp 互斥锁完全失效，
> 并发安装将不再串行化，可能导致 venv 损坏。

```go
// Per-corp mutex to serialize pip install/uninstall operations.
// Multiple concurrent installs to the same venv can corrupt the environment;
// reads (PipList) are safe to run concurrently with other reads.
//
// Implementation: sync.Map lazily creates one *sync.Mutex per corpName.
type UvManager struct {
    // ... existing fields ...
    pipOpsMu sync.Map // corpName (string) -> *sync.Mutex
}

// CorpLock acquires the per-corp mutex and returns an unlock function.
// Exported because handler (internal/api) calls it across packages.
// MUST be called on the shared UvManager singleton (h.eng.UvManager),
// never on a per-request NewUvManager() instance — see note above.
func (um *UvManager) CorpLock(corpName string) func() {
    actual, _ := um.pipOpsMu.LoadOrStore(corpName, &sync.Mutex{})
    mu := actual.(*sync.Mutex)
    mu.Lock()
    return func() { mu.Unlock() }
}
```

Handler 层在调用 `PipInstall`/`PipUninstall` 前获取锁（必须用共享单例）：

```go
unlock := h.eng.UvManager.CorpLock(corpName)  // NOT uvbridge.NewUvManager()
defer unlock()
return h.eng.UvManager.PipInstall(ctx, uvPath, corpName, packages)
```

#### 4.4.5 构造函数修订与 Engine 接线（共享单例）

```go
// NewUvManager creates a UvManager. The resolver is optional — when nil,
// ResolveUvBinary skips tier-1 (explicit) and goes straight to system detection.
func NewUvManager() *UvManager {
    homeDir, _ := os.UserHomeDir()
    binDir := filepath.Join(homeDir, ".corpit", "bin")
    return &UvManager{
        binDir:     binDir,
        uvPath:     filepath.Join(binDir, uvBinaryName),
        httpClient: &http.Client{Timeout: 5 * time.Minute},
    }
}
```

**设计说明**：`NewUvManager()` 签名保持不变（无参构造），`ResolveUvBinary` 的 explicitPath 参数由调用方（handler）从 `app_settings` 读取后传入。这样 UvManager 不依赖 DB repository，保持包内自洽。

**Engine 接线（共享单例，第三轮微调补充；第四轮偏离 1+2 实施回写）**：

UvManager 必须作为进程级共享单例由 Engine 持有，原因：`pipOpsMu sync.Map`（§4.4.4）是实例字段，锁只在同一实例上才生效。`NewUvManager()` 只在 `NewEngine` 中调用一次，所有 handler 通过 `h.eng.UvManager` 访问，禁止在 handler 内 `uvbridge.NewUvManager()`。

> **第四轮偏离 1（包路径）**：UvManager 落地在 `internal/uvbridge/uv_manager.go`（不是原写的 `internal/mcp/uv_manager.go`），原因是 `internal/mcp` 已依赖 `internal/engine`，反向依赖会触发 Go import cycle。`internal/engine` 与 `internal/mcp` 都单向 import `internal/uvbridge`。
>
> **第四轮偏离 2（字段类型用接口）**：`Engine.UvManager` 字段类型**不是**具体 `*uvbridge.UvManager`，而是定义在 `internal/engine` 包内的接口 `engine.UvBridge`（10 个方法）。理由：handler 层（`internal/api/handlers`）单元测试需要注入 stub mock，避免真实 `uv venv/pip` 子进程操作。`*uvbridge.UvManager` 隐式实现该接口；`NewEngine` 仍赋具体单例。这不违背「共享单例」约束——实例仍是 Engine 持有的全局唯一对象、handler 不 New、`pipOpsMu` 仍是实例字段；接口化只解耦了编译期类型，未改变运行期单例语义。

```go
// internal/engine/engine.go

// UvBridge is the subset of uv operations exposed by uvbridge.UvManager.
// Declared in the engine package (rather than importing the concrete
// *uvbridge.UvManager) so handler-layer tests can inject a stub instead of
// running real uv venv / pip commands. The production NewEngine assigns the
// concrete uvbridge.UvManager, which satisfies this interface implicitly.
//
// Method semantics mirror uvbridge.UvManager exactly — see uv_manager.go
// for per-method docs.
type UvBridge interface {
    GetOrInstallUv(ctx context.Context) (string, error)
    RunScript(ctx context.Context, scriptName, argsJSON string) (*uvbridge.ScriptResult, error)
    ResolveUvBinary(ctx context.Context, explicitPath string, allowDownload bool) (*uvbridge.UvBinaryResolution, error)
    DetectSystemUv() *uvbridge.SystemUvDetection
    CreatePersistentEnv(ctx context.Context, uvPath, corpName string) error
    PersistentEnvExists(corpName string) bool
    PipList(ctx context.Context, uvPath, corpName string) ([]uvbridge.PipPackage, error)
    PipInstall(ctx context.Context, uvPath, corpName string, packages []string) error
    PipUninstall(ctx context.Context, uvPath, corpName, packageName string) error
    CorpLock(corpName string) func()
}

type Engine struct {
    // ... existing fields ...
    AppSettingsRepo *repository.AppSettingsRepo
    UvManager       UvBridge // 共享单例，进程级唯一；字段类型为 engine.UvBridge 接口
                              // （*uvbridge.UvManager 隐式实现；NewEngine 赋具体单例）
}

func NewEngine(/* ... */) *Engine {
    eng := &Engine{/* ... */}
    // Initialize UvManager once; reuse across all requests.
    // 赋具体 *uvbridge.UvManager 单例（满足 UvBridge 接口）
    eng.UvManager = uvbridge.NewUvManager()
    // ... rest of init ...
    return eng
}
```

handler 通过 `h.eng.UvManager` 调用所有 uv 管理面方法（ResolveUvBinary、CorpLock、PipList/PipInstall/PipUninstall、CreatePersistentEnv 等），**禁止在 handler 内 `uvbridge.NewUvManager()`**。handler 测试中可注入实现 `engine.UvBridge` 的 stub（替代真实 uv 子进程操作）。注：Agent 执行面（`tools_python.go` 的 `RunScript`，§4.2.2）是第一轮已审计通过的内容，其 `NewUvManager()` 不涉及 `pipOpsMu` 锁，本次不做修改——但未来 engineer 在实施时若已接入 `h.eng.UvManager`，可在执行面复用同一单例，以减少重复初始化。

### 4.5 持久 Python 环境与包管理（第二轮追加）

#### 4.5.1 per-corp vs 全局：利弊论证与结论

| 维度 | per-corp（`~/.corpit/corps/{corp}/uv-env/`） | 全局（`~/.corpit/uv-env/`） |
|---|---|---|
| 隔离性 | 各 corp 包集互不干扰，遵循 DSN_15 隔离精神 | 不同 corp 需要冲突版本时无法共存（如 corp A 要 torch 1.x，corp B 要 2.x） |
| 磁盘开销 | 每个 venv 独立，但 uv 的 Python 解释器下载缓存在 `~/.cache/uv/` 共享，实际增量只是 site-packages | 单份，最省空间 |
| 清理 | 删除 corp 目录即清理环境 | 需手动卸载包 |
| 安全隔离 | 一个 corp 安装的包不影响另一个 corp 的脚本执行面 | 包冲突可能影响所有 corp |
| 复杂度 | 需要 corpName 参数贯穿所有 pip 方法 | 方法签名更简单 |
| 用户心智 | 不同 corp 的设置页看到各自的包列表，直觉清晰 | 所有 corp 共享同一包列表，但设置页是 per-corp 选择的，语义割裂 |

**结论：per-corp**。理由：
1. 与 DSN_15 的 per-corp 数据隔离原则一致（DB、agents、workspace 都已 per-corp）。
2. 磁盘开销可控：uv venv 不复制 Python 解释器（使用符号链接到 uv 管理的共享 Python），增量仅为 site-packages。
3. 前端设置页已有 corp 选择器模式（参考 `MemorySettings.vue`），per-corp 环境与现有 UX 一致。
4. 全局环境在多 corp 场景下的包冲突问题是硬伤。

目录约定：`~/.corpit/corps/{corpName}/uv-env/`（已在 §4.3 `CorpUvEnvDir` 定义）。

#### 4.5.2 uv 路径配置的持久化载体

**uv 二进制路径是全局资产**（不随 corp 切换），而持久 Python 环境是 per-corp 资产。两者载体不同：

| 资产 | 载体 | 理由 |
|---|---|---|
| uv 二进制路径 | 全局 DB `app_settings` 表 | 全局、运行时可改、不需重启；与 `provider_configs` 同属全局 DB |
| 持久 Python 环境 | 文件系统 `~/.corpit/corps/{corp}/uv-env/` | per-corp、环境即状态（存在即已创建）、随 corp 目录清理 |

**`app_settings` 表 DDL**（全局 DB 新增迁移）：

```sql
CREATE TABLE IF NOT EXISTS app_settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
```

**Repository**（`internal/storage/repository/app_settings_repo.go`）：

```go
type AppSettingsRepo struct {
    db *sql.DB // global DB
}

func (r *AppSettingsRepo) Get(ctx context.Context, key string) (string, error) {
    var value string
    err := r.db.QueryRowContext(ctx, "SELECT value FROM app_settings WHERE key = ?", key).Scan(&value)
    if errors.Is(err, sql.ErrNoRows) {
        return "", nil // key not set → empty string (not an error)
    }
    return value, err
}

func (r *AppSettingsRepo) Set(ctx context.Context, key, value string) error {
    _, err := r.db.ExecContext(ctx,
        `INSERT INTO app_settings (key, value, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP)
         ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP`,
        key, value)
    return err
}
```

**Key 约定**：`uv.binary_path`（存储用户显式指定的 uv 二进制绝对路径，空值表示使用自动检测）。

**Engine 集成**：在 `Engine` 结构体新增 `AppSettingsRepo *repository.AppSettingsRepo`，在 `NewEngine` 中从 `globalDB` 构造。

#### 4.5.3 安装同步/异步结论

| 方案 | 优点 | 缺点 |
|---|---|---|
| **同步等待**（选定） | API 设计简单（POST → 阻塞 → 返回结果）；前端无需轮询；即时反馈 | 长请求（torch 等大包可能 60s+）；用户导航离开则请求中断但服务端继续执行 |
| 异步任务（如 reindex） | 非阻塞；可显示进度；用户可离开 | 需 job tracking + 轮询 + status endpoint，过度工程化 |

**结论：同步等待**，超时 300s。理由：
1. 大多数包安装 < 30s。
2. Fiber `WriteTimeout: 0`（SSE 已禁用写超时），长请求不受限。
3. 操作员发起操作，预期等待。
4. MVP 阶段保持简单；若后续有需求可演进为异步（同 reindex 的 job pattern）。
5. 用户导航离开时浏览器断开连接，但服务端 `exec.CommandContext` 仍会执行完成——结果丢失但不影响环境一致性（pip install 是原子操作，要么成功要么回滚）。

#### 4.5.4 前端包列表性能与 UX

- `uv pip list` 典型输出 < 100 条，无需虚拟滚动或分页。
- 提供**搜索过滤输入框**（前端 computed 属性过滤，纯客户端，无额外 API 调用）。
- 包列表按名称字母序排序。
- 安装时显示 loading spinner + 正在安装的包名。
- 安装成功后自动刷新包列表。

#### 4.5.5 超时配置

| 操作 | 超时 | 理由 |
|---|---|---|
| `PipInstall` | 300s | 大包（torch ~2GB、numpy 编译）可能数分钟 |
| `PipUninstall` | 60s | 卸载通常很快 |
| `PipList` | 30s | 纯读操作 |
| `CreatePersistentEnv` | 120s | uv venv 首次需下载 Python 运行时 |
| `ResolveUvBinary`（allowDownload=true，含下载） | 300s | 首次下载 uv 二进制 ~30MB；allowDownload=false 的只读解析无网络 IO，走常规请求超时 |

超时通过 `context.WithTimeout` 在 handler 层设置，传入 UvManager 方法。

---

## 5. Skill 文件设计

路径：`docs/skills/python-bridge.md`（项目文档区，作为参考模板）

> **第四轮偏离 5（skill 文件位置）**：原设计写 `agents/{corp}/skills/python-bridge.md`，前提是 DSN_24 Skill Registry 已实施。实际 DSN_24 未实施，现状是 DSN_6 workspace-skill 模式（手动放 agent workspace）。本期把 skill 模板内容暂存 `docs/skills/python-bridge.md`（项目文档区），文件末尾附挂载说明——操作员按 DSN_6 流程把模板内容复制到具体 agent 的 workspace 下完成挂载。未来 DSN_24 Skill Registry 实施后，可回归原路径方案。

````markdown
---
name: python-bridge
description: Python script execution capability via uv runtime
version: 1.0.0
---

# Python Bridge Skill

You have access to a Python execution bridge through the `corpit_run_python_script` MCP tool. This allows you to leverage Python ecosystem libraries without requiring the user to pre-install Python.

## How It Works

- **Runtime**: Scripts are executed via `uv` (a Rust-based Python package manager that auto-downloads Python and dependencies).
- **Isolation**: Each script runs in an isolated environment managed by uv.
- **Dependencies**: Scripts use PEP 723 inline metadata to declare dependencies, which uv installs automatically.

## Available Scripts

### fetch_url_text

Fetch content from a URL and return plain text.

**Input**:
```json
{
    "script_name": "fetch_url_text",
    "args": {
        "url": "https://example.com"
    }
}
```

**Output**:
```json
{
    "stdout": "...",
    "stderr": "...",
    "exit_code": 0,
    "result": {
        "content": "<!DOCTYPE html>...",
        "status_code": 200,
        "error": null
    }
}
```

**Use Cases**:
- Fetch documentation or API specs from a URL
- Download data files for analysis
- Verify URL accessibility

## Limitations

- **No arbitrary code execution**: You can ONLY call pre-registered scripts listed above. You cannot pass custom Python code strings.
- **Timeout**: Scripts have a 60-second execution timeout.
- **Network access**: Subject to sandbox network policies (see your permission mode).
- **Output size**: Large outputs (>1MB) may be truncated.

## Error Handling

If a script fails:
- Check `stderr` for error messages
- `exit_code != 0` indicates failure
- `result.error` may contain a user-friendly error description

## Security

- All scripts are code-reviewed and version-controlled.
- Scripts cannot access files outside the Corp workspace without explicit permission.
- Network access is governed by your Agent's sandbox policy.
````

---

## 6. 安全考量

### 6.1 核心安全边界：禁止任意代码执行

这是本设计最重要的非功能性约束：**`corpit_run_python_script` 只能运行 `scriptWhitelist` 里登记的、随 Corpit 源码一起版本控制的脚本，Agent 无法以任何方式传入自定义代码或自定义脚本路径**。具体保障：

- `scriptWhitelist` 是 Go 代码级别的硬编码 `map[string]bool`，新增脚本必须修改 Go 代码并重新编译发布，不存在运行时动态注册接口
- MCP 工具 schema 的 `script_name` 字段用 `enum` 声明（从 `scriptWhitelist` 的 key 动态生成），不是自由字符串，LLM 侧就能看到"只有这几个可选"
- Handler 对 `script_name` 做精确匹配查表，找不到直接拒绝，**不做任何字符串拼接/模板渲染来生成脚本路径**，从根本上杜绝路径穿越或脚本替换
- `args` 序列化为 JSON 字符串后作为单个 argv 元素传给 `exec.Command`（不经过 shell），脚本内部自行 `json.loads` 解析，天然避免 shell 注入；Go 侧也不应把 `args` 的字段值直接插入到被执行的命令行片段中
- 这条"只跑白名单脚本、拒绝任意代码"的红线，是未来新增 OCR/Search/PDF 等能力时必须延续的硬约束，建议写入 `.claude/rules/development-conventions.md`

### 6.2 下载来源与完整性校验

- `uv` 二进制固定从 `github.com/astral-sh/uv/releases/download/{uvVersion}/...` 官方仓库下载，不使用镜像源（除非未来专门为受限网络环境设计降级方案，且降级方案仍必须保留 checksum 校验）
- 下载后**强制**校验官方发布的 `.sha256`，校验失败必须删除已下载的临时文件并返回明确错误，绝不允许"校验失败但继续安装"这种旁路
- 不 shell out 执行官方一键安装脚本 `astral.sh/uv/install.sh`（curl\|sh 模式）。这与 DSN_26 §"绝对禁区"列出的 `curl|sh` 属于同一类被明确列为禁区的风险模式高度相关——即使这里是 Corpit 自己的运维代码而非 Agent 触发的操作，也应该主动规避这个模式，改为 Go 原生 `net/http` 下载 + 校验 + 解压，全程可控可审计，不引入"执行未经审查的远程 shell 脚本"这个供应链风险面

### 6.3 与 Sandbox 权限系统（DSN_8 / DSN_26）的关系

现状核实（2026-07-08）：`SandboxManager.Evaluate()` / `SandboxEnforcer.EvaluateTool` 目前均未在生产执行路径上生效（DSN_8 §8.7、DSN_26 现状说明）。本设计不改变这个现状，但做以下"面向未来"的适配：

1. **风险定性**：`corpit_run_python_script` 执行的是 Corpit 自己审查过的脚本（而非 Agent 生成的任意命令），行为性质更接近 DSN_8 §8.3 里的 `npm install`/`make`（Moderate），而不是 DSN_26 §"工作成果级危险"里的 `rm -rf`/`chmod`/`git push --force`那类破坏性操作——`fetch_url_text` 脚本本身只读取一个外部 URL，不做任何本地写入或破坏性操作。
2. **具体到 `fetch_url_text`**：它请求的是 Agent 可控的任意 URL，通常指向沙箱信任区域之外的公网资源，在 DSN_26 `open` 档的语义下应归类为"**越界读**"——按 DSN_26 现有设计，`open` 档下"越界读降级为审计"（允许执行但记录审计事件），而不是需要用户交互式确认的"越界写/执行"。这是一个比较友好的风险定位，但**结论应视为初步判断，实际接入时仍需 designer/qa 复核**。
3. **纳管钩子设计**：`UvManager.RunScript` 的调用点（`tools_python.go` 里 handler 内）是未来 `SandboxEnforcer.EvaluateTool` 接入执行路径时的天然插桩位置。建议的接入方式：调用 `EvaluateTool` 前，把该脚本的静态风险标签（例如后续在 `scriptWhitelist` 旁边扩展一个 `scriptRiskLevel map[string]string`，标注每个脚本是否涉及网络出站/是否只读）作为结构化参数传入，而不是依赖对字面 shell 命令文本做模式匹配（因为实际执行的 argv 永远是 `uv run <fixed-path> --json-args <json>`，字面文本本身无法区分不同脚本的风险差异）。
4. 即使本期不强制拦截，只要按上述方式预留结构化风险标签，未来 `EvaluateTool` 真正接入时，这个工具不需要重新设计——只需要在 handler 里补一次 `sandboxEnforcer.EvaluateTool(...)` 调用并处理 Deny/Ask 分支。

### 6.4 并发与资源限制

- 建议在 `UvManager` 或工具 handler 层增加一个全局信号量（初始容量建议 3），限制同时运行的 `uv run` 子进程数，避免多个 Agent 并发调用打满宿主机 CPU/内存
- 每次调用必须有超时（Skill 文档已声明 60 秒），通过 `exec.CommandContext` 的 `ctx` 超时取消实现，超时后需确认 Go 侧能正确 kill 掉整个子进程树（`uv run` 会 fork 出实际的 Python 解释器进程），不留僵尸进程
- 首次冷启动下载 uv 二进制的过程本身也应有合理超时（建议 2-5 分钟量级，覆盖弱网环境的 ~20-30MB 下载），避免一次调用因为下载卡住而无限期占用信号量名额

### 6.5 管理面安全与 Sandbox 关系（第二轮追加）

**管理面 API 不经过 Agent Sandbox 路径**：

1. 管理面 REST API（`/api/v1/settings/uv`、`/api/v1/corps/:id/python-env/*`）由 Corp 操作员通过 Web 浏览器调用，不经过 `SandboxManager.Evaluate()` 或 `SandboxEnforcer.EvaluateTool`。这与 §6.3 的 Agent 执行面路径完全分离。
2. **管理面 API 不暴露为 MCP 工具**：Agent 无法调用包安装/卸载接口。只有操作员能通过 Web 设置页管理持久环境。这确保了 §6.1「禁止任意代码执行」红线不被管理面旁路。

**供应链风险提示与审计**：

3. 任意 PyPI 包存在供应链/恶意代码风险（恶意包名仿冒、依赖混淆攻击等）。但包安装属 **Corp 操作员自担运维行为**，类比 `ProvidersSettings` 配置 API Key——操作员对自己安装的包负责。
4. **不适用 DSN_32 白名单约束**：白名单约束针对的是 Agent 执行面（防止 Agent 传任意代码），管理面的包安装是操作员主动行为，不需要白名单审批。
5. **前端警告**：安装时显示供应链风险提示（"安装第三方包存在供应链风险，请仅安装可信来源的包"），操作员确认后才执行。
6. **审计日志**：所有 install/uninstall 操作写入审计日志（复用现有 `logs` 表 / `ListLogs` API），记录操作者、corp、包名、时间戳、结果。

---

## 7. 影响范围（文件清单）

### 7.1 执行面（第一轮，已审计通过）

| 文件 | 变更类型 | 说明 |
|---|---|---|
| `internal/config/paths.go` | 新增函数 | `BinDir()`、`UvPath()`、`PyscriptsDir()` |
| `internal/config/paths_test.go` | 新增测试 | 覆盖新增路径函数 |
| `internal/uvbridge/uv_manager.go` | 新建 | `UvManager`、`GetOrInstallUv`、`RunScript`、平台探测、下载校验解压逻辑（第四轮偏离 1：从 `internal/mcp/uv_manager.go` 移到独立包 `internal/uvbridge`，避免 import cycle） |
| `internal/uvbridge/uv_manager_test.go` | 新建 | 单元测试，下载/校验逻辑用 `httptest.Server` mock，不依赖真实网络 |
| `internal/mcp/tools_python.go` | 新建 | `corpit_run_python_script` 工具注册、`scriptWhitelist` |
| `internal/mcp/tools_python_test.go` | 新建 | 工具层单元测试（mock `UvManager`，覆盖白名单拒绝/参数校验/正常路径） |
| `internal/mcp/pyscripts/fetch_url_text.py` | 新建 | 验证 demo 脚本（PEP 723 格式，httpx 依赖） |
| `docs/skills/python-bridge.md` | 新建 | 本文档 §5 的 skill 内容，作为参考模板（第四轮偏离 5：DSN_24 Skill Registry 未实施，本期按 DSN_6 workspace-skill 模式手动挂载，模板内容暂存项目文档区） |
| `docs/design/DSN_INDEX.md` | 修改 | 追加 32 号索引条目 |
| `docs/design/DSN_32_uv_python_bridge.md` | 新建 | 本文档 |
| `.claude/rules/development-conventions.md`（如适用） | 建议追加 | 记录"新增预置脚本必须走白名单硬编码，禁止运行时动态注册"这条约束，供后续能力扩展时的贡献者遵循 |

### 7.2 管理面（第二轮追加）

| 文件 | 变更类型 | 说明 |
|---|---|---|
| `internal/config/paths.go` | 修改（追加） | 新增 `CorpUvEnvDir()`、`CorpUvEnvPython()`；新增 `runtime` import |
| `internal/config/paths_test.go` | 修改（追加） | 覆盖 `CorpUvEnvDir` / `CorpUvEnvPython`（含 Windows 分支） |
| `internal/uvbridge/uv_manager.go` | 修改（追加） | `ResolveUvBinary`（含 `allowDownload` 参数）、`DetectSystemUv`、`getUvVersion`、`CreatePersistentEnv`、`PersistentEnvExists`、`PipList`、`PipInstall`、`PipUninstall`、`parsePipList`、`CorpLock`（导出，供 handler 跨包调用）、`UvBinaryResolution`/`SystemUvDetection`/`PipPackage` 类型；`ErrEnvNotInitialized` sentinel（第四轮偏离 1：位置从 `internal/mcp/uv_manager.go` 改为 `internal/uvbridge/uv_manager.go`） |
| `internal/uvbridge/uv_manager_test.go` | 修改（追加） | 覆盖三档路径解析、OS 探测 mock、pip list 解析、install/uninstall exit code、并发锁 |
| `internal/storage/migrations.go` | 修改（追加） | 全局 DB 新增 `app_settings` 表 DDL |
| `internal/storage/repository/app_settings_repo.go` | 新建 | `AppSettingsRepo`（`Get`/`Set`），操作全局 DB |
| `internal/storage/repository/app_settings_repo_test.go` | 新建 | 单元测试 |
| `internal/engine/engine.go` | 修改（追加） | `Engine` 新增 `AppSettingsRepo` 字段 + `UvManager` 字段（共享单例，类型为 `engine.UvBridge` 接口，第四轮偏离 2）+ `UvBridge` 接口定义（10 方法）；`NewEngine` 赋具体 `uvbridge.NewUvManager()` 单例 |
| `internal/api/handlers/python_env_handlers.go` | 新建 | 管理面 handler：uv 路径 GET/PUT、OS 探测、持久环境创建/状态、包列表/安装/卸载 |
| `internal/api/handlers/python_env_handlers_test.go` | 新建 | handler 层单元测试（mock UvManager + AppSettingsRepo） |
| `internal/api/server.go` | 修改（追加） | 注册管理面路由（8 条新路由，见 §12.1） |
| `web/src/views/settings/PythonBridgeSettings.vue` | 新建 | 前端管理面组件（三块 UI：uv 路径 + 环境状态 + 包管理） |
| `web/src/views/SettingsView.vue` | 修改（追加） | 菜单新增 `python-bridge` 条目 |
| `web/src/router/index.ts` | 修改（追加） | 新增 `/settings/python-bridge` 路由 |
| `web/src/api/client.ts` | 修改（追加） | 新增 uv 管理 + python-env 管理 API 函数 |
| `web/src/types/index.ts` | 修改（追加） | 新增 `UvBinaryStatus`、`SystemUvDetection`、`PythonEnvStatus`、`PipPackage` 类型 |
| `web/src/i18n/zh-CN.ts` | 修改（追加） | 新增 `settings.pythonBridge` 等 i18n key |
| `web/src/i18n/en-US.ts` | 修改（追加） | 同上英文版 |

---

## 8. 验证方式（本地手动验证步骤）

### 8.1 执行面验证（第一轮）

1. `go build ./...` 确认新增代码编译通过；`go vet ./...` 和 `go test ./...` 确认无重复 `package` 声明等低级问题（历史教训：`create_file`/`replace_string_in_file` 偶发在新建 `.go` 文件时插入多余 `package` 行）
2. 冷启动验证：删除（或确保不存在）`~/.corpit/bin/uv`，触发一次 `UvManager.GetOrInstallUv(ctx)`（可临时加一条隐藏调试用的 CLI 子命令，或写一个一次性 `go run` 小程序），确认：
   - 下载、校验、解压全部成功
   - `~/.corpit/bin/uv`（或 Windows 下 `uv.exe`）存在且可执行
   - 重复调用不再触发下载（幂等）
3. 调用 `corpit_run_python_script(script_name="fetch_url_text", args={"url": "https://example.com"})`，确认返回结果里 `result.content` 含 HTML 文本、`result.status_code == 200`
4. 故意传入未注册的 `script_name`，确认返回明确的"script not whitelisted"错误
5. 断网测试：清空 `~/.corpit/bin/uv` 后断开网络重复步骤 2，确认返回可读的下载失败提示（含网络/代理排查建议），而不是裸 panic 或 Go error stack
6. 并发测试：连续发起超过信号量容量的调用，确认超出部分收到明确的"busy, retry later"类错误而不是无限期挂起
7. `go test ./internal/mcp/... ./internal/config/...` 全绿

### 8.2 管理面验证（第二轮追加）

8. **uv 路径三档解析**：调用 `GET /api/v1/settings/uv`，确认返回 `source` 字段正确反映当前档位。依次测试：(a) 不设 explicitPath 且 PATH 无 uv → `source: "corpit-managed"` 或 `"not-found"`；(b) 在 PATH 放一个 uv → `source: "system"`；(c) `PUT /api/v1/settings/uv` 设一个 explicitPath → `source: "explicit"`。
9. **OS 探测**：调用 `POST /api/v1/settings/uv/detect`，确认能正确探测到 PATH 上的 uv 及其版本号。
10. **持久环境创建**：对选定 corp 调用 `POST /api/v1/corps/:id/python-env`，确认 `~/.corpit/corps/{corp}/uv-env/bin/python` 存在。重复调用确认幂等（已存在时不报错）。
11. **包列表**：调用 `GET /api/v1/corps/:id/python-env/packages`，确认返回结构化包列表（新环境通常为空或只有 pip/setuptools）。
12. **包安装**：调用 `POST /api/v1/corps/:id/python-env/packages` body `{"packages": ["httpx"]}`，确认安装成功后再调 list 能看到 httpx。
13. **包卸载**：调用 `DELETE /api/v1/corps/:id/python-env/packages/httpx`，确认卸载后再调 list 看不到 httpx。
14. **前端 UI**：打开设置页 → Python 桥接分项，确认能看到 uv 路径配置区、系统 uv 探测结果、corp 选择器、环境状态、包列表（含搜索过滤）、安装/卸载操作。
15. **审计日志**：安装/卸载包后检查审计日志（`GET /api/v1/logs`），确认有对应记录。
16. `go test ./internal/mcp/... ./internal/api/handlers/... ./internal/storage/...` 全绿。

---

## 9. 风险与缓解

### 9.1 执行面风险（第一轮，已审计通过）

| 风险 | 影响 | 缓解 |
|---|---|---|
| GitHub Releases 在受限网络环境不可达 | 首次下载失败，功能不可用 | 明确的错误提示 + 修复建议（配置代理/手动放置二进制到 `~/.corpit/bin/uv`）；本机已知环境通常有本地代理可达，非阻断性问题 |
| uv 上游发布新版本行为变化 | 固定 pin 版本不受影响，但长期不跟进会滞后 | 本期不做自动升级，`uvVersion` 常量集中管理，升级需人工验证后修改一行常量并重跑 §8 验证清单 |
| 脚本白名单被误用为"通用代码执行" | 安全边界被架空，退化为任意代码执行后门 | Code Review 硬性检查：任何新增 `scriptWhitelist` 条目必须对应一个版本控制内的固定 `.py` 文件，不接受运行时动态注册；建议写入团队开发规范 |
| 单个脚本长时间挂起或卡死 | 占用并发信号量，影响其他 Agent 调用 | `context` 超时 + 需验证 kill 掉完整子进程树（`uv run` fork 出的 Python 解释器），见 §6.4 |
| 下载/校验逻辑本身有 bug 导致误装坏二进制 | 后续所有 Python 桥接调用失败 | `uv_manager_test.go` 用 `httptest` 覆盖"校验和不匹配则拒绝安装"场景；`GetOrInstallUv` 出错必须清理半成品文件，不留下"看起来已安装但实际损坏"的状态 |
| `uv run` 版本号硬编码写错（如本轮审计发现的 "v" 前缀错误） | 下载 URL 404，功能完全不可用 | 已由 Lead 审计修正为 `uvVersion = "0.11.28"` 且去掉多余的 `v` 前缀；实施前 engineer 应实际访问一次下载 URL 人工确认可达 |

### 9.2 管理面风险（第二轮追加）

| 风险 | 影响 | 缓解 |
|---|---|---|
| 安装恶意 PyPI 包（供应链攻击） | 恶意代码在 corp 持久环境中执行，可能窃取数据或破坏环境 | 属操作员自担运维行为（§6.5）；前端安装时警告 + 审计日志；未来可考虑集成 `pip-audit` 或 uv 的 audit 功能做已知漏洞扫描 |
| 用户配置了错误的 explicitPath（指向不存在的文件） | uv 操作全部失败 | `ResolveUvBinary` 对 explicitPath 做 `os.Stat` 校验，无效时降级到下一档；前端 PUT 时后端校验路径存在性并返回 400 |
| 并发安装导致 venv 损坏 | pip 写操作并发执行可能破坏 site-packages 元数据 | per-corp 互斥锁串行化所有 install/uninstall（§4.4.4） |
| 大包安装超时（如 torch 在弱网下 > 300s） | 安装失败，但已下载部分可能残留 | 300s 超时 + 明确错误提示；残留的临时文件由 uv 自身在下次安装时清理 |
| `uv pip list` 输出格式跨版本变化导致解析失败 | 包列表显示为空或解析错误 | 解析逻辑保守处理（`strings.Fields` 按空白分割，跳过无法解析的行、跳过表头与分隔线 `-----`）；单测需用真实 uv 0.11.28 输出样本覆盖（含表头 + 分隔线 + 数据行）；升级 uv 时需回归测试 |
| 持久环境与 PEP 723 临时环境的依赖版本不一致 | 未来脚本消费持久环境时可能遇到版本冲突（future 风险，本期不触发） | 本期脚本不消费持久环境（N6）；未来接入时需设计依赖协调策略 |

---

## 10. 未来扩展点

- **叠加具体能力**：OCR/Web Search（作为兜底方案）/PDF 抽取等，都可以按"新增一个 `scriptWhitelist` 条目 + 一个 `.py` 文件 + 更新 skill 文档"的方式加入，不需要改动 `UvManager` 或 `tools_python.go` 的核心逻辑
- **MCP 子进程分离**：如果未来某个 Python 能力需要长驻状态（比如维持一个模型常驻内存以降低冷启动延迟，典型场景是 OCR 模型加载），可以考虑把该脚本升级为独立的 Python MCP Server 子进程（Go 通过 stdio/socket 走 MCP 协议通信）。本期的一次性 `uv run` 模式和未来的常驻子进程模式可以并存，不互斥，具体演进时机取决于实际使用频率和延迟要求
- **Sandbox 纳管**：见 §6.3，等 DSN_26 的 `EvaluateTool` 真正接入执行路径时，回来给 `scriptWhitelist` 补充结构化风险标签并接入调用
- **uv 自动升级**：可以在未来加一个类似 `corpit tools check-updates` 的运维命令，由人工触发而非自动静默升级，避免上游行为变化在无人察觉的情况下影响生产
- **脚本消费持久环境（第二轮 future）**：本期 `corpit_run_python_script` 仍走 PEP 723 临时环境。未来可扩展工具参数加 `env: "persistent"|"ephemeral"`（默认 ephemeral 保持向后兼容），或在脚本头声明使用持久环境。接入时需设计：(a) 持久环境中缺少脚本所需依赖时的降级策略（自动 install 还是报错）、(b) 依赖版本冲突检测、(c) 安全评估（持久环境中安装的任意包会影响脚本执行面，需要与 §6.1 白名单约束协调）
- **安装富反馈**：当前 install/uninstall 仅依赖 exit code + stderr。未来可使用 `uv pip install --report -` 获取 JSON 格式的安装报告（含解析的依赖树、安装的文件列表），为前端提供更丰富的安装结果展示
- **异步安装任务**：如果大包安装频繁导致同步等待体验差，可演进为异步 job pattern（同 reindex），前端轮询状态
- **环境销毁（第四轮 future）**：本期 §11.1 UI 预留了「销毁环境」按钮但 §12 路由表未提供对应端点——用户需求"删除"指删包（PipUninstall，已实现），销毁整个环境非硬需求。未来可加 `DELETE /corps/:id/python-env`（`os.RemoveAll(config.CorpUvEnvDir(corpName))` + 审计日志），前端按钮才正式启用
- **环境导出/导入**：`uv pip freeze > requirements.txt` 导出当前环境快照，支持 corp 环境复制和版本控制

---

## 11. 前端管理面 UI（第二轮追加）

### 11.1 组件结构

新增前端分项组件 `web/src/views/settings/PythonBridgeSettings.vue`，参照现有分项模式（`ProvidersSettings.vue` / `MemorySettings.vue` / `SkillsSettings.vue`）。

组件分为三大区域：

```
PythonBridgeSettings.vue
├── §A uv 路径配置区（全局，不随 corp 切换）
│   ├── 当前解析状态展示（source badge + path + version）
│   ├── 显式路径输入框 + 保存按钮
│   ├── "自动检测"按钮（触发 POST /settings/uv/detect）
│   └── 系统 uv 探测结果展示（found/not-found + path + version）
│
├── §B Corp 选择器（per-corp 操作，参照 MemorySettings 模式）
│   └── <select> 绑定 selectedCorpId
│
└── §C 持久 Python 环境与包管理区（per-corp）
    ├── 环境状态卡片
    │   ├── 存在：显示 Python 版本 + "销毁环境"按钮（危险操作，需确认）【future，本期未实现：§12 路由表未提供环境销毁端点 DELETE /corps/:id/python-env，详见 §10 future 扩展】
    │   └── 不存在：显示"创建环境"按钮
    ├── 包列表区（环境存在时显示）
    │   ├── 搜索过滤输入框
    │   ├── 包列表表格（name, version, uninstall 按钮）
    │   └── "安装包"输入框 + 安装按钮（含供应链风险警告）
    └── 操作结果反馈区（成功/失败/loading）
```

### 11.2 路由与菜单注册

**路由**（`web/src/router/index.ts`）：

```ts
{
  path: 'python-bridge',
  name: 'settings-python-bridge',
  component: () => import('@/views/settings/PythonBridgeSettings.vue'),
},
```

**菜单项**（`web/src/views/SettingsView.vue`，插入到 `settings.ai` 组，位于 `skills` 之后）：

```ts
{ id: 'python-bridge', labelKey: 'settings.pythonBridge', icon: Package, route: '/settings/python-bridge' },
```

图标选用 `Package`（lucide-vue-next），语义为"包管理"。

**i18n key**：
- `settings.pythonBridge`: "Python 桥接" (zh-CN) / "Python Bridge" (en-US)

### 11.3 交互流程

**uv 路径配置**：
1. 组件 `onMounted` 调用 `getUvStatus()`，展示当前解析结果。
2. 用户在输入框填入显式路径 → 点击保存 → 调用 `setUvPath(path)` → 刷新状态。
3. 用户清空输入框保存 → explicitPath 清空 → 系统自动降级到 OS 探测或自下载。
4. 点击"检测系统 uv" → 调用 `detectSystemUv()` → 展示探测结果。

**持久环境管理**：
1. 用户选择 corp → 组件加载该 corp 的环境状态 + 包列表。
2. 环境不存在 → 显示"创建环境"按钮 → 点击后调用 `createPythonEnv(corpId)` → 成功后加载包列表。
3. 环境存在 → 显示包列表 → 用户搜索过滤。
4. 安装包：用户输入包名（支持多个，空格分隔）→ 显示供应链风险警告 → 确认 → 调用 `installPythonPackage(corpId, packages)` → loading → 成功后刷新列表。
5. 卸载包：点击包旁边的卸载按钮 → 确认 → 调用 `uninstallPythonPackage(corpId, pkg)` → 刷新列表。

### 11.4 前端 API Client 函数

在 `web/src/api/client.ts` 新增：

```ts
// --- uv binary management (global) ---

export function getUvStatus(): Promise<UvBinaryStatus> {
  return request<UvBinaryStatus>('/settings/uv')
}

export function setUvPath(path: string): Promise<UvBinaryStatus> {
  return request<UvBinaryStatus>('/settings/uv', {
    method: 'PUT',
    body: JSON.stringify({ binary_path: path }),
  })
}

export function detectSystemUv(): Promise<SystemUvDetection> {
  return request<SystemUvDetection>('/settings/uv/detect', { method: 'POST' })
}

// --- persistent Python environment (per-corp) ---

export function createPythonEnv(corpId: string): Promise<PythonEnvStatus> {
  return request<PythonEnvStatus>(`/corps/${encodeURIComponent(corpId)}/python-env`, {
    method: 'POST',
  })
}

export function getPythonEnvStatus(corpId: string): Promise<PythonEnvStatus> {
  return request<PythonEnvStatus>(`/corps/${encodeURIComponent(corpId)}/python-env`)
}

export function listPythonPackages(corpId: string): Promise<{ packages: PipPackage[] }> {
  return request<{ packages: PipPackage[] }>(
    `/corps/${encodeURIComponent(corpId)}/python-env/packages`,
  )
}

export function installPythonPackage(
  corpId: string,
  packages: string[],
): Promise<{ installed: string[] }> {
  return request<{ installed: string[] }>(
    `/corps/${encodeURIComponent(corpId)}/python-env/packages`,
    { method: 'POST', body: JSON.stringify({ packages }) },
  )
}

export function uninstallPythonPackage(
  corpId: string,
  pkg: string,
): Promise<{ ok: boolean }> {
  return request<{ ok: boolean }>(
    `/corps/${encodeURIComponent(corpId)}/python-env/packages/${encodeURIComponent(pkg)}`,
    { method: 'DELETE' },
  )
}
```

### 11.5 前端类型定义

在 `web/src/types/index.ts` 新增：

```ts
export interface UvBinaryStatus {
  source: 'explicit' | 'system' | 'corpit-managed' | 'not-found'
  path: string
  version: string
  explicit_path: string
  system_uv: SystemUvDetection | null
}

export interface SystemUvDetection {
  found: boolean
  path?: string
  version?: string
}

export interface PythonEnvStatus {
  exists: boolean
  path?: string
  python_version?: string
}

export interface PipPackage {
  name: string
  version: string
}
```

---

## 12. 管理面 REST API（第二轮追加）

### 12.1 路由清单

在 `internal/api/server.go` `setupRoutes()` 注册（8 条新路由；另 1 条 future 占位未实现，见代码块末尾注释）：

```go
// uv binary path management (global)
api.Get("/settings/uv", h.GetUvStatus)
api.Put("/settings/uv", h.SetUvPath)
api.Post("/settings/uv/detect", h.DetectSystemUv)

// persistent Python environment (per-corp)
api.Post("/corps/:id/python-env", h.CreatePythonEnv)
api.Get("/corps/:id/python-env", h.GetPythonEnvStatus)
api.Get("/corps/:id/python-env/packages", h.ListPythonPackages)
api.Post("/corps/:id/python-env/packages", h.InstallPythonPackage)
api.Delete("/corps/:id/python-env/packages/:pkg", h.UninstallPythonPackage)
//
// FUTURE（本期未实现，第四轮端点缺口标注）：
//   api.Delete("/corps/:id/python-env", h.DestroyPythonEnv)
// 配合 §11.1 的"销毁环境"按钮——本期未实施，留待 future（详见 §10）。

### 12.2 Handler 实现

新建 `internal/api/handlers/python_env_handlers.go`，所有方法挂在 `*Handler` 上（参照 `provider_handlers.go` / `memory_engine_handlers.go` 模式）。

> **注意项 5 已核实（第四轮偏离 3）**：`h.eng.CorpManager.GetCorpName(ctx, corpID)` **不存在**。已核实的等价 API 是 `CorpManager.GetCorp(ctx, corpID) (*repository.Corp, error)`，handler 用 `corp.Name` 读 corpName，封装在辅助函数 `resolveCorpName(ctx, corpID) (string, error)`（返回 `fiber.NewError(404)` 当 corp 查不到）。下方 handler 示例代码原写的 `GetCorpName(ctx, corpID)` 调用全部替换为 `resolveCorpName(ctx, corpID)`——行为等价，只是 API 名称不同。
>
> **审计日志约定（第四轮偏离 4）**：`engine.Engine` 无导出的 `Logger` 字段（logger 私有）。审计日志改用 handler 自己的 `*slog.Logger`（`h.logger`），封装在辅助函数 `logPipEvent(event, corpName string, packages []string, err error)`（接受 nil error 表示成功）——与现有 handler（如 `memory_engine_handlers`）一致。下方 handler 示例代码原写的 `h.eng.Logger.Info(...)` 调用替换为 `h.logPipEvent(...)`（或直接 `h.logger.Info(...)`）。
>
> **共享单例约定（必修项 1）**：所有 handler 通过 `h.eng.UvManager` 访问 UvManager（Engine 持有的共享单例），禁止 `uvbridge.NewUvManager()`。详见 §4.4.5 Engine 接线。
>
> **只读解析约定（必修项 2）**：只读操作（GetUvStatus/DetectSystemUv/GetPythonEnvStatus/ListPythonPackages）调用 `ResolveUvBinary(..., false)`（不下载）；写操作（CreatePythonEnv/InstallPythonPackage/UninstallPythonPackage）调用 `ResolveUvBinary(..., true)`（允许下载）。详见 §4.4.1。

#### 12.2.1 DTO 定义

```go
// --- uv binary DTOs ---

type uvBinaryStatusDTO struct {
    Source       string             `json:"source"`
    Path         string             `json:"path"`
    Version      string             `json:"version"`
    ExplicitPath string             `json:"explicit_path"`
    SystemUv     *mcp.SystemUvDetection `json:"system_uv"`
}

type setUvPathReq struct {
    BinaryPath string `json:"binary_path"`
}

type systemUvDTO struct {
    Found   bool   `json:"found"`
    Path    string `json:"path,omitempty"`
    Version string `json:"version,omitempty"`
}

// --- python env DTOs ---

type pythonEnvStatusDTO struct {
    Exists        bool   `json:"exists"`
    Path          string `json:"path,omitempty"`
    PythonVersion string `json:"python_version,omitempty"`
}

type pipPackageDTO struct {
    Name    string `json:"name"`
    Version string `json:"version"`
}

type installPackageReq struct {
    Packages []string `json:"packages"`
}
```

#### 12.2.2 uv 路径 Handler

```go
// GetUvStatus returns the current uv binary resolution status.
// GET /api/v1/settings/uv
// Read-only: uses allowDownload=false so viewing status NEVER triggers download.
func (h *Handler) GetUvStatus(c fiber.Ctx) error {
    ctx := c.Context()

    // Read explicit path from global DB app_settings
    explicitPath, _ := h.eng.AppSettingsRepo.Get(ctx, "uv.binary_path")

    resolution, err := h.eng.UvManager.ResolveUvBinary(ctx, explicitPath, false)
    if err != nil && resolution == nil {
        return fiber.NewError(fiber.StatusInternalServerError, err.Error())
    }

    // Even if resolution returned not-found, return the status for display
    return c.JSON(uvBinaryStatusDTO{
        Source:       resolution.Source,
        Path:         resolution.Path,
        Version:      resolution.Version,
        ExplicitPath: resolution.ExplicitPath,
        SystemUv:     resolution.SystemUv,
    })
}

// SetUvPath sets the explicit uv binary path in global app_settings.
// PUT /api/v1/settings/uv  body: {"binary_path": "/usr/local/bin/uv"}
// Empty string clears the explicit path (revert to auto-detection).
func (h *Handler) SetUvPath(c fiber.Ctx) error {
    var req setUvPathReq
    if err := c.Bind().JSON(&req); err != nil {
        return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
    }

    // Validate path exists (if non-empty)
    if req.BinaryPath != "" {
        if info, err := os.Stat(req.BinaryPath); err != nil || info.IsDir() {
            return fiber.NewError(fiber.StatusBadRequest,
                fmt.Sprintf("uv binary not found at path: %s", req.BinaryPath))
        }
    }

    ctx := c.Context()
    if err := h.eng.AppSettingsRepo.Set(ctx, "uv.binary_path", req.BinaryPath); err != nil {
        return fiber.NewError(fiber.StatusInternalServerError, err.Error())
    }

    // Return updated status
    return h.GetUvStatus(c)
}

// DetectSystemUv triggers OS-level uv detection (exec.LookPath).
// POST /api/v1/settings/uv/detect
// Read-only: DetectSystemUv only runs exec.LookPath, never downloads.
func (h *Handler) DetectSystemUv(c fiber.Ctx) error {
    detection := h.eng.UvManager.DetectSystemUv()
    return c.JSON(systemUvDTO{
        Found:   detection.Found,
        Path:    detection.Path,
        Version: detection.Version,
    })
}
```

#### 12.2.3 持久环境 Handler

```go
// CreatePythonEnv creates/initializes the corp's persistent Python environment.
// POST /api/v1/corps/:id/python-env
// Idempotent: if env already exists, returns current status without error.
func (h *Handler) CreatePythonEnv(c fiber.Ctx) error {
    corpID := c.Params("id")
    if corpID == "" {
        return fiber.NewError(fiber.StatusBadRequest, "corp id is required")
    }

    ctx, cancel := context.WithTimeout(c.Context(), 120*time.Second)
    defer cancel()

    corpName, err := h.resolveCorpName(ctx, corpID)
    if err != nil {
        return err // resolveCorpName 已返回 fiber.NewError(404)
    }

    explicitPath, _ := h.eng.AppSettingsRepo.Get(ctx, "uv.binary_path")
    resolution, err := h.eng.UvManager.ResolveUvBinary(ctx, explicitPath, true) // write op: allowDownload=true
    if err != nil {
        return fiber.NewError(fiber.StatusServiceUnavailable,
            "uv binary not available: "+err.Error())
    }

    if !h.eng.UvManager.PersistentEnvExists(corpName) {
        if err := h.eng.UvManager.CreatePersistentEnv(ctx, resolution.Path, corpName); err != nil {
            return fiber.NewError(fiber.StatusInternalServerError, err.Error())
        }
    }

    return c.JSON(pythonEnvStatusDTO{
        Exists: true,
        Path:   config.CorpUvEnvDir(corpName),
    })
}

// GetPythonEnvStatus returns the corp's persistent environment status.
// GET /api/v1/corps/:id/python-env
func (h *Handler) GetPythonEnvStatus(c fiber.Ctx) error {
    corpID := c.Params("id")
    ctx := c.Context()

    corpName, err := h.resolveCorpName(ctx, corpID)
    if err != nil {
        return err // resolveCorpName 已返回 fiber.NewError(404)
    }

    exists := h.eng.UvManager.PersistentEnvExists(corpName)

    dto := pythonEnvStatusDTO{Exists: exists}
    if exists {
        dto.Path = config.CorpUvEnvDir(corpName)
        // Best-effort Python version (non-fatal if it fails)
        // Could run `{python} --version` here
    }
    return c.JSON(dto)
}

// ListPythonPackages lists installed packages in the corp's persistent environment.
// GET /api/v1/corps/:id/python-env/packages
func (h *Handler) ListPythonPackages(c fiber.Ctx) error {
    corpID := c.Params("id")
    ctx, cancel := context.WithTimeout(c.Context(), 30*time.Second)
    defer cancel()

    corpName, err := h.resolveCorpName(ctx, corpID)
    if err != nil {
        return err // resolveCorpName 已返回 fiber.NewError(404)
    }

    if !h.eng.UvManager.PersistentEnvExists(corpName) {
        return fiber.NewError(fiber.StatusPreconditionFailed,
            "persistent environment not initialized; POST /python-env first")
    }

    explicitPath, _ := h.eng.AppSettingsRepo.Get(ctx, "uv.binary_path")
    resolution, err := h.eng.UvManager.ResolveUvBinary(ctx, explicitPath, false) // read-only: allowDownload=false
    if err != nil {
        return fiber.NewError(fiber.StatusServiceUnavailable, err.Error())
    }

    packages, err := h.eng.UvManager.PipList(ctx, resolution.Path, corpName)
    if err != nil {
        return fiber.NewError(fiber.StatusInternalServerError, err.Error())
    }

    dtos := make([]pipPackageDTO, len(packages))
    for i, p := range packages {
        dtos[i] = pipPackageDTO{Name: p.Name, Version: p.Version}
    }
    return c.JSON(fiber.Map{"packages": dtos})
}

// InstallPythonPackage installs one or more packages into the corp's environment.
// POST /api/v1/corps/:id/python-env/packages  body: {"packages": ["httpx", "numpy"]}
// Synchronous: blocks until install completes or times out (300s).
func (h *Handler) InstallPythonPackage(c fiber.Ctx) error {
    corpID := c.Params("id")
    var req installPackageReq
    if err := c.Bind().JSON(&req); err != nil {
        return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
    }
    if len(req.Packages) == 0 {
        return fiber.NewError(fiber.StatusBadRequest, "packages array is required")
    }

    ctx, cancel := context.WithTimeout(c.Context(), 300*time.Second)
    defer cancel()

    corpName, err := h.resolveCorpName(ctx, corpID)
    if err != nil {
        return err // resolveCorpName 已返回 fiber.NewError(404)
    }

    if !h.eng.UvManager.PersistentEnvExists(corpName) {
        return fiber.NewError(fiber.StatusPreconditionFailed,
            "persistent environment not initialized")
    }

    explicitPath, _ := h.eng.AppSettingsRepo.Get(ctx, "uv.binary_path")
    resolution, err := h.eng.UvManager.ResolveUvBinary(ctx, explicitPath, true) // write op: allowDownload=true
    if err != nil {
        return fiber.NewError(fiber.StatusServiceUnavailable, err.Error())
    }

    // Serialize concurrent writes to this corp's venv (must use shared singleton)
    unlock := h.eng.UvManager.CorpLock(corpName)
    defer unlock()

    if err := h.eng.UvManager.PipInstall(ctx, resolution.Path, corpName, req.Packages); err != nil {
        // Audit log: install failed（第四轮偏离 4：经 h.logger 的 logPipEvent 辅助封装，
        // 因 engine.Engine.Logger 未导出；签名 logPipEvent(event, corpName, packages, err)）
        h.logPipEvent("install failed", corpName, req.Packages, err)
        return fiber.NewError(fiber.StatusInternalServerError, err.Error())
    }

    // Audit log: install succeeded
    h.logPipEvent("installed", corpName, req.Packages, nil)

    return c.JSON(fiber.Map{"installed": req.Packages})
}

// UninstallPythonPackage removes a package from the corp's environment.
// DELETE /api/v1/corps/:id/python-env/packages/:pkg
func (h *Handler) UninstallPythonPackage(c fiber.Ctx) error {
    corpID := c.Params("id")
    pkg := c.Params("pkg")
    if pkg == "" {
        return fiber.NewError(fiber.StatusBadRequest, "package name is required")
    }

    ctx, cancel := context.WithTimeout(c.Context(), 60*time.Second)
    defer cancel()

    corpName, err := h.resolveCorpName(ctx, corpID)
    if err != nil {
        return err // resolveCorpName 已返回 fiber.NewError(404)
    }

    if !h.eng.UvManager.PersistentEnvExists(corpName) {
        return fiber.NewError(fiber.StatusPreconditionFailed,
            "persistent environment not initialized")
    }

    explicitPath, _ := h.eng.AppSettingsRepo.Get(ctx, "uv.binary_path")
    resolution, err := h.eng.UvManager.ResolveUvBinary(ctx, explicitPath, true) // write op: allowDownload=true
    if err != nil {
        return fiber.NewError(fiber.StatusServiceUnavailable, err.Error())
    }

    unlock := h.eng.UvManager.CorpLock(corpName)
    defer unlock()

    if err := h.eng.UvManager.PipUninstall(ctx, resolution.Path, corpName, pkg); err != nil {
        h.logPipEvent("uninstall failed", corpName, []string{pkg}, err)
        return fiber.NewError(fiber.StatusInternalServerError, err.Error())
    }

    h.logPipEvent("uninstalled", corpName, []string{pkg}, nil)

    return c.JSON(fiber.Map{"ok": true})
}
```

### 12.3 API 契约总表

| Method | Path | Request Body | Response | 超时 | ResolveUvBinary 模式 | 说明 |
|---|---|---|---|---|---|---|
| GET | `/settings/uv` | — | `UvBinaryStatus` | — | allowDownload=**false** | 当前 uv 路径解析状态（只读，不下载） |
| PUT | `/settings/uv` | `{binary_path: string}` | `UvBinaryStatus` | — | allowDownload=**false**（委托 GetUvStatus） | 设置/清空显式路径 |
| POST | `/settings/uv/detect` | — | `SystemUvDetection` | — | 不调 ResolveUvBinary（仅 LookPath） | OS 探测 PATH 上的 uv |
| POST | `/corps/:id/python-env` | — | `PythonEnvStatus` | 120s | allowDownload=**true** | 创建/初始化持久环境（幂等） |
| GET | `/corps/:id/python-env` | — | `PythonEnvStatus` | — | 不调 ResolveUvBinary（仅 PersistentEnvExists） | 环境状态 |
| GET | `/corps/:id/python-env/packages` | — | `{packages: PipPackage[]}` | 30s | allowDownload=**false** | 包列表（只读） |
| POST | `/corps/:id/python-env/packages` | `{packages: string[]}` | `{installed: string[]}` | 300s | allowDownload=**true** | 安装包（同步） |
| DELETE | `/corps/:id/python-env/packages/:pkg` | — | `{ok: boolean}` | 60s | allowDownload=**true** | 卸载包 |
| DELETE | `/corps/:id/python-env` | — | — | — | — | **future（本期未实现）**：销毁整个 corp 环境（配合 §11.1 销毁按钮），见 §10 未来扩展 |

### 12.4 错误码约定

| 场景 | HTTP Status | 错误消息 |
|---|---|---|
| corp 不存在 | 404 | `corp not found` |
| uv 二进制不可用 | 503 | `uv binary not available: ...` |
| 持久环境未初始化 | 412 | `persistent environment not initialized; POST /python-env first` |
| explicitPath 指向无效路径 | 400 | `uv binary not found at path: ...` |
| 包安装失败（pip exit code != 0） | 500 | `uv pip install failed: ...` + stderr |
| 包名为空 | 400 | `package name is required` |
