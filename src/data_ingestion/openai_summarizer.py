"""Async OpenAI client for summarizing market news and classifying sentiment."""

from __future__ import annotations

import json
from typing import Any

from openai import AsyncOpenAI

from src.core.circuit_breaker import get_circuit_registry
from src.core.retry import retry_async_call
from src.schemas.contracts import NewsItem


class OpenAINotConfiguredError(RuntimeError):
    """Raised when OpenAI summarization is invoked without a configured API key."""


class OpenAIRateLimitError(RuntimeError):
    """Raised when OpenAI max calls per run is exceeded."""


class OpenAISummarizer:
    """Async wrapper around OpenAI Chat Completions for concise research summaries & sentiment."""

    def __init__(
        self,
        api_key: str,
        model: str = "gpt-4o-mini",
        timeout_seconds: float = 20.0,
        max_calls_per_run: int = 5,
        client: Any | None = None,
    ) -> None:
        self.api_key = api_key.strip()
        self.model = model
        self.timeout_seconds = timeout_seconds
        self.max_calls_per_run = max_calls_per_run
        self.calls_made: int = 0
        self._client = client

    def _get_client(self) -> Any:
        if self._client is not None:
            return self._client
        if not self.api_key:
            raise OpenAINotConfiguredError("OPENAI_API_KEY is not configured")
        self._client = AsyncOpenAI(api_key=self.api_key, timeout=self.timeout_seconds)
        return self._client

    async def summarize_text(
        self,
        system_prompt: str,
        user_prompt: str,
        max_tokens: int = 300,
        cost_tracker: Any | None = None,
    ) -> str:
        """Send a summarization prompt to OpenAI and return the trimmed response text."""
        if self.calls_made >= self.max_calls_per_run:
            raise OpenAIRateLimitError(f"OpenAI rate limit reached ({self.max_calls_per_run} calls per run)")
        client = self._get_client()
        breaker = get_circuit_registry().get("openai")

        async def _call_openai() -> Any:
            return await client.chat.completions.create(
                model=self.model,
                messages=[
                    {"role": "system", "content": system_prompt},
                    {"role": "user", "content": user_prompt},
                ],
                max_tokens=max_tokens,
                temperature=0.2,
            )

        response = await breaker.call_async(
            lambda: retry_async_call(
                _call_openai,
                max_attempts=3,
                backoff=1.0,
                exceptions=(Exception,),
            )
        )
        self.calls_made += 1
        usage = getattr(response, "usage", None)
        if cost_tracker is not None:
            cost_tracker.record_openai(
                prompt_tokens=int(getattr(usage, "prompt_tokens", 0) or 0),
                completion_tokens=int(getattr(usage, "completion_tokens", 0) or 0),
                total_tokens=int(getattr(usage, "total_tokens", 0) or 0),
            )
        content = response.choices[0].message.content or ""
        return content.strip()

    async def summarize_news(
        self,
        symbol: str,
        items: list[NewsItem],
        max_bullets: int = 4,
        cost_tracker: Any | None = None,
    ) -> str:
        """Summarize a list of NewsItem articles into concise trading-relevant bullets."""
        if not items:
            return f"No news items available to summarize for {symbol.upper()}."

        headlines = "\n".join(f"- [{item.source}] {item.title}: {item.body[:240]}" for item in items[:12])
        system_prompt = (
            "You are a concise quantitative market research analyst. "
            "Summarize key catalysts and sentiment drivers without inventing facts."
        )
        user_prompt = (
            f"Summarize the following news for {symbol.upper()} in at most {max_bullets} bullet points:\n"
            f"{headlines}"
        )
        return await self.summarize_text(
            system_prompt=system_prompt,
            user_prompt=user_prompt,
            cost_tracker=cost_tracker,
        )

    async def summarize_research(
        self,
        symbol: str,
        findings: list[str],
        risks: list[str],
        cost_tracker: Any | None = None,
    ) -> str:
        """Summarize multi-agent findings and risks into an executive brief for the Release Gate."""
        findings_block = "\n".join(f"- {f}" for f in findings) or "- None"
        risks_block = "\n".join(f"- {r}" for r in risks) or "- None"
        system_prompt = (
            "You are a risk-aware trading research assistant. "
            "Produce a brief 2-3 sentence executive summary highlighting edge and key risks."
        )
        user_prompt = f"Symbol: {symbol.upper()}\nFindings:\n{findings_block}\nRisks:\n{risks_block}"
        return await self.summarize_text(
            system_prompt=system_prompt,
            user_prompt=user_prompt,
            max_tokens=220,
            cost_tracker=cost_tracker,
        )

    async def analyze_article_sentiment(
        self,
        item: NewsItem,
        cost_tracker: Any | None = None,
    ) -> dict[str, Any]:
        """Summarize and classify one news article into BULLISH, BEARISH, or NEUTRAL (-1..1)."""
        system_prompt = (
            "Classify financial news sentiment. Respond strictly as JSON with keys: "
            '"sentiment" (BULLISH, BEARISH, or NEUTRAL), "score" (float between -1.0 and 1.0), '
            'and "summary" (1 concise sentence).'
        )
        user_prompt = f"Title: {item.title}\nBody: {item.body[:400]}"
        raw = await self.summarize_text(
            system_prompt=system_prompt,
            user_prompt=user_prompt,
            max_tokens=160,
            cost_tracker=cost_tracker,
        )
        sentiment = "NEUTRAL"
        score = 0.0
        summary = item.body[:200] or item.title
        try:
            cleaned = raw.strip().removeprefix("```json").removeprefix("```").removesuffix("```").strip()
            parsed = json.loads(cleaned)
            cand_label = str(parsed.get("sentiment", "NEUTRAL")).upper()
            if cand_label in ("BULLISH", "BEARISH", "NEUTRAL"):
                sentiment = cand_label
            score = max(-1.0, min(1.0, float(parsed.get("score", 0.0))))
            if parsed.get("summary"):
                summary = str(parsed["summary"]).strip()
        except Exception:
            upper = raw.upper()
            if "BULLISH" in upper:
                sentiment, score = "BULLISH", 0.6
            elif "BEARISH" in upper:
                sentiment, score = "BEARISH", -0.6

        return {
            "headline": item.title,
            "source": item.source,
            "sentiment": sentiment,
            "score": round(score, 4),
            "summary": summary,
        }

    async def analyze_top_articles(
        self,
        items: list[NewsItem],
        max_articles: int = 5,
        cost_tracker: Any | None = None,
    ) -> dict[str, Any]:
        """Summarize and score up to 5 top articles (respecting max 5 OpenAI calls per run)."""
        cap = min(max_articles, self.max_calls_per_run)
        analyzed: list[dict[str, Any]] = []
        for item in items[:cap]:
            if self.calls_made >= self.max_calls_per_run:
                break
            analyzed.append(await self.analyze_article_sentiment(item, cost_tracker=cost_tracker))

        if not analyzed:
            return {"overall_score": 0.0, "overall_label": "NEUTRAL", "articles": []}

        avg_score = round(sum(a["score"] for a in analyzed) / len(analyzed), 4)
        if avg_score >= 0.15:
            overall_label = "BULLISH"
        elif avg_score <= -0.15:
            overall_label = "BEARISH"
        else:
            overall_label = "NEUTRAL"
        return {
            "overall_score": avg_score,
            "overall_label": overall_label,
            "articles": analyzed,
        }
