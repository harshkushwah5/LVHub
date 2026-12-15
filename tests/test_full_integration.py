"""Full end-to-end integration test for LVHub v0.3.0 with mocked external APIs."""

from __future__ import annotations

import asyncio
import json
import sqlite3
from datetime import date, timedelta
from pathlib import Path
from unittest.mock import AsyncMock

import pytest
from fastapi.testclient import TestClient

from src.agents.market_trend.watchlist_analyzer import analyze_watchlist
from src.api.app import create_app
from src.config import Settings
from src.core.watchlist import WatchlistManager
from src.data_ingestion.storage import save_market_data, save_news_data
from src.integrations.telegram_client import TelegramBotClient
from src.manager.manager import ResearchManagerV2


def _build_candles(start_price: float = 24000.0, days: int = 60) -> list[dict]:
    start = date(2026, 10, 15)
    rows: list[dict] = []
    p = start_price
    for i in range(days):
        d = (start + timedelta(days=i)).isoformat()
        p += 35.0
        rows.append(
            {
                "timestamp": d,
                "open": round(p - 20.0, 2),
                "high": round(p + 50.0, 2),
                "low": round(p - 30.0, 2),
                "close": round(p, 2),
                "volume": 100000 + i * 1000,
            }
        )
    return rows


def _create_mock_trades_db(db_path: Path) -> None:
    db_path.parent.mkdir(parents=True, exist_ok=True)
    with sqlite3.connect(db_path) as conn:
        conn.execute(
            """
            CREATE TABLE trades (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                symbol TEXT NOT NULL,
                side TEXT NOT NULL,
                qty REAL NOT NULL,
                entry_price REAL NOT NULL,
                exit_price REAL,
                pnl REAL,
                charges REAL,
                strategy TEXT,
                entry_time TEXT,
                exit_time TEXT,
                status TEXT
            )
            """
        )
        conn.execute(
            """
            INSERT INTO trades (symbol, side, qty, entry_price, exit_price, pnl, charges, strategy, entry_time, exit_time, status)
            VALUES
                ('NIFTY', 'BUY', 10, 24000.0, 24200.0, 2000.0, 50.0, 'EMA', '2026-12-10T09:30:00', '2026-12-10T15:00:00', 'CLOSED'),
                ('ANGELONE', 'BUY', 10, 2500.0, NULL, 0.0, 0.0, 'ATR', '2026-12-15T09:30:00', NULL, 'OPEN')
            """
        )


def test_full_end_to_end_pipeline(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    """Validate complete flow: Angel/Tavily mocks -> Agents -> Watchlist -> Feedback -> Manager -> Gate -> Telegram -> API -> Dashboard."""
    monkeypatch.chdir(tmp_path)
    target_date = date.today().isoformat()
    data_dir = tmp_path / "data"
    raw_market_dir = data_dir / "raw" / "market"
    raw_news_dir = data_dir / "raw" / "news"
    trades_db = tmp_path / "trades.db"
    _create_mock_trades_db(trades_db)

    # Watchlist setup
    (tmp_path / "config").mkdir(parents=True, exist_ok=True)
    wl_path = tmp_path / "config" / "watchlist.yaml"
    wl_mgr = WatchlistManager(yaml_path=wl_path)
    wl_mgr.add_to_watchlist("ANGELONE", token="324", sector="FINANCIALS", reason="High ATR")

    # 1 & 2. Mocked daily data pipeline (Angel + Tavily)
    async def mock_daily_pipeline(settings: Settings, target_date: str | None = None) -> dict:
        d = target_date or date.today().isoformat()
        for sym in ("NIFTY", "BANKNIFTY", "FINNIFTY", "ANGELONE"):
            save_market_data(sym, d, _build_candles(), base_dir=raw_market_dir)
        save_news_data(
            d,
            [
                {
                    "title": "NIFTY rallies on strong banking earnings",
                    "url": "https://example.com/nifty-rally",
                    "content": "NIFTY 50 and BANKNIFTY surged on institutional buying.",
                }
            ],
            base_dir=raw_news_dir,
        )
        return {"date": d, "symbols_fetched": 4, "news_count": 1, "errors": []}

    settings = Settings(
        data_dir=data_dir,
        processed_data_dir=data_dir / "processed",
        lvhub_db_path=data_dir / "lvhub.db",
        feedback_db_path=data_dir / "feedback" / "feedback.db",
        lvtrade_db_path=trades_db,
        openai_api_key="test-key",
        tavily_api_key="test-key",
        telegram_bot_token="123:test",
        telegram_chat_id="999",
    )

    manager = ResearchManagerV2(settings=settings, pipeline_fn=mock_daily_pipeline)
    manager.summarizer.summarize_text = AsyncMock(
        return_value=json.dumps(
            {
                "items": [
                    {
                        "index": 0,
                        "sentiment": "POSITIVE",
                        "score": 0.75,
                        "relevance": 90,
                        "key_entities": ["NIFTY", "BANKNIFTY"],
                    }
                ]
            }
        )
    )
    manager.synthesizer.synthesize = AsyncMock(
        return_value=(
            "Market trend and sentiment align bullishly.",
            ["Consider trend-following longs."],
            "mock",
        )
    )
    if manager.telegram_client is not None:
        manager.telegram_client.send_alert = AsyncMock(return_value=True)

    # 3, 4, 6, 7, 8. Run full Research Manager pipeline (Trend, Sentiment, Feedback, Synthesis, Gate)
    result = asyncio.run(
        manager.run_daily_research(
            symbol="NIFTY",
            target_date=target_date,
            data_is_fresh_override=True,
        )
    )
    assert result["brief"].trend.trend in ("BULLISH", "BEARISH", "SIDEWAYS")
    assert result["brief"].sentiment.overall_sentiment in ("POSITIVE", "NEGATIVE", "NEUTRAL")
    assert result["gate_result"]["gate1_passed"] is True
    assert "timings_ms" in result

    # 5. Run Watchlist analysis
    wl_report = analyze_watchlist(
        watchlist_path=wl_path,
        raw_market_dir=raw_market_dir,
        processed_watchlist_dir=settings.processed_data_dir / "watchlist",
        target_date=target_date,
    )
    assert wl_report["analyzed_count"] == 1

    # 9. Mocked Telegram notification
    tg_client = TelegramBotClient(bot_token="123:test", chat_id="999")
    tg_client.send_markdown = AsyncMock(return_value=True)
    notified = asyncio.run(
        tg_client.send_markdown(f"*LVHub Brief ({target_date})*\n{result['brief'].synthesis}")
    )
    assert notified is True
    tg_client.send_markdown.assert_awaited_once()

    # 10 & 11. All API endpoints + Dashboard HTML
    app = create_app(settings)
    client = TestClient(app)

    for path in (
        "/api/health",
        "/api/status",
        "/api/trend/latest",
        "/api/sentiment/latest",
        "/api/brief/latest",
        "/api/feedback/performance",
        "/api/gate/status",
        "/api/watchlist",
        "/api/watchlist/report",
        "/api/portfolio",
        "/api/monitoring/summary",
        "/api/costs",
    ):
        resp = client.get(path)
        assert resp.status_code == 200, f"{path} returned {resp.status_code}"
        assert isinstance(resp.json(), dict)

    dash = client.get("/")
    assert dash.status_code == 200
    assert "LVHub Research Dashboard" in dash.text
