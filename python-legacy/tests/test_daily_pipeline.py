"""Tests for Day 8 daily data pipeline, Tavily NSE/stock news dedup, and error isolation."""

from __future__ import annotations

import asyncio
from datetime import UTC, datetime
from pathlib import Path

import httpx

from src.core.config import Settings
from src.data_ingestion.angel_fetcher import AngelOneFetcher
from src.data_ingestion.daily_pipeline import is_nse_market_closed, run_daily_pipeline
from src.data_ingestion.storage import load_news_data
from src.integrations.tavily_client import TavilyNewsClient


def test_tavily_nse_and_stock_news_with_url_dedup(tmp_path: Path) -> None:
    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            json={
                "results": [
                    {
                        "url": "https://economictimes.indiatimes.com/nifty-today/",
                        "title": "NIFTY climbs on banking strength",
                        "content": "NSE indices rose in broad-based buying.",
                        "score": 0.92,
                        "published_date": datetime.now(UTC).isoformat(),
                    },
                    {
                        "url": "https://economictimes.indiatimes.com/nifty-today",  # duplicate URL without trailing slash
                        "title": "NIFTY climbs on banking strength (duplicate)",
                        "content": "Duplicate entry.",
                        "score": 0.80,
                        "published_date": datetime.now(UTC).isoformat(),
                    },
                ]
            },
        )

    client = TavilyNewsClient(api_key="tvly-test", transport=httpx.MockTransport(handler))
    nse_articles = asyncio.run(
        client.fetch_nse_news(
            query=["NSE market today", "NIFTY outlook"],
            max_results=10,
            save_dir=tmp_path / "news",
            target_date="2026-12-15",
        )
    )
    assert len(nse_articles) == 1
    assert len(load_news_data("2026-12-15", base_dir=tmp_path / "news")) == 1

    stock_articles = asyncio.run(
        client.fetch_stock_news(
            "RELIANCE", max_results=5, save_dir=tmp_path / "news", target_date="2026-12-15"
        )
    )
    assert len(stock_articles) == 1


def test_daily_pipeline_success_and_market_closed_skip(tmp_path: Path) -> None:
    # Weekend check (Saturday)
    assert is_nse_market_closed("2026-12-19") is True
    # Holiday check
    assert is_nse_market_closed("2026-12-25") is True

    cfg = Settings(
        data_dir=tmp_path / "data",
        market_symbols=["NIFTY", "BANKNIFTY"],
        news_queries=["NSE market today"],
    )
    closed_res = asyncio.run(run_daily_pipeline(settings=cfg, target_date="2026-12-19"))
    assert closed_res["status"] == "skipped_market_closed"
    assert closed_res["market_closed"] is True

    class _MockSmartAPI:
        def getCandleData(self, params):
            return {
                "status": True,
                "data": [["2026-12-15T09:15:00+05:30", 24500.0, 24600.0, 24480.0, 24590.0, 50000]],
            }

    def tavily_handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            json={
                "results": [
                    {
                        "url": "https://moneycontrol.com/news/nse-close",
                        "title": "NSE closes higher",
                        "content": "IT and Pharma indices lead.",
                        "score": 0.9,
                        "published_date": datetime.now(UTC).isoformat(),
                    }
                ]
            },
        )

    fetcher = AngelOneFetcher(
        raw_market_dir=tmp_path / "data" / "raw" / "market",
        min_interval_seconds=0.0,
        smartapi_client=_MockSmartAPI(),
    )
    tavily = TavilyNewsClient(api_key="tvly-test", transport=httpx.MockTransport(tavily_handler))

    ok_res = asyncio.run(
        run_daily_pipeline(
            settings=cfg,
            angel_fetcher=fetcher,
            tavily_client=tavily,
            target_date="2026-12-15",
        )
    )
    assert ok_res["status"] == "success"
    assert ok_res["symbols_fetched"] == 2
    assert ok_res["news_count"] == 1
    assert ok_res["errors"] == []


def test_daily_pipeline_isolates_source_failure(tmp_path: Path) -> None:
    class _BrokenSmartAPI:
        def getCandleData(self, params):
            raise RuntimeError("Angel API timeout")

    def tavily_handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            json={
                "results": [
                    {
                        "url": "https://livemint.com/market-update",
                        "title": "Market steady despite global cues",
                        "content": "Domestic inflows remain resilient.",
                        "score": 0.85,
                        "published_date": datetime.now(UTC).isoformat(),
                    }
                ]
            },
        )

    cfg = Settings(
        data_dir=tmp_path / "data",
        market_symbols=["NIFTY"],
        news_queries=["NSE market today"],
    )
    fetcher = AngelOneFetcher(
        raw_market_dir=tmp_path / "data" / "raw" / "market",
        min_interval_seconds=0.0,
        smartapi_client=_BrokenSmartAPI(),
    )
    tavily = TavilyNewsClient(api_key="tvly-test", transport=httpx.MockTransport(tavily_handler))

    partial_res = asyncio.run(
        run_daily_pipeline(
            settings=cfg,
            angel_fetcher=fetcher,
            tavily_client=tavily,
            target_date="2026-12-15",
        )
    )
    assert partial_res["status"] == "partial"
    assert partial_res["symbols_fetched"] == 0
    assert partial_res["news_count"] == 1
    assert len(partial_res["errors"]) == 1
