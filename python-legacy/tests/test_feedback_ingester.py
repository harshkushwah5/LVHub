"""Tests for FeedbackIngester v2, PerformanceTracker v2, accuracy, and /api/feedback/* endpoints."""

from __future__ import annotations

import asyncio
import json
import sqlite3
from datetime import UTC, datetime, timedelta
from pathlib import Path

from fastapi.testclient import TestClient

from src.api.app import create_app
from src.config import Settings
from src.core.database import SharedResearchCore
from src.data_ingestion.storage import save_market_data
from src.feedback.ingester import FeedbackIngester
from src.feedback.tracker import PerformanceTracker
from src.feedback.trade_reader import TradeReader
from src.messaging.event_bus import InMemoryEventBus
from src.monitoring.health_monitor import HealthMonitor


def _seed_trades_db(db_path: Path) -> None:
    now = datetime.now(UTC)
    t1_in = (now - timedelta(hours=3)).isoformat()
    t1_out = (now - timedelta(hours=1)).isoformat()
    t2_in = (now - timedelta(hours=4)).isoformat()
    t2_out = (now - timedelta(hours=2)).isoformat()

    with sqlite3.connect(db_path) as conn:
        conn.execute(
            """
            CREATE TABLE trades (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                mode TEXT,
                symbol TEXT,
                side TEXT,
                qty REAL,
                entry_price REAL,
                exit_price REAL,
                gross_pnl REAL,
                charges REAL,
                net_pnl REAL,
                status TEXT,
                entry_time TEXT,
                exit_time TEXT
            )
            """
        )
        conn.executemany(
            """
            INSERT INTO trades
                (mode, symbol, side, qty, entry_price, exit_price, gross_pnl, charges, net_pnl, status, entry_time, exit_time)
            VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
            """,
            [
                (
                    "ema_cross",
                    "RELIANCE",
                    "BUY",
                    10,
                    2505.0,
                    2560.0,
                    550.0,
                    25.0,
                    525.0,
                    "closed",
                    t1_in,
                    t1_out,
                ),
                ("atr_trail", "TCS", "BUY", 5, 4010.0, 3980.0, -150.0, 20.0, -170.0, "closed", t2_in, t2_out),
            ],
        )


def test_ingest_daily_feedback_and_performance_summary(tmp_path: Path) -> None:
    lvtrade_db = tmp_path / "trades.db"
    _seed_trades_db(lvtrade_db)
    feedback_db = tmp_path / "feedback" / "feedback.db"

    core = SharedResearchCore(HealthMonitor(), db_path=tmp_path / "lvhub.db")
    ingester = FeedbackIngester(core, lvtrade_db_path=lvtrade_db, feedback_db_path=feedback_db)

    daily = asyncio.run(
        ingester.ingest_daily_feedback(
            target_date="2026-12-15",
            predicted_pnl_by_symbol={"RELIANCE": 400.0, "TCS": 100.0},
            expected_entries={"RELIANCE": 2500.0, "TCS": 4000.0},
        )
    )
    assert daily["total_trades"] == 2
    assert daily["fills_accuracy"] == 1.0
    assert daily["avg_slippage"] == 7.5
    assert daily["actual_net_pnl"] == 355.0
    assert "ema_cross" in daily["strategy_performance"]
    assert feedback_db.is_file()

    with sqlite3.connect(feedback_db) as conn:
        cnt = conn.execute("SELECT COUNT(*) FROM daily_feedback").fetchone()[0]
    assert cnt == 1

    tracker = PerformanceTracker(core)
    perf = tracker.get_performance_summary(
        days=30,
        trade_reader=TradeReader(lvtrade_db),
        output_dir=tmp_path / "feedback",
        report_date="2026-12-15",
    )
    assert perf["total_trades"] == 2
    assert perf["win_loss_ratio"] == 1.0
    assert perf["best_trade"] == 525.0
    assert perf["worst_trade"] == -170.0
    assert perf["avg_holding_minutes"] == 120.0
    assert Path(perf["output_path"]).is_file()


def test_recommendation_accuracy_and_feedback_api_endpoints(tmp_path: Path) -> None:
    lvtrade_db = tmp_path / "trades.db"
    _seed_trades_db(lvtrade_db)

    raw_dir = tmp_path / "raw"
    proc_dir = tmp_path / "processed"
    save_market_data(
        "NIFTY",
        "2026-12-14",
        [
            {
                "timestamp": "2026-12-14T15:30:00",
                "open": 100,
                "high": 101,
                "low": 99,
                "close": 100.0,
                "volume": 10,
            }
        ],
        base_dir=raw_dir / "market",
    )
    save_market_data(
        "NIFTY",
        "2026-12-15",
        [
            {
                "timestamp": "2026-12-15T15:30:00",
                "open": 100,
                "high": 104,
                "low": 100,
                "close": 103.0,
                "volume": 10,
            }
        ],
        base_dir=raw_dir / "market",
    )
    save_market_data(
        "NIFTY",
        "2026-12-16",
        [
            {
                "timestamp": "2026-12-16T15:30:00",
                "open": 103,
                "high": 103,
                "low": 98,
                "close": 99.0,
                "volume": 10,
            }
        ],
        base_dir=raw_dir / "market",
    )

    trends_dir = proc_dir / "trends"
    trends_dir.mkdir(parents=True, exist_ok=True)
    (trends_dir / "2026-12-14.json").write_text(
        json.dumps({"reports": {"NIFTY": {"trend": "BULLISH"}}}), encoding="utf-8"
    )
    (trends_dir / "2026-12-15.json").write_text(
        json.dumps({"reports": {"NIFTY": {"trend": "BEARISH"}}}), encoding="utf-8"
    )

    sent_dir = proc_dir / "sentiment"
    sent_dir.mkdir(parents=True, exist_ok=True)
    (sent_dir / "2026-12-14.json").write_text(
        json.dumps({"report": {"overall_score": 0.7}}), encoding="utf-8"
    )
    (sent_dir / "2026-12-15.json").write_text(
        json.dumps({"report": {"overall_score": -0.6}}), encoding="utf-8"
    )

    acc = PerformanceTracker.get_recommendation_accuracy(
        trends_dir=trends_dir,
        sentiment_dir=sent_dir,
        market_dir=raw_dir / "market",
        symbol="NIFTY",
    )
    assert acc["trend_predictions_evaluated"] == 2
    assert acc["trend_direction_accuracy"] == 1.0
    assert acc["sentiment_return_correlation"] == 1.0

    cfg = Settings(
        app_env="development",
        lvtrade_db_path=lvtrade_db,
        feedback_db_path=tmp_path / "feedback" / "feedback.db",
        lvhub_db_path=tmp_path / "lvhub.db",
        raw_data_dir=raw_dir,
        processed_data_dir=proc_dir,
    )
    app = create_app(settings=cfg, event_bus=InMemoryEventBus())
    client = TestClient(app)

    r_recent = client.get("/api/feedback/recent")
    assert r_recent.status_code == 200
    assert r_recent.json()["stats"]["total_trades"] == 2

    r_perf = client.get("/api/feedback/performance")
    assert r_perf.status_code == 200
    assert r_perf.json()["net_pnl"] == 355.0

    r_acc = client.get("/api/feedback/accuracy")
    assert r_acc.status_code == 200
    assert r_acc.json()["trend_direction_accuracy"] == 1.0

    r_ingest = client.post("/api/feedback/ingest")
    assert r_ingest.status_code == 200
    assert r_ingest.json()["total_trades"] == 2
