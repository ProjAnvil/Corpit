//go:build eval

package eval

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/tests/share"
)

// =====================================================================
// Scripted OPC Harness Self-Test（确定性，无 LLM、无 API key）
//
// τ-bench 方法论要求先验证评估器本身，再信它对模型的裁决。本测试用
// ScriptedProvider（"理想 agent"）跑完整的 OPC case 集：
//
//   prompt → MCP 工具调用（真实 handler）→ 审计/事件 → 世界状态终态
//   → Metric 判定 → pass^k 打分
//
// 全部 case 必须 PASS —— 任何 FAIL 都说明观测层/断言层/脚本绑定有 bug
// （而不是模型行为差距）。这是唯一一个失败即 t.Fatalf 的 eval 测试。
//
// 运行：make test-eval-harness（CI 无密钥执行）
// =====================================================================

// seededAgentNames mirrors tests/share seedData (bootstrap.go).  They must
// be registered on the ScriptSource BEFORE the engine boots, because each
// ScriptedProvider resolves its identity from the construction-time system
// prompt at boot.
var seededAgentNames = []string{"Alice", "Bob", "Charlie", "Diana"}

// setupScriptedEnv builds an eval environment whose provider is the
// ScriptedProvider bound to the given rule source.  EnableMCP mirrors the
// real-LLM eval env so agents carry the production corpit_* tool set.
func setupScriptedEnv(t *testing.T, source *ScriptSource) *EvalEnv {
	t.Helper()

	for _, name := range seededAgentNames {
		source.AddAgent(name)
	}

	registry := provider.NewRegistry(nil)
	RegisterScriptedProvider(registry, source)
	factory := makeProviderFactory(registry, "scripted", "", "", "")

	env := &EvalEnv{
		EngineEnv: share.SetupEngineEnv(t, share.BootstrapOptions{
			ProviderFactory:    factory,
			ProviderName:       "scripted",
			ProviderConfigJSON: "{}",
			EnableMCP:          true,
		}),
	}

	nameToID := make(map[string]string, len(env.Agents))
	for name, agent := range env.Agents {
		nameToID[name] = agent.ID
	}
	env.Deps = &EvalDeps{
		AgentNameToID: nameToID,
		Registry:      env.Engine.AgentRegistry,
	}

	// Stop the task orchestrator in scripted mode: its auto-decompose /
	// auto-assign pipeline races with the case scenarios (newly created
	// tasks are auto-assigned before the scripted delegate can assign
	// them, and its decomposition prompts fire scripted rules
	// prematurely).  The real-LLM suite keeps it for production parity.
	if env.Engine.TaskOrchestrator != nil {
		env.Engine.TaskOrchestrator.Stop()
	}

	return env
}

// TestScriptedOPCHarness runs the OPC workflow cases in deterministic
// scripted mode and requires every case (and every metric) to pass.
func TestScriptedOPCHarness(t *testing.T) {
	source := NewScriptSource()
	env := setupScriptedEnv(t, source)
	defer env.Cleanup()

	// Fast-but-safe timing: the scripted provider answers instantly, so a
	// short settle delay suffices.  minWait (10s per repeat, hardcoded in
	// waitForAgentActivity) still dominates the wall clock.
	cfg := &EvalConfig{
		Provider:      "scripted",
		Repeats:       2,
		PassThreshold: 0.99, // deterministic mode: every repeat must pass
		TurnTimeout:   120 * time.Second,
		SettleDelay:   3 * time.Second,
	}
	if dir := os.Getenv("CORPIT_SCRIPTED_REPORT_DIR"); dir != "" {
		cfg.ReportDir = dir
	} else {
		cfg.ReportDir = filepath.Join(t.TempDir(), "report")
	}

	cases := BuildOPCCases(cfg, source)
	runner := NewRunner(cfg, env, cases)

	report := runner.Run(context.Background())

	// ── The harness itself must be green ──
	for _, cr := range report.Cases {
		if cr.Result != "PASS" {
			t.Errorf("scripted harness case %s FAILED (deterministic mode must always pass — this is an evaluator bug, not a model gap):", cr.Name)
			for _, mr := range cr.Metrics {
				if mr.Result == "PASS" {
					continue
				}
				t.Errorf("  metric %s: %d/%d passed", mr.Name, mr.Passes, mr.Total)
				for i, run := range mr.Runs {
					if !run.Passed {
						t.Errorf("    run %d: %s", i+1, run.Reason)
					}
				}
			}
			continue
		}
		t.Logf("[PASS] %s", cr.Name)
		for _, mr := range cr.Metrics {
			t.Logf("    %s: %d/%d", mr.Name, mr.Passes, mr.Total)
		}
	}

	if report.Summary.Failed > 0 {
		t.Fatalf("scripted OPC harness: %d/%d cases failed — evaluator is broken, fix before trusting real-LLM verdicts",
			report.Summary.Failed, report.Summary.TotalCases)
	}
}
