"""Async OpenAI client for summarizing market news and research findings."""

from __future__ import annotations

from typing import Any

from openai import AsyncOpenAI

from src.schemas.contracts import NewsItem


class OpenAINotConfiguredError(RuntimeError):
    """Raised when OpenAI summarization is invoked without a configured API key."""


class OpenAISummarizer:
    """Async wrapper around OpenAI Chat Completions for concise research summaries."""

    def __init__(
        self,
        api_key: str,
        model: str = "gpt-4o-mini",
        timeout_seconds: float = 20.0,
        client: Any | None = None,
    ) -> None:
        self.api_key = api_key.strip()
        self.model = model
        self.timeout_seconds = timeout_seconds
        self._client = client

    def _get_client(self) -> Any:
        if self._client is not None:
            return self._client
        if not self.api_key:
            raise OpenAINotConfiguredError("OPENAI_API_KEY is not configured")
        self._client = AsyncOpenAI(api_key=self.api_key, timeout=self.timeout_seconds)
        return self._client

    async def summarize_text(self, system_prompt: str, user_prompt: str, max_tokens: int = 300) -> str:
        """Send a summarization prompt to OpenAI and return the trimmed response text."""
        client = self._get_client()
        response = await client.chat.completions.create(
            model=self.model,
            messages=[
                {"role": "system", "content": system_prompt},
                {"role": "user", "content": user_prompt},
            ],
            max_tokens=max_tokens,
            temperature=0.2,
        )
        content = response.choices[0].message.content or ""
        return content.strip()

    async def summarize_news(
        self,
        symbol: str,
        items: list[NewsItem],
        max_bullets: int = 4,
    ) -> str:
        """Summarize a list of NewsItem articles into concise trading-relevant bullets."""
        if not items:
            return f"No news items available to summarize for {symbol.upper()}."

        headlines = "\n".join(
            f"- [{item.source}] {item.title}: {item.body[:240]}" for item in items[:12]
        )
        system_prompt = (
            "You are a concise quantitative market research analyst. "
            "Summarize key catalysts and sentiment drivers without inventing facts."
        )
        user_prompt = (
            f"Summarize the following news for {symbol.upper()} in at most {max_bullets} bullet points:\n"
            f"{headlines}"
        )
        return await self.summarize_text(system_prompt=system_prompt, user_prompt=user_prompt)

    async def summarize_research(
        self,
        symbol: str,
        findings: list[str],
        risks: list[str],
    ) -> str:
        """Summarize multi-agent findings and risks into an executive brief for the Release Gate."""
        findings_block = "\n".join(f"- {f}" for f in findings) or "- None"
        risks_block = "\n".join(f"- {r}" for r in risks) or "- None"
        system_prompt = (
            "You are a risk-aware trading research assistant. "
            "Produce a brief 2-3 sentence executive summary highlighting edge and key risks."
        )
        user_prompt = (
            f"Symbol: {symbol.upper()}\n"
            f"Findings:\n{findings_block}\n"
            f"Risks:\n{risks_block}"
        )
        return await self.summarize_text(system_prompt=system_prompt, user_prompt=user_prompt, max_tokens=220)
