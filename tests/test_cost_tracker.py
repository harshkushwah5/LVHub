"""Tests for MonitoringCostTracker INR calculations, alert thresholds, and /api/costs."""

from __future__ import annotations

from pathlib import Path

from fastapi.testclient import TestClient

from src.api.app import create_app
from src.config import Settings
from src.messaging.event_bus import InMemoryEventBus
from src.monitoring.cost_tracker import MonitoringCostTracker


def test_cost_tracker_accuracy_and_thresholds(tmp_path: Path) -> None:
    store = tmp_path / "metrics" / "api_costs.json"
    tracker = MonitoringCostTracker(store_path=store, daily_alert_inr=50.0, monthly_alert_inr=500.0)

    # 1M input ($0.15) + 1M output ($0.60) = $0.75 * 84 = ₹63.00 -> triggers daily > ₹50 alert
    tracker.record_openai(input_tokens=1_000_000, output_tokens=1_000_000, target_date="2026-12-15")
    tracker.record_tavily(searches=25, target_date="2026-12-15")
    tracker.record_angel(calls=10, target_date="2026-12-15")

    summary = tracker.summary(target_date="2026-12-15")
    assert summary["daily"]["cost_inr"] == 63.0
    assert summary["daily"]["daily_alert"] is True
    assert summary["monthly"]["tavily_free_remaining"] == 975
    assert summary["daily"]["angel_rate_limit_headroom_per_min"] == 50
    assert any("Daily cost" in a for a in summary["alerts"])


def test_api_costs_and_monitoring_summary_endpoints(tmp_path: Path) -> None:
    cfg = Settings(
        app_env="development",
        data_dir=tmp_path / "data",
        lvhub_db_path=tmp_path / "lvhub.db",
    )
    app = create_app(settings=cfg, event_bus=InMemoryEventBus())
    client = TestClient(app)

    c_resp = client.get("/api/costs")
    assert c_resp.status_code == 200
    assert "daily" in c_resp.json()
    assert "monthly" in c_resp.json()

    m_resp = client.get("/api/monitoring/summary")
    assert m_resp.status_code == 200
    data = m_resp.json()
    assert "health" in data
    assert "api_calls_24h" in data
    assert "error_rate_7d" in data
    assert "uptime_30d_pct" in data
