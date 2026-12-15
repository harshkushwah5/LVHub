"""Data validation layer for candles, TrendReport, SentimentReport, and DailyBrief."""

from __future__ import annotations

import math
from typing import Any


class DataValidationError(ValueError):
    """Raised when market candles or agent reports fail schema/range validation."""

    def __init__(self, field: str, reason: str) -> None:
        self.field = field
        self.reason = reason
        super().__init__(f"Validation failed on '{field}': {reason}")


def _check_finite_number(value: Any, field: str) -> float:
    if value is None or isinstance(value, bool):
        raise DataValidationError(field, "must be a finite number, got None/bool")
    try:
        num = float(value)
    except (TypeError, ValueError) as exc:
        raise DataValidationError(field, f"not numeric ({value!r})") from exc
    if not math.isfinite(num):
        raise DataValidationError(field, f"must be finite, got {value!r}")
    return num


def _get_attr_or_key(obj: Any, key: str) -> Any:
    if isinstance(obj, dict):
        return obj.get(key)
    return getattr(obj, key, None)


def validate_candle(candle: dict[str, Any] | Any) -> None:
    """Validate OHLCV candle values: finite, non-negative, open != 0, high >= low."""
    if candle is None:
        raise DataValidationError("candle", "cannot be None")

    ts = _get_attr_or_key(candle, "timestamp")
    if ts is None or str(ts).strip() == "":
        raise DataValidationError("timestamp", "missing or empty")

    o = _check_finite_number(_get_attr_or_key(candle, "open"), "open")
    h = _check_finite_number(_get_attr_or_key(candle, "high"), "high")
    low = _check_finite_number(_get_attr_or_key(candle, "low"), "low")
    c = _check_finite_number(_get_attr_or_key(candle, "close"), "close")
    v = _check_finite_number(_get_attr_or_key(candle, "volume"), "volume")

    if o <= 0.0:
        raise DataValidationError("open", f"must be > 0, got {o}")
    if h < 0.0 or low < 0.0 or c < 0.0 or v < 0.0:
        raise DataValidationError("ohlcv", "negative prices or volume not allowed")
    if h < low:
        raise DataValidationError("high", f"high ({h}) < low ({low})")
    if h < max(o, c):
        raise DataValidationError("high", f"high ({h}) < max(open={o}, close={c})")
    if low > min(o, c):
        raise DataValidationError("low", f"low ({low}) > min(open={o}, close={c})")


def validate_trend_report(report: dict[str, Any] | Any) -> None:
    """Validate TrendReport fields, trend label, and 0-100 confidence."""
    if report is None:
        raise DataValidationError("trend_report", "cannot be None")

    for req in ("symbol", "date", "trend", "reasoning"):
        val = _get_attr_or_key(report, req)
        if not val or not str(val).strip():
            raise DataValidationError(req, "missing or empty")

    trend_val = str(_get_attr_or_key(report, "trend")).upper()
    if trend_val not in ("BULLISH", "BEARISH", "SIDEWAYS"):
        raise DataValidationError("trend", f"invalid trend '{trend_val}'")

    conf = _check_finite_number(_get_attr_or_key(report, "confidence"), "confidence")
    if not 0.0 <= conf <= 100.0:
        raise DataValidationError("confidence", f"must be in 0..100, got {conf}")

    for metric in ("ema20", "ema50", "rsi14", "atr14", "adx14", "macd_histogram"):
        _check_finite_number(_get_attr_or_key(report, metric), metric)


def validate_sentiment_report(report: dict[str, Any] | Any) -> None:
    """Validate SentimentReport fields, -1..1 score, and article_count > 0."""
    if report is None:
        raise DataValidationError("sentiment_report", "cannot be None")

    for req in ("date", "overall_sentiment", "vs_yesterday", "reasoning"):
        val = _get_attr_or_key(report, req)
        if not val or not str(val).strip():
            raise DataValidationError(req, "missing or empty")

    sent = str(_get_attr_or_key(report, "overall_sentiment")).upper()
    if sent not in ("POSITIVE", "NEGATIVE", "NEUTRAL"):
        raise DataValidationError("overall_sentiment", f"invalid sentiment '{sent}'")

    score = _check_finite_number(_get_attr_or_key(report, "overall_score"), "overall_score")
    if not -1.0 <= score <= 1.0:
        raise DataValidationError("overall_score", f"must be in -1.0..1.0, got {score}")

    count = _check_finite_number(_get_attr_or_key(report, "article_count"), "article_count")
    if count <= 0:
        raise DataValidationError("article_count", f"must be > 0, got {count}")


def validate_daily_brief(brief: dict[str, Any] | Any) -> None:
    """Validate DailyBrief has valid trend, sentiment, feedback, synthesis, and confidence."""
    if brief is None:
        raise DataValidationError("daily_brief", "cannot be None")

    date_val = _get_attr_or_key(brief, "date")
    if not date_val or not str(date_val).strip():
        raise DataValidationError("date", "missing or empty")

    trend = _get_attr_or_key(brief, "trend")
    validate_trend_report(trend)

    sentiment = _get_attr_or_key(brief, "sentiment")
    if sentiment is None:
        raise DataValidationError("sentiment", "cannot be None")
    if (
        _get_attr_or_key(sentiment, "article_count") is not None
        and float(_get_attr_or_key(sentiment, "article_count")) > 0
    ):
        validate_sentiment_report(sentiment)

    feedback = _get_attr_or_key(brief, "feedback")
    if not isinstance(feedback, dict):
        raise DataValidationError("feedback", "must be a dict")

    synthesis = _get_attr_or_key(brief, "synthesis")
    if not synthesis or not str(synthesis).strip():
        raise DataValidationError("synthesis", "missing or empty")

    conf = _check_finite_number(_get_attr_or_key(brief, "confidence"), "confidence")
    if not 0.0 <= conf <= 100.0:
        raise DataValidationError("confidence", f"must be in 0..100, got {conf}")
