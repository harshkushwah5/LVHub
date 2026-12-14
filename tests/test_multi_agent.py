"""Tests for Blueprint v2: direct 6-agent orchestration, Release Gate, checkpoints, immutable audit, and feedback loop."""

from __future__ import annotations

import asyncio
from datetime import datetime, timedelta, timezone

import pytest
from fastapi.testclient import TestClient

from src.agents.release_gate import ReleaseGate
from src.agents.research_manager import ALL_AGENT_KEYS, ResearchManager
from src.analytics.strategy_tester import run_strategy_backtest
from src.api.app import create_app
from src.config import Settings
from src.core.shared_core import SharedResearchCore
from src.data_ingestion.market_loader import generate_synthetic_ohlcv, generate_synthetic_trades
from src.messaging.event_bus import InMemoryEventBus
from src.monitoring.audit_analyzer import LogAuditAnalyzer
from src.monitoring.health_monitor import HealthMonitor
from src.schemas.contracts import ActionRecommendation, NewsItem
from src.schemas.multi_agent import (
    AgentHealthStatus,
    ApprovalStatus,
    AuditLogEntry,
    BacktestRequest,
    ExecutionFeedbackRecord,
    ReleaseDecisionRequest,
    ResearchTaskRequest,
    TaskCheckpointState,
)


def _fresh_bars(n_bars: int = 80, drift: float = 0.004, seed: int = 12):
    bars = generate_synthetic_ohlcv(n_bars=n_bars, drift=drift, volatility=0.01, seed=seed)
    now = datetime.now(timezone.utc)
    # Anchor the latest bar within the last 60 seconds so < 5 min freshness passes
    offset = now - bars[-1].timestamp
    for bar in bars:
        bar.timestamp = bar.timestamp + offset - timedelta(seconds=30)
    return bars


def test_strategy_backtester_runs_and_reports_metrics() -> None:
    bars = _fresh_bars(n_bars=120, drift=0.003, seed=42)
    result = run_strategy_backtest(
        BacktestRequest(
            symbol="BTCUSDT",
            timeframe="1h",
            bars=bars,
            fast_span=8,
            slow_span=21,
        )
    )
    assert result.total_bars == 120
    assert result.total_trades >= 1
    assert 0.0 <= result.win_rate <= 1.0
    assert 0.0 <= result.max_drawdown_pct <= 1.0


def test_health_monitor_freshness_and_missing_data_alerts() -> None:
    monitor = HealthMonitor(max_data_age_seconds=300)
    now = datetime(2026, 12, 14, 12, 0, tzinfo=timezone.utc)

    bars = generate_synthetic_ohlcv(n_bars=5)
    bars[-1].timestamp = now - timedelta(seconds=120)
    fresh_reports = monitor.evaluate_data_freshness(bars=bars, reference_time=now)
    assert fresh_reports[0].is_fresh is True
    assert monitor.snapshot().overall_status == AgentHealthStatus.HEALTHY

    bars[-1].timestamp = now - timedelta(seconds=600)
    stale_reports = monitor.evaluate_data_freshness(bars=bars, reference_time=now)
    assert stale_reports[0].is_fresh is False
    snap = monitor.snapshot()
    assert snap.overall_status == AgentHealthStatus.DEGRADED
    assert any("stale" in a.message.lower() for a in snap.alerts)

    missing_reports = monitor.evaluate_data_freshness(bars=[], reference_time=now)
    assert missing_reports[0].missing_data_detected is True


def test_immutable_append_only_audit_analyzer() -> None:
    analyzer = LogAuditAnalyzer(slow_threshold_ms=500.0)
    entry1 = AuditLogEntry(
        correlation_id="c1",
        actor="MarketTrendAgent",
        action="analyze_market_trend",
        data_sources_used=("shared_core.market_ohlcv",),
        decision_summary="bullish",
        duration_ms=45.0,
        success=True,
    )
    entry2 = AuditLogEntry(
        correlation_id="c1",
        actor="NewsSentimentAgent",
        action="analyze_news_and_social_sentiment",
        data_sources_used=("shared_core.tavily_news",),
        decision_summary="timeout",
        duration_ms=1200.0,
        success=False,
    )
    analyzer.record(entry1)
    analyzer.record(entry2)

    recent = analyzer.recent_entries()
    assert isinstance(recent, tuple)
    assert len(recent) == 2

    with pytest.raises(Exception):
        entry1.decision_summary = "tampered"  # type: ignore[misc]

    insight = analyzer.analyze()
    assert insight.total_events == 2
    assert insight.success_rate == 0.5
    assert insight.data_usage_counts["shared_core.market_ohlcv"] == 1
    assert len(insight.anomalies) == 2


def test_research_manager_direct_agents_release_gate_and_checkpoint_resume() -> None:
    monitor = HealthMonitor(max_data_age_seconds=300)
    audit = LogAuditAnalyzer()
    shared_core = SharedResearchCore(health_monitor=monitor)
    bus = InMemoryEventBus()
    gate = ReleaseGate(event_bus=bus, health_monitor=monitor)
    manager = ResearchManager(monitor, audit, shared_core, gate, bus)

    bars = _fresh_bars(n_bars=80, drift=0.004, seed=12)
    trades = generate_synthetic_trades(n_trades=15)
    news = [
        NewsItem(
            source="wire",
            title="Bullish institutional inflows boost BTC rally",
            published_at=datetime.now(timezone.utc),
            author_credibility=0.9,
        )
    ]

    summary = asyncio.run(
        manager.run_research_cycle(
            ResearchTaskRequest(
                symbol="BTCUSDT",
                timeframe="1h",
                bars=bars,
                trades=trades,
                news_items=news,
                social_posts=[{"platform": "x", "text": "Strong breakout!", "verified": True, "followers": 10000}],
            )
        )
    )
    assert set(summary.agent_reports.keys()) == set(ALL_AGENT_KEYS)
    assert summary.data_quality.passed is True
    assert summary.release_gate.human_approval_status == ApprovalStatus.PENDING_APPROVAL
    assert summary.release_gate.executable_by_lvtrade is False
    assert gate.list_approved_for_lvtrade() == []

    # Human approves via Release Gate -> now deliverable to LVTrade
    approved = asyncio.run(
        gate.review(
            summary.release_gate.release_id,
            ReleaseDecisionRequest(decision="approve", reviewer="harsh", comment="Looks solid"),
        )
    )
    assert approved.executable_by_lvtrade is True
    assert len(gate.list_approved_for_lvtrade()) == 1

    # Verify checkpoint resume runs only pending agents
    partial_task = ResearchTaskRequest(symbol="BTCUSDT", timeframe="1h", bars=bars)
    partial_cp = TaskCheckpointState(
        task_id="cp-test-1",
        correlation_id="corr-cp-1",
        symbol="BTCUSDT",
        status="failed",
        completed_agents={"market_trend": summary.agent_reports["market_trend"]},
        pending_agents=[k for k in ALL_AGENT_KEYS if k != "market_trend"],
        task_request=partial_task,
        last_error="simulated interruption",
    )
    manager.save_checkpoint(partial_cp)
    resumed = asyncio.run(manager.resume_task("cp-test-1"))
    assert resumed.task_id == "cp-test-1"
    assert manager.get_checkpoint("cp-test-1").status == "completed"  # type: ignore[union-attr]


def test_release_gate_blocks_stale_data_and_closes_feedback_loop_api() -> None:
    app = create_app(settings=Settings(app_env="development"), event_bus=InMemoryEventBus())
    client = TestClient(app)

    # 1) Stale bars (> 5 min old) must fail Gate 1 and drop to research-only
    stale_bars = generate_synthetic_ohlcv(n_bars=70, drift=0.003)
    stale_serialized = [b.model_dump(mode="json") for b in stale_bars]
    stale_resp = client.post(
        "/api/v1/research/orchestrate",
        json={"symbol": "BTCUSDT", "timeframe": "1h", "bars": stale_serialized},
    )
    assert stale_resp.status_code == 200
    stale_payload = stale_resp.json()["payload"]
    assert stale_payload["data_quality"]["passed"] is False
    assert stale_payload["release_gate"]["human_approval_status"] == "blocked_data_quality"
    assert stale_payload["release_gate"]["research_only_fallback"] is True

    # Attempting human approval on a Gate-1-blocked record must fail (409)
    blocked_id = stale_payload["release_gate"]["release_id"]
    conflict_resp = client.post(
        f"/api/v1/portal/approvals/{blocked_id}",
        json={"decision": "approve", "reviewer": "harsh"},
    )
    assert conflict_resp.status_code == 409

    # 2) Post execution feedback from external LVTrade into SharedResearchCore
    fb_resp = client.post(
        "/api/v1/lvtrade/feedback",
        json={
            "symbol": "BTCUSDT",
            "order_status": "filled",
            "requested_qty": 1.0,
            "filled_qty": 1.0,
            "expected_price": 60000.0,
            "executed_price": 60240.0,
            "slippage_bps": 40.0,
            "realized_pnl": 125.0,
        },
    )
    assert fb_resp.status_code == 200
    assert fb_resp.json()["avg_slippage_bps"] == 40.0

    # 3) Fresh bars pass Gate 1, capture elevated slippage feedback warning, and approve in Portal
    fresh_serialized = [b.model_dump(mode="json") for b in _fresh_bars(n_bars=70, drift=0.003)]
    fresh_resp = client.post(
        "/api/v1/research/orchestrate",
        json={"symbol": "BTCUSDT", "timeframe": "1h", "bars": fresh_serialized},
    )
    assert fresh_resp.status_code == 200
    fresh_payload = fresh_resp.json()["payload"]
    assert fresh_payload["data_quality"]["passed"] is True
    assert fresh_payload["data_quality"]["feedback_connected"] is True
    assert any("slippage" in r.lower() for r in fresh_payload["risks"])

    release_id = fresh_payload["release_gate"]["release_id"]
    approve_resp = client.post(
        f"/api/v1/portal/approvals/{release_id}",
        json={"decision": "approve", "reviewer": "harsh", "comment": "Approved for LVTrade"},
    )
    assert approve_resp.status_code == 200
    assert approve_resp.json()["executable_by_lvtrade"] is True

    lv_recs = client.get("/api/v1/lvtrade/recommendations")
    assert lv_recs.status_code == 200
    assert len(lv_recs.json()) == 1
    assert lv_recs.json()[0]["release_id"] == release_id

    audit_entries = client.get("/api/v1/portal/audit/entries")
    assert audit_entries.status_code == 200
    assert len(audit_entries.json()) >= 14
