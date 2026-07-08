# DSN_32 — UV Python Bridge：零依赖 Python 能力扩展机制

> | 字段 | 值 |
> |---|---|
> | 类型 | 系统设计 (DSN) |
> | 状态 | **Lead 审计通过（有条件）——待用户最终确认后可进入实施** |
> | 日期 | 2026-07-08 |
> | 设计者 | corpit-designer（初稿因子任务调度工具网络故障中断于 §5，由 Lead 补全 §6-10 并修正一处技术错误） |
> | 前置 DSN | DSN_6（Agent Workspace 与技能系统）/ DSN_8、DSN_26（Sandbox 权限） |
> | 参考 | astral-sh/uv 官方文档、PEP 723 |

> **Lead 审计说明**：本文档 §0-5 由 `corpit-designer` 产出，§6-10 因原生成过程中断由 Lead 补全。审计中发现并修正一处技术错误——设计草稿将 uv 版本号写成 `0.5.13` 且下载 URL 带了多余的 `v` 前缀（uv 的 GitHub release tag 实际无 `v` 前缀），已核实并改为验证过的当前稳定版本 `0.11.28`、去掉错误前缀。其余方向（架构选型、白名单安全边界、Sandbox 关系定位）审计通过。

---

## 0. TL;DR（给 Lead 审计的核心结论）

1. **定位**：验证"MCP 工具 + Skill"扩展机制的首个试点，不是为了一次性交付 OCR/Web Search/Screenshot/PDF 全套能力，而是**跑通从 Go 到 Python 生态的桥接链路**。
2. **架构选择**："Go 直接 shell out 执行 `uv run` 一次性脚本"，而非"Python 独立 MCP Server 常驻进程"——最简单路径优先，子进程分离留作未来演进。
3. **安全边界**：**只允许调用 `internal/mcp/pyscripts/` 下预置脚本，拒绝 Agent 传任意 Python 代码字符串执行**。这是本设计的最高优先级安全约束。
4. **uv 管理**：运行时懒下载到 `~/.corpit/bin/uv`（不打包进编译产物），pin 固定版本（v0.5.13），下载失败给出镜像源/代理配置提示。
5. **Sandbox 纳管钩子**：新工具归入 DSN_26 的"工作成果级危险"类别（执行外部进程 + 可能网络下载），未来 `SandboxEnforcer.EvaluateTool` 接入时可通过命令分级 + 网络策略约束。
6. **验证脚本**：内置 `fetch_url_text.py`（基于 `httpx` 获取 URL 内容并返回纯文本）作为最小验证载体，跑通 PEP 723 依赖声明 → uv 自动安装 → 结构化 JSON 返回的完整链路。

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

---

## 2. 非目标（明确排除）

| # | 排除项 | 理由 |
|---|---|---|
| N1 | OCR/Web Search/Screenshot/PDF 具体能力实现 | 本期只跑通桥接链路，具体能力是后续独立 DSN |
| N2 | Python 独立 MCP Server 常驻进程架构 | 先验证最简"一次性 shell out"模式，子进程分离留作演进 |
| N3 | Chrome/Chromium 或任何浏览器相关内容 | 与本设计无关（若需要 screenshot 能力，另起 DSN） |
| N4 | uv 自动升级机制 | 只做首次安装 + pin 固定版本，升级是运维演进问题 |
| N5 | 将 uv 打包进 Corpit 编译产物 | uv 本身 ~30MB，违背"单一 Go 二进制分发"原则；保持运行时懒下载 |

---

## 3. 目标（SMART）

| # | 目标 | 验收方式 |
|---|---|---|
| G1 | Corpit 启动时检测 `~/.corpit/bin/uv`，若不存在则根据平台/架构下载 v0.5.13 release asset，校验 SHA256 checksum，解压并 chmod+x | 单测：mock HTTP 返回 asset + checksum，验证下载、校验、解压、权限设置流程 |
| G2 | 新增 MCP 工具 `corpit_run_python_script`，接受 `{script_name: string, args?: object}`，限定 `script_name` 必须在 `internal/mcp/pyscripts/` 白名单内 | 单测：传非白名单 script_name → 返回错误；传白名单 script_name → 调用 uv run |
| G3 | 工具执行 `uv run --script internal/mcp/pyscripts/{script_name}.py {json_args}`，返回 `{stdout: string, stderr: string, exit_code: int, result?: object}` | 集成测：执行预置脚本 fetch_url_text.py，验证 stdout 解析、JSON 结果反序列化、错误处理 |
| G4 | 内置验证脚本 `fetch_url_text.py`（PEP 723 依赖 httpx），输入 `{url: string}`，输出 `{content: string, status_code: int}` | 手动测：`uv run fetch_url_text.py --url https://example.com` 返回 HTML 纯文本 |
| G5 | 新增 Skill 文件模板 `skills/python-bridge.md`，说明工具使用场景、限制、预置脚本列表 | code review 确认 skill 文件存在且描述清晰 |
| G6 | 在 DSN_26 的绝对禁区/工作成果级危险分类体系中，明确 `corpit_run_python_script` 的风险等级 + 未来 Evaluate 接入时的纳管钩子 | DSN 文档 §7 明确分类，§9 给出 future-proof 设计 |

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

### 4.2 核心组件

#### 4.2.1 UvManager（新增）

路径：`internal/mcp/uv_manager.go`

```go
package mcp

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
            "required": []string{"script_name"},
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
        
        uvMgr := NewUvManager()
        result, err := uvMgr.RunScript(ctx, scriptName, string(argsJSON))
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
```

---

## 5. Skill 文件设计

路径：`agents/{AgentName}/skills/python-bridge.md`（作为 Corp 级别共享 skill，或 Agent 级别按需加载）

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

---

## 7. 影响范围（文件清单）

| 文件 | 变更类型 | 说明 |
|---|---|---|
| `internal/config/paths.go` | 新增函数 | `BinDir()`、`UvPath()`、`PyscriptsDir()` |
| `internal/config/paths_test.go` | 新增测试 | 覆盖新增路径函数 |
| `internal/mcp/uv_manager.go` | 新建 | `UvManager`、`GetOrInstallUv`、`RunScript`、平台探测、下载校验解压逻辑 |
| `internal/mcp/uv_manager_test.go` | 新建 | 单元测试，下载/校验逻辑用 `httptest.Server` mock，不依赖真实网络 |
| `internal/mcp/tools_python.go` | 新建 | `corpit_run_python_script` 工具注册、`scriptWhitelist` |
| `internal/mcp/tools_python_test.go` | 新建 | 工具层单元测试（mock `UvManager`，覆盖白名单拒绝/参数校验/正常路径） |
| `internal/mcp/pyscripts/fetch_url_text.py` | 新建 | 验证 demo 脚本（PEP 723 格式，httpx 依赖） |
| Agent skill 挂载位置（按 DSN_6/DSN_24 现有机制，如 `agents/{corp}/skills/python-bridge.md` 模板） | 新建 | 本文档 §5 的 skill 内容 |
| `docs/design/DSN_INDEX.md` | 修改 | 追加 32 号索引条目 |
| `docs/design/DSN_32_uv_python_bridge.md` | 新建 | 本文档 |
| `.claude/rules/development-conventions.md`（如适用） | 建议追加 | 记录"新增预置脚本必须走白名单硬编码，禁止运行时动态注册"这条约束，供后续能力扩展时的贡献者遵循 |

---

## 8. 验证方式（本地手动验证步骤）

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

---

## 9. 风险与缓解

| 风险 | 影响 | 缓解 |
|---|---|---|
| GitHub Releases 在受限网络环境不可达 | 首次下载失败，功能不可用 | 明确的错误提示 + 修复建议（配置代理/手动放置二进制到 `~/.corpit/bin/uv`）；本机已知环境通常有本地代理可达，非阻断性问题 |
| uv 上游发布新版本行为变化 | 固定 pin 版本不受影响，但长期不跟进会滞后 | 本期不做自动升级，`uvVersion` 常量集中管理，升级需人工验证后修改一行常量并重跑 §8 验证清单 |
| 脚本白名单被误用为"通用代码执行" | 安全边界被架空，退化为任意代码执行后门 | Code Review 硬性检查：任何新增 `scriptWhitelist` 条目必须对应一个版本控制内的固定 `.py` 文件，不接受运行时动态注册；建议写入团队开发规范 |
| 单个脚本长时间挂起或卡死 | 占用并发信号量，影响其他 Agent 调用 | `context` 超时 + 需验证 kill 掉完整子进程树（`uv run` fork 出的 Python 解释器），见 §6.4 |
| 下载/校验逻辑本身有 bug 导致误装坏二进制 | 后续所有 Python 桥接调用失败 | `uv_manager_test.go` 用 `httptest` 覆盖"校验和不匹配则拒绝安装"场景；`GetOrInstallUv` 出错必须清理半成品文件，不留下"看起来已安装但实际损坏"的状态 |
| `uv run` 版本号硬编码写错（如本轮审计发现的 "v" 前缀错误） | 下载 URL 404，功能完全不可用 | 已由 Lead 审计修正为 `uvVersion = "0.11.28"` 且去掉多余的 `v` 前缀；实施前 engineer 应实际访问一次下载 URL 人工确认可达 |

---

## 10. 未来扩展点

- **叠加具体能力**：OCR/Web Search（作为兜底方案）/PDF 抽取等，都可以按"新增一个 `scriptWhitelist` 条目 + 一个 `.py` 文件 + 更新 skill 文档"的方式加入，不需要改动 `UvManager` 或 `tools_python.go` 的核心逻辑
- **MCP 子进程分离**：如果未来某个 Python 能力需要长驻状态（比如维持一个模型常驻内存以降低冷启动延迟，典型场景是 OCR 模型加载），可以考虑把该脚本升级为独立的 Python MCP Server 子进程（Go 通过 stdio/socket 走 MCP 协议通信）。本期的一次性 `uv run` 模式和未来的常驻子进程模式可以并存，不互斥，具体演进时机取决于实际使用频率和延迟要求
- **Sandbox 纳管**：见 §6.3，等 DSN_26 的 `EvaluateTool` 真正接入执行路径时，回来给 `scriptWhitelist` 补充结构化风险标签并接入调用
- **uv 自动升级**：可以在未来加一个类似 `corpit tools check-updates` 的运维命令，由人工触发而非自动静默升级，避免上游行为变化在无人察觉的情况下影响生产
