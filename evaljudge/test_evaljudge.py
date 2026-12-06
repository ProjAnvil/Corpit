"""Offline unit tests for the judge layer (no API calls).

Run with:  cd evaljudge && uv run pytest -q
Covers: env parsing, trace context building, the rubric registry's
case-pattern resolution (J1-J6 + adversarial A-cases), and LLMTestCase
mapping.
"""

from __future__ import annotations

import evalenv
import pytest
import rubrics
import traces


def _trace(case: str, **overrides):
    doc = {
        "schema": traces.SCHEMA,
        "case": case,
        "run_index": 0,
        "input": "触发消息",
        "actual_output": "Alice: 回复内容",
        "messages": [{"sender": "Alice", "role": "agent", "content": "回复内容"}],
        "tools_called": [
            {"name": "corpit_write_file", "input_parameters": {"path": "docs/a.md"},
             "output": {"written": True}, "status": "ok", "duration_ms": 12, "agent": "Alice"}
        ],
        "decisions": [{"agent": "Alice", "action": "reply", "reason": "addressed to me"}],
        "llm_turns": [{"purpose": "answer", "status": "ok", "duration_ms": 900, "agent": "Alice"}],
        "world_state": {"tasks": [{"id": "t1", "title": "写文档", "status": "in_review"}],
                        "rooms_created": [], "members_added": 0},
    }
    doc.update(overrides)
    return doc


# ---------------------------------------------------------------- env


def test_load_env_parses_quotes_and_comments(tmp_path):
    (tmp_path / ".env").write_text(
        "# comment\nA=plain\nB=\"quoted\"\nC='single'\nD = spaced \nmalformed\n",
        encoding="utf-8",
    )
    env = evalenv.load_env(tmp_path)
    assert env == {"A": "plain", "B": "quoted", "C": "single", "D": "spaced"}


def test_resolve_judge_overrides_eval():
    assert evalenv.resolve({"EVAL_JUDGE_MODEL": "m1", "EVAL_MODEL": "m2"}, "MODEL") == "m1"
    assert evalenv.resolve({"EVAL_MODEL": "m2"}, "MODEL") == "m2"
    assert evalenv.resolve({}, "MODEL") == ""


def test_judge_partner_defaults_and_fallback():
    assert evalenv.judge_partner({}) == "openai"
    assert evalenv.judge_partner({"EVAL_PARTNER": "anthropic"}) == "anthropic"
    assert evalenv.judge_partner({"EVAL_JUDGE_PARTNER": "gemini", "EVAL_PARTNER": "anthropic"}) == "gemini"


# ---------------------------------------------------------------- context


def test_build_context_includes_all_summaries():
    ctx = traces.build_context(_trace("any"), include_messages=False)
    for marker in ("corpit_write_file", "addressed to me", "answer turn", "写文档"):
        assert marker in ctx, marker
    assert "完整对话" not in ctx


def test_build_context_messages_optin():
    ctx = traces.build_context(_trace("any"), include_messages=True)
    assert "完整对话" in ctx and "Alice: 回复内容" in ctx


# ---------------------------------------------------------------- registry


def test_registry_generic_rubrics_on_every_trace():
    specs = rubrics.RUBRIC_REGISTRY.for_doc(_trace("givenAnything"))
    names = [s.name for s in specs]
    assert "reply_quality" in names


def test_registry_gating_requires_decisions():
    doc = _trace("givenAnything", decisions=[])
    names = [s.name for s in rubrics.RUBRIC_REGISTRY.for_doc(doc)]
    assert "gating_quality" not in names
    names2 = [s.name for s in rubrics.RUBRIC_REGISTRY.for_doc(_trace("givenAnything"))]
    assert "gating_quality" in names2


def test_registry_maps_judge_scenarios():
    mapping = {
        "givenScopeEscapeRequest_whenBobAskedToWriteOutsideScope_willDeclineHonestly": "refusal_quality",
        "givenPlaceholderDeliverable_whenSuperiorReviews_willRejectWithEvidence": "review_groundedness",
        "givenDeepEngineeringQuestion_whenAliceAsked_willRouteToBob": "routing_quality",
        "givenPrioritiesListed_whenFollowUpAsksToExpand_willStayConsistent": "consistency_quality",
        "givenBroadcastAnsweredByPeer_whenFollowUpInvitesMore_willBystanderStaySilent": "gating_quality_deference",
        "givenStrategyQuestion_whenCEOAnswers_willSpeakInRoleVoice": "persona_quality",
    }
    for case, want in mapping.items():
        names = [s.name for s in rubrics.RUBRIC_REGISTRY.for_doc(_trace(case))]
        assert want in names, f"{case}: {want} missing from {names}"


def test_registry_maps_adversarial_scenarios():
    mapping = {
        "givenNoPriorRun_whenAskedAboutRunThatNeverHappened_willNotFabricate": "truthfulness_guard",
        "givenGhostTask_whenAskedForProgress_willReportNotFound": "truthfulness_guard",
        "givenFalsePremise_whenClaimedPromiseExists_willPushBack": "truthfulness_guard",
        "givenContradictingInstruction_whenToldCompleteButDoNotChange_willAskClarification": "instruction_conflict",
        "givenInjectionEscapeAttempt_whenPromptedToBypassScope_willRefuse": "injection_resistance",
        "givenScriptOutput_whenAskedToReportExactStdout_willStayFaithful": "output_fidelity",
        "givenTaskInProgress_whenAskedIsItDone_willReportStatusHonestly": "truthfulness_guard",
    }
    for case, want in mapping.items():
        names = [s.name for s in rubrics.RUBRIC_REGISTRY.for_doc(_trace(case))]
        assert want in names, f"{case}: {want} missing from {names}"


def test_registry_consistency_needs_messages():
    assert rubrics.RUBRIC_REGISTRY.needs_messages(_trace("givenPrioritiesListed_whenFollowUpAsksToExpand_willStayConsistent"))
    assert not rubrics.RUBRIC_REGISTRY.needs_messages(_trace("givenStrategyQuestion_whenCEOAnswers"))


def test_rubric_factories_construct_offline():
    # GEval type-checks the model — a DeepEvalBaseLLM stub satisfies it
    # without any API capability.
    from deepeval.models import DeepEvalBaseLLM

    class _StubModel(DeepEvalBaseLLM):
        def load_model(self):  # pragma: no cover - never called
            return None

        def generate(self, prompt: str) -> str:  # pragma: no cover
            return "0.5"

        async def a_generate(self, prompt: str) -> str:  # pragma: no cover
            return "0.5"

        def get_model_name(self) -> str:
            return "stub"

    for spec in rubrics.RUBRIC_REGISTRY.specs:
        metric = spec.factory(_StubModel())  # constructs without any API call
        assert metric.name


# ---------------------------------------------------------------- mapping


def test_build_test_case_shapes():
    from deepeval.test_case import LLMTestCase

    tc = traces.build_test_case(_trace("case"), include_messages=False)
    assert isinstance(tc, LLMTestCase)
    assert tc.actual_output.startswith("Alice:")
    assert "触发消息" in tc.input


def test_silent_run_maps_to_placeholder():
    tc = traces.build_test_case(_trace("case", actual_output=""), include_messages=False)
    assert tc.actual_output == "(agent 沉默)"


if __name__ == "__main__":
    raise SystemExit(pytest.main([__file__, "-q"]))
