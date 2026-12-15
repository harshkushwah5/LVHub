"""Tests for Tavily news client, social stream normalizer, data cleaning, and live sentiment endpoint."""

from __future__ import annotations

import asyncio
from datetime import UTC, datetime

import httpx
import pandas as pd
import pytest
from fastapi.testclient import TestClient

from src.api.app import create_app
from src.config import Settings
from src.data_ingestion.social_loader import normalize_social_posts
from src.data_ingestion.tavily_news import TavilyNewsClient, TavilyNotConfiguredError
from src.messaging.event_bus import InMemoryEventBus
from src.preprocessing.cleaning import clean_ohlcv_dataframe, clean_text


def test_clean_ohlcv_dataframe_dedup_bounds_and_outlier_clip() -> None:
    df = pd.DataFrame(
        [
            {
                "timestamp": "2026-01-01T01:00:00Z",
                "open": 100.0,
                "high": 102.0,
                "low": 99.0,
                "close": 101.0,
                "volume": 10.0,
            },
            {
                "timestamp": "2026-01-01T00:00:00Z",
                "open": 100.0,
                "high": 98.0,
                "low": 105.0,
                "close": 100.0,
                "volume": -5.0,
            },
            {
                "timestamp": "2026-01-01T02:00:00Z",
                "open": 101.0,
                "high": 400.0,
                "low": 100.0,
                "close": 350.0,
                "volume": 20.0,
            },
        ]
    )
    cleaned = clean_ohlcv_dataframe(df, max_bar_return=0.25)
    assert len(cleaned) == 3
    assert cleaned["volume"].min() >= 0.0
    assert (cleaned["high"] >= cleaned[["open", "close"]].max(axis=1)).all()
    assert (cleaned["low"] <= cleaned[["open", "close"]].min(axis=1)).all()
    assert bool(cleaned.loc[2, "outlier_clipped"]) is True
    assert cleaned.loc[2, "close"] <= 101.0 * 1.250001


def test_clean_text_and_social_normalizer() -> None:
    raw = "Massive BTC breakout! &amp; inflows surge https://example.com/news"
    assert clean_text(raw) == "Massive BTC breakout! & inflows surge"

    items = normalize_social_posts(
        [
            {
                "platform": "X",
                "text": "Bullish ETF accumulation continues https://t.co/abc",
                "verified": True,
                "followers": 25000,
                "created_at": "2026-06-01T10:00:00Z",
            },
            {"platform": "reddit", "text": ""},
        ],
        default_symbol="BTCUSDT",
    )
    assert len(items) == 1
    assert items[0].source == "x"
    assert items[0].symbols == ["BTCUSDT"]
    assert items[0].author_credibility > 0.7


def test_tavily_client_raises_when_unconfigured() -> None:
    client = TavilyNewsClient(api_key="")
    with pytest.raises(TavilyNotConfiguredError):
        asyncio.run(client.fetch_news("BTCUSDT"))


def test_tavily_client_fetches_normalizes_and_caches() -> None:
    call_count = 0

    def handler(request: httpx.Request) -> httpx.Response:
        nonlocal call_count
        call_count += 1
        assert request.url.path == "/search"
        return httpx.Response(
            200,
            json={
                "results": [
                    {
                        "url": "https://www.coindesk.com/markets/btc-rally",
                        "title": "Bitcoin surges on strong institutional inflows",
                        "content": "Analysts see bullish momentum and breakout above resistance.",
                        "score": 0.88,
                        "published_date": datetime.now(UTC).isoformat(),
                    }
                ]
            },
        )

    transport = httpx.MockTransport(handler)
    client = TavilyNewsClient(
        api_key="tvly-test-key",
        cache_ttl_seconds=60,
        transport=transport,
    )

    first = asyncio.run(client.fetch_news("BTCUSDT"))
    second = asyncio.run(client.fetch_news("BTCUSDT"))

    assert call_count == 1  # Second call served from TTL cache
    assert len(first) == 1
    assert first[0].source == "coindesk.com"
    assert first[0].author_credibility == 0.88
    assert second == first


def test_live_sentiment_endpoint_unconfigured_and_mocked() -> None:
    # Unconfigured returns 503 cleanly
    unconfigured_app = create_app(
        settings=Settings(app_env="development", tavily_api_key=""),
        event_bus=InMemoryEventBus(),
    )
    unconfigured_client = TestClient(unconfigured_app)
    resp_503 = unconfigured_client.post(
        "/api/v1/research/sentiment/live",
        json={"symbol": "BTCUSDT"},
    )
    assert resp_503.status_code == 503

    # Mocked Tavily client returns 200 with positive SentimentInsight
    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            json={
                "results": [
                    {
                        "url": "https://reuters.com/finance/btc",
                        "title": "Strong rally and approval boost bullish sentiment",
                        "content": "Massive inflows support upward growth.",
                        "score": 0.9,
                        "published_date": datetime.now(UTC).isoformat(),
                    }
                ]
            },
        )

    tavily_client = TavilyNewsClient(
        api_key="tvly-test-key",
        transport=httpx.MockTransport(handler),
    )
    live_app = create_app(
        settings=Settings(app_env="development"),
        event_bus=InMemoryEventBus(),
        tavily_client=tavily_client,
    )
    client = TestClient(live_app)
    resp_200 = client.post(
        "/api/v1/research/sentiment/live",
        json={"symbol": "BTCUSDT", "days": 2, "max_results": 5},
    )
    assert resp_200.status_code == 200
    body = resp_200.json()
    assert body["payload"]["symbol"] == "BTCUSDT"
    assert body["payload"]["label"] == "positive"
    assert body["payload"]["item_count"] == 1
