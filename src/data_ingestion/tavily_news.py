"""Async Tavily Search API client for fetching live financial/crypto news."""

from __future__ import annotations

import json
import re
import time
from datetime import UTC, datetime
from pathlib import Path
from typing import Any
from urllib.parse import urlparse

import httpx

from src.core.circuit_breaker import get_circuit_registry
from src.core.logging import get_logger
from src.core.retry import retry_async_call
from src.data_ingestion.storage import save_news_data
from src.schemas.contracts import NewsItem

logger = get_logger("lvhub.tavily")

DEFAULT_NSE_QUERIES = [
    "NSE market today",
    "NIFTY outlook",
    "Indian stock market",
]


class TavilyNotConfiguredError(RuntimeError):
    """Raised when Tavily API is invoked without a configured API key."""


class TavilyRateLimitError(RuntimeError):
    """Raised when Tavily max calls per run is exceeded."""


class TavilyNewsClient:
    """Async Tavily REST client with TTL caching, daily disk cache, and rate limiting."""

    def __init__(
        self,
        api_key: str,
        base_url: str = "https://api.tavily.com",
        timeout_seconds: float = 10.0,
        cache_ttl_seconds: int = 300,
        max_calls_per_run: int = 10,
        transport: httpx.AsyncBaseTransport | None = None,
    ) -> None:
        self.api_key = api_key.strip()
        self.base_url = base_url.rstrip("/")
        self.timeout_seconds = timeout_seconds
        self.cache_ttl_seconds = cache_ttl_seconds
        self.max_calls_per_run = max_calls_per_run
        self.calls_made: int = 0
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
            return datetime.now(UTC)
        try:
            parsed = datetime.fromisoformat(raw_date.replace("Z", "+00:00"))
            return parsed if parsed.tzinfo else parsed.replace(tzinfo=UTC)
        except ValueError:
            return datetime.now(UTC)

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
        if self.calls_made >= self.max_calls_per_run:
            raise TavilyRateLimitError(f"Tavily rate limit reached ({self.max_calls_per_run} calls per run)")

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

        async def _post_search() -> dict[str, Any]:
            async with httpx.AsyncClient(
                timeout=self.timeout_seconds,
                transport=self._transport,
            ) as client:
                response = await client.post(f"{self.base_url}/search", json=payload)
                response.raise_for_status()
                return response.json()

        breaker = get_circuit_registry().get("tavily")
        data = await breaker.call_async(
            lambda: retry_async_call(
                _post_search,
                max_attempts=3,
                backoff=1.0,
                exceptions=(httpx.HTTPError, TimeoutError),
            )
        )
        self.calls_made += 1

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

    async def search_and_save_raw(
        self,
        query: str,
        symbol: str = "NIFTY50",
        raw_dir: str | Path = Path("data/raw"),
        max_results: int = 3,
    ) -> tuple[list[NewsItem], Path]:
        """Run Tavily search and persist raw normalized results to data/raw/ as JSON."""
        items = await self.fetch_news(
            symbol=symbol,
            query=query,
            max_results=max_results,
        )
        out_dir = Path(raw_dir)
        out_dir.mkdir(parents=True, exist_ok=True)
        slug = re.sub(r"[^a-z0-9]+", "_", query.lower()).strip("_")[:40] or "search"
        stamp = datetime.now(UTC).strftime("%Y%m%d_%H%M%S")
        out_path = out_dir / f"tavily_{slug}_{stamp}.json"
        payload = {
            "query": query,
            "symbol": symbol,
            "fetched_at": datetime.now(UTC).isoformat(),
            "results": [item.model_dump(mode="json") for item in items[:max_results]],
        }
        out_path.write_text(json.dumps(payload, indent=2), encoding="utf-8")
        return items[:max_results], out_path

    async def fetch_daily_market_news(
        self,
        watchlist: list[str] | None = None,
        cache_dir: str | Path = Path("data/raw/news"),
        report_date: str | None = None,
        max_results_per_query: int = 3,
        cost_tracker: Any | None = None,
    ) -> tuple[list[NewsItem], Path, bool]:
        """Fetch daily NSE/NIFTY & watchlist news with aggressive YYYY-MM-DD.json caching."""
        resolved_date = report_date or datetime.now(UTC).strftime("%Y-%m-%d")
        out_dir = Path(cache_dir)
        out_dir.mkdir(parents=True, exist_ok=True)
        cache_path = out_dir / f"{resolved_date}.json"

        if cache_path.is_file():
            cached_payload = json.loads(cache_path.read_text(encoding="utf-8"))
            cached_items = [NewsItem.model_validate(r) for r in cached_payload.get("results", [])]
            return cached_items, cache_path, True

        queries: list[tuple[str, str]] = [
            ("NIFTY50", "NSE India market today"),
            ("NIFTY50", "NIFTY 50 news"),
        ]
        for sym in watchlist or []:
            queries.append((sym.upper(), f"{sym.upper()} NSE India stock sector news"))

        all_items: list[NewsItem] = []
        seen_titles: set[str] = set()
        for sym, q in queries:
            if self.calls_made >= self.max_calls_per_run:
                break
            fetched = await self.fetch_news(
                symbol=sym,
                query=q,
                max_results=max_results_per_query,
            )
            if cost_tracker is not None:
                cost_tracker.record_tavily(1)
            for item in fetched:
                key = item.title.strip().lower()
                if key not in seen_titles:
                    seen_titles.add(key)
                    all_items.append(item)

        payload = {
            "date": resolved_date,
            "fetched_at": datetime.now(UTC).isoformat(),
            "calls_made": self.calls_made,
            "results": [item.model_dump(mode="json") for item in all_items],
        }
        cache_path.write_text(json.dumps(payload, indent=2), encoding="utf-8")
        return all_items, cache_path, False

    async def _search_raw(
        self,
        query: str,
        max_results: int = 10,
        topic: str = "news",
        days: int = 3,
    ) -> list[dict[str, Any]]:
        """Execute a raw Tavily search returning normalized dicts with URLs."""
        if not self.api_key:
            raise TavilyNotConfiguredError("TAVILY_API_KEY is not configured")
        if self.calls_made >= self.max_calls_per_run:
            raise TavilyRateLimitError(f"Tavily rate limit reached ({self.max_calls_per_run} calls per run)")

        payload = {
            "api_key": self.api_key,
            "query": query,
            "topic": topic,
            "days": days,
            "max_results": max_results,
            "search_depth": "basic",
            "include_answer": False,
        }

        async def _post_search() -> dict[str, Any]:
            async with httpx.AsyncClient(
                timeout=self.timeout_seconds,
                transport=self._transport,
            ) as client:
                response = await client.post(f"{self.base_url}/search", json=payload)
                response.raise_for_status()
                return response.json()

        breaker = get_circuit_registry().get("tavily")
        data = await breaker.call_async(
            lambda: retry_async_call(
                _post_search,
                max_attempts=3,
                backoff=1.0,
                exceptions=(httpx.HTTPError, TimeoutError),
            )
        )
        self.calls_made += 1

        articles: list[dict[str, Any]] = []
        for entry in data.get("results", []):
            url = str(entry.get("url") or "").strip()
            title = str(entry.get("title") or "").strip()
            content = str(entry.get("content") or "").strip()
            if not title and not content:
                continue
            articles.append(
                {
                    "url": url,
                    "source": self._extract_source(url),
                    "title": title or content[:120],
                    "summary": content,
                    "published_date": entry.get("published_date") or datetime.now(UTC).isoformat(),
                    "score": float(entry.get("score") or 0.6),
                    "query": query,
                }
            )
        return articles

    @staticmethod
    def _deduplicate_by_url(articles: list[dict[str, Any]]) -> list[dict[str, Any]]:
        seen_urls: set[str] = set()
        seen_titles: set[str] = set()
        deduped: list[dict[str, Any]] = []
        for art in articles:
            norm_url = str(art.get("url") or "").strip().rstrip("/").lower()
            norm_title = str(art.get("title") or "").strip().lower()
            if norm_url and norm_url in seen_urls:
                continue
            if not norm_url and norm_title in seen_titles:
                continue
            if norm_url:
                seen_urls.add(norm_url)
            if norm_title:
                seen_titles.add(norm_title)
            deduped.append(art)
        return deduped

    async def fetch_nse_news(
        self,
        query: str | list[str] | None = None,
        max_results: int = 10,
        save_dir: str | Path | None = Path("data/raw/news"),
        target_date: str | None = None,
    ) -> list[dict[str, Any]]:
        """Fetch NSE-specific market news, deduplicate by URL, and save to data/raw/news/{date}/."""
        queries = [query] if isinstance(query, str) else (list(query) if query else list(DEFAULT_NSE_QUERIES))
        date_str = target_date or datetime.now(UTC).date().isoformat()
        collected: list[dict[str, Any]] = []

        for q in queries:
            try:
                rows = await self._search_raw(query=q, max_results=max_results)
                collected.extend(rows)
            except (TavilyNotConfiguredError, TavilyRateLimitError):
                raise
            except Exception as exc:
                logger.warning("Tavily NSE query '%s' failed gracefully: %s", q, exc)

        deduped = self._deduplicate_by_url(collected)[:max_results]
        if save_dir is not None and deduped:
            save_news_data(
                target_date=date_str,
                articles=deduped,
                base_dir=save_dir,
                filename="articles.json",
            )
        return deduped

    async def fetch_stock_news(
        self,
        symbol: str,
        max_results: int = 5,
        save_dir: str | Path | None = Path("data/raw/news"),
        target_date: str | None = None,
    ) -> list[dict[str, Any]]:
        """Fetch stock-specific NSE news, deduplicate by URL, and optionally archive."""
        sym = symbol.upper().strip()
        date_str = target_date or datetime.now(UTC).date().isoformat()
        query = f"{sym} NSE India stock news"
        try:
            rows = await self._search_raw(query=query, max_results=max_results)
        except (TavilyNotConfiguredError, TavilyRateLimitError):
            raise
        except Exception as exc:
            logger.warning("Tavily stock query '%s' failed gracefully: %s", query, exc)
            return []

        deduped = self._deduplicate_by_url(rows)[:max_results]
        if save_dir is not None and deduped:
            save_news_data(
                target_date=date_str,
                articles=deduped,
                base_dir=save_dir,
                filename=f"{sym.lower()}_news.json",
            )
        return deduped
