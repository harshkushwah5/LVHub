"""Batch OpenAI gpt-4o-mini sentiment scorer with keyword-based fallback."""

from __future__ import annotations

import json
import re
from typing import Any

from src.core.cost_tracker import ApiCostTracker
from src.core.logging import get_logger
from src.data_ingestion.openai_summarizer import OpenAINotConfiguredError, OpenAISummarizer

logger = get_logger("lvhub.sentiment_scorer")

BULLISH_WORDS = {
    "rally",
    "surge",
    "gain",
    "gains",
    "bullish",
    "breakout",
    "inflows",
    "growth",
    "beat",
    "upgrade",
    "outperform",
    "strong",
    "positive",
    "record",
    "recovery",
    "high",
}
BEARISH_WORDS = {
    "fall",
    "drop",
    "selloff",
    "bearish",
    "crash",
    "outflow",
    "outflows",
    "weak",
    "downgrade",
    "slump",
    "decline",
    "loss",
    "losses",
    "risk",
    "fear",
    "correction",
}
NSE_RELEVANCE_TERMS = {
    "nse",
    "nifty",
    "banknifty",
    "finnifty",
    "sensex",
    "sebi",
    "rbi",
    "fii",
    "dii",
    "india",
    "indian",
    "rupee",
    "it",
    "pharma",
    "banking",
    "reliance",
    "tcs",
    "infy",
    "hdfc",
}
KNOWN_ENTITIES = [
    "NIFTY",
    "BANKNIFTY",
    "FINNIFTY",
    "SENSEX",
    "IT",
    "PHARMA",
    "BANKING",
    "AUTO",
    "RELIANCE",
    "TCS",
    "INFY",
    "HDFCBANK",
    "ICICIBANK",
    "SBIN",
    "LT",
    "ITC",
]


def _extract_entities(text: str) -> list[str]:
    upper = text.upper()
    found = [ent for ent in KNOWN_ENTITIES if re.search(rf"\b{re.escape(ent)}\b", upper)]
    return found


def keyword_score_article(article: dict[str, Any]) -> dict[str, Any]:
    """Deterministic keyword-based fallback scorer when OpenAI is unavailable."""
    title = str(article.get("title") or "")
    snippet = str(article.get("summary") or article.get("body") or "")[:180]
    text = f"{title} {snippet}".lower()
    tokens = set(re.findall(r"[a-z]+", text))

    bull_hits = len(tokens & BULLISH_WORDS)
    bear_hits = len(tokens & BEARISH_WORDS)
    total_hits = bull_hits + bear_hits

    if total_hits == 0:
        score = 0.0
        sentiment = "NEUTRAL"
    else:
        score = max(-1.0, min(1.0, round((bull_hits - bear_hits) / max(2, total_hits), 4)))
        sentiment = "POSITIVE" if score >= 0.15 else ("NEGATIVE" if score <= -0.15 else "NEUTRAL")

    rel_hits = len(tokens & NSE_RELEVANCE_TERMS)
    relevance = min(100, 25 + rel_hits * 15) if rel_hits > 0 else 20

    return {
        **article,
        "title": title,
        "snippet": snippet,
        "sentiment": sentiment,
        "score": score,
        "relevance": relevance,
        "key_entities": _extract_entities(f"{title} {snippet}"),
        "scoring_method": "keyword_fallback",
    }


class SentimentScorer:
    """Batch scores news articles (up to 10 per OpenAI call) with keyword fallback."""

    def __init__(
        self,
        summarizer: OpenAISummarizer | None = None,
        cost_tracker: ApiCostTracker | None = None,
        batch_size: int = 10,
    ) -> None:
        self.summarizer = summarizer
        self.cost_tracker = cost_tracker
        self.batch_size = max(1, min(10, batch_size))

    async def _score_batch_openai(self, batch: list[dict[str, Any]]) -> list[dict[str, Any]]:
        if self.summarizer is None:
            raise OpenAINotConfiguredError("OpenAISummarizer not provided")

        items_payload = [
            {
                "idx": idx,
                "title": str(art.get("title") or "")[:120],
                "snippet": str(art.get("summary") or art.get("body") or "")[:160],
            }
            for idx, art in enumerate(batch)
        ]
        system_prompt = (
            "Score each Indian/NSE financial news item. Return ONLY a JSON array of objects with keys: "
            "idx (int), sentiment (POSITIVE|NEGATIVE|NEUTRAL), score (float -1.0..1.0), "
            "relevance (int 0..100 for NSE/NIFTY), key_entities (list of stock/sector strings)."
        )
        user_prompt = json.dumps(items_payload, separators=(",", ":"))
        raw = await self.summarizer.summarize_text(
            system_prompt=system_prompt,
            user_prompt=user_prompt,
            max_tokens=500,
            cost_tracker=self.cost_tracker,
        )
        cleaned = raw.strip().removeprefix("```json").removeprefix("```").removesuffix("```").strip()
        parsed = json.loads(cleaned)
        if not isinstance(parsed, list):
            raise ValueError("OpenAI batch response was not a JSON list")

        by_idx = {int(entry["idx"]): entry for entry in parsed if isinstance(entry, dict) and "idx" in entry}
        scored: list[dict[str, Any]] = []
        for idx, art in enumerate(batch):
            entry = by_idx.get(idx)
            if entry is None:
                scored.append(keyword_score_article(art))
                continue
            label = str(entry.get("sentiment", "NEUTRAL")).upper()
            if label not in ("POSITIVE", "NEGATIVE", "NEUTRAL"):
                label = "NEUTRAL"
            score = max(-1.0, min(1.0, float(entry.get("score", 0.0))))
            relevance = max(0, min(100, int(entry.get("relevance", 50))))
            entities = [str(e).upper() for e in (entry.get("key_entities") or [])]
            scored.append(
                {
                    **art,
                    "title": str(art.get("title") or ""),
                    "snippet": str(art.get("summary") or art.get("body") or "")[:160],
                    "sentiment": label,
                    "score": round(score, 4),
                    "relevance": relevance,
                    "key_entities": entities,
                    "scoring_method": "openai_batch",
                }
            )
        return scored

    async def score_articles(self, articles: list[dict[str, Any]]) -> list[dict[str, Any]]:
        """Score all articles in batches of up to 10, falling back to keywords on API errors."""
        if not articles:
            return []

        results: list[dict[str, Any]] = []
        for i in range(0, len(articles), self.batch_size):
            batch = articles[i : i + self.batch_size]
            try:
                batch_scored = await self._score_batch_openai(batch)
                results.extend(batch_scored)
                if self.cost_tracker is not None:
                    logger.info(
                        "Scored batch of %d articles via OpenAI (total_tokens=%d)",
                        len(batch),
                        self.cost_tracker.openai_tokens,
                    )
            except (OpenAINotConfiguredError, Exception) as exc:
                logger.warning("OpenAI scoring unavailable/failed (%s); using keyword fallback.", exc)
                results.extend(keyword_score_article(art) for art in batch)
        return results
