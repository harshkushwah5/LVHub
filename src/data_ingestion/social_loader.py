"""Social media stream normalization into NewsItem contracts."""

from __future__ import annotations

import math
from datetime import datetime, timezone
from typing import Any

from src.schemas.contracts import NewsItem


def _compute_author_credibility(verified: bool, followers: int) -> float:
    base = 0.55 if verified else 0.35
    follower_boost = min(0.35, math.log10(max(followers, 1) + 1.0) * 0.06)
    return round(min(0.92, base + follower_boost), 4)


def normalize_social_posts(
    raw_posts: list[dict[str, Any]],
    default_symbol: str | None = None,
) -> list[NewsItem]:
    """Convert raw social posts (X, Reddit, Telegram) into validated NewsItem records."""
    items: list[NewsItem] = []
    for post in raw_posts:
        text = str(post.get("text") or post.get("body") or "").strip()
        if not text:
            continue

        platform = str(post.get("platform") or "social").lower()
        title = str(post.get("title") or text[:100]).strip()
        raw_ts = post.get("created_at") or post.get("published_at")
        if isinstance(raw_ts, datetime):
            published_at = raw_ts if raw_ts.tzinfo else raw_ts.replace(tzinfo=timezone.utc)
        elif isinstance(raw_ts, str) and raw_ts.strip():
            published_at = datetime.fromisoformat(raw_ts.replace("Z", "+00:00"))
            if published_at.tzinfo is None:
                published_at = published_at.replace(tzinfo=timezone.utc)
        else:
            published_at = datetime.now(timezone.utc)

        raw_symbols = post.get("symbols") or ([default_symbol] if default_symbol else [])
        symbols = [str(sym).upper() for sym in raw_symbols if sym]
        credibility = _compute_author_credibility(
            verified=bool(post.get("verified", False)),
            followers=int(post.get("followers", 0) or 0),
        )

        items.append(
            NewsItem(
                source=platform,
                title=title,
                body=text,
                published_at=published_at,
                symbols=symbols,
                author_credibility=credibility,
            )
        )

    return items
