"""Day 6 tests for passive Execution Feedback Loop, PerformanceTracker, confidence scoring, and report section."""

from __future__ import annotations

import asyncio
import sqlite3
from datetime import UTC, datetime, timedelta
from pathlib import Path

from src.agents.strategy.agent import StrategyTestingAgent
from src.core.database import SharedResearchCore
from src.core.reporting import generate_daily_report
from src.feedback.ingester import FeedbackIngester
from src.feedback.tracker import PerformanceTracker
from src.monitoring.health_monitor import HealthMonitor


def test_feedback_ingestion_from_readonly_lvtrade_db(tmp_path: Path) -> None:
    lvtrade_db = tmp_path / "lvtrade_trades.db"
    now = datetime.now(UTC)
    rec_time = (now - timedelta(seconds=45)).isoformat()
    exec_time = now.isoformat()

    with sqlite3.connect(lvtrade_db) as conn:
        conn.execute(
            "CREATE TABLE trades (id INTEGER PRIMARY KEY, mode TEXT, symbol TEXT, qty REAL, entry_price REAL, exit_price REAL, net_pnl REAL, entry_time TEXT, exit_time TEXT)"
        )
        conn.execute(
            "INSERT INTO trades (mode, symbol, qty, entry_price, exit_price, net_pnl, entry_time, exit_time) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
            ("paper", "NIFTY50", 10.0, 24510.0, 24610.0, 1000.0, exec_time, exec_time),
        )

    lvhub_db = tmp_path / "lvhub.db"
    core = SharedResearchCore(HealthMonitor(), db_path=lvhub_db)
    ingester = FeedbackIngester(core, lvtrade_db_path=lvtrade_db)

    recommendations = [
        {
            "recommendation_id": "rec-1",
            "symbol": "NIFTY50",
            "strategy_name": "ema_crossover",
            "recommended_entry": 24500.0,
            "recommended_at": rec_time,
        }
    ]
    reconciled = asyncio.run(ingester.ingest(recommendations))
    assert len(reconciled) == 1
    assert reconciled[0]["slippage"] == 10.0
    assert reconciled[0]["actual_pnl"] == 1000.0
    assert reconciled[0]["latency_seconds"] == 45.0

    stored = asyncio.run(core.list_recommendation_feedback())
    assert len(stored) == 1
    assert stored[0]["recommendation_id"] == "rec-1"


def test_performance_tracker_metrics_and_confidence_scoring(tmp_path: Path) -> None:
    core = SharedResearchCore(HealthMonitor(), db_path=tmp_path / "lvhub.db")
    tracker = PerformanceTracker(core, high_slippage_bps=25.0)
    now = datetime.now(UTC)

    rows = [
        {
            "recommendation_id": "r1",
            "symbol": "RELIANCE",
            "strategy_name": "ema_crossover",
            "actual_pnl": 500.0,
            "slippage": 2.0,
            "slippage_bps": 10.0,
            "latency_seconds": 12.0,
            "status": "executed",
            "executed_at": (now - timedelta(days=2)).isoformat(),
        },
        {
            "recommendation_id": "r2",
            "symbol": "RELIANCE",
            "strategy_name": "ema_crossover",
            "actual_pnl": 300.0,
            "slippage": 1.0,
            "slippage_bps": 8.0,
            "latency_seconds": 8.0,
            "status": "executed",
            "executed_at": (now - timedelta(days=5)).isoformat(),
        },
        {
            "recommendation_id": "r3",
            "symbol": "TCS",
            "strategy_name": "donchian",
            "actual_pnl": -250.0,
            "slippage": 15.0,
            "slippage_bps": 40.0,
            "latency_seconds": 20.0,
            "status": "executed",
            "executed_at": (now - timedelta(days=40)).isoformat(),
        },
    ]

    metrics = tracker.compute_metrics(rows, total_recommendations=4, now=now)
    assert metrics["recommendations_made"] == 4
    assert metrics["recommendations_executed"] == 3
    assert metrics["hit_rate"] == round(2 / 3, 4)
    assert metrics["rolling_30d_hit_rate"] == 1.0
    assert metrics["rolling_30d_count"] == 2
    assert metrics["lvhub_attributed_pnl"] == 550.0
    assert metrics["high_slippage_symbols"] == ["TCS"]

    confs = asyncio.run(tracker.update_strategy_confidences(rows))
    assert confs["ema_crossover"]["confidence"] > 0.70
    assert confs["donchian"]["confidence"] < 0.70

    persisted_confs = asyncio.run(core.list_strategy_confidence())
    assert len(persisted_confs) == 2

    comp = {"rankings": [{"strategy_name": "ema_crossover"}, {"strategy_name": "donchian"}]}
    StrategyTestingAgent.apply_feedback_confidences(comp, confs)
    assert comp["rankings"][0]["feedback_confidence"] == confs["ema_crossover"]["confidence"]
    assert comp["rankings"][1]["feedback_confidence"] == confs["donchian"]["confidence"]


def test_end_to_end_feedback_cycle_and_report_section(tmp_path: Path) -> None:
    core = SharedResearchCore(HealthMonitor(), db_path=tmp_path / "lvhub.db")
    ingester = FeedbackIngester(core)
    tracker = PerformanceTracker(core)

    recommendations = [
        {
            "recommendation_id": "rec-a",
            "symbol": "INFY",
            "strategy_name": "atr_trailing",
            "recommended_entry": 1800.0,
        },
        {
            "recommendation_id": "rec-b",
            "symbol": "HDFCBANK",
            "strategy_name": "atr_trailing",
            "recommended_entry": 1700.0,
        },
    ]
    executed_trades = [
        {
            "recommendation_id": "rec-a",
            "symbol": "INFY",
            "entry_price": 1802.0,
            "exit_price": 1840.0,
            "actual_pnl": 380.0,
        },
        {
            "recommendation_id": "rec-b",
            "symbol": "HDFCBANK",
            "entry_price": 1701.0,
            "exit_price": 1720.0,
            "actual_pnl": 190.0,
        },
    ]

    reconciled = asyncio.run(ingester.ingest(recommendations, executed_trades=executed_trades))
    metrics = tracker.compute_metrics(reconciled, total_recommendations=len(recommendations))
    confs = asyncio.run(tracker.update_strategy_confidences(reconciled))

    report_path = generate_daily_report(
        symbol="NIFTY50",
        output_dir=tmp_path / "reports",
        report_date="2026-12-16",
        execution_feedback={"metrics": metrics, "strategy_confidences": confs},
    )
    text = report_path.read_text(encoding="utf-8")
    assert "## 6. Execution Feedback" in text
    assert "2 / 2" in text
    assert "570.00" in text
    assert "atr_trailing" in text
