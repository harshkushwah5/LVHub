"""Day 4 tests for daily news cache, rate limits, OpenAI sentiment DB storage, cost tracking, and Market Context."""

from __future__ import annotations

import asyncio
import csv
import json
from datetime import datetime, timezone
from pathlib import Path
from types import SimpleNamespace

import httpx
import pytest

from src.agents.leaf_agents import NewsSentimentAgent
from src.cli import run_all_cmd
from src.core.config import Settings
from src.core.cost_tracker import ApiCostTracker
from src.core.database import SharedResearchCore
from src.data_ingestion.tavily_news import TavilyNewsClient, TavilyRateLimitError
from src.integrations.openai_client import OpenAISummarizer
from src.monitoring.audit_analyzer import LogAuditAnalyzer
from src.monitoring.health_monitor import HealthMonitor
from src.schemas.contracts import NewsItem


def test_tavily_daily_cache_and_rate_limit(tmp_path: Path) -> None:
    http_calls = 0

    def handler(request: httpx.Request) -> httpx.Response:
        nonlocal http_calls
        http_calls += 1
        return httpx.Response(
            200,
            json={
                "results": [
                    {
                        "url": "https://economictimes.indiatimes.com/markets/nifty",
                        "title": f"Market headline {http_calls}",
                        "content": "NSE NIFTY 50 institutional buying continues.",
                        "score": 0.9,
                        "published_date": datetime.now(timezone.utc).isoformat(),
                    }
                ]
            },
        )

    tracker = ApiCostTracker(csv_path=tmp_path / "api_costs.csv")
    client = TavilyNewsClient(
        api_key="tvly-test",
        max_calls_per_run=10,
        transport=httpx.MockTransport(handler),
    )

    items1, cache_path, from_cache1 = asyncio.run(
        client.fetch_daily_market_news(
            watchlist=["RELIANCE"],
            cache_dir=tmp_path / "news",
            report_date="2026-12-15",
            cost_tracker=tracker,
        )
    )
    assert from_cache1 is False
    assert cache_path.is_file()
    assert http_calls == 3  # NSE + NIFTY 50 + RELIANCE
    assert tracker.tavily_calls == 3

    # Second run on same date MUST hit disk cache without making any HTTP calls
    items2, _, from_cache2 = asyncio.run(
        client.fetch_daily_market_news(
            watchlist=["RELIANCE"],
            cache_dir=tmp_path / "news",
            report_date="2026-12-15",
            cost_tracker=tracker,
        )
    )
    assert from_cache2 is True
    assert len(items2) == len(items1)
    assert http_calls == 3

    # Rate limit enforcement
    limited = TavilyNewsClient(
        api_key="tvly-test",
        max_calls_per_run=1,
        transport=httpx.MockTransport(handler),
    )
    asyncio.run(limited.fetch_news("NIFTY50"))
    with pytest.raises(TavilyRateLimitError):
        asyncio.run(limited.fetch_news("BANKNIFTY"))


def test_openai_sentiment_scoring_and_db_persistence(tmp_path: Path) -> None:
    class _MockCompletions:
        async def create(self, **kwargs):
            return SimpleNamespace(
                choices=[
                    SimpleNamespace(
                        message=SimpleNamespace(
                            content='{"sentiment": "BULLISH", "score": 0.75, "summary": "Strong FII inflows."}'
                        )
                    )
                ],
                usage=SimpleNamespace(prompt_tokens=120, completion_tokens=30, total_tokens=150),
            )

    tracker = ApiCostTracker(csv_path=tmp_path / "api_costs.csv")
    summarizer = OpenAISummarizer(
        api_key="sk-test",
        model="gpt-4o-mini",
        max_calls_per_run=5,
        client=SimpleNamespace(chat=SimpleNamespace(completions=_MockCompletions())),
    )

    items = [
        NewsItem(
            source="moneycontrol.com",
            title=f"Headline {i}",
            body="Market rally continues.",
            published_at=datetime.now(timezone.utc),
        )
        for i in range(7)  # 7 items, must cap at 5 OpenAI calls
    ]

    bundle = asyncio.run(summarizer.analyze_top_articles(items, max_articles=5, cost_tracker=tracker))
    assert len(bundle["articles"]) == 5
    assert bundle["overall_label"] == "BULLISH"
    assert bundle["overall_score"] == 0.75
    assert summarizer.calls_made == 5
    assert tracker.openai_tokens == 750

    core = SharedResearchCore(HealthMonitor(), db_path=tmp_path / "lvhub.db")
    saved_count = asyncio.run(core.save_news_sentiment_records("2026-12-15", bundle["articles"]))
    assert saved_count == 5
    rows = asyncio.run(core.list_news_sentiment(report_date="2026-12-15"))
    assert len(rows) == 5
    assert rows[0]["sentiment"] == "BULLISH"

    csv_path = tracker.flush_daily("2026-12-15")
    assert csv_path.is_file()
    with csv_path.open("r", encoding="utf-8") as fh:
        csv_rows = list(csv.DictReader(fh))
    assert len(csv_rows) == 1
    assert csv_rows[0]["openai_tokens"] == "750"


def test_full_pipeline_bearish_sentiment_warns_gate_and_writes_market_context(tmp_path: Path) -> None:
    def tavily_handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            json={
                "results": [
                    {
                        "url": "https://reuters.com/india-selloff",
                        "title": "Heavy FII selling drags NIFTY lower",
                        "content": "Global risk-off triggers sharp decline across sectors.",
                        "score": 0.9,
                        "published_date": datetime.now(timezone.utc).isoformat(),
                    }
                ]
            },
        )

    class _BearishCompletions:
        async def create(self, **kwargs):
            return SimpleNamespace(
                choices=[
                    SimpleNamespace(
                        message=SimpleNamespace(
                            content='{"sentiment": "BEARISH", "score": -0.8, "summary": "Broad market selloff."}'
                        )
                    )
                ],
                usage=SimpleNamespace(prompt_tokens=100, completion_tokens=20, total_tokens=120),
            )

    tavily = TavilyNewsClient(api_key="tvly-test", transport=httpx.MockTransport(tavily_handler))
    summarizer = OpenAISummarizer(
        api_key="sk-test",
        client=SimpleNamespace(chat=SimpleNamespace(completions=_BearishCompletions())),
    )

    cfg = Settings(
        lvhub_db_path=tmp_path / "lvhub.db",
        lvtrade_db_path=tmp_path / "missing.db",
        raw_data_dir=tmp_path / "raw",
        processed_data_dir=tmp_path / "processed",
    )
    res = asyncio.run(
        run_all_cmd(
            cfg,
            symbol="NIFTY50",
            tavily_client=tavily,
            openai_summarizer=summarizer,
        )
    )
    assert res["sentiment_label"] == "BEARISH"
    assert res["sentiment_score"] == -0.8
    assert Path(res["api_costs_csv"]).is_file()
    report_text = Path(res["report_path"]).read_text(encoding="utf-8")
    assert "## 5. Market Context" in report_text
    assert "BEARISH" in report_text
    assert "Heavy FII selling drags NIFTY lower" in report_text
