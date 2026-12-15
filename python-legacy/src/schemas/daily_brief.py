"""Dataclass schema for Research Manager v2 DailyBrief."""

from __future__ import annotations

from dataclasses import asdict, dataclass
from typing import Any

from src.schemas.sentiment import SentimentReport
from src.schemas.trend import TrendReport


@dataclass
class DailyBrief:
    """Synthesized daily research brief sent through Release Gate v2."""

    date: str
    trend: TrendReport
    sentiment: SentimentReport
    feedback: dict[str, Any]
    synthesis: str
    recommendations: list[str]
    confidence: int  # 0-100
    warnings: list[str]

    def to_dict(self) -> dict[str, Any]:
        """Convert DailyBrief (including nested dataclasses) to a JSON-serializable dict."""
        return asdict(self)
