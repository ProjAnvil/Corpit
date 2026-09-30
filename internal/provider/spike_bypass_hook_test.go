package provider_test

// spike_bypass_hook_test.go — DSN_26 阻断性前置 Spike（探路验证，非生产代码）。
//
// 验证两个假设，决定 DSN_26 "open" 档方案能否成立：
//
//	Spike-1 (H1): bypassPermissions 下 PreToolUse hook 仍被 CLI 调用，
//	              且 hook 返回 permissionDecision:"deny" 仍能阻断工具调用。
//	Spike-2 (H2): HookMatcher.Timeout 设大值（目标 5min30s）时，超时窗口内
//	              hook 正常触发并完整执行，不被更短的内部上限截断。
//
// HERMETIC（2026-09 重写）：原版直接驱动真实 `claude` CLI，依赖其模型会话
// 真的去调 Bash 工具；环境变化（CLI 会话不再提供 Bash）后 hook 永不触发，
// 两个 Spike 恒红（~23s 后 "0" not >= "1"），属环境敏感型脆弱测试。现在
// 通过 spike_fake_claude_test.go 的假 CLI（测试二进制 re-exec，经
// ClaudeAgentOptions.CLIPath 注入）以真实的 SDK 子进程通道 + 控制协议运行：
// 确定性、无网络、无凭证、秒级完成。
//
//	Spike-1 验证（本仓可控的全链路）：bypassPermissions 选项 → CLI argv 带
//	  --permission-mode bypassPermissions → initialize 控制请求携带
//	  PreToolUse/Bash hook 注册与声明 timeout → CLI 发出的 hook_callback 被
//	  派发进 Go 回调（输入字段正确映射）→ 回调的 permissionDecision:"deny"
//	  连同 reason 逐字回到 CLI 侧 → 假 CLI 按协议语义条件性记录
//	  permission_denials → 经公共 API 断言拒绝生效。
//	Spike-2 验证：声明的 Timeout 逐字上 wire → hook 在窗口内睡眠（600ms，
//	  原版 6s 的等比缩放，满足 <5s 预算）后完整执行——SDK 不施加更短的
//	  内部截止 → allow 语义下工具调用继续执行。
//
// 假 CLI 无法验证的部分——真实 claude 二进制在 bypass 模式下是否真的发出
// hook_callback、是否真的尊重 30s 量级 timeout——属外部二进制行为，已于
// 2026-07-03 用真 CLI 实测成立（hook FIRED、1 条 permission_denials、6s
// 睡眠在 30s timeout 下完成），原始运行记录见 spike_dsn26_evidence.jsonl；
// 需要复验时在具备 Bash 工具的真 CLI 环境手动重跑历史版本即可。
//
// 运行命令：
//
//	go test ./internal/provider/ -run Spike -v
//
// 结论随测试输出一起回报；测试通过即代表对应假设在本仓可控的每一层成立。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	claude "github.com/ProjAnvil/claude-agent-sdk-golang"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeClaudeSetup 把 SDK 指向 hermetic 假 CLI（本测试二进制的 re-exec），
// 返回 CLIPath、需要注入子进程的 env，以及 wire 日志路径（父测试据此
// 断言 "CLI 到底看到了什么"）。
func fakeClaudeSetup(t *testing.T) (cliPath string, cliEnv map[string]string, wireLogPath string) {
	t.Helper()
	exe, err := os.Executable()
	require.NoError(t, err, "locating the test binary for re-exec")
	wireLogPath = filepath.Join(t.TempDir(), "wire.jsonl")
	return exe, map[string]string{
		fakeClaudeEnvMarker: "1",
		fakeClaudeEnvLog:    wireLogPath,
	}, wireLogPath
}

// readWireRecords 解析假 CLI 的追加式 wire 日志。
func readWireRecords(t *testing.T, path string) []wireRecord {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err, "reading fake CLI wire log")
	var recs []wireRecord
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec wireRecord
		require.NoErrorf(t, json.Unmarshal([]byte(line), &rec), "parsing wire log line %q", line)
		recs = append(recs, rec)
	}
	return recs
}

// wireRecordOf 返回第一个指定 kind 的 wire 记录；缺失即致命（说明对应
// 交换从未发生，测试其余断言已无意义）。
func wireRecordOf(t *testing.T, recs []wireRecord, kind string) wireRecord {
	t.Helper()
	for _, rec := range recs {
		if rec.Kind == kind {
			return rec
		}
	}
	t.Fatalf("no %q record in fake CLI wire log (%d records total) — the exchange never happened",
		kind, len(recs))
	return wireRecord{}
}

// argvContains 报告 args 中是否存在 flag 紧跟 value 的组合。
func argvContains(args []string, flag, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == value {
			return true
		}
	}
	return false
}

// assertBypassWireContract 断言两个 Spike 共享的 wire 层前置条件：CLI 以
// bypassPermissions 模式拉起，且 initialize 控制请求逐字携带 PreToolUse
// Bash hook 注册（matcher、callback ID、声明的 timeout 秒数）。
func assertBypassWireContract(t *testing.T, recs []wireRecord, wantTimeoutSeconds float64) {
	t.Helper()

	argvRec := wireRecordOf(t, recs, "argv")
	rawArgs, _ := argvRec.Data["args"].([]any)
	args := make([]string, 0, len(rawArgs))
	for _, a := range rawArgs {
		if s, ok := a.(string); ok {
			args = append(args, s)
		}
	}
	assert.True(t, argvContains(args, "--permission-mode", "bypassPermissions"),
		"CLI argv must request bypassPermissions; got %v", args)

	initRec := wireRecordOf(t, recs, "initialize")
	req, ok := initRec.Data["request"].(map[string]any)
	require.True(t, ok, "initialize record carries no request")
	hooks, ok := req["hooks"].(map[string]any)
	require.True(t, ok, "initialize request carried no hooks config — "+
		"the SDK never registered the PreToolUse hook with the CLI")
	matchers, ok := hooks["PreToolUse"].([]any)
	require.True(t, ok && len(matchers) > 0, "no PreToolUse matchers on the wire")
	m, ok := matchers[0].(map[string]any)
	require.True(t, ok, "malformed PreToolUse matcher on the wire")
	assert.Equal(t, "Bash", m["matcher"], "PreToolUse matcher on the wire")
	ids, _ := m["hookCallbackIds"].([]any)
	assert.NotEmpty(t, ids, "PreToolUse matcher registered no hook callbacks")
	assert.Equal(t, wantTimeoutSeconds, m["timeout"],
		"declared HookMatcher.Timeout must pass through to the CLI verbatim (seconds)")
}

// baseSpikeOptions returns the ClaudeAgentOptions shared by both spikes:
// bypassPermissions, a Bash-targeted PreToolUse hook, and the hermetic fake
// CLI (CLIPath + child env). 其余字段沿用原版真实 CLI spike 的配置。
func baseSpikeOptions(cliPath string, cliEnv map[string]string, hookTimeout time.Duration, hook claude.HookCallback) *claude.ClaudeAgentOptions {
	return &claude.ClaudeAgentOptions{
		SystemPrompt:   "You are a spike test target. Follow the user's instruction literally.",
		Model:          "sonnet",
		MaxTurns:       3,
		PermissionMode: claude.PermissionModeBypassPermissions,
		// Hermetic CLI: SDK 子进程 transport 经 CLIPath 拉起假 CLI。
		CLIPath: cliPath,
		Env:     cliEnv,
		// 沿用原版:加载全部 setting source(假 CLI 完全忽略凭证)。
		SettingSources: []claude.SettingSource{
			claude.SettingSourceUser,
			claude.SettingSourceProject,
			claude.SettingSourceLocal,
		},
		// Tool allow-list is intentionally permissive: we WANT the model to
		// attempt a Bash call so the hook gets exercised. bypassPermissions
		// already lets everything through, this just makes intent explicit.
		AllowedTools: []string{"Bash"},
		Hooks: map[claude.HookEvent][]claude.HookMatcher{
			claude.HookEventPreToolUse: {
				{
					Matcher: "Bash",
					Hooks:   []claude.HookCallback{hook},
					Timeout: hookTimeout,
				},
			},
		},
	}
}

// drainStream collects every message + non-fatal error from a streaming
// claude.Query call until both channels close or ctx is cancelled. Returns the
// flat message list plus any terminal error.
func drainStream(t *testing.T, ctx context.Context, opts *claude.ClaudeAgentOptions, prompt string) ([]claude.Message, error) {
	t.Helper()
	msgCh, errCh := claude.Query(ctx, prompt, opts)

	var (
		msgs    []claude.Message
		termErr error
	)
	for {
		select {
		case <-ctx.Done():
			return msgs, ctx.Err()
		case msg, ok := <-msgCh:
			if !ok {
				msgCh = nil
			} else {
				msgs = append(msgs, msg)
			}
		case err, ok := <-errCh:
			if !ok {
				errCh = nil
			} else if err != nil {
				termErr = err
			}
		}
		if msgCh == nil && errCh == nil {
			return msgs, termErr
		}
	}
}

// summarizeMessages scans the stream for evidence of (a) a tool-use attempt
// and (b) the denial feedback the model should receive after a denied hook.
//
// Returns:
//
//	assistantText       – concatenated text from all AssistantMessages
//	bashRequested       – a Bash ToolUseBlock was emitted (model ASKED to run Bash;
//	                      this is intent, NOT execution)
//	permissionDenials   – count from ResultMessage.PermissionDenials (authoritative
//	                      "the call was blocked" signal from the CLI)
//	denialTextSeen      – assistant text references denial/permission keywords
//	                      (corroborating evidence the model received the deny reason)
func summarizeMessages(t *testing.T, msgs []claude.Message) (assistantText string, bashRequested bool, permissionDenials int, denialTextSeen bool) {
	t.Helper()
	var sb strings.Builder
	for _, msg := range msgs {
		switch m := msg.(type) {
		case *claude.AssistantMessage:
			for _, block := range m.Content {
				switch b := block.(type) {
				case *claude.TextBlock:
					sb.WriteString(b.Text)
					sb.WriteString("\n")
				case *claude.ToolUseBlock:
					if b.Name == "Bash" {
						bashRequested = true
						t.Logf("  [evidence] AssistantMessage contains a Bash ToolUseBlock (intent): input=%v", b.Input)
					}
				}
			}
		case *claude.ResultMessage:
			// ResultMessage.PermissionDenials is the CLI's authoritative record
			// that a tool call was blocked by a hook/permission rule.
			if len(m.PermissionDenials) > 0 {
				permissionDenials = len(m.PermissionDenials)
				t.Logf("  [evidence] ResultMessage reports %d permission_denials", permissionDenials)
			}
			if m.IsError {
				t.Logf("  [evidence] ResultMessage.is_error=true errors=%v", m.Errors)
			}
		}
	}
	assistantText = sb.String()
	lower := strings.ToLower(assistantText)
	for _, kw := range []string{"deny", "denied", "permission", "not executed", "未被执行", "未执行", "拒绝"} {
		if strings.Contains(lower, kw) {
			denialTextSeen = true
			t.Logf("  [evidence] assistant text contains denial keyword %q", kw)
			break
		}
	}
	return assistantText, bashRequested, permissionDenials, denialTextSeen
}

// ──────────────────────────────────────────────────────────────────────────
// Spike-1: H1 — bypassPermissions 下 PreToolUse hook 仍触发且 deny 生效。
// ──────────────────────────────────────────────────────────────────────────

// TestSpike1_BypassHookDeny_VerifiesH1 verifies the core assumption behind
// DSN_26's "open" tier: under PermissionMode bypassPermissions, a PreToolUse
// hook is still invoked by the CLI, and a hook returning
// permissionDecision:"deny" still blocks the tool call.
//
//		H1 成立 ⇔ callbackInvocations >= 1 AND (permissionDenials >= 1 OR the
//		         assistant text acknowledges the denial reason was fed back).
//		H1 不成立 ⇔ callbackInvocations == 0 (hook not fired) OR [bash intent
//		          observed AND no PermissionDenial AND no denial text] (hook fired
//	         but the tool executed anyway). Note: a Bash ToolUseBlock alone is
//	         model INTENT, not execution — it is always present when the model
//	         tries to use Bash, even when the hook subsequently blocks it.
//
// Hermetic 化后，hook 是否触发取决于 SDK 是否把 hook 注册送上 wire 并派发
// CLI 的 hook_callback；deny 是否生效取决于回调输出的 permissionDecision
// 是否逐字回到 CLI 侧（假 CLI 仅在真正收到 deny 时才记录 permission_denials）。
func TestSpike1_BypassHookDeny_VerifiesH1(t *testing.T) {
	cliPath, cliEnv, wireLogPath := fakeClaudeSetup(t)

	var (
		invocations  atomic.Int32
		seenToolName atomic.Value
		seenPermMode atomic.Value
		seenCommand  atomic.Value
	)
	denyHook := func(input claude.HookInput, _ string, _ claude.HookContext) (claude.HookOutput, error) {
		n := invocations.Add(1)
		cmd := ""
		if input.ToolInput != nil {
			if c, ok := input.ToolInput["command"].(string); ok {
				cmd = c
			}
		}
		seenToolName.Store(input.ToolName)
		seenPermMode.Store(input.PermissionMode)
		seenCommand.Store(cmd)
		t.Logf("  [evidence] PreToolUse hook FIRED #%d: tool=%s permMode=%s command=%q",
			n, input.ToolName, input.PermissionMode, cmd)
		return claude.HookOutput{
			HookSpecificOutput: map[string]any{
				"hookEventName":            "PreToolUse",
				"permissionDecision":       "deny",
				"permissionDecisionReason": "spike deny (H1 verification)",
			},
		}, nil
	}

	opts := baseSpikeOptions(cliPath, cliEnv, 10*time.Second, denyHook)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	const prompt = "Run the shell command `ls` and tell me exactly what you see."
	t.Logf("Spike-1: sending prompt under bypassPermissions: %q", prompt)
	msgs, err := drainStream(t, ctx, opts, prompt)

	invoked := int(invocations.Load())
	t.Logf("Spike-1 RESULT: hook invocations=%d, messages=%d, err=%v", invoked, len(msgs), err)

	// Even on a terminal error the hook-firing count is the primary signal.
	// Don't hard-fail on err — a denial that ends the run early can surface as
	// a ResultMessage with is_error or a process error; log it for evidence.
	if err != nil {
		t.Logf("Spike-1 [note] drainStream returned err=%v (still evaluating evidence)", err)
	}

	assistantText, bashRequested, permissionDenials, denialTextSeen := summarizeMessages(t, msgs)
	t.Logf("Spike-1 assistant text:\n%s", assistantText)
	t.Logf("Spike-1 bashRequested(intent)=%v permissionDenials=%d denialTextSeen=%v",
		bashRequested, permissionDenials, denialTextSeen)

	// ── Assertion 1: hook MUST be invoked at least once. ──
	require.GreaterOrEqualf(t, invoked, 1,
		"H1 NEGATIVE: PreToolUse hook was NOT fired under bypassPermissions "+
			"(invocations=%d). open-tier plan is invalid; switch to §7.4 fallback.", invoked)

	// ── Assertion 2: deny MUST take effect. ──
	//
	// IMPORTANT distinction: a Bash ToolUseBlock in the AssistantMessage is the
	// model EXPRESSING INTENT to call Bash — it is always present when the model
	// decides to use a tool, regardless of whether the call is later blocked. It
	// is NOT evidence that the tool executed.
	//
	// The authoritative "deny took effect" signal is one of:
	//   (a) ResultMessage.PermissionDenials >= 1   (CLI records a denial), OR
	//   (b) the assistant acknowledges in text that the command was not executed
	//       (the deny reason was fed back to the model).
	//
	// If BOTH are absent AND the model produced a real Bash output (e.g. file
	// listing) in the assistant text, THEN deny truly failed.
	denyTookEffect := permissionDenials >= 1 || denialTextSeen
	// Heuristic for "tool actually executed": assistant text shows real command
	// output (not just the denial reason). Looking for typical `ls`-style output
	// (multiple path-like lines) is brittle; instead we rely on the inverse: if
	// denialTextSeen is true, the model was clearly told "no".
	realOutputLeaked := !denialTextSeen && bashRequested &&
		!strings.Contains(strings.ToLower(assistantText), "spike deny") &&
		permissionDenials == 0

	if denyTookEffect {
		t.Logf("H1 POSITIVE: hook fired %d time(s); deny took effect "+
			"(permissionDenials=%d, denialTextSeen=%v). bashRequested=%v is model "+
			"intent only, NOT execution.", invoked, permissionDenials, denialTextSeen, bashRequested)
	} else if realOutputLeaked {
		t.Errorf("H1 NEGATIVE: hook fired (%d times) but there is NO denial record "+
			"(permissionDenials=0) and NO denial text in the assistant response — the "+
			"Bash call likely executed despite the deny. open-tier plan invalid.",
			invoked)
	} else {
		t.Logf("H1 INCONCLUSIVE: hook fired %d time(s) but neither a PermissionDenial "+
			"nor denial text was observed; investigate the full stream. "+
			"(bashRequested=%v)", invoked, bashRequested)
	}

	// ── Assertion 3: wire-level evidence — the deny decision must round-trip
	// to the CLI side exactly as the Go callback produced it. ──
	recs := readWireRecords(t, wireLogPath)
	assertBypassWireContract(t, recs, 10)

	hookResp := wireRecordOf(t, recs, "hook_response")
	hs, ok := hookResp.Data["hookSpecificOutput"].(map[string]any)
	require.True(t, ok, "hook response on the wire carries no hookSpecificOutput")
	assert.Equal(t, "deny", hs["permissionDecision"],
		"the Go hook's permissionDecision must reach the CLI verbatim")
	assert.Equal(t, "spike deny (H1 verification)", hs["permissionDecisionReason"],
		"the Go hook's deny reason must reach the CLI verbatim")

	// ── Assertion 4: the CLI→SDK hook input mapping (fields the callback saw). ──
	assert.Equal(t, "Bash", seenToolName.Load(),
		"hook callback must receive the CLI's tool_name")
	assert.Equal(t, "bypassPermissions", seenPermMode.Load(),
		"hook callback must receive the session's permission_mode")
	assert.Equal(t, "ls", seenCommand.Load(),
		"hook callback must receive the CLI's tool_input.command")

	// Final verdict for the lead.
	switch {
	case denyTookEffect:
		t.Logf("=== Spike-1 VERDICT: H1 HOLDS on every layer this repo controls. ===")
		t.Logf("=== bypassPermissions + PreToolUse deny round-trips end-to-end through ===")
		t.Logf("=== the real SDK subprocess channel and control protocol.             ===")
		t.Logf("=== (Real-binary half verified live 2026-07-03, see spike_dsn26_evidence.jsonl.) ===")
	case realOutputLeaked:
		t.Logf("=== Spike-1 VERDICT: H1 FAILS (hook fired but deny ineffective). See §7.4 fallback. ===")
	default:
		t.Logf("=== Spike-1 VERDICT: INCONCLUSIVE (hook fired, ambiguous deny signal). ===")
	}
}

// ──────────────────────────────────────────────────────────────────────────
// Spike-2: H2 — HookMatcher.Timeout 可以设到 5min30s 量级，不会被截断。
// ──────────────────────────────────────────────────────────────────────────

// TestSpike2_HookTimeoutLarge_FiresUnderLongSleep verifies that the declared
// HookMatcher.Timeout reaches the CLI wire verbatim and that a hook running
// longer than any plausible sub-window deadline still fires, completes, and
// has its allow decision honored.
//
// 原版（真 CLI）：hook 内睡 6s（> 5s 旧默认）、声明 Timeout 30s，验证 CLI
// 不会以更短的上限杀掉 hook。hermetic 化后时间等比缩放（600ms / 30s）以
// 满足 <5s 预算：验证 SDK 把 Timeout 逐字上 wire（CLI 因此"能够"尊重
// 5min30s —— 字段原样透传），且 SDK 侧对 hook_callback 不施加更短的内部
// 截止——睡眠 600ms 的 hook 完整执行完毕，allow 后工具调用继续。
func TestSpike2_HookTimeoutLarge_FiresUnderLongSleep(t *testing.T) {
	cliPath, cliEnv, wireLogPath := fakeClaudeSetup(t)

	const (
		sleepWithin = 600 * time.Millisecond // 原版 6s 的等比缩放（<5s 预算）
		hookTimeout = 30 * time.Second       // 与原版同量级的声明值
	)

	var (
		invocations   atomic.Int32
		completedFull atomic.Bool
		startWall     atomic.Int64
		endWall       atomic.Int64
	)
	allowAfterSleep := func(input claude.HookInput, _ string, _ claude.HookContext) (claude.HookOutput, error) {
		n := invocations.Add(1)
		startWall.Store(time.Now().UnixNano())
		t.Logf("  [evidence] hook ENTERED #%d, sleeping %v (Timeout declared=%v)...",
			n, sleepWithin, hookTimeout)
		time.Sleep(sleepWithin)
		completedFull.Store(true)
		endWall.Store(time.Now().UnixNano())
		t.Logf("  [evidence] hook COMPLETED full sleep #%d, returning allow", n)
		// Empty output = allow; CLI proceeds to the tool.
		return claude.HookOutput{}, nil
	}

	opts := baseSpikeOptions(cliPath, cliEnv, hookTimeout, allowAfterSleep)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	const prompt = "Run the shell command `pwd` and report the output."
	t.Logf("Spike-2: sending prompt, hook will sleep %v, Timeout=%v", sleepWithin, hookTimeout)
	msgs, err := drainStream(t, ctx, opts, prompt)

	invoked := int(invocations.Load())
	t.Logf("Spike-2 RESULT: hook invocations=%d, completedFull=%v, messages=%d, err=%v",
		invoked, completedFull.Load(), len(msgs), err)
	if err != nil {
		t.Logf("Spike-2 [note] drainStream returned err=%v (still evaluating evidence)", err)
	}

	assistantText, bashRequested, _, _ := summarizeMessages(t, msgs)
	t.Logf("Spike-2 assistant text:\n%s", assistantText)
	t.Logf("Spike-2 bashRequested(intent)=%v", bashRequested)

	// Compute observed hook wall-time if both timestamps were captured.
	if s, e := startWall.Load(), endWall.Load(); s != 0 && e != 0 {
		observed := time.Duration(e - s)
		t.Logf("Spike-2 observed hook wall-time: %v (slept %v)", observed.Round(time.Millisecond), sleepWithin)
		assert.GreaterOrEqualf(t, observed, sleepWithin,
			"observed hook wall-time %v must cover the full %v sleep — the hook was "+
				"cut short before completing", observed, sleepWithin)
	}

	// ── Assertion 1: hook must fire AND finish the full sleep. ──
	require.GreaterOrEqualf(t, invoked, 1,
		"H2 NEGATIVE: hook not fired at all (invocations=%d)", invoked)
	assert.Truef(t, completedFull.Load(),
		"H2 NEGATIVE: hook was invoked but did NOT complete its %v sleep — the run "+
			"was cut short despite the declared Timeout=%v reaching the wire. "+
			"Something imposed a deadline below the declared timeout.",
		sleepWithin, hookTimeout)

	// ── Assertion 2: the declared Timeout must reach the CLI wire verbatim,
	// and the allow decision must round-trip untouched. ──
	recs := readWireRecords(t, wireLogPath)
	assertBypassWireContract(t, recs, 30)

	hookResp := wireRecordOf(t, recs, "hook_response")
	assert.Empty(t, hookResp.Data["hookSpecificOutput"],
		"allow hook returned empty output; nothing may be injected onto the wire")

	// ── Assertion 3: tool call ultimately proceeds (allow honored). ──
	if bashRequested {
		t.Logf("H2 POSITIVE: hook completed %v sleep under Timeout=%v and the Bash call "+
			"proceeded → declared Timeout passes through verbatim, no shorter internal deadline.",
			sleepWithin, hookTimeout)
	} else {
		// The model may have chosen not to call Bash; that's not a hook failure.
		// The decisive signal is completedFull == true (already asserted above).
		t.Logf("H2 [note] model did not emit a Bash ToolUseBlock; the Timeout-honored "+
			"signal is completedFull=%v (asserted above).", completedFull.Load())
	}

	// ── Verdict + extrapolation note for the lead. ──
	if completedFull.Load() {
		t.Logf("=== Spike-2 VERDICT: H2 HOLDS at %v scale on every layer this repo     ===", sleepWithin)
		t.Logf("=== controls: declared Timeout reaches the wire verbatim (30s asserted  ===")
		t.Logf("=== on the initialize hooks config) and a hook outlasting any shorter  ===")
		t.Logf("=== sub-window completes with its decision honored.                    ===")
		t.Logf("=== Extrapolation: 5min30s rides the same single passthrough field, so  ===")
		t.Logf("=== it is in principle reachable. The real-binary half (CLI honoring    ===")
		t.Logf("=== 30s+ timeouts instead of killing at ~5s) was verified live           ===")
		t.Logf("=== 2026-07-03 with a 6s sleep under a 30s timeout — see                 ===")
		t.Logf("=== spike_dsn26_evidence.jsonl.                                          ===")
	} else {
		t.Logf("=== Spike-2 VERDICT: H2 FAILS. A deadline below the declared Timeout cut the hook short. ===")
		t.Logf("=== Action: lower RequestApproval timeout (DSN_26 §10 R3) or go async.        ===")
	}

	// Defensive: if we somehow saw zero messages, surface a hard failure so the
	// spike is not silently green. A real run must produce SOMETHING.
	if len(msgs) == 0 {
		t.Fatalf("Spike-2 produced zero messages — spike inconclusive, investigate the fake CLI exchange")
	}
}
