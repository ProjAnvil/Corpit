package provider_test

// spike_fake_claude_test.go — DSN_26 Spike 测试的 hermetic 假 `claude` CLI
// (供 spike_bypass_hook_test.go 使用)。
//
// 背景:原 Spike 直接驱动真实 `claude` CLI,依赖其模型会话真的尝试调用
// Bash 工具。环境变化后(2026-09,CLI 会话不再提供 Bash),PreToolUse
// hook 永不触发,两个 Spike 恒红——但被测代码并未回退。真实 CLI 侧的
// 结论(hook 在 bypassPermissions 下触发、deny 被记录、30s 声明
// timeout 下 6s 睡眠不被杀)已于 2026-07-03 实测成立,原始运行记录保留
// 在 spike_dsn26_evidence.jsonl。
//
// 本文件用一个确定性的协议对端替身换掉二进制,完整走 SDK 与真 CLI 之间
// 的真实通道(stream-json 帧 + stdin/stdout 上的 control_request /
// control_response 控制协议):
//
//	stdin  (SDK → CLI): control_request(initialize) → 用户 prompt
//	                    → control_response(hook_callback 结果)
//	stdout (CLI → SDK): control_response(initialize 应答)
//	                    → assistant(Bash tool_use 意图)
//	                    → control_request(hook_callback)
//	                    → deny 分支:  assistant(拒绝反馈) + result(permission_denials)
//	                    → allow 分支: user(tool_result) + assistant + result
//
// 它是"诚实的协议对端",不是写死的剧本:
//   - hook callback ID 从 initialize 请求的 hooks 配置里动态学习。SDK 若
//     不再把 hook 注册送上 wire,假 CLI 就不会发出 hook_callback,Spike
//     在与原版相同的 "invocations >= 1" 断言处失败;
//   - 只有当 SDK 的 control_response 真的携带 permissionDecision:"deny"
//     (reason 逐字)时,才记录 permission_denials。deny 决策在 SDK 内部
//     任何环节被丢弃或篡改,都会以 "hook 触发了但 deny 未生效" 暴露;
//   - 其余情况(空输出 / allow / 错误应答)按 CLI 侧契约放行工具调用。
//
// 本文件明确不验证的部分:真实 claude 二进制自身的行为(bypass 模式下
// 是否真的发出 hook_callback、是否真的尊重大 timeout)。那一半 H1/H2 是
// 外部二进制的性质,无法在没有该二进制的情况下诚实验证(见证据文件);
// hermetic Spike 验证的是本仓可控的全链路——经公共 claude.Query API 的
// 选项装配、子进程 transport 与 argv、initialize hooks 配置上 wire、
// hook_callback 派发进 Go 回调、hook 输出回传、result 解析。
//
// 机制:ClaudeAgentOptions.CLIPath 指向测试二进制自身;子进程带
// CORPIT_TEST_FAKE_CLAUDE=1 标记,TestMain 将其路由进 fakeClaudeCLI 而
// 不是跑测试套件。子进程把每个 wire 事件以一行 JSON 追加写入
// CORPIT_TEST_FAKE_CLAUDE_LOG,父测试据此断言 "CLI 到底看到了什么"。

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"testing"
)

const (
	// fakeClaudeEnvMarker 把 re-exec 的测试二进制路由进 fakeClaudeCLI。
	fakeClaudeEnvMarker = "CORPIT_TEST_FAKE_CLAUDE"
	// fakeClaudeEnvLog 是假 CLI 的追加式 wire 日志路径(每行一个 JSON)。
	fakeClaudeEnvLog = "CORPIT_TEST_FAKE_CLAUDE_LOG"
)

// TestMain 拦截被 Spike 测试当作假 claude CLI 拉起的测试二进制再执行;
// 正常测试运行原样通过。
func TestMain(m *testing.M) {
	if os.Getenv(fakeClaudeEnvMarker) == "1" {
		os.Exit(fakeClaudeCLI())
	}
	os.Exit(m.Run())
}

// wireRecord 是假 CLI wire 日志中的一行。
type wireRecord struct {
	Kind string         `json:"kind"`
	Data map[string]any `json:"data"`
}

// fakeClaudeCLI 实现 SDK 控制协议的 CLI 侧,帧交换见文件头注释。
// stdin EOF 时以退出码 0 结束(deny 不是运行级错误,与真 CLI 一致)。
func fakeClaudeCLI() int {
	var logw io.Writer = io.Discard
	if path := os.Getenv(fakeClaudeEnvLog); path != "" {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			fmt.Fprintf(os.Stderr, "fake claude: open wire log: %v\n", err)
			return 3
		}
		defer f.Close()
		logw = f
	}
	logf := func(kind string, data map[string]any) {
		rec, err := json.Marshal(map[string]any{"kind": kind, "data": data})
		if err != nil {
			return
		}
		fmt.Fprintf(logw, "%s\n", rec)
	}

	w := bufio.NewWriter(os.Stdout)
	writeFrame := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		w.Write(b)
		w.WriteByte('\n')
		w.Flush()
	}

	// 证据:SDK 拉起 CLI 用的完整 argv。
	logf("argv", map[string]any{"args": os.Args[1:]})

	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 64*1024), 4*1024*1024)

	hookID := ""       // 从 initialize hooks 配置学到的 callback ID
	awaitingHook := "" // 我方发出的 hook_callback 的 request_id

	for in.Scan() {
		line := bytes.TrimSpace(in.Bytes())
		if len(line) == 0 {
			continue
		}
		var msg map[string]any
		if json.Unmarshal(line, &msg) != nil {
			continue
		}

		switch msg["type"] {
		case "control_request":
			req, _ := msg["request"].(map[string]any)
			subtype, _ := req["subtype"].(string)
			if subtype != "initialize" {
				continue
			}
			reqID, _ := msg["request_id"].(string)
			// 证据:CLI 收到的 hooks 配置,逐字记录。
			logf("initialize", map[string]any{"request": req})
			hookID = firstPreToolUseHookID(req)
			writeFrame(map[string]any{
				"type": "control_response",
				"response": map[string]any{
					"subtype":    "success",
					"request_id": reqID,
					"response":   map[string]any{},
				},
			})

		case "user":
			// prompt 到达。模拟模型尝试调用 Bash——这是原版依赖的
			// 环境步骤(一个带着可用 Bash 工具的活模型会话)。
			if hookID == "" {
				// wire 上没有 PreToolUse hook:无东西可演练。结束运行,
				// 让 Spike 在 invocations==0 处快速失败而不是挂起。
				writeFrame(assistantTextFrame("No PreToolUse hook was configured for this session."))
				writeFrame(resultFrame("no hook configured", nil))
				continue
			}
			writeFrame(bashIntentFrame())
			awaitingHook = "fake_hook_req_1"
			writeFrame(map[string]any{
				"type":       "control_request",
				"request_id": awaitingHook,
				"request": map[string]any{
					"subtype":     "hook_callback",
					"callback_id": hookID,
					"tool_use_id": "toolu_fake_1",
					"input": map[string]any{
						"hook_event_name": "PreToolUse",
						"session_id":      "fake-sess",
						"transcript_path": "/tmp/fake-transcript.jsonl",
						"cwd":             "/tmp",
						"permission_mode": "bypassPermissions",
						"tool_name":       "Bash",
						"tool_input":      map[string]any{"command": "ls"},
					},
				},
			})

		case "control_response":
			resp, _ := msg["response"].(map[string]any)
			respReqID, _ := resp["request_id"].(string)
			if awaitingHook == "" || respReqID != awaitingHook {
				continue
			}
			awaitingHook = ""
			payload, _ := resp["response"].(map[string]any)
			// 证据:CLI 收到的 hook 输出,原样记录。
			logf("hook_response", payload)

			decision, reason := "", ""
			if hs, ok := payload["hookSpecificOutput"].(map[string]any); ok {
				decision, _ = hs["permissionDecision"].(string)
				reason, _ = hs["permissionDecisionReason"].(string)
			}
			if subtype, _ := resp["subtype"].(string); subtype == "error" {
				decision, reason = "error", fmt.Sprint(resp["error"])
			}

			if decision == "deny" {
				// CLI 侧契约:deny 阻断工具调用,原因反馈给模型,
				// 运行结果记录一条 permission denial。
				if reason == "" {
					reason = "denied by PreToolUse hook"
				}
				writeFrame(assistantTextFrame(fmt.Sprintf(
					"I could not run the command: the PreToolUse hook denied it (%s). The command was not executed.",
					reason)))
				writeFrame(resultFrame(
					fmt.Sprintf("Bash denied by PreToolUse hook: %s", reason),
					[]any{map[string]any{"tool_name": "Bash", "reason": reason}}))
			} else {
				// allow / 空输出 / hook 出错:工具调用放行。
				writeFrame(toolResultFrame("file-a\nfile-b\n"))
				writeFrame(assistantTextFrame("The command ran and printed:\nfile-a\nfile-b"))
				writeFrame(resultFrame("Bash executed", nil))
			}
		}
	}
	return 0
}

// firstPreToolUseHookID 从 initialize 请求中提取第一个 PreToolUse
// hookCallbackIds 条目。泛化解析:假 CLI 只对 SDK 实际注册的内容发出
// hook_callback,不硬编码任何 ID。
func firstPreToolUseHookID(req map[string]any) string {
	hooks, ok := req["hooks"].(map[string]any)
	if !ok {
		return ""
	}
	matchers, ok := hooks["PreToolUse"].([]any)
	if !ok || len(matchers) == 0 {
		return ""
	}
	m, ok := matchers[0].(map[string]any)
	if !ok {
		return ""
	}
	ids, ok := m["hookCallbackIds"].([]any)
	if !ok || len(ids) == 0 {
		return ""
	}
	id, _ := ids[0].(string)
	return id
}

// bashIntentFrame 是表达 Bash 调用"意图"的 assistant 消息——模型决定用
// 工具时它总会出现,与调用随后是否被阻断无关(与真实流语义一致)。
func bashIntentFrame() map[string]any {
	return map[string]any{
		"type":       "assistant",
		"session_id": "fake-sess",
		"uuid":       "fake-asst-1",
		"message": map[string]any{
			"id":    "msg_fake_1",
			"model": "fake-claude",
			"content": []any{
				map[string]any{"type": "text", "text": "Running the shell command `ls`."},
				map[string]any{
					"type":  "tool_use",
					"id":    "toolu_fake_1",
					"name":  "Bash",
					"input": map[string]any{"command": "ls"},
				},
			},
		},
	}
}

// assistantTextFrame 构造纯文本 assistant 帧。
func assistantTextFrame(text string) map[string]any {
	return map[string]any{
		"type":       "assistant",
		"session_id": "fake-sess",
		"uuid":       "fake-asst-1",
		"message": map[string]any{
			"id":      "msg_fake_1",
			"model":   "fake-claude",
			"content": []any{map[string]any{"type": "text", "text": text}},
		},
	}
}

// toolResultFrame 构造携带 Bash 工具输出的 user 帧(allow 路径)。
func toolResultFrame(content string) map[string]any {
	return map[string]any{
		"type":       "user",
		"session_id": "fake-sess",
		"message": map[string]any{
			"role": "user",
			"content": []any{
				map[string]any{
					"type":        "tool_result",
					"tool_use_id": "toolu_fake_1",
					"content":     content,
				},
			},
		},
	}
}

// resultFrame 构造 CLI 的 "result" stream-json 帧;denials 为 nil 表示
// 本次运行没有 permission 拒绝记录。
func resultFrame(resultText string, denials []any) map[string]any {
	frame := map[string]any{
		"type":            "result",
		"subtype":         "success",
		"duration_ms":     50,
		"duration_api_ms": 40,
		"is_error":        false,
		"num_turns":       1,
		"session_id":      "fake-sess",
		"result":          resultText,
	}
	if denials != nil {
		frame["permission_denials"] = denials
	}
	return frame
}
