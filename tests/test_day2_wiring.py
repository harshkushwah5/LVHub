"""Day 2 tests for drawdown/daily_summary mining, Tavily raw save, Daily Report, CLI, and Scheduler."""

from __future__ import annotations

import asyncio
import json
import sqlite3
from datetime import UTC, datetime
from pathlib import Path
from zoneinfo import ZoneInfo

import httpx

from src.agents.historical.agent import HistoricalDataAgent
from src.cli import main as cli_main
from src.cli import run_tavily_cmd
from src.core.config import Settings
from src.core.database import SharedResearchCore
from src.core.reporting import generate_daily_report
from src.integrations.tavily_client import TavilyNewsClient
from src.monitoring.audit_analyzer import LogAuditAnalyzer
from src.monitoring.health_monitor import HealthMonitor
from src.scheduler import seconds_until_next_run


def test_historical_agent_drawdown_and_daily_summary(tmp_path: Path) -> None:
    lvtrade_db = tmp_path / "trades.db"
    with sqlite3.connect(lvtrade_db) as conn:
        conn.execute("CREATE TABLE trades (id INTEGER PRIMARY KEY, mode TEXT, symbol TEXT, net_pnl REAL)")
        conn.executemany(
            "INSERT INTO trades (mode, symbol, net_pnl) VALUES (?, ?, ?)",
            [
                ("paper", "NIFTY50", 200.0),
                ("paper", "NIFTY50", -80.0),
                ("paper", "BANKNIFTY", -50.0),
                ("live", "RELIANCE", 300.0),
            ],
        )
        conn.execute(
            "CREATE TABLE daily_summary (date TEXT, mode TEXT, trades INTEGER, wins INTEGER, gross_pnl REAL, charges REAL, net_pnl REAL, report TEXT)"
        )
        conn.execute(
            "INSERT INTO daily_summary VALUES ('2026-12-15', 'paper', 3, 1, 100.0, 30.0, 70.0, 'ok')"
        )

    lvhub_db = tmp_path / "lvhub.db"
    core = SharedResearchCore(HealthMonitor(), db_path=lvhub_db)
    agent = HistoricalDataAgent(core.health_monitor, LogAuditAnalyzer(), core, lvtrade_db_path=lvtrade_db)

    stats = asyncio.run(agent.ingest_lvtrade_history())
    assert stats["total_trades"] == 4
    assert stats["max_drawdown"] == 130.0
    assert stats["max_consecutive_losses"] == 2
    assert stats["daily_summary_count"] == 1
    assert "paper" in stats["by_strategy"]
    assert "live" in stats["by_strategy"]


def test_tavily_search_and_save_raw(tmp_path: Path) -> None:
    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            json={
                "results": [
                    {
                        "url": "https://economictimes.indiatimes.com/markets/nifty",
                        "title": "NIFTY 50 holds steady above 24,500",
                        "content": "Banking and IT stocks lead gains in afternoon trade.",
                        "score": 0.91,
                        "published_date": datetime.now(UTC).isoformat(),
                    },
                    {
                        "url": "https://moneycontrol.com/news/nifty-trend",
                        "title": "FII flows turn positive ahead of expiry",
                        "content": "Institutional buying supports index futures.",
                        "score": 0.85,
                        "published_date": datetime.now(UTC).isoformat(),
                    },
                ]
            },
        )

    client = TavilyNewsClient(api_key="tvly-test", transport=httpx.MockTransport(handler))
    cfg = Settings(raw_data_dir=tmp_path / "raw")
    res = asyncio.run(run_tavily_cmd(cfg, query="NIFTY 50 market trend today", tavily_client=client))

    raw_file = Path(res["raw_file"])
    assert raw_file.is_file()
    saved = json.loads(raw_file.read_text(encoding="utf-8"))
    assert len(saved["results"]) == 2
    assert res["results"][0]["title"] == "NIFTY 50 holds steady above 24,500"


def test_generate_daily_report_markdown(tmp_path: Path) -> None:
    report_path = generate_daily_report(
        symbol="NIFTY50",
        output_dir=tmp_path / "reports",
        report_date="2026-12-16",
        tavily_news=[{"title": "NIFTY rallies", "source": "et.com", "body": "Strong breadth."}],
        historical_stats={
            "total_trades": 10,
            "win_rate": 0.6,
            "avg_pnl": 50.0,
            "total_pnl": 500.0,
            "max_drawdown": 120.0,
            "profit_factor": 1.8,
        },
        strategy_comparison={
            "best_strategy": "ema_8_21_rsi",
            "rankings": [
                {
                    "strategy_name": "ema_8_21_rsi",
                    "annualized_sharpe": 1.5,
                    "total_return_pct": 0.12,
                    "win_rate": 0.6,
                    "max_drawdown_pct": 0.08,
                    "total_trades": 12,
                    "passed_validation": True,
                }
            ],
        },
        release_gate_records=[
            {
                "human_approval_status": "pending_approval",
                "recommendation": {
                    "symbol": "NIFTY50",
                    "action": "buy",
                    "strategy_name": "ema_8_21_rsi",
                    "confidence": 0.8,
                },
            }
        ],
    )
    assert report_path.name == "2026-12-16.md"
    content = report_path.read_text(encoding="utf-8")
    assert "NIFTY rallies" in content
    assert "ema_8_21_rsi" in content
    assert "pending_approval" in content


def test_cli_commands_and_scheduler(tmp_path: Path, capsys) -> None:
    cfg = Settings(
        lvhub_db_path=tmp_path / "lvhub.db",
        lvtrade_db_path=tmp_path / "missing_trades.db",
        raw_data_dir=tmp_path / "raw",
        processed_data_dir=tmp_path / "processed",
    )

    assert cli_main(["status"], settings=cfg) == 0
    status_out = json.loads(capsys.readouterr().out)
    assert status_out["overall_status"] == "healthy"

    assert cli_main(["run-historical"], settings=cfg) == 0
    hist_out = json.loads(capsys.readouterr().out)
    assert hist_out["bars_count"] == 60

    assert cli_main(["run-strategy", "--symbol", "NIFTY50"], settings=cfg) == 0
    strat_out = json.loads(capsys.readouterr().out)
    assert strat_out["strategies_tested"] == 3

    assert cli_main(["run-all", "--symbol", "NIFTY50"], settings=cfg) == 0
    all_out = json.loads(capsys.readouterr().out)
    assert Path(all_out["report_path"]).is_file()

    ist = ZoneInfo("Asia/Kolkata")
    delay = seconds_until_next_run(hour=16, minute=0, now=datetime(2026, 12, 16, 15, 0, tzinfo=ist))
    assert abs(delay - 3600.0) < 1e-6
