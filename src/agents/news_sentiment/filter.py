"""News filtering, impact ranking, fuzzy deduplication, and watchlist matching."""

from __future__ import annotations

from difflib import SequenceMatcher
from typing import Any


def filter_relevant_news(
    articles: list[dict[str, Any]],
    min_relevance: int = 30,
) -> list[dict[str, Any]]:
    """Keep articles whose relevance score is >= min_relevance."""
    return [art for art in articles if int(art.get("relevance", 0)) >= min_relevance]


def rank_by_impact(articles: list[dict[str, Any]]) -> list[dict[str, Any]]:
    """Sort articles descending by abs(score) * relevance."""
    return sorted(
        articles,
        key=lambda art: abs(float(art.get("score", 0.0))) * float(art.get("relevance", 0)),
        reverse=True,
    )


def deduplicate_news(
    articles: list[dict[str, Any]],
    similarity_threshold: float = 0.82,
) -> list[dict[str, Any]]:
    """Remove duplicate stories using fuzzy title similarity."""
    unique: list[dict[str, Any]] = []
    seen_titles: list[str] = []

    for art in articles:
        title = str(art.get("title") or "").strip().lower()
        if not title:
            continue
        is_dup = any(
            SequenceMatcher(None, title, prev).ratio() >= similarity_threshold
            for prev in seen_titles
        )
        if not is_dup:
            seen_titles.append(title)
            unique.append(art)
    return unique


def extract_watchlist_mentions(
    articles: list[dict[str, Any]],
    watchlist: list[str],
) -> list[dict[str, Any]]:
    """Flag articles mentioning any symbol from the watchlist."""
    clean_watch = [sym.upper().strip() for sym in watchlist if sym.strip()]
    flagged: list[dict[str, Any]] = []

    for art in articles:
        haystack = " ".join(
            [
                str(art.get("title") or ""),
                str(art.get("snippet") or art.get("summary") or ""),
                " ".join(str(e) for e in (art.get("key_entities") or [])),
            ]
        ).upper()
        mentions = [sym for sym in clean_watch if sym in haystack]
        updated = dict(art)
        updated["watchlist_mentions"] = mentions
        flagged.append(updated)
    return flagged
