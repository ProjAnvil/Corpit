//go:build eval

package eval

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// =====================================================================
// Scripted Scenario Harness（TC-S1，确定性，无 LLM、无 API key、无网络）
//
// 与 TestScriptedOPCHarness 的区别：OPC harness 复用 share.SetupEngineEnv
// 的 TestCorp（手工种子 4 agent）；本 harness 走生产入职路径 ——
// SeedCorpFromWizard 建 IT 公司（3 部门 + 17 role template）→ case Given
// 里 HireAndBoot 新 agent（provider 覆盖为 scripted）→ 授技能 → 设权限
// → 建房 → 触发 → agent 经真实 MCP 工具链调 corpit_run_python_script
// （FakeUv + 系统 python3 执行真实 hello_world.py）→ 终态断言。
//
// 运行：make test-eval-harness（CI 无密钥执行）
// =====================================================================

// TestScriptedScenarioHarness runs the TC-S1 end-to-end case in deterministic
// scripted mode and requires every metric to pass.
func TestScriptedScenarioHarness(t *testing.T) {
	source := NewScriptSource()
	env := setupScenarioEnv(t, source)
	defer env.Cleanup()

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

	cases := BuildScenarioCases(cfg, source)
	runner := NewRunner(cfg, env, cases)

	report := runner.Run(context.Background())

	// ── The harness itself must be green ──
	for _, cr := range report.Cases {
		if cr.Result != "PASS" {
			t.Errorf("scripted scenario case %s FAILED (deterministic mode must always pass — this is an evaluator bug, not a model gap):", cr.Name)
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
		t.Fatalf("scripted scenario harness: %d/%d cases failed — evaluator is broken, fix before trusting real-LLM verdicts",
			report.Summary.Failed, report.Summary.TotalCases)
	}
}
