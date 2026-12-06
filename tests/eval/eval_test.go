//go:build eval

package eval

import (
	"context"
	"fmt"
	"os"
	"testing"
)

// evalCfg is the loaded configuration, shared between TestMain and tests.
var evalCfg *EvalConfig

// TestMain loads the .env file before any test runs.  If eval is not
// configured (no .env or EVAL_ENABLED != true), all tests SKIP.
func TestMain(m *testing.M) {
	cfg, err := LoadEvalConfig()
	if err != nil {
		// .env exists but is unreadable — log and continue with disabled state.
		fmt.Fprintf(os.Stderr, "eval: warning: failed to load .env: %v\n", err)
		cfg = &EvalConfig{Enabled: false}
	}
	evalCfg = cfg

	os.Exit(m.Run())
}

// TestEvalSuite runs all 8 eval cases sequentially against a real provider.
//
// Offline fallback (acceptance criterion G7): if EVAL_ENABLED is not "true"
// or no .env is present, the test SKIPs — it must NEVER fail in a clean
// checkout without API keys.
func TestEvalSuite(t *testing.T) {
	if evalCfg == nil || !evalCfg.Enabled {
		t.Skip("eval not configured — set EVAL_ENABLED=true in .env to enable")
	}

	if err := evalCfg.Validate(); err != nil {
		t.Skipf("eval config invalid: %v", err)
	}

	prov, model, apiKey, _, _ := evalCfg.ResolveAgentProvider("")
	t.Logf("eval enabled: provider=%s model=%s key=%s", prov, model, MaskAPIKey(apiKey))

	// ── Create shared environment with real provider ──

	env := SetupEvalEnv(t, evalCfg)
	defer env.Cleanup()

	// ── Build cases and run ──

	cases := BuildCases(evalCfg)
	// OPC workflow cases (τ-bench style kanban / workfolder / multi-agent
	// delegation) share the same runner; script=nil = real-LLM mode.
	cases = append(cases, BuildOPCCases(evalCfg, nil)...)
	runner := NewRunner(evalCfg, env, cases)

	ctx := context.Background()
	report := runner.Run(ctx)

	// ── Log summary ──

	t.Logf("eval suite complete: %d/%d cases passed (%d failed)",
		report.Summary.Passed, report.Summary.TotalCases, report.Summary.Failed)

	// Print per-case results.
	for _, cr := range report.Cases {
		t.Logf("  [%s] %s (threshold=%.0f%%)", cr.Result, cr.Name, cr.Threshold*100)
		for _, mr := range cr.Metrics {
			t.Logf("    %s: %s (%d/%d = %.0f%%)", mr.Result, mr.Name, mr.Passes, mr.Total, mr.PassRate*100)
		}
	}

	// The suite does not call t.Fatal/t.Error on eval failures — the report
	// is the primary output.  Eval failures indicate model behaviour gaps,
	// not code bugs.  Callers inspect the JSON/Markdown report for details.
}

// TestOPCEvalSuite runs ONLY the OPC workflow cases (τ-bench style kanban /
// workfolder / multi-agent delegation) against a real provider.  Gated by
// EVAL_OPC=true in addition to the global EVAL_ENABLED — use it for a
// focused real-LLM pass without paying for the full v1 suite:
//
//	EVAL_OPC=true go test -tags=eval -run TestOPCEvalSuite tests/eval/ -v
func TestOPCEvalSuite(t *testing.T) {
	if evalCfg == nil || !evalCfg.Enabled {
		t.Skip("eval not configured — set EVAL_ENABLED=true in .env to enable")
	}
	if os.Getenv("EVAL_OPC") != "true" {
		t.Skip("OPC-focused suite not requested — set EVAL_OPC=true to enable")
	}
	if err := evalCfg.Validate(); err != nil {
		t.Skipf("eval config invalid: %v", err)
	}

	prov, model, apiKey, _, _ := evalCfg.ResolveAgentProvider("")
	t.Logf("OPC eval: provider=%s model=%s key=%s", prov, model, MaskAPIKey(apiKey))

	env := SetupEvalEnv(t, evalCfg)
	defer env.Cleanup()

	// script=nil → real-LLM mode: the model itself decides whether/how to
	// call the corpit_* tools; the τ-bench world-state metrics judge.
	cases := BuildOPCCases(evalCfg, nil)
	// Broadcast-gating cases: TC-D7 doubles as the reply-diffusion probe
	// (exactly-one vs both-qualified-answering).
	cases = append(cases, BuildDecisionCases(evalCfg, nil)...)
	// Judge-layer scenarios (refusal / review / routing / consistency /
	// deference / persona) and adversarial red-team probes — run them with
	// the OPC suite when explicitly requested so a focused pass stays cheap
	// by default.
	if os.Getenv("EVAL_JUDGE") == "true" {
		cases = append(cases, BuildJudgeCases(evalCfg, nil)...)
		cases = append(cases, BuildAdversarialCases(evalCfg, nil)...)
	}
	runner := NewRunner(evalCfg, env, cases)

	report := runner.Run(context.Background())

	t.Logf("OPC eval complete: %d/%d cases passed (%d failed)",
		report.Summary.Passed, report.Summary.TotalCases, report.Summary.Failed)
	for _, cr := range report.Cases {
		t.Logf("  [%s] %s (threshold=%.0f%%)", cr.Result, cr.Name, cr.Threshold*100)
		for _, mr := range cr.Metrics {
			t.Logf("    %s: %s (%d/%d = %.0f%%)", mr.Result, mr.Name, mr.Passes, mr.Total, mr.PassRate*100)
		}
	}
}
