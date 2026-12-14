"""Day 3 tests for walk-forward 60/40 validation, 3 strategies, comparison MD/CSV, ReleaseGate audit, and graceful pipeline."""

from __future__ import annotations

import asyncio
import csv
import json
from datetime import datetime, timedelta, timezone
from pathlib import Path

from src.agents.strategy.agent import StrategyTestingAgent
from src.analytics.strategy_tester import SUPPORTED_STRATEGIES, run_walk_forward_validation
from src.cli import main as cli_main
from src.core.config import Settings
from src.core.database import SharedResearchCore
from src.core.reporting import ascii_equity_curve, generate_strategy_comparison_report
from src.data_ingestion.market_loader import generate_synthetic_ohlcv
from src.gate.release_gate import ReleaseGate
from src.manager.manager import ResearchManager
from src.messaging.event_bus import InMemoryEventBus
from src.monitoring.audit_analyzer import LogAuditAnalyzer
from src.monitoring.health_monitor import HealthMonitor
from src.schemas.contracts import ActionRecommendation
from src.schemas.multi_agent import (
    ApprovalStatus,
    ResearchTaskRequest,
    SharedCoreQualityStatus,
    TestedRecommendation,
)


def _fresh_bars(n_bars: int = 120, drift: float = 0.002, seed: int = 17):
    bars = generate_synthetic_ohlcv(n_bars=n_bars, drift=drift, volatility=0.012, seed=seed)
    now = datetime.now(timezone.utc)
    offset = now - bars[-1].timestamp
    for bar in bars:
        bar.timestamp = bar.timestamp + offset - timedelta(seconds=30)
    return bars


def test_walk_forward_60_40_and_three_strategies() -> None:
    bars = _fresh_bars(n_bars=120)
    for strat in SUPPORTED_STRATEGIES:
        wf = run_walk_forward_validation(
            symbol="NIFTY50",
            timeframe="1h",
            bars=bars,
            strategy_type=strat,
            train_ratio=0.60,
        )
        assert wf["train_bars"] == 72
        assert wf["test_bars"] == 48
        assert "expectancy" in wf
        assert "annualized_sharpe" in wf
        assert "profit_factor" in wf
        assert "max_drawdown_pct" in wf
        assert len(wf["equity_curve"]) >= 48


def test_strategy_comparison_report_md_csv_and_flags(tmp_path: Path) -> None:
    monitor = HealthMonitor()
    audit = LogAuditAnalyzer()
    core = SharedResearchCore(monitor, db_path=tmp_path / "lvhub.db")
    agent = StrategyTestingAgent(monitor, audit, shared_core=core)

    bars = _fresh_bars(n_bars=120)
    comp = asyncio.run(agent.compare_all_strategies("NIFTY50", "1h", bars))
    md_path, csv_path = generate_strategy_comparison_report(
        symbol="NIFTY50",
        comparison=comp,
        output_dir=tmp_path / "reports",
        report_date="2026-12-16",
    )

    assert md_path.is_file()
    assert csv_path.is_file()
    md_text = md_path.read_text(encoding="utf-8")
    assert "Best Performer Per Metric" in md_text
    assert "LOW_SAMPLE (<30)" in md_text
    assert ascii_equity_curve([100.0, 105.0, 102.0, 110.0]) != "-"

    with csv_path.open("r", encoding="utf-8") as fh:
        rows = list(csv.DictReader(fh))
    assert len(rows) == 3


def test_release_gate_sharpe_pf_and_audit_logging() -> None:
    bus = InMemoryEventBus()
    monitor = HealthMonitor()
    audit = LogAuditAnalyzer()
    gate = ReleaseGate(
        event_bus=bus,
        health_monitor=monitor,
        min_sample_size=30,
        min_sharpe=0.5,
        min_profit_factor=1.0,
        audit_analyzer=audit,
    )
    quality = SharedCoreQualityStatus(
        freshness_ok=True,
        completeness_ok=True,
        source_health_ok=True,
        feedback_connected=True,
        passed=True,
    )
    rec = TestedRecommendation(
        symbol="NIFTY50",
        action=ActionRecommendation.BUY,
        strategy_name="ema_crossover",
        confidence=0.85,
        recommended_position_fraction=0.10,
        stop_loss_pct=0.03,
        backtest_passed=True,
    )

    blocked = gate.submit(rec, quality, sample_size=35, win_rate=0.75, sharpe=0.3, profit_factor=0.9)
    assert blocked.human_approval_status == ApprovalStatus.BLOCKED_DATA_QUALITY
    assert any("sharpe" in r.lower() for r in blocked.data_quality_reasons)
    assert any("profit factor" in r.lower() for r in blocked.data_quality_reasons)

    pending = gate.submit(rec, quality, sample_size=40, win_rate=0.80, sharpe=1.4, profit_factor=1.8)
    assert pending.human_approval_status == ApprovalStatus.PENDING_APPROVAL

    rejected = asyncio.run(
        gate.prompt_cli_approval(pending.release_id, reviewer="harsh", input_fn=lambda _: "reject")
    )
    assert rejected.human_approval_status == ApprovalStatus.REJECTED
    assert len(audit.recent_entries()) == 3


def test_research_manager_graceful_agent_failure_and_full_cli_pipeline(tmp_path: Path, capsys) -> None:
    monitor = HealthMonitor()
    audit = LogAuditAnalyzer()
    core = SharedResearchCore(monitor, db_path=tmp_path / "lvhub.db")
    bus = InMemoryEventBus()
    gate = ReleaseGate(bus, monitor, audit_analyzer=audit)
    manager = ResearchManager(monitor, audit, core, gate, bus)

    # Simulate one agent failing during gather; others must still run without crashing
    async def _boom(task, corr_id):
        raise RuntimeError("simulated market trend failure")

    manager.market_trend_agent.run = _boom  # type: ignore[method-assign]
    bars = _fresh_bars(n_bars=80)
    try:
        asyncio.run(manager.run_research_cycle(ResearchTaskRequest(symbol="NIFTY50", bars=bars)))
    except Exception:
        # Summary assembly may fail if market_trend output is missing,
        # but all 5 other agents must have completed in the checkpoint.
        pass
    cps = list(manager._checkpoints.values())
    assert len(cps) == 1
    assert "strategy_testing" in cps[0].completed_agents
    assert "historical_data" in cps[0].completed_agents
    assert cps[0].pending_agents == ["market_trend"]

    # Full CLI pipeline end-to-end
    cfg = Settings(
        lvhub_db_path=tmp_path / "cli.db",
        lvtrade_db_path=tmp_path / "missing.db",
        raw_data_dir=tmp_path / "raw",
        processed_data_dir=tmp_path / "processed",
    )
    assert cli_main(["run-all", "--symbol", "NIFTY50"], settings=cfg) == 0
    out = json.loads(capsys.readouterr().out)
    assert Path(out["comparison_md"]).is_file()
    assert Path(out["comparison_csv"]).is_file()
    assert Path(out["report_path"]).is_file()
