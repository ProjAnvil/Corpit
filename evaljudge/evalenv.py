"""Judge-layer environment configuration.

Resolves the judge's LLM settings from the repo-root .env: EVAL_JUDGE_*
keys with fallback to the EVAL_* ones (same convention as the Go eval
suite), plus the score threshold used for the overall verdict.
"""

from __future__ import annotations

from pathlib import Path

# Partners supported by the judge layer. Keep in sync with the Go engine's
# langchain partners (internal/provider/langchain.go Partner*).
JUDGE_PARTNERS = ("openai", "anthropic", "ollama", "gemini")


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
    """One setting: EVAL_JUDGE_<suffix> wins over EVAL_<suffix>."""
    return env.get(f"EVAL_JUDGE_{suffix}") or env.get(f"EVAL_{suffix}", "")


def judge_partner(env: dict[str, str]) -> str:
    return (env.get("EVAL_JUDGE_PARTNER") or env.get("EVAL_PARTNER") or "openai").lower()


def judge_threshold(env: dict[str, str]) -> float:
    try:
        return float(env.get("EVAL_JUDGE_THRESHOLD", "0.8"))
    except ValueError:
        return 0.8
