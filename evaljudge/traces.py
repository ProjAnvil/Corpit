"""Trace loading and evidence assembly.

Loads corpit.eval.trace/v1 documents exported by the Go eval runner and
builds the evidence block (tool trajectory / decisions / llm turns / world
state / transcript) that gets appended to the judge prompt, plus the
LLMTestCase mapping itself.
"""

from __future__ import annotations

import json
import sys
from pathlib import Path
from typing import Any

SCHEMA = "corpit.eval.trace/v1"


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
