"""Judgement report writer.

Aggregates per-trace rubric rows into corpit.eval.judgement/v1 and writes
judge_report.json next to the traces.
"""

from __future__ import annotations

import json
import time
from pathlib import Path
from typing import Any

from evalenv import judge_partner, judge_threshold, resolve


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
