"""End-to-end Phase 2 integration test: Pipeline -> Trend -> Sentiment -> Feedback -> Manager -> Gate -> API."""

from __future__ import annotations

import asyncio
import sqlite3
from datetime import UTC, date, datetime, timedelta
from pathlib import Path
from types import SimpleNamespace

import httpx
from fastapi.testclient import TestClient

from src.api.app import create_app
from src.config import Settings
from src.data_ingestion.angel_fetcher import AngelOneFetcher
from src.data_ingestion.daily_pipeline import run_daily_pipeline
from src.data_ingestion.storage import save_market_data
from src.integrations.tavily_client import TavilyNewsClient
from src.manager.manager import ResearchManagerV2
from src.messaging.event_bus import InMemoryEventBus
from src.schemas.daily_brief import DailyBrief


def _seed_trades(db_path: Path) -> None:
    now = datetime.now(UTC)
    t_in = (now - timedelta(hours=3)).isoformat()
    t_out = (now - timedelta(hours=1)).isoformat()
    with sqlite3.connect(db_path) as conn:
        conn.execute(
            """
            CREATE TABLE trades (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                mode TEXT, symbol TEXT, side TEXT, qty REAL,
                entry_price REAL, exit_price REAL, gross_pnl REAL,
                charges REAL, net_pnl REAL, status TEXT,
                entry_time TEXT, exit_time TEXT
            )
            """
        )
        conn.execute(
            """
            INSERT INTO trades
                (mode, symbol, side, qty, entry_price, exit_price, gross_pnl, charges, net_pnl, status, entry_time, exit_time)
            VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
            """,
            ("ema_cross", "NIFTY", "BUY", 10, 24500.0, 24600.0, 1000.0, 40.0, 960.0, "closed", t_in, t_out),
        )


def test_full_phase2_end_to_end_pipeline_and_dashboard(tmp_path: Path) -> None:
    data_dir = tmp_path / "data"
    raw_dir = data_dir / "raw"
    proc_dir = data_dir / "processed"
    lvtrade_db = tmp_path / "trades.db"
    _seed_trades(lvtrade_db)

    # Seed 64 prior days of NIFTY candles so EMA50/ADX14 compute cleanly
    end_d = date(2026, 12, 15)
    prior_candles = []
    for i in range(64):
        d = (end_d - timedelta(days=64 - i)).isoformat()
        c = 23500.0 + i * 15.0
        prior_candles.append(
            {
                "timestamp": f"{d}T15:30:00+05:30",
                "open": c - 5.0,
                "high": c + 15.0,
                "low": c - 15.0,
                "close": c,
                "volume": 90000,
            }
        )
    save_market_data("NIFTY", "2026-12-14", prior_candles, base_dir=raw_dir / "market")

    class _MockSmartAPI:
        def getCandleData(self, params):
            return {
                "status": True,
                "data": [["2026-12-15T15:30:00+05:30", 24480.0, 24620.0, 24460.0, 24600.0, 140000]],
            }

    def tavily_handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            json={
                "results": [
                    {
                        "url": "https://economictimes.indiatimes.com/nifty-record",
                        "title": "NIFTY rallies on strong FII inflows",
                        "content": "NSE benchmark gains led by banking and IT.",
                        "score": 0.93,
                        "published_date": datetime.now(UTC).isoformat(),
                    }
                ]
            },
        )

    cfg = Settings(
        app_env="development",
        data_dir=data_dir,
        raw_data_dir=raw_dir,
        processed_data_dir=proc_dir,
        market_symbols=["NIFTY"],
        news_queries=["NSE market today"],
        lvtrade_db_path=lvtrade_db,
        feedback_db_path=proc_dir / "feedback" / "feedback.db",
        lvhub_db_path=tmp_path / "lvhub.db",
    )

    fetcher = AngelOneFetcher(
        raw_market_dir=raw_dir / "market",
        min_interval_seconds=0.0,
        smartapi_client=_MockSmartAPI(),
    )
    tavily = TavilyNewsClient(api_key="tvly-test", transport=httpx.MockTransport(tavily_handler))

    async def _wired_pipeline(**kwargs):
        return await run_daily_pipeline(
            settings=cfg,
            angel_fetcher=fetcher,
            tavily_client=tavily,
            target_date="2026-12-15",
        )

    manager = ResearchManagerV2(settings=cfg, pipeline_fn=_wired_pipeline)
    # Mock OpenAI on sentiment & synthesizer for deterministic offline test
    manager.sentiment_agent.openai_summarizer = None
    manager.synthesizer.summarizer = None

    res = asyncio.run(manager.run_daily_research(symbol="NIFTY", target_date="2026-12-15"))
    brief: DailyBrief = res["brief"]
    assert brief.trend.trend == "BULLISH"
    assert brief.sentiment.overall_sentiment == "POSITIVE"
    assert brief.feedback["net_pnl"] == 960.0
    assert res["gate_result"]["gate1_passed"] is True
    assert SimpleNamespace(**res["gate_result"]).gate2_status == "PENDING_HUMAN_APPROVAL"

    # Verify via FastAPI dashboard & endpoints
    app = create_app(settings=cfg, event_bus=InMemoryEventBus())
    client = TestClient(app)

    assert client.get("/").status_code == 200
    assert client.get("/api/brief/latest").json()["trend"]["trend"] == "BULLISH"
    assert client.get("/api/trend/latest").json()["report"]["symbol"] == "NIFTY"
    assert client.get("/api/sentiment/latest").json()["report"]["overall_sentiment"] == "POSITIVE"
    assert client.get("/api/feedback/performance").json()["net_pnl"] == 960.0
    assert client.get("/api/gate/status").json()["gate1_passed"] is True
    assert client.get("/api/export/csv?type=trend&days=30").status_code == 200
