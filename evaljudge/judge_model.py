"""Construction of the judge LLM.

Builds the evaluation-dedicated judge model with langchain's
init_chat_model over the same partner set the Go engine supports
(openai / anthropic / ollama / gemini), wrapped in deepeval's
DeepEvalBaseLLM adapter so GEval can drive it.
"""

from __future__ import annotations

import sys
from typing import Any

from evalenv import JUDGE_PARTNERS, judge_partner, resolve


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
