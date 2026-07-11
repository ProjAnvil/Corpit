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
