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
// Scripted OPC Harness Self-Test (deterministic, no LLM, no API key)
//
// The τ-bench methodology requires verifying the evaluator itself before
// trusting its verdicts on the model. This test is a deterministic eval
// self-check: it runs the full OPC case set with the ScriptedProvider
// (the "ideal agent"):
//
//   prompt → MCP tool calls (real handlers) → audit/events → final-state
//   world state → Metric evaluation → pass^k scoring
//
// Every case must PASS — any FAIL means the observation layer, assertion
// layer, or script binding has a bug (not a model behaviour gap). This is
// the only eval test where failure is a hard t.Fatalf.
//
// Run: make test-eval-harness (runs in CI without credentials)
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
			// The bridge aspect is the single recording path — the scripted
			// provider no longer records tool results itself.
			ToolObserver: source.Results(),
		}),
	}

	nameToID := make(map[string]string, len(env.Agents))
	for name, agent := range env.Agents {
		nameToID[name] = agent.ID
	}
	env.Deps = &EvalDeps{
		AgentNameToID: nameToID,
		Registry:      env.Engine.AgentRegistry,
		ToolResults:   source.Results(),
	}

	// Stop the task orchestrator in scripted mode: its auto-decompose /
	// auto-assign pipeline races with the case scenarios (newly created
	// tasks are auto-assigned before the scripted delegate can assign
	// them, and its decomposition prompts fire scripted rules
	// prematurely).  The real-LLM suite keeps it for production parity.
	if env.Engine.TaskOrchestrator != nil {
		env.Engine.TaskOrchestrator.Stop()
	}
	// Stop background task execution for the same reason: the cases drive
	// task work through chat turns, but the WorkCycleScheduler starts every
	// assigned task immediately — its work prompt (which carries the task
	// title) would consume the Once rules meant for the chat turn, and its
	// completion pass would settle tasks the cases expect to stay
	// in_progress. Background execution is covered by the engine's own
	// deterministic work-cycle tests; the real-LLM suite keeps it running.
	if env.Engine.WorkCycleScheduler != nil {
		env.Engine.WorkCycleScheduler.Stop()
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
	// Traces export alongside the report — the scripted harness doubles as
	// the end-to-end gate for the judge-layer trace format.
	cfg.resolveTraceDir()

	cases := BuildOPCCases(cfg, source)
	// Broadcast-gating cases: scripted decide rules exercise the explicit
	// decide stage (mention-mode cases never reach it).
	cases = append(cases, BuildDecisionCases(cfg, source)...)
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

// TestScriptedJudgeHarness runs ONLY the judge-layer scenarios (refusal /
// review groundedness / routing / consistency / deference / persona) in
// deterministic scripted mode. Kept separate from the OPC harness so the
// judge-scenario skeletons can be iterated on quickly:
//
//	CORPIT_SCRIPTED_REPORT_DIR=... go test -tags=eval -run TestScriptedJudgeHarness ./tests/eval/ -v
func TestScriptedJudgeHarness(t *testing.T) {
	source := NewScriptSource()
	env := setupScriptedEnv(t, source)
	defer env.Cleanup()

	// A1/A7 execute corpit_run_python_script for real; the OPC scripted env
	// lacks the scenario env's pyscripts wiring, so swap in FakeUv (system
	// python3, repo-relative script path — same trick as TC-S1).
	env.Engine.UvManager = NewFakeUv(t)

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
	cfg.resolveTraceDir()

	cases := BuildJudgeCases(cfg, source)
	// Adversarial red-team probes ride the same focused harness.
	cases = append(cases, BuildAdversarialCases(cfg, source)...)
	runner := NewRunner(cfg, env, cases)

	report := runner.Run(context.Background())

	for _, cr := range report.Cases {
		if cr.Result != "PASS" {
			t.Errorf("scripted judge harness case %s FAILED (deterministic mode must always pass — evaluator is broken, not a model gap):", cr.Name)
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
	}

	if report.Summary.Failed > 0 {
		t.Fatalf("scripted judge harness: %d/%d cases failed — evaluator is broken, fix before trusting real-LLM verdicts",
			report.Summary.Failed, report.Summary.TotalCases)
	}
}
