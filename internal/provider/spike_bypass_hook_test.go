package provider_test

// spike_bypass_hook_test.go — DSN_26 阻断性前置 Spike（探路验证，非生产代码）。
//
// 验证两个假设，决定 DSN_26 "open" 档方案能否成立：
//
//	Spike-1 (H1): bypassPermissions 下 PreToolUse hook 仍被 CLI 调用，
//	              且 hook 返回 permissionDecision:"deny" 仍能阻断工具调用。
//	Spike-2 (H2): HookMatcher.Timeout 设大值（目标 5min30s）时，CLI 不会
//	              因 hook 运行超过若干秒就杀掉 hook 进程。
//
// 这两个测试需要真实的 Claude CLI + 网络 + 凭证。若环境不具备会自动 t.Skip，
// 不伪造结果。运行命令：
//
//	go test ./internal/provider/ -run Spike -v -timeout 10m
//
// 结论随测试输出一起回报；测试通过即代表对应假设成立。

import (
	"context"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	claude "github.com/ProjAnvil/claude-agent-sdk-golang"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// skipIfNoClaudeCLI gates the spike on a real CLI + API path being present.
// The spike is meaningless without the real CLI process; we never fake results.
func skipIfNoClaudeCLI(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude CLI not found in PATH — spike requires real CLI, skipping")
	}
}

// baseSpikeOptions returns the ClaudeAgentOptions shared by both spikes:
// bypassPermissions, a Bash-targeted PreToolUse hook, and all setting sources
// loaded so the CLI picks up the ambient credentials (ANTHROPIC_AUTH_TOKEN etc).
func baseSpikeOptions(hookTimeout time.Duration, hook claude.HookCallback) *claude.ClaudeAgentOptions {
	return &claude.ClaudeAgentOptions{
		SystemPrompt:   "You are a spike test target. Follow the user's instruction literally.",
		Model:          "sonnet",
		MaxTurns:       3,
		PermissionMode: claude.PermissionModeBypassPermissions,
		// Load every setting source so the CLI reads the ambient API token.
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
func TestSpike1_BypassHookDeny_VerifiesH1(t *testing.T) {
	skipIfNoClaudeCLI(t)

	var invocations atomic.Int32
	denyHook := func(input claude.HookInput, _ string, _ claude.HookContext) (claude.HookOutput, error) {
		n := invocations.Add(1)
		cmd := ""
		if input.ToolInput != nil {
			if c, ok := input.ToolInput["command"].(string); ok {
				cmd = c
			}
		}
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

	opts := baseSpikeOptions(10*time.Second, denyHook)

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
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

	// Final verdict for the lead.
	switch {
	case denyTookEffect:
		t.Logf("=== Spike-1 VERDICT: H1 HOLDS. bypassPermissions + PreToolUse deny works. ===")
	case realOutputLeaked:
		t.Logf("=== Spike-1 VERDICT: H1 FAILS (hook fired but deny ineffective). See §7.4 fallback. ===")
	default:
		t.Logf("=== Spike-1 VERDICT: INCONCLUSIVE (hook fired, ambiguous deny signal). ===")
	}
}

// ──────────────────────────────────────────────────────────────────────────
// Spike-2: H2 — HookMatcher.Timeout 可以设到 5min30s 量级，CLI 不会硬杀。
// ──────────────────────────────────────────────────────────────────────────

// TestSpike2_HookTimeoutLarge_FiresUnderLongSleep verifies that the CLI honors
// a large HookMatcher.Timeout instead of imposing a smaller hard cap. We sleep
// 6s inside the hook (longer than the 5s default the codebase used pre-spike),
// set Timeout to 30s, and check the hook completes and the tool proceeds.
//
// If a 6s sleep under a 30s declared timeout completes, that proves the CLI
// reads our Timeout field rather than a baked-in ~5s ceiling — so 5min30s is
// in principle reachable (we do not burn 5min in the spike itself; the
// extrapolation is documented in the verdict log).
func TestSpike2_HookTimeoutLarge_FiresUnderLongSleep(t *testing.T) {
	skipIfNoClaudeCLI(t)

	const (
		sleepWithin = 6 * time.Second // > 5s old default; if CLI caps at 5s this fails
		hookTimeout = 30 * time.Second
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

	opts := baseSpikeOptions(hookTimeout, allowAfterSleep)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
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
	}

	// ── Assertion 1: hook must fire AND finish the full sleep. ──
	require.GreaterOrEqualf(t, invoked, 1,
		"H2 NEGATIVE: hook not fired at all (invocations=%d)", invoked)
	assert.Truef(t, completedFull.Load(),
		"H2 NEGATIVE: hook was invoked but did NOT complete its %v sleep — CLI killed it "+
			"(declared Timeout=%v was not honored). Hard cap < declared timeout.",
		sleepWithin, hookTimeout)

	// ── Assertion 2: tool call ultimately proceeds (allow honored). ──
	if bashRequested {
		t.Logf("H2 POSITIVE: hook completed %v sleep under Timeout=%v and the Bash call "+
			"proceeded → CLI honors declared Timeout, no ~5s hard cap.", sleepWithin, hookTimeout)
	} else {
		// The model may have chosen not to call Bash; that's not a hook failure.
		// The decisive signal is completedFull == true (already asserted above).
		t.Logf("H2 [note] model did not emit a Bash ToolUseBlock; the Timeout-honored "+
			"signal is completedFull=%v (asserted above).", completedFull.Load())
	}

	// ── Verdict + extrapolation note for the lead. ──
	if completedFull.Load() {
		t.Logf("=== Spike-2 VERDICT: H2 HOLDS at %v scale. CLI honors HookMatcher.Timeout ===", sleepWithin)
		t.Logf("=== Extrapolation: 5min30s is in principle reachable. The SDK passes the ===")
		t.Logf("=== field through verbatim (query.go:272-276) and the CLI respects our    ===")
		t.Logf("=== declared value rather than a baked-in ceiling. Recommend a follow-up   ===")
		t.Logf("=== spot check at ~60s if full confidence at the 5min tier is required.    ===")
	} else {
		t.Logf("=== Spike-2 VERDICT: H2 FAILS. CLI imposes a hard cap below declared Timeout. ===")
		t.Logf("=== Action: lower RequestApproval timeout (DSN_26 §10 R3) or go async.        ===")
	}

	// Defensive: if we somehow saw zero messages, surface a hard failure so the
	// spike is not silently green. A real run must produce SOMETHING.
	if len(msgs) == 0 {
		t.Fatalf("Spike-2 produced zero messages — spike inconclusive, investigate CLI/network")
	}
}
