"""Async Tavily Search API client for fetching live financial/crypto news."""

from __future__ import annotations

import time
from datetime import datetime, timezone
from urllib.parse import urlparse

import httpx

from src.schemas.contracts import NewsItem


class TavilyNotConfiguredError(RuntimeError):
    """Raised when Tavily API is invoked without a configured API key."""


class TavilyNewsClient:
    """Async Tavily REST client with TTL caching and NewsItem normalization."""

    def __init__(
        self,
        api_key: str,
        base_url: str = "https://api.tavily.com",
        timeout_seconds: float = 10.0,
        cache_ttl_seconds: int = 300,
        transport: httpx.AsyncBaseTransport | None = None,
    ) -> None:
        self.api_key = api_key.strip()
        self.base_url = base_url.rstrip("/")
        self.timeout_seconds = timeout_seconds
        self.cache_ttl_seconds = cache_ttl_seconds
        self._transport = transport
        self._cache: dict[tuple[str, str, str, int, int], tuple[float, list[NewsItem]]] = {}

    @staticmethod
    def _build_query(symbol: str, custom_query: str | None) -> str:
        if custom_query and custom_query.strip():
            return custom_query.strip()
        clean_sym = symbol.upper().replace("USDT", "").replace("USD", "")
        return f"{clean_sym} {symbol.upper()} market news price catalyst"

    @staticmethod
    def _parse_published_at(raw_date: str | None) -> datetime:
        if not raw_date:
            return datetime.now(timezone.utc)
        try:
            parsed = datetime.fromisoformat(raw_date.replace("Z", "+00:00"))
            return parsed if parsed.tzinfo else parsed.replace(tzinfo=timezone.utc)
        except ValueError:
            return datetime.now(timezone.utc)

    @staticmethod
    def _extract_source(url: str | None) -> str:
        if not url:
            return "tavily"
        host = urlparse(url).netloc.lower()
        return host.removeprefix("www.") or "tavily"

    async def fetch_news(
        self,
        symbol: str,
        query: str | None = None,
        topic: str = "news",
        days: int = 3,
        max_results: int = 8,
    ) -> list[NewsItem]:
        """Fetch recent news articles from Tavily and map them into NewsItem contracts."""
        if not self.api_key:
            raise TavilyNotConfiguredError("TAVILY_API_KEY is not configured")

        resolved_query = self._build_query(symbol, query)
        cache_key = (symbol.upper(), resolved_query, topic, days, max_results)
        now_mono = time.monotonic()

        if self.cache_ttl_seconds > 0 and cache_key in self._cache:
            cached_at, cached_items = self._cache[cache_key]
            if now_mono - cached_at < self.cache_ttl_seconds:
                return list(cached_items)

        payload = {
            "api_key": self.api_key,
            "query": resolved_query,
            "topic": topic,
            "days": days,
            "max_results": max_results,
            "search_depth": "basic",
            "include_answer": False,
        }

        async with httpx.AsyncClient(
            timeout=self.timeout_seconds,
            transport=self._transport,
        ) as client:
            response = await client.post(f"{self.base_url}/search", json=payload)
            response.raise_for_status()
            data = response.json()

        items: list[NewsItem] = []
        for entry in data.get("results", []):
            title = str(entry.get("title") or "").strip()
            body = str(entry.get("content") or "").strip()
            if not title and not body:
                continue
            relevance = float(entry.get("score") or 0.6)
            credibility = max(0.3, min(0.95, relevance))
            items.append(
                NewsItem(
                    source=self._extract_source(entry.get("url")),
                    title=title or body[:120],
                    body=body,
                    published_at=self._parse_published_at(entry.get("published_date")),
                    symbols=[symbol.upper()],
                    author_credibility=round(credibility, 4),
                )
            )

        if self.cache_ttl_seconds > 0:
            self._cache[cache_key] = (now_mono, list(items))

        return items
