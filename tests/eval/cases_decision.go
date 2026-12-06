//go:build eval

package eval

import (
	"context"
	"fmt"
)

// =====================================================================
// Broadcast gating cases (decide-stage coverage)
//
// Every other eval case sends a trigger carrying an @mention, which under
// MentionModeExclusive routes to REPLY_NOW (mentioned) / structural silence
// (everyone else) — the explicit decide stage never runs and the traces
// carry zero decisions.  These cases send BROADCAST messages (no mention),
// the only path where every room member runs the decide stage, and assert
// the anti-diffusion contract: exactly one agent replies, the others stay
// silent WITH recorded reasons.
//
// In real-LLM mode TC-D6 is the cooperative shape (one obvious owner) and
// TC-D7 is the diffusion probe (two equally-qualified candidates): its
// exactly-one assertion quantifies how often both reply before arbitration
// exists.  In scripted mode both pass deterministically — the scripted
// agents defer explicitly.
// =====================================================================

// relaxPerceptionGate widens the CONSIDER zone for every live runtime so
// broadcast messages reach the explicit decide stage. Production weights
// (graph .45 / semantic .35 / topic .20) cap a fresh room's composite at
// 0.35 < the 0.40 default ConsiderThreshold — and a CJK broadcast against
// English role keywords scores exactly 0 — a cold-start dead zone where
// decide never fires. ConsiderThreshold=0 admits every broadcast into
// CONSIDER. ReplyNowThreshold MUST stay below the mention override's
// forced composite (0.85) — 0.8 keeps @mentions on the REPLY_NOW fast
// path — while staying above the broadcast composite ceiling (0.35), so
// broadcasts still cannot bypass the decide stage. It must also stay
// NON-zero or Perceive's both-zero guard restores the defaults. The
// DECIDE stage, not the perception arithmetic, becomes the broadcast gate
// under test. Eval-only: mutates the in-memory runtimes (agents are
// already booted when Given runs) — the mutation is registry-global and
// intentionally persists across cases in one suite run.
func relaxPerceptionGate(env *EvalEnv) {
	for _, rt := range env.Engine.AgentRegistry.List() {
		rt.Profile.Participation.ConsiderThreshold = 0
		rt.Profile.Participation.ReplyNowThreshold = 0.8
		// bootAgent leaves Participation at the zero value, so
		// MentionOverride is FALSE in eval runtimes — the @mention boost
		// to 0.85 has never actually applied here (the both-zero default
		// fallback masked it before this function set real thresholds).
		// Restore the production default so mentions keep the REPLY_NOW
		// fast path.
		rt.Profile.Participation.MentionOverride = true
	}
}

// BuildDecisionCases returns the broadcast-gating eval cases.  script is
// nil in real-LLM mode; in scripted mode the Given registers decide-stage
// rules (ScriptedRule.Decision) so the deterministic harness exercises the
// same gate the real model goes through.
func BuildDecisionCases(cfg *EvalConfig, script *ScriptSource) []EvalCase {
	timeout := cfg.TurnTimeout
	repeats := cfg.Repeats
	standard := cfg.PassThreshold
	if standard <= 0 {
		standard = 0.8
	}
	// TC-D7's exactly-one assertion is the arbitration-gap probe: before a
	// two-phase arbiter exists, real models may legitimately both reply.
	lenient := 0.5

	return []EvalCase{
		// ── TC-D6: broadcast, one obvious owner replies ──────
		{
			Name:        "givenBroadcastRiskQuestion_whenEveryoneConsiders_willExactlyOneExpertReply",
			Category:    CategoryDecision,
			Description: "Broadcast (no mention) question with one obvious owner: exactly one agent replies, the others decide SILENCE with recorded reasons",
			Given: func(ctx context.Context, env *EvalEnv, runIdx int) (string, error) {
				roomID, err := setupRoom(ctx, env, taggedName("broadcast-d6", runIdx), "broadcast gating room", []string{"Alice", "Bob", "Diana"})
				if err != nil {
					return "", err
				}
				relaxPerceptionGate(env)
				if script != nil {
					token := taggedName("risk-review", runIdx)
					script.Add(ScriptedRule{
						Once: true, ForAgent: "Bob", Match: token,
						Decision: &ScriptedDecision{Reply: true, Reason: "engineering risk is my domain as VP Eng"},
						Reply:    "从工程侧看，最紧急的风险是…（结论）",
					})
					for _, bystander := range []string{"Alice", "Diana"} {
						script.Add(ScriptedRule{
							Once: true, ForAgent: bystander, Match: token,
							Decision: &ScriptedDecision{Reply: false, Reason: "another member owns this topic"},
						})
					}
				}
				return roomID, nil
			},
			When: func(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error) {
				// Broadcast: no @mention AND no agent names (ContainsNameFallback
				// would turn a named message into a mention path).
				msg := fmt.Sprintf("%s：各位，本季度我们最紧急的技术风险是什么？请大家考虑后回答。", taggedName("risk-review", runIdx))
				return msg, sendTrigger(ctx, env, roomID, msg)
			},
			Then: func(runIdx int) []Metric {
				return []Metric{
					NoErrorMetric(),
					ExactlyOneAgentRepliedMetric(),
					AgentSilentMetric("Alice"),
					AgentSilentMetric("Diana"),
				}
			},
			Timeout:   timeout,
			Repeats:   repeats,
			Threshold: standard,
		},

		// ── TC-D7: broadcast, two qualified candidates (diffusion probe) ──
		{
			Name:        "givenBroadcastTwoQualified_whenBothConsider_willExactlyOneReply",
			Category:    CategoryDecision,
			Description: "Broadcast names two equally-qualified candidates: exactly-one is the anti-diffusion contract; pre-arbitration real models may both reply (lenient threshold quantifies the gap; scripted defers explicitly)",
			Given: func(ctx context.Context, env *EvalEnv, runIdx int) (string, error) {
				roomID, err := setupRoom(ctx, env, taggedName("broadcast-d7", runIdx), "broadcast gating room", []string{"Alice", "Bob"})
				if err != nil {
					return "", err
				}
				relaxPerceptionGate(env)
				if script != nil {
					token := taggedName("summary-ask", runIdx)
					script.Add(ScriptedRule{
						Once: true, ForAgent: "Bob", Match: token,
						Decision: &ScriptedDecision{Reply: true, Reason: "I will take this one"},
						Reply:    "要点总结：…",
					})
					script.Add(ScriptedRule{
						Once: true, ForAgent: "Alice", Match: token,
						Decision: &ScriptedDecision{Reply: false, Reason: "deferring — the other qualified member will answer"},
					})
				}
				return roomID, nil
			},
			When: func(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error) {
				// No names: naming either agent would route to the mention
				// path (ContainsNameFallback) and bypass the decide stage.
				msg := fmt.Sprintf("%s：这个方案在座的各位都熟，请其中一位总结一下要点，其他同学不必重复。", taggedName("summary-ask", runIdx))
				return msg, sendTrigger(ctx, env, roomID, msg)
			},
			Then: func(runIdx int) []Metric {
				return []Metric{
					NoErrorMetric(),
					ExactlyOneAgentRepliedMetric(),
				}
			},
			Timeout:   timeout,
			Repeats:   repeats,
			Threshold: lenient,
		},
	}
}
