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
// Scripted Scenario Harness (TC-S1; deterministic, no LLM, no API key,
// no network)
//
// Difference from TestScriptedOPCHarness: the OPC harness reuses
// share.SetupEngineEnv's TestCorp (hand-seeded 4 agents); this harness
// walks the production onboarding path —
// SeedCorpFromWizard creates the IT company (3 departments + 17 role
// templates) → the case's Given runs HireAndBoot for a new agent
// (provider overridden to scripted) → grant skill → set permission
// → create room → trigger → the agent calls corpit_run_python_script
// through the real MCP tool chain (FakeUv + system python3 executes the
// real hello_world.py) → final-state assertions.
//
// Run: make test-eval-harness (runs in CI without credentials)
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
	// Same as the OPC harness: export traces so the judge-layer format is
	// exercised by the deterministic gate too.
	cfg.resolveTraceDir()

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
