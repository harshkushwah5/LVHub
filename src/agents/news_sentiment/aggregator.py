"""Sentiment aggregation engine producing SentimentReport with sector breakdown."""

from __future__ import annotations

from collections import defaultdict
from datetime import UTC, datetime
from typing import Any

from src.schemas.sentiment import SentimentReport

SECTOR_ENTITY_MAP: dict[str, str] = {
    "BANKNIFTY": "BANKING",
    "FINNIFTY": "BANKING",
    "HDFCBANK": "BANKING",
    "ICICIBANK": "BANKING",
    "SBIN": "BANKING",
    "BANKING": "BANKING",
    "IT": "IT",
    "TCS": "IT",
    "INFY": "IT",
    "PHARMA": "PHARMA",
    "AUTO": "AUTO",
    "RELIANCE": "ENERGY",
    "LT": "INFRA",
    "ITC": "FMCG",
    "NIFTY": "BROAD_MARKET",
    "SENSEX": "BROAD_MARKET",
}


def aggregate_sentiment(
    articles: list[dict[str, Any]],
    report_date: str | None = None,
    previous_score: float | None = None,
) -> SentimentReport:
    """Aggregate scored articles into a SentimentReport with sector breakdown and vs_yesterday."""
    date_str = report_date or datetime.now(UTC).date().isoformat()
    if not articles:
        return SentimentReport(
            date=date_str,
            overall_sentiment="NEUTRAL",
            overall_score=0.0,
            article_count=0,
            top_bullish=[],
            top_bearish=[],
            sector_sentiment={},
            vs_yesterday="STABLE",
            reasoning="No relevant articles available for sentiment aggregation.",
        )

    weights = [max(1.0, float(a.get("relevance", 50))) for a in articles]
    weighted_sum = sum(float(a.get("score", 0.0)) * w for a, w in zip(articles, weights))
    overall_score = round(weighted_sum / sum(weights), 4)

    if overall_score >= 0.15:
        overall_sentiment = "POSITIVE"
    elif overall_score <= -0.15:
        overall_sentiment = "NEGATIVE"
    else:
        overall_sentiment = "NEUTRAL"

    sector_scores: dict[str, list[float]] = defaultdict(list)
    for art in articles:
        score_val = float(art.get("score", 0.0))
        entities = [str(e).upper() for e in (art.get("key_entities") or [])]
        matched_sectors = {SECTOR_ENTITY_MAP[e] for e in entities if e in SECTOR_ENTITY_MAP}
        if not matched_sectors:
            matched_sectors = {"BROAD_MARKET"}
        for sec in matched_sectors:
            sector_scores[sec].append(score_val)

    sector_sentiment = {
        sec: round(sum(vals) / len(vals), 4)
        for sec, vals in sorted(sector_scores.items())
    }

    bullish_sorted = sorted(
        [a for a in articles if float(a.get("score", 0.0)) > 0],
        key=lambda a: float(a.get("score", 0.0)),
        reverse=True,
    )
    bearish_sorted = sorted(
        [a for a in articles if float(a.get("score", 0.0)) < 0],
        key=lambda a: float(a.get("score", 0.0)),
    )

    top_bullish = [
        {"title": a.get("title", ""), "score": float(a.get("score", 0.0)), "source": a.get("source", "")}
        for a in bullish_sorted[:3]
    ]
    top_bearish = [
        {"title": a.get("title", ""), "score": float(a.get("score", 0.0)), "source": a.get("source", "")}
        for a in bearish_sorted[:3]
    ]

    if previous_score is None:
        vs_yesterday = "STABLE"
    else:
        diff = overall_score - previous_score
        if diff >= 0.10:
            vs_yesterday = "IMPROVING"
        elif diff <= -0.10:
            vs_yesterday = "WORSENING"
        else:
            vs_yesterday = "STABLE"

    reasoning = (
        f"Aggregated {len(articles)} relevant articles; weighted score={overall_score:+.2f} "
        f"({overall_sentiment}), trend vs yesterday={vs_yesterday}."
    )
    return SentimentReport(
        date=date_str,
        overall_sentiment=overall_sentiment,
        overall_score=overall_score,
        article_count=len(articles),
        top_bullish=top_bullish,
        top_bearish=top_bearish,
        sector_sentiment=sector_sentiment,
        vs_yesterday=vs_yesterday,
        reasoning=reasoning,
    )
