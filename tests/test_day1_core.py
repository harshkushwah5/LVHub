"""Day 1 unit tests for config, async SQLite core, BaseAgent, Historical/Strategy agents, OpenAI, and ReleaseGate."""

from __future__ import annotations

import asyncio
import json
import sqlite3
from datetime import UTC, datetime
from pathlib import Path
from types import SimpleNamespace

import pytest

from src.agents.base import BaseAgent
from src.agents.leaf_agents import (
    HistoricalDataAgent,
    MarketTrendAgent,
    StrategyTestingAgent,
)
from src.agents.release_gate import ReleaseGate
from src.config import Settings
from src.core.shared_core import SharedResearchCore
from src.data_ingestion.market_loader import generate_synthetic_ohlcv
from src.data_ingestion.openai_summarizer import (
    OpenAINotConfiguredError,
    OpenAISummarizer,
)
from src.messaging.event_bus import InMemoryEventBus
from src.monitoring.audit_analyzer import LogAuditAnalyzer
from src.monitoring.health_monitor import HealthMonitor
from src.schemas.contracts import ActionRecommendation, NewsItem
from src.schemas.multi_agent import (
    ApprovalStatus,
    ResearchTaskRequest,
    SharedCoreQualityStatus,
    TestedRecommendation,
)


def test_settings_yaml_dotenv_and_env_precedence(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    yaml_file = tmp_path / "settings.yaml"
    yaml_file.write_text(
        "app_name: yaml-app\napi_port: 9001\nmin_sample_size: 35\n",
        encoding="utf-8",
    )
    dotenv_file = tmp_path / ".env"
    dotenv_file.write_text(
        "API_PORT=9002\nOPENAI_MODEL=gpt-4o\n",
        encoding="utf-8",
    )
    monkeypatch.setenv("OPENAI_MODEL", "gpt-4.1-mini")

    cfg = Settings.from_env(yaml_path=yaml_file, dotenv_path=dotenv_file)
    assert cfg.app_name == "yaml-app"
    assert cfg.api_port == 9002
    assert cfg.min_sample_size == 35
    assert cfg.openai_model == "gpt-4.1-mini"


def test_shared_core_async_sqlite_persistence(tmp_path: Path) -> None:
    db_path = tmp_path / "lvhub_test.db"
    monitor = HealthMonitor()
    core = SharedResearchCore(health_monitor=monitor, db_path=db_path)

    async def _run() -> None:
        await core.initialize_db()
        row_id = await core.save_research_result(
            task_id="t-1",
            correlation_id="c-1",
            symbol="BTCUSDT",
            result_type="trend",
            payload={"direction": "bullish"},
        )
        assert row_id >= 1
        rows = await core.list_research_results(symbol="BTCUSDT")
        assert len(rows) == 1
        assert rows[0]["payload"]["direction"] == "bullish"

    asyncio.run(_run())
    assert db_path.is_file()


def test_base_agent_health_and_status() -> None:
    monitor = HealthMonitor()
    audit = LogAuditAnalyzer()
    agent = MarketTrendAgent(monitor, audit)
    assert isinstance(agent, BaseAgent)
    initial = agent.get_status()
    assert initial["name"] == "MarketTrendAgent"
    assert initial["status"] == "healthy"

    bars = generate_synthetic_ohlcv(n_bars=40, drift=0.002, seed=7)
    asyncio.run(agent.run(ResearchTaskRequest(symbol="BTCUSDT", bars=bars), "corr-base"))
    after = agent.health_check()
    assert after.name == "MarketTrendAgent"
    assert after.latency_ms >= 0.0


def test_historical_data_agent_reads_lvtrade_db_readonly_and_stores_stats(tmp_path: Path) -> None:
    lvtrade_db = tmp_path / "lvtrade_trades.db"
    with sqlite3.connect(lvtrade_db) as conn:
        conn.execute("CREATE TABLE trades (id INTEGER PRIMARY KEY, symbol TEXT, strategy_id TEXT, pnl REAL)")
        conn.executemany(
            "INSERT INTO trades (symbol, strategy_id, pnl) VALUES (?, ?, ?)",
            [
                ("RELIANCE", "ema_cross", 150.0),
                ("RELIANCE", "ema_cross", -50.0),
                ("TCS", "vwap_reversion", 200.0),
                ("INFY", "vwap_reversion", 100.0),
            ],
        )

    lvhub_db = tmp_path / "lvhub.db"
    monitor = HealthMonitor()
    audit = LogAuditAnalyzer()
    core = SharedResearchCore(health_monitor=monitor, db_path=lvhub_db)
    agent = HistoricalDataAgent(monitor, audit, core, lvtrade_db_path=lvtrade_db)

    stats = asyncio.run(agent.ingest_lvtrade_history())
    assert stats["total_trades"] == 4
    assert stats["win_rate"] == 0.75
    assert stats["avg_pnl"] == 100.0
    assert stats["best_trade_pnl"] == 200.0
    assert stats["worst_trade_pnl"] == -50.0
    assert stats["by_strategy"]["ema_cross"]["win_rate"] == 0.5
    assert stats["by_strategy"]["vwap_reversion"]["win_rate"] == 1.0

    with sqlite3.connect(lvhub_db) as conn:
        count = conn.execute("SELECT COUNT(*) FROM historical_trade_stats").fetchone()[0]
    assert count == 3  # "all" + 2 strategies


def test_strategy_testing_agent_compare_and_load_lvtrade_results(tmp_path: Path) -> None:
    lvhub_db = tmp_path / "lvhub_bt.db"
    monitor = HealthMonitor()
    audit = LogAuditAnalyzer()
    core = SharedResearchCore(health_monitor=monitor, db_path=lvhub_db)
    agent = StrategyTestingAgent(monitor, audit, shared_core=core)

    bars = generate_synthetic_ohlcv(n_bars=90, drift=0.003, seed=21)
    comparison = asyncio.run(
        agent.compare_strategies(
            symbol="BTCUSDT",
            timeframe="1h",
            bars=bars,
            param_grid=[(5, 13), (8, 21)],
        )
    )
    assert comparison["strategies_tested"] == 2
    assert len(comparison["rankings"]) == 2
    persisted = asyncio.run(core.list_backtest_results(symbol="BTCUSDT"))
    assert len(persisted) == 2

    json_file = tmp_path / "lvtrade_backtest.json"
    json_file.write_text(
        json.dumps([{"strategy": "shark_v1", "trades": 30, "win_rate": 0.6, "sharpe": 1.45}]),
        encoding="utf-8",
    )
    loaded = agent.load_lvtrade_backtest_results(json_file)
    assert len(loaded) == 1
    assert loaded[0]["strategy_name"] == "shark_v1"
    assert loaded[0]["annualized_sharpe"] == 1.45


def test_openai_summarizer_unconfigured_and_mocked() -> None:
    unconfigured = OpenAISummarizer(api_key="")
    with pytest.raises(OpenAINotConfiguredError):
        asyncio.run(unconfigured.summarize_research("BTCUSDT", ["Trend bullish"], []))

    class _MockCompletions:
        async def create(self, **kwargs):
            return SimpleNamespace(
                choices=[
                    SimpleNamespace(message=SimpleNamespace(content="- BTC rally driven by ETF inflows."))
                ]
            )

    mock_client = SimpleNamespace(chat=SimpleNamespace(completions=_MockCompletions()))
    summarizer = OpenAISummarizer(api_key="sk-test", client=mock_client)
    news = [
        NewsItem(
            source="coindesk.com",
            title="BTC ETF inflows surge",
            body="Institutional inflows reached record highs.",
            published_at=datetime.now(UTC),
        )
    ]
    summary = asyncio.run(summarizer.summarize_news("BTCUSDT", news))
    assert "ETF inflows" in summary


def test_release_gate_statistical_rules_and_cli_prompt() -> None:
    bus = InMemoryEventBus()
    monitor = HealthMonitor()
    gate = ReleaseGate(event_bus=bus, health_monitor=monitor, min_sample_size=20, max_p_value=0.05)

    rec = TestedRecommendation(
        symbol="BTCUSDT",
        action=ActionRecommendation.BUY,
        strategy_name="ema_8_21_rsi",
        confidence=0.82,
        recommended_position_fraction=0.10,
        stop_loss_pct=0.03,
        backtest_passed=True,
    )
    ok_quality = SharedCoreQualityStatus(
        freshness_ok=True,
        completeness_ok=True,
        source_health_ok=True,
        feedback_connected=True,
        passed=True,
    )

    # Small sample size must block at Gate 1
    blocked = gate.submit(rec, ok_quality, sample_size=8, win_rate=0.75)
    assert blocked.data_quality_passed is False
    assert blocked.human_approval_status == ApprovalStatus.BLOCKED_DATA_QUALITY
    assert any("sample size" in r.lower() for r in blocked.data_quality_reasons)

    # Statistically significant sample (30 trades, 80% win rate -> p < 0.001) passes Gate 1
    pending = gate.submit(rec, ok_quality, sample_size=30, win_rate=0.80)
    assert pending.data_quality_passed is True
    assert pending.human_approval_status == ApprovalStatus.PENDING_APPROVAL

    # CLI prompt approval
    approved = asyncio.run(
        gate.prompt_cli_approval(
            pending.release_id,
            reviewer="harsh",
            input_fn=lambda _: "approve",
        )
    )
    assert approved.human_approval_status == ApprovalStatus.APPROVED
    assert approved.executable_by_lvtrade is True


def test_shared_core_postgres_mode_mocked(monkeypatch: pytest.MonkeyPatch) -> None:
    executed_queries: list[str] = []

    class _FakeConn:
        async def execute(self, query: str, *args):
            executed_queries.append(query.strip().split()[0].upper())
            return "OK"

        async def fetchval(self, query: str, *args):
            executed_queries.append("INSERT_RETURNING")
            return 42

        async def fetch(self, query: str, *args):
            return [
                {
                    "id": 42,
                    "task_id": "t-pg",
                    "correlation_id": "c-pg",
                    "symbol": "BTCUSDT",
                    "result_type": "trend",
                    "payload_json": json.dumps({"direction": "bullish"}),
                    "created_at": "2026-12-15T00:00:00+00:00",
                }
            ]

        async def close(self) -> None:
            return None

    async def _fake_connect(**kwargs):
        assert kwargs["host"] == "localhost"
        assert kwargs["port"] == 5432
        assert kwargs["database"] == "lvhub"
        return _FakeConn()

    monkeypatch.setattr("src.core.shared_core.asyncpg.connect", _fake_connect)

    core = SharedResearchCore(
        health_monitor=HealthMonitor(),
        database_url="postgresql://postgres:secret@localhost:5432/lvhub",
    )
    assert core.uses_postgres is True
    assert core.has_persistence is True

    async def _run() -> None:
        await core.initialize_db()
        row_id = await core.save_research_result("t-pg", "c-pg", "BTCUSDT", "trend", {"direction": "bullish"})
        assert row_id == 42
        rows = await core.list_research_results(symbol="BTCUSDT")
        assert len(rows) == 1
        assert rows[0]["payload"]["direction"] == "bullish"

    asyncio.run(_run())
    assert "CREATE" in executed_queries
    assert "INSERT_RETURNING" in executed_queries
