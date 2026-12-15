"""Tests for DataValidationError and candle/trend/sentiment/brief validators."""

from __future__ import annotations

import math

import pytest

from src.core.validators import (
    DataValidationError,
    validate_candle,
    validate_daily_brief,
    validate_sentiment_report,
    validate_trend_report,
)
from src.schemas.daily_brief import DailyBrief
from src.schemas.sentiment import SentimentReport
from src.schemas.trend import TrendReport


def test_validate_candle_valid_and_edge_cases() -> None:
    validate_candle(
        {
            "timestamp": "2026-12-15T15:30:00",
            "open": 100.0,
            "high": 105.0,
            "low": 98.0,
            "close": 103.0,
            "volume": 1000,
        }
    )

    for bad in (
        None,
        {"timestamp": "", "open": 100.0, "high": 105.0, "low": 98.0, "close": 103.0, "volume": 10},
        {"timestamp": "2026-12-15", "open": 0.0, "high": 105.0, "low": 98.0, "close": 103.0, "volume": 10},
        {
            "timestamp": "2026-12-15",
            "open": 100.0,
            "high": math.nan,
            "low": 98.0,
            "close": 103.0,
            "volume": 10,
        },
        {"timestamp": "2026-12-15", "open": 100.0, "high": 95.0, "low": 98.0, "close": 97.0, "volume": 10},
        {"timestamp": "2026-12-15", "open": 100.0, "high": 105.0, "low": 98.0, "close": 103.0, "volume": -5},
    ):
        with pytest.raises(DataValidationError):
            validate_candle(bad)


def test_validate_reports_and_daily_brief() -> None:
    trend = TrendReport("NIFTY", "2026-12-15", "BULLISH", 80, 24500.0, 24200.0, 62.0, 100.0, 25.0, 12.0, "ok")
    sent = SentimentReport("2026-12-15", "POSITIVE", 0.6, 4, [], [], {}, "STABLE", "ok")
    brief = DailyBrief(
        "2026-12-15", trend, sent, {"total_trades": 2}, "Bullish synthesis", ["Buy dips"], 80, []
    )

    validate_trend_report(trend)
    validate_sentiment_report(sent)
    validate_daily_brief(brief)

    bad_trend = TrendReport(
        "NIFTY", "2026-12-15", "BULLISH", 150, 24500.0, 24200.0, 62.0, 100.0, 25.0, 12.0, "ok"
    )
    with pytest.raises(DataValidationError):
        validate_trend_report(bad_trend)

    bad_sent = SentimentReport("2026-12-15", "POSITIVE", 0.6, 0, [], [], {}, "STABLE", "ok")
    with pytest.raises(DataValidationError):
        validate_sentiment_report(bad_sent)
