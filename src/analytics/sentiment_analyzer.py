"""News and social media sentiment scoring with recency decay."""

from __future__ import annotations

import math
import re
from datetime import datetime, timezone

from src.preprocessing.cleaning import clean_text
from src.schemas.contracts import SentimentInsight, SentimentLabel, SentimentRequest

_TOKEN_RE = re.compile(r"[a-zA-Z']+")

_POSITIVE_LEXICON = {
    "bullish": 0.9,
    "surge": 0.85,
    "surges": 0.85,
    "rally": 0.8,
    "breakout": 0.8,
    "adoption": 0.75,
    "inflow": 0.75,
    "inflows": 0.75,
    "upgrade": 0.7,
    "beat": 0.65,
    "growth": 0.6,
    "strong": 0.6,
    "gain": 0.55,
    "gains": 0.55,
    "optimistic": 0.65,
    "support": 0.45,
    "approval": 0.8,
    "accumulation": 0.7,
}

_NEGATIVE_LEXICON = {
    "bearish": -0.9,
    "crash": -0.95,
    "plunge": -0.85,
    "selloff": -0.8,
    "outflow": -0.75,
    "outflows": -0.75,
    "hack": -0.95,
    "exploit": -0.9,
    "ban": -0.85,
    "lawsuit": -0.8,
    "downgrade": -0.7,
    "miss": -0.65,
    "weak": -0.6,
    "loss": -0.6,
    "losses": -0.6,
    "panic": -0.8,
    "liquidation": -0.75,
    "fear": -0.65,
}

_NEGATORS = {"not", "no", "never", "without", "hardly"}
_BOOSTERS = {"very": 1.3, "strongly": 1.35, "massive": 1.4, "extremely": 1.4, "sharp": 1.25}


def _score_text(text: str) -> tuple[float, list[str]]:
    tokens = _TOKEN_RE.findall(clean_text(text).lower())
    if not tokens:
        return 0.0, []

    total = 0.0
    hits = 0
    drivers: list[str] = []

    for idx, tok in enumerate(tokens):
        weight = _POSITIVE_LEXICON.get(tok)
        if weight is None:
            weight = _NEGATIVE_LEXICON.get(tok)
        if weight is None:
            continue

        prev_tok = tokens[idx - 1] if idx > 0 else ""
        if prev_tok in _NEGATORS:
            weight = -0.8 * weight
        elif prev_tok in _BOOSTERS:
            weight = weight * _BOOSTERS[prev_tok]

        total += weight
        hits += 1
        drivers.append(tok)

    if hits == 0:
        return 0.0, []

    normalized = math.tanh(total / math.sqrt(hits + 1.0))
    return normalized, drivers


def analyze_sentiment(
    request: SentimentRequest,
    reference_time: datetime | None = None,
) -> SentimentInsight:
    """Aggregate news/social sentiment weighted by recency decay and author credibility."""
    now = reference_time or datetime.now(timezone.utc)
    weighted_sum = 0.0
    total_weight = 0.0
    pos_count = 0
    neg_count = 0
    driver_counts: dict[str, int] = {}

    for item in request.items:
        item_score, drivers = _score_text(f"{item.title} {item.body}")
        pub = item.published_at if item.published_at.tzinfo else item.published_at.replace(tzinfo=timezone.utc)
        age_hours = max(0.0, (now - pub).total_seconds() / 3600.0)
        decay = 0.5 ** (age_hours / request.half_life_hours)
        weight = max(0.05, item.author_credibility) * decay

        weighted_sum += item_score * weight
        total_weight += weight

        if item_score > 0.1:
            pos_count += 1
        elif item_score < -0.1:
            neg_count += 1

        for drv in drivers:
            driver_counts[drv] = driver_counts.get(drv, 0) + 1

    final_score = max(-1.0, min(1.0, weighted_sum / total_weight)) if total_weight > 0 else 0.0
    if final_score >= 0.12:
        label = SentimentLabel.POSITIVE
    elif final_score <= -0.12:
        label = SentimentLabel.NEGATIVE
    else:
        label = SentimentLabel.NEUTRAL

    n_items = len(request.items)
    agreement = max(pos_count, neg_count) / n_items if n_items > 0 else 0.0
    confidence = max(0.1, min(0.98, abs(final_score) * 0.65 + agreement * 0.35))
    top_drivers = sorted(driver_counts, key=lambda k: driver_counts[k], reverse=True)[:5]

    return SentimentInsight(
        symbol=request.symbol,
        score=round(final_score, 4),
        label=label,
        confidence=round(confidence, 4),
        item_count=n_items,
        positive_ratio=round(pos_count / n_items, 4),
        negative_ratio=round(neg_count / n_items, 4),
        top_drivers=top_drivers,
    )
