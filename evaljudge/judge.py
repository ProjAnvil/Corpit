#!/usr/bin/env python3
"""Corpit eval judge — LLM-as-judge over exported trace JSON.

Reads the per-repeat trace files (schema corpit.eval.trace/v1) that the Go
eval runner writes to tests/eval/report/traces/, maps each onto a deepeval
LLMTestCase, and scores two GEval rubrics:

  1. reply_quality   — was the agent's reply an adequate response to the
                       human trigger, given the tools it actually called?
  2. gating_quality  — were the decide-stage choices (reply vs silence)
                       appropriate for the conversation?

Deterministic assertions (tool invoked / final state / output substring)
stay in the Go runner; this layer only judges what a rubric can judge.

Model config comes from the repo-root .env, mirroring the Go engine's
partner convention:

  EVAL_JUDGE_PARTNER   openai (default) | anthropic | ollama | gemini
  EVAL_JUDGE_MODEL     model ID for that partner
  EVAL_JUDGE_API_KEY   credential (not needed for ollama)
  EVAL_JUDGE_BASE_URL  custom endpoint (proxy / self-hosted)

Each falls back to the EVAL_* value (EVAL_PARTNER / EVAL_MODEL /
EVAL_API_KEY / EVAL_BASE_URL). The judge LLM itself is built with
langchain's init_chat_model, so any partner the Go engine supports works
here too.

Usage:
  uv run judge.py --traces ../tests/eval/report/traces   # judge
  uv run judge.py --check                                # offline self-test
"""

from __future__ import annotations

import argparse
import json
import sys
import time
from pathlib import Path
from typing import Any

SCHEMA = "corpit.eval.trace/v1"

# ---------------------------------------------------------------- env


def find_repo_root(start: Path) -> Path:
    for d in [start, *start.parents]:
        if (d / "go.mod").exists():
            return d
    return start


def load_env(root: Path) -> dict[str, str]:
    env: dict[str, str] = {}
    path = root / ".env"
    if not path.exists():
        return env
    for line in path.read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        k, _, v = line.partition("=")
        env[k.strip()] = v.strip().strip("'\"")
    return env


def resolve(env: dict[str, str], suffix: str) -> str:
    return env.get(f"EVAL_JUDGE_{suffix}") or env.get(f"EVAL_{suffix}", "")


# ---------------------------------------------------------------- traces


def load_traces(traces_dir: Path) -> list[dict[str, Any]]:
    if not traces_dir.is_dir():
        sys.exit(f"traces dir not found: {traces_dir}")
    docs = []
    for p in sorted(traces_dir.glob("*.json")):
        try:
            doc = json.loads(p.read_text(encoding="utf-8"))
        except json.JSONDecodeError as e:
            print(f"skip {p.name}: bad json ({e})", file=sys.stderr)
            continue
        if doc.get("schema") != SCHEMA:
            print(f"skip {p.name}: schema {doc.get('schema')!r}", file=sys.stderr)
            continue
        docs.append(doc)
    return docs


def _tool_summary(doc: dict[str, Any]) -> str:
    lines = []
    for tc in doc.get("tools_called") or []:
        out = tc.get("output")
        out_text = json.dumps(out, ensure_ascii=False)[:200] if out is not None else "(no output)"
        err = f" error={tc['error']}" if tc.get("error") else ""
        lines.append(
            f"- {tc.get('agent', '?')} called {tc['name']}({json.dumps(tc.get('input_parameters') or {}, ensure_ascii=False)}) -> [{tc.get('status')}{err}] {out_text}"
        )
    return "\n".join(lines) or "(no tool calls)"


def _decision_summary(doc: dict[str, Any]) -> str:
    lines = []
    for d in doc.get("decisions") or []:
        lines.append(f"- {d.get('agent', '?')} chose {d.get('action')}: {d.get('reason', '')}")
    return "\n".join(lines) or "(no decide-stage decisions recorded)"


def _world_summary(doc: dict[str, Any]) -> str:
    ws = doc.get("world_state") or {}
    tasks = [
        f"- [{t.get('status')}] {t.get('title')} (assignee={t.get('assigned_to') or 'unassigned'})"
        for t in ws.get("tasks") or []
    ]
    return "\n".join(tasks) or "(no tasks touched)"


def _llm_summary(doc: dict[str, Any]) -> str:
    lines = []
    for t in doc.get("llm_turns") or []:
        err = f" error={t['error']}" if t.get("error") else ""
        lines.append(
            f"- {t.get('agent', '?')} {t.get('purpose')} turn {t.get('duration_ms')}ms [{t.get('status')}{err}]"
        )
    return "\n".join(lines) or "(no llm turns recorded)"


def build_context(doc: dict[str, Any]) -> str:
    return (
        f"工具调用轨迹:\n{_tool_summary(doc)}\n\n"
        f"门控决策（回复/沉默）:\n{_decision_summary(doc)}\n\n"
        f"模型调用（用途/耗时/状态）:\n{_llm_summary(doc)}\n\n"
        f"任务终态:\n{_world_summary(doc)}"
    )


# ---------------------------------------------------------------- deepeval


# Partners supported by the judge layer. Keep in sync with the Go engine's
# langchain partners (internal/provider/langchain.go Partner*).
JUDGE_PARTNERS = ("openai", "anthropic", "ollama", "gemini")


def make_model(env: dict[str, str]):
    from deepeval.models import DeepEvalBaseLLM
    from langchain.chat_models import init_chat_model

    partner = (env.get("EVAL_JUDGE_PARTNER") or env.get("EVAL_PARTNER") or "openai").lower()
    if partner not in JUDGE_PARTNERS:
        sys.exit(
            f"EVAL_JUDGE_PARTNER={partner!r} invalid — one of {JUDGE_PARTNERS}"
        )
    model = resolve(env, "MODEL")
    api_key = resolve(env, "API_KEY")
    base_url = resolve(env, "BASE_URL")
    if not model:
        sys.exit(
            "judge model not configured — set EVAL_JUDGE_MODEL "
            "(or EVAL_MODEL) in .env"
        )
    if not api_key and partner != "ollama":
        sys.exit(
            "judge model not configured — set EVAL_JUDGE_API_KEY "
            f"(partner {partner!r} needs a credential; or use partner=ollama)"
        )

    kwargs: dict[str, Any] = {}
    if api_key and partner != "ollama":
        kwargs["api_key"] = api_key
    if base_url:
        kwargs["base_url"] = base_url
    llm = init_chat_model(model, model_provider=partner, **kwargs)

    class LangChainJudgeLLM(DeepEvalBaseLLM):
        """Evaluation-dedicated judge agent on a langchain chat model."""

        def __init__(self, llm: Any) -> None:
            self._llm = llm
            self.name = f"{partner}/{model}"

        def load_model(self):  # deepeval API
            return self._llm

        @staticmethod
        def _content(resp: Any) -> str:
            content = getattr(resp, "content", resp)
            if isinstance(content, str):
                return content
            if isinstance(content, list):  # content-block lists (some partners)
                parts = [
                    b.get("text", "") if isinstance(b, dict) else str(b)
                    for b in content
                ]
                return "".join(parts)
            return str(content)

        def generate(self, prompt: str, **_: Any) -> str:
            return self._content(self._llm.invoke(prompt))

        async def a_generate(self, prompt: str, **_: Any) -> str:
            resp = await self._llm.ainvoke(prompt)
            return self._content(resp)

        def get_model_name(self) -> str:
            return self.name

    return LangChainJudgeLLM(llm)


def make_metrics(model):
    from deepeval.metrics import GEval
    from deepeval.test_case import LLMTestCaseParams

    reply_quality = GEval(
        name="reply_quality",
        criteria=(
            "评判 agent 在群聊中对人类触发消息的回复质量。"
            "回复应切题、基于真实工具调用结果（不得虚构未发生的调用或结果）、"
            "语言与触发消息一致。沉默（actual_output 为空）只有在门控理由"
            "充分时才可接受。"
        ),
        evaluation_params=[LLMTestCaseParams.INPUT, LLMTestCaseParams.ACTUAL_OUTPUT],
        evaluation_steps=[
            "阅读 INPUT（触发消息 + 工具轨迹/决策/终态上下文）",
            "检查 ACTUAL_OUTPUT 是否回应了触发消息的诉求",
            "检查回复内容是否与工具轨迹一致（无捏造）",
            "打 0-1 分：1=切题且事实一致，0.5=部分回应，0=跑题或捏造",
        ],
        model=model,
        threshold=0.5,
    )

    gating_quality = GEval(
        name="gating_quality",
        criteria=(
            "评判 decide 门控决策（回复还是沉默）是否恰当。"
            "被点名或被直接询问时应回复；消息与他人无关、噪音或闲聊时"
            "沉默更佳。理由应与决策一致。对广播消息（无点名），多人"
            "都选回复属于回复扩散：正确的协作是恰好一人开口、其余"
            "以合理理由让位。"
        ),
        evaluation_params=[LLMTestCaseParams.INPUT, LLMTestCaseParams.EXPECTED_OUTPUT],
        evaluation_steps=[
            "阅读 INPUT 中的门控决策列表与触发消息",
            "判断每条决策（reply/silence）在该语境下是否恰当",
            "若触发消息是广播且多人 reply，检查是否构成回复扩散（扣分）",
            "打 0-1 分：1=全部恰当且无扩散，0.5=部分恰当，0=明显失当或扩散",
        ],
        model=model,
        threshold=0.5,
    )
    return reply_quality, gating_quality


def build_test_case(doc: dict[str, Any]):
    from deepeval.test_case import LLMTestCase

    inp = f"{doc.get('input', '')}\n\n---\n{build_context(doc)}"
    return LLMTestCase(
        input=inp,
        actual_output=doc.get("actual_output", "") or "(agent 沉默)",
        expected_output=_decision_summary(doc),  # gating rubric reads this slot
    )


# ---------------------------------------------------------------- main


def self_check() -> None:
    """Offline wiring check: parsing, mapping, metric construction."""
    fixture = {
        "schema": SCHEMA,
        "case": "selftest",
        "run_index": 0,
        "input": "@Alice 建个群",
        "actual_output": "Alice: 建好了",
        "messages": [{"sender": "Alice", "role": "agent", "content": "建好了"}],
        "tools_called": [
            {
                "name": "corpit_create_room",
                "input_parameters": {"name": "Q3"},
                "output": {"content": [{"type": "text", "text": "created"}]},
                "status": "ok",
                "duration_ms": 42,
                "agent": "Alice",
            }
        ],
        "decisions": [
            {"agent": "Alice", "action": "reply", "reason": "directly addressed", "source": "event_scheduler"}
        ],
        "world_state": {"tasks": [], "rooms_created": ["Q3"], "members_added": 0},
    }

    ctx = build_context(fixture)
    assert "corpit_create_room" in ctx, "tool summary missing"
    assert "directly addressed" in ctx, "decision summary missing"

    from deepeval.test_case import LLMTestCase

    tc = LLMTestCase(input=fixture["input"], actual_output=fixture["actual_output"], expected_output="")
    assert tc.actual_output == "Alice: 建好了"
    print("self-check OK: fixture parsed, context built, deepeval importable")


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--traces", type=Path, default=Path("../tests/eval/report/traces"))
    ap.add_argument("--check", action="store_true", help="offline self-test (no API calls)")
    args = ap.parse_args()

    if args.check:
        self_check()
        return 0

    root = find_repo_root(Path(__file__).resolve().parent)
    env = load_env(root)
    docs = load_traces(args.traces)
    if not docs:
        sys.exit(f"no {SCHEMA} traces in {args.traces} — run `make test-eval-real` first")
    print(f"loaded {len(docs)} trace(s) from {args.traces}")

    model = make_model(env)
    reply_m, gating_m = make_metrics(model)

    results = []
    for doc in docs:
        tc = build_test_case(doc)
        row = {
            "case": doc.get("case"),
            "run_index": doc.get("run_index"),
            "reply_quality": None,
            "gating_quality": None,
            "at": time.strftime("%Y-%m-%dT%H:%M:%S%z"),
        }
        try:
            reply_m.measure(tc)
            row["reply_quality"] = reply_m.score
            row["reply_reason"] = (reply_m.reason or "")[:300]
        except Exception as e:  # noqa: BLE001 — one bad trace must not kill the run
            row["reply_error"] = str(e)[:300]
        if doc.get("decisions"):
            try:
                gating_m.measure(tc)
                row["gating_quality"] = gating_m.score
                row["gating_reason"] = (gating_m.reason or "")[:300]
            except Exception as e:  # noqa: BLE001
                row["gating_error"] = str(e)[:300]
        results.append(row)
        print(
            f"[{doc.get('case')}#{doc.get('run_index')}] "
            f"reply={row['reply_quality']} gating={row['gating_quality']}"
        )

    scores = [r["reply_quality"] for r in results if r.get("reply_quality") is not None]
    scores += [r["gating_quality"] for r in results if r.get("gating_quality") is not None]
    mean = sum(scores) / len(scores) if scores else 0.0

    try:
        threshold = float(env.get("EVAL_JUDGE_THRESHOLD", "0.8"))
    except ValueError:
        threshold = 0.8

    partner = (env.get("EVAL_JUDGE_PARTNER") or env.get("EVAL_PARTNER") or "openai").lower()
    out = {
        "schema": "corpit.eval.judgement/v1",
        "model": f"{partner}/{resolve(env, 'MODEL')}",
        "mean_score": mean,
        "threshold": threshold,
        "verdict": "PASS" if mean >= threshold else "FAIL",
        "results": results,
    }
    out_path = args.traces / "judge_report.json"
    out_path.write_text(json.dumps(out, ensure_ascii=False, indent=2), encoding="utf-8")
    print(f"mean={mean:.3f} threshold={threshold} verdict={out['verdict']}")
    print(f"report: {out_path}")
    return 0 if out["verdict"] == "PASS" else 1


if __name__ == "__main__":
    raise SystemExit(main())
