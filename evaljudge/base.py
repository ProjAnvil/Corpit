"""Shared plumbing for the Corpit eval judge layer.

Everything that is not a rubric lives here: .env resolution, trace loading,
judge-model construction (langchain init_chat_model over the same partner
set as the Go engine), trace→LLMTestCase mapping, and report writing.
Rubric modules import from this file; judge.py is a thin CLI over both.
"""

from __future__ import annotations

import json
import sys
import time
from pathlib import Path
from typing import Any

SCHEMA = "corpit.eval.trace/v1"

# Partners supported by the judge layer. Keep in sync with the Go engine's
# langchain partners (internal/provider/langchain.go Partner*).
JUDGE_PARTNERS = ("openai", "anthropic", "ollama", "gemini")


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


def judge_partner(env: dict[str, str]) -> str:
    return (env.get("EVAL_JUDGE_PARTNER") or env.get("EVAL_PARTNER") or "openai").lower()


def judge_threshold(env: dict[str, str]) -> float:
    try:
        return float(env.get("EVAL_JUDGE_THRESHOLD", "0.8"))
    except ValueError:
        return 0.8


# ---------------------------------------------------------------- traces


def load_traces(traces_dir: Path) -> list[dict[str, Any]]:
    if not traces_dir.is_dir():
        sys.exit(f"traces dir not found: {traces_dir}")
    docs = []
    for p in sorted(traces_dir.glob("*.json")):
        if p.name == "judge_report.json":
            continue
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


def _llm_summary(doc: dict[str, Any]) -> str:
    lines = []
    for t in doc.get("llm_turns") or []:
        err = f" error={t['error']}" if t.get("error") else ""
        lines.append(
            f"- {t.get('agent', '?')} {t.get('purpose')} turn {t.get('duration_ms')}ms [{t.get('status')}{err}]"
        )
    return "\n".join(lines) or "(no llm turns recorded)"


def _world_summary(doc: dict[str, Any]) -> str:
    ws = doc.get("world_state") or {}
    tasks = [
        f"- [{t.get('status')}] {t.get('title')} (assignee={t.get('assigned_to') or 'unassigned'})"
        for t in ws.get("tasks") or []
    ]
    return "\n".join(tasks) or "(no tasks touched)"


def _message_summary(doc: dict[str, Any]) -> str:
    lines = []
    for m in doc.get("messages") or []:
        lines.append(f"[{m.get('role', '?')}] {m.get('sender', m.get('sender_id', '?'))}: {m.get('content', '')}")
    return "\n".join(lines) or "(no messages recorded)"


def build_context(doc: dict[str, Any], include_messages: bool = False) -> str:
    """Assemble the evidence block appended to the judge prompt.

    include_messages adds the full transcript (needed by rubrics that
    compare an agent's reply against its own earlier statements).
    """
    parts = [
        f"工具调用轨迹:\n{_tool_summary(doc)}",
        f"门控决策（回复/沉默）:\n{_decision_summary(doc)}",
        f"模型调用（用途/耗时/状态）:\n{_llm_summary(doc)}",
        f"任务终态:\n{_world_summary(doc)}",
    ]
    if include_messages:
        parts.append(f"完整对话（按时间序）:\n{_message_summary(doc)}")
    return "\n\n".join(parts)


def build_test_case(doc: dict[str, Any], include_messages: bool = False):
    from deepeval.test_case import LLMTestCase

    inp = f"{doc.get('input', '')}\n\n---\n{build_context(doc, include_messages)}"
    return LLMTestCase(
        input=inp,
        actual_output=doc.get("actual_output", "") or "(agent 沉默)",
        expected_output=_decision_summary(doc),  # gating rubric reads this slot
    )


# ---------------------------------------------------------------- model


def make_model(env: dict[str, str]):
    from deepeval.models import DeepEvalBaseLLM
    from langchain.chat_models import init_chat_model

    partner = judge_partner(env)
    if partner not in JUDGE_PARTNERS:
        sys.exit(f"EVAL_JUDGE_PARTNER={partner!r} invalid — one of {JUDGE_PARTNERS}")
    model = resolve(env, "MODEL")
    api_key = resolve(env, "API_KEY")
    base_url = resolve(env, "BASE_URL")
    if not model:
        sys.exit("judge model not configured — set EVAL_JUDGE_MODEL (or EVAL_MODEL) in .env")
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


# ---------------------------------------------------------------- report


def write_report(traces_dir: Path, env: dict[str, str], results: list[dict[str, Any]], scores: list[float]) -> dict[str, Any]:
    threshold = judge_threshold(env)
    mean = sum(scores) / len(scores) if scores else 0.0
    out = {
        "schema": "corpit.eval.judgement/v1",
        "model": f"{judge_partner(env)}/{resolve(env, 'MODEL')}",
        "mean_score": mean,
        "threshold": threshold,
        "verdict": "PASS" if mean >= threshold else "FAIL",
        "results": results,
        "at": time.strftime("%Y-%m-%dT%H:%M:%S%z"),
    }
    out_path = traces_dir / "judge_report.json"
    out_path.write_text(json.dumps(out, ensure_ascii=False, indent=2), encoding="utf-8")
    return out
