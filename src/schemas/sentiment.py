"""Dataclass schema for News & Sentiment Agent v2 reports."""

from __future__ import annotations

from dataclasses import asdict, dataclass
from typing import Any


@dataclass
class SentimentReport:
    """Aggregated market news & sentiment report."""

    date: str
    overall_sentiment: str  # POSITIVE / NEGATIVE / NEUTRAL
    overall_score: float  # -1.0 to 1.0
    article_count: int
    top_bullish: list[dict[str, Any]]  # [{title, score, source}]
    top_bearish: list[dict[str, Any]]
    sector_sentiment: dict[str, float]  # {sector: score}
    vs_yesterday: str  # IMPROVING / WORSENING / STABLE
    reasoning: str

    def to_dict(self) -> dict[str, Any]:
        """Convert SentimentReport to a JSON-serializable dictionary."""
        return asdict(self)
