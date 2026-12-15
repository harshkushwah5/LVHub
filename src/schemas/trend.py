"""Dataclass schemas for Market Trend Agent v2 reports and sector rotation."""

from __future__ import annotations

from dataclasses import asdict, dataclass
from typing import Any


@dataclass
class TrendReport:
    """Structured technical trend report produced from real OHLCV data."""

    symbol: str
    date: str
    trend: str  # BULLISH / BEARISH / SIDEWAYS
    confidence: int  # 0-100
    ema20: float
    ema50: float
    rsi14: float
    atr14: float
    adx14: float
    macd_histogram: float
    reasoning: str
    sector_rotation: dict[str, Any] | None = None

    def to_dict(self) -> dict[str, Any]:
        """Convert TrendReport to a JSON-serializable dictionary."""
        return asdict(self)


@dataclass
class SectorReport:
    """Cross-index sector rotation comparison (NIFTY vs BANKNIFTY vs FINNIFTY)."""

    date: str
    leading_sectors: list[str]
    lagging_sectors: list[str]
    sector_scores: dict[str, float]
    sector_trends: dict[str, str]
    summary: str

    def to_dict(self) -> dict[str, Any]:
        """Convert SectorReport to a JSON-serializable dictionary."""
        return asdict(self)
