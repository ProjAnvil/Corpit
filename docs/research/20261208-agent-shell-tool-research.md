# Agent Shell 执行能力调研

- 日期：2026-12-08
- 范围：Corpit 当前工具面为何没有 shell；harness 如何授权 shell；外部实现对照；落地建议
- 结论先行：Corpit 不缺沙箱设计，缺的是一个把 shell 挂进 MCP 工具面的执行器。补这个执行器时，必须同时把 DSN_26 的判定逻辑接到 MCP 桥（bridgeHandler）上，否则等于绕过现有安全层。

---

## 一、现场事实

`~/.corpit/serve.log`，2026-12-08 15:38 一轮真实任务（Corpit IT / golang-hello-world）：

- Agent 自述：`确认本会话无 Shell 工具；corpit_run_python_script 仅白名单 fetch_url_text/hello_world，实测无法转发 shell 命令`。
- 交付物 `REVIEW.md` 结论：`本环境工具集中没有 Shell / Bash，以下我一条都没跑`，列出 `gofmt -l .`、`go vet ./...`、`go test ./...`、`go run .`、`git init`、`gate.sh` 全部未执行。
- 任务因此判定不通过：静态审核通过，动态门禁全缺。
- 本次会话实际可用工具（日志可见）：`corpit_read_file`、`corpit_write_file`、`corpit_run_python_script`、`corpit_update_plan`、`corpit_list_my_tasks`、任务/聊天/记忆类工具。
- 同一份日志 2026-07-03 的历史记录里存在 `component=sandbox_enforcer, tool=Bash` 的审计行——说明 Bash 曾经可用，属于切换引擎后的能力回退。

## 二、根因：三层断链

1. **工具面**：`internal/config/config.go:208` 仍声明 `DefaultBuiltinTools = []string{"Read","Write","Edit","Bash"}`。但 langchain 引擎只注入两类工具——`internal/engine/tools.go` 里的少量内建（`create_room` 等）与 `internal/mcp/server.go:659 AsProviderTools` 暴露的 `corpit_*` MCP 工具。`Bash` 只存在于常量里，从未注册到 `ToolRegistry`，模型看不到它。

2. **执行器**：唯一的命令执行面是 `internal/mcp/tools_python.go` 的 `corpit_run_python_script`，硬白名单两个脚本（`fetch_url_text`、`hello_world`），设计上明确拒绝 shell 转发（`args` 以单个 argv 元素传入，永不进 shell）。没有第二条执行路径。

3. **安全层悬空**：`internal/engine/sandbox_enforcer.go` 是完整的 DSN_26 状态机（绝对黑名单 → SandboxManager.Evaluate → Deny/Audit/Ask 三分类 → ToolApprovalManager 阻塞审批 → L2/L3 记忆写回），但它 `toSandboxRequest` 只识别四个 Claude 内建工具名 `Bash|Write|Edit|Read`（`sandbox_enforcer.go:310`），而 `opts.SandboxEnforcer` 只被 Claude provider 消费；`internal/provider/langchain*.go` 对 `SandboxEnforcer` 零引用。也就是说：**当前引擎下这套沙箱从未被执行过一次**（日志里 7 月那批 `tool=Bash` 审计来自 Claude 时代）。

结论：加 shell 不是「解除限制」，是「补一条执行路径，并把它接回已经写好但被旁路的安全层」。

## 三、Harness 如何授权 Agent 执行 shell

机理上分三步，缺一不可：

1. **能力声明（tools 列表）**：harness 把工具 schema 放进请求的 `tools` 字段，模型只能从中选择。工具不存在，模型永远无法调用——这就是本次故障的形态，模型没有「偷偷执行」的可能。
2. **动作产出（tool_use）**：模型输出的只是一段结构化 JSON（工具名 + 参数），不含副作用。它无法执行任何东西。
3. **调度层裁决（dispatch gate）**：harness 收到 `tool_use` 后自己决定：执行、拒绝、还是先问人。所有权限、沙箱、审批、审计发生在这一层，位于模型的可达范围之外。这是「授权」的唯一定义位置。

由此得到的工程判断：**shell 自由度的上限由 dispatch gate 的粒度决定，不由提示词决定**。同一份 `Bash` 工具，可以做成「全部放行」，也可以做成「只允许 `go test ./...` 在某个目录内跑 30 秒」。区别全在 gate。

外部实现归纳出四种 gate 形态：

| 形态 | 判定依据 | 代表 | 代价 |
|---|---|---|---|
| 前缀/规则匹配 | 命令字符串前缀或正则 | Claude Code `permissions.allow/ask/deny`（`Bash(npm test:*)`）；MCP shell server 的命令白名单 | 便宜；可被解释器绕过（`docker exec ... npm test`、`sh -c`） |
| 风险分类 + 人工审批 | 命令分类为 safe/moderate/dangerous，越界弹审批 | Codex `--ask-for-approval`；Corpit DSN_26 | 语义准；审批疲劳，Anthropic 实测用户批准率约 93% |
| OS 级沙箱 | 内核强制文件系统/网络边界 | Claude Code（macOS Seatbelt / Linux bubblewrap）、Codex（Seatbelt / Landlock / bwrap）、OpenHands（Docker） | 强；平台相关，需降级策略 |
| 容器/远端执行 | 整机隔离，用完即弃 | OpenHands DockerRuntime、claude.ai gVisor、OpenShell | 最强；需要镜像与状态恢复 |

关键经验（Anthropic）：单纯逐条审批会失效——用户批准 93% 的请求，安全价值趋零。改用 OS 沙箱（工作区可读写、网络默认拒绝）后，权限弹窗下降 84%，同时安全性上升。**沙箱降低审批量，审批兜住沙箱外的事**，两者是互补，不是替代。

## 四、外部实现要点对照

**Claude Code**
- 规则三等：`allow` / `ask` / `deny`，求值顺序 `deny → ask → allow`；Bash 规则按整段命令行匹配，`&&` 链要求每段各自命中。
- 模式：`default` / `acceptEdits` / `plan` / `dontAsk` / `auto`（分类器代审）/ `bypassPermissions`。
- 沙箱：macOS Seatbelt、Linux/WSL2 bubblewrap+socat；默认允许写工作目录，网络经沙箱外代理按域名放行；`autoAllowBashIfSandboxed` 控制沙箱内是否免确认（新版本默认改为仍走权限流程）。
- 逃逸阀 `dangerouslyDisableSandbox` 需再过一次权限审批，可被 `allowUnsandboxedCommands: false` 关闭。

**OpenAI Codex**
- 三档沙箱：`read-only` / `workspace-write` / `danger-full-access`，与审批策略 `on-request` / `never` 正交组合。
- 命名权限配置集，可 `extends = ":workspace"`；`:workspace` 默认可写工作区，但 `.git`、`.codex` 只读，网络默认关闭。
- shell 工具即 `spawn_command_under_sandbox(program_and_args, cwd, env, permission_profile, network_proxy)`；模型可对单条命令请求更高权限，**批准权在 harness**。
- Windows 上使用受限令牌 + ACL 白名单实现同等语义。

**OpenHands**
- 动作是封闭词表（`CmdRunAction` / `FileEditAction` / `IPythonRunCellAction` …），每个动作返回带类型 Observation，全部写入 EventStream——可重放、可审计。
- 执行在 Docker 容器内（ActionExecutionServer，REST 接收 action）；另有 `process`（不安全）与 `remote` provider。
- 设计取向：给 Agent 完整 Linux 环境，但把它关在一次容器里；最坏情况是删容器。

**MCP shell server 生态**
- 共同骨架：`ALLOWED_COMMANDS` 白名单 + `execFile(shell:false)` 不走 `sh -c` + 超时 + 输出上限 + 目录白名单 + 审计日志。`shell-mcp` 加到 8 层（含符号链接解析、环境变量清洗、硬编码黑名单）。
- 明确警告：白名单只管可执行文件名，不管被允许程序的副作用（`find -exec`、`awk`、`python`、`env` 都能再开 shell）。
- 标准侧：MCP Security Standard `MCP-EXEC-02` 要求命令白名单、执行前校验、拒绝路径存在、白名单最小化。

**NVIDIA OpenShell / AgentScope Java Harness**
- OpenShell：沙箱内策略可被 Agent「提议」，但默认挂起等人工批准，Agent 不能自批；文件系统与进程限制在沙箱启动时固定。附带「策略证明器」用形式化方法核验策略实际授予的权限。
- AgentScope Harness：三种文件系统模式（本机+Shell / 远端共享存储 / 沙箱执行）。远端共享存储模式**默认不注册 Shell 工具**——按场景裁剪能力面是正当设计，不是缺陷。
- 这条对 Corpit 有直接参考价值：能力面应当按 corp / agent 配置裁剪，而不是全局一刀切。

**macOS/Linux 隔离原语现状**
- macOS：`sandbox-exec` + SBPL 文本策略（`(deny file-write*)` 再精确 `allow`），Apple 已标记 deprecated，但系统仍提供；主流实现（Claude Code、DSHCode、ai-jail）都在启动时做功能探测，探测失败则 fail-closed。
- Linux：bubblewrap（mount namespace，优先）/ Landlock（5.13+，无需 root，旧内核 ABI 报 partial）/ seccomp 叠加。

## 五、Corpit 落地方案

前提约束（来自现有代码，不新造轮子）：

- 已有：`SandboxManager.Evaluate`（命令风险分类 `builtinRiskMap` 覆盖 go/npm/python/git 常用命令）、`IsAbsoluteCommandBlacklist`、`ToolApprovalManager`（allow / deny / always_allow / always_deny + Web 审批卡片 + SessionRule）、组织级 `ResourceFile/ActionExecute` 权限、`ResolveAgentScopeDir` 工作区解析、审计日志、`UvManager` 的 `exec.CommandContext` 范式。
- 缺口：MCP 桥没有沙箱钩子；没有命令执行器。

### 方案 A：最小可用（1 天量级）

新增 `corpit_run_shell`，工具内联做四件事：绝对黑名单 → `SandboxManager.Evaluate` → 需要时 `ToolApproval.RequestApproval` → `exec.CommandContext("/bin/sh","-c",cmd)`。

- 参数：`command`（必填）、`cwd`（相对作用域）、`timeout_sec`（默认 120，上限 600）。
- 输出：`stdout` / `stderr` / `exit_code` / `duration_ms`，各截断 64 KiB。
- 环境变量清洗：剔除 `*_KEY`、`*_TOKEN`、`*_SECRET`、`AWS_*`。
- 适用：本机开发、内部可信 corp。

### 方案 B：推荐（方案 A + 三层收口，3–5 天）

1. **并发与生命周期**：每 agent 串行（复用 uvbridge 的 per-corp mutex 模式），防止并发 shell 互踩工作区。
2. **门控位置下移**：把 `EvaluateTool` 接进 `bridgeHandler`（`server.go:678` 附近），对所有工具统一生效，而不是只在新工具里做。这样 `corpit_write_file` 也顺带被沙箱覆盖，补上当前「MCP 工具绕过沙箱」的注释所承认的缺口。
3. **审批带回房间**：enforcer 目前 `roomID=""`。调度器已有 room 级 `ToolApprovalCallback`；shell 工具应从调度上下文取 roomID，让审批卡片落到正确房间。
4. **OS 沙箱**：`exec.Command("/usr/bin/sandbox-exec","-p",profile,"--",cmd)`（macOS）与 `bwrap --ro-bind / / --bind <scope> <scope> --dev /dev --`（Linux）。profile 生成写死为「默认允许读、拒绝写、放行 scope 与 TMPDIR、禁网」。探测失败 → fail-closed，与主流实现一致。
5. **能力开关**：`corp` 级 `shell_enabled` + agent 级 `permission_mode` 复用现有 tier（restricted 仅 safe 命令、open 放行 moderate、supervised 逐条审批）。

### 方案 C：容器化（长期）

对齐 OpenHands/OpenShell：每 room 一个容器，`workspace` bind mount，网络默认关闭，容器状态随会话保留。收益是彻底隔离，成本是部署复杂度与冷启动。当前 `Dockerfile` 只服务自身进程，需要额外的 sandbox 镜像与编排。

### 对照

| 维度 | A | B | C |
|---|---|---|---|
| 动态门禁可用 | 是 | 是 | 是 |
| 越界防护 | 字符串级 | 字符串 + 内核级 | 机器级 |
| 审批疲劳 | 中 | 低（沙箱内免审） | 低 |
| 实现成本 | 低 | 中 | 高 |
| 跨平台 | 是 | macOS/Linux 需双实现 | 统一 |

建议先落 B 的 1–3（约 2 天即可解锁 `go test` 类任务），第 4 项单独排期。

## 六、改动清单（方案 B）

| 文件 | 改动 |
|---|---|
| `internal/mcp/tools_shell.go`（新增） | 注册 `corpit_run_shell`；schema、参数校验、结果截断 |
| `internal/mcp/server.go:517` | `registerAllTools` 增加 `registerShellTools` |
| `internal/mcp/server.go:678` | `bridgeHandler` 前置沙箱判定，deny 直接返回错误给模型 |
| `internal/mcp/tool_permissions.go:18` | 映射 `corpit_run_shell → ResourceFile/ActionExecute` |
| `internal/engine/sandbox_enforcer.go:310` | `toSandboxRequest` 增加 `corpit_run_shell`（读 `command`、`cwd`） |
| `internal/engine/shell_exec.go`（新增） | 进程执行：cwd 限定、超时、env 清洗、输出截断、审计 |
| `internal/engine/shell_sandbox_darwin.go` / `_linux.go` | Seatbelt / bwrap profile 生成与探测 |
| `internal/config/config.go` | corp 级 `shell_enabled`、超时与输出上限默认值 |
| `docs/design/DSN_26_*.md` | 补一节：MCP 桥作为第二判定点 |

复用而非重写：`IsAbsoluteCommandBlacklist`、`SandboxManager.Evaluate`、`ClassifyCommand`、`ToolApprovalManager.RequestApprovalBoundary`、`AuditLogger`。

## 七、风险与未决

1. **审批死锁**：`RequestApproval` 默认阻塞 5 分钟。无人值守的自动群聊里，shell 审批会卡住整轮。需要「无人在场 → 降级为 deny」的显式策略，或 turn 级超时。
2. **多 agent 共享工作区**：日志里已出现 `gate.sh` 写入碰撞（同一路径 last-writer-wins），Agent 自己也因此定了「单一写入者」规则。shell 一旦并发，碰撞面更大。至少要做到 per-agent 串行 + 写入路径审计。
3. **解释器逃逸**：白名单对 `sh -c`、`find -exec`、`awk`、`python -c` 无效。字符串级判定只能当「减少误触」，不能当安全边界；真正的边界必须靠 OS 沙箱。
4. **`sandbox-exec` 弃用**：Apple 已标记 deprecated。需要启动探测 + fail-closed，并在文档里写明「这是意外防护，不是对抗恶意代码的边界」。
5. **网络**：动态门禁真正需要的是 `go mod download`、`npm install` 这类网络访问。全禁会阻断正常工作流；建议默认拒绝 + 域名白名单 + 首次访问走审批，与 Claude Code 同构。
6. **Python 桥定位**：`corpit_run_python_script` 的白名单机制与 shell 工具的定位需要写清：前者是「预置可信脚本」，后者是「通用命令」。不要把 shell 塞进 Python 白名单，那会把 DSN_32 的结构性安全（路径不可拼接）破坏掉。

## 八、参考资料

- Anthropic, Beyond permission prompts: making Claude Code more secure and autonomous — https://www.anthropic.com/research/claude-code-sandboxing
- Anthropic, How we contain Claude across products — https://www.anthropic.com/research/how-we-contain-claude
- Claude Code Docs, Configure the sandboxed Bash tool — https://code.claude.com/docs/en/sandboxing
- Claude Code Docs, Settings（permissions / sandbox 键） — https://code.claude.com/docs/en/settings
- 中文整理：权限怎么配：allow、ask、deny，再加一层沙箱 — https://www.claude-cn.org/posts/claude-code-permissions-sandbox
- 中文整理：开了沙箱也要确认了：沙箱内 Bash 默认走正常权限流程 — https://www.claude-cn.org/posts/Claude-code-sandbox-bash-permission-default.html
- OpenAI, Inside the Codex sandbox — https://openai.com/index/inside-the-codex-sandbox
- OpenAI, Agent approvals & security — https://developers.openai.com/codex/agent-approvals-security
- OpenHands, Runtime Architecture — https://docs.openhands.dev/openhands/usage/architecture/runtime
- OpenHands, Sandboxes Overview — https://docs.openhands.dev/openhands/usage/sandboxes/overview
- tumf/mcp-shell-server — https://github.com/mcp-research/tumf__mcp-shell-server
- shell-mcp（8 层防护实现） — https://github.com/kg912/shell-mcp
- MCP Security Standard, MCP-EXEC-02 Command Allowlisting — https://mcp-security-standard.org/en/v0.1.0/controls/exec/mcp-exec-02-command-allowlisting
- NVIDIA OpenShell 运行时权限控制（中文报道） — https://news.qq.com/rain/a/20260929A000PH00
- AgentScope Java Harness 内置工具与沙箱（中文报道） — https://news.qq.com/rain/a/20260515A02FZG00
- 沙箱隔离后端对比：bwrap / Landlock / Seatbelt / Windows ACL — https://blog.gitcode.com/e5bb6131374117132ee69744cf5aa15c.html
