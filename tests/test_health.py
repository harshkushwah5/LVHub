"""Tests for get_system_health and UptimeMonitor transitions."""

from __future__ import annotations

import asyncio
from datetime import UTC, datetime, timedelta
from pathlib import Path

from src.core.circuit_breaker import CircuitBreakerRegistry
from src.core.config import Settings
from src.integrations.telegram_client import TelegramBotClient
from src.monitoring.health import get_system_health
from src.monitoring.metrics import MetricsCollector
from src.monitoring.uptime import UptimeMonitor


def test_system_health_healthy_degraded_and_unhealthy(tmp_path: Path) -> None:
    cfg = Settings(
        data_dir=tmp_path / "data",
        lvhub_db_path=tmp_path / "lvhub.db",
    )
    reg = CircuitBreakerRegistry()
    metrics = MetricsCollector(db_path=tmp_path / "metrics.db")
    now = datetime.now(UTC)

    # All healthy
    h1 = get_system_health(settings=cfg, metrics=metrics, registry=reg, now=now)
    assert h1["overall_status"] == "HEALTHY"
    assert h1["components"]["database"]["status"] == "HEALTHY"

    # 1 component OPEN -> overall DEGRADED
    for _ in range(5):
        reg.get("angel").record_failure("timeout")
    h2 = get_system_health(settings=cfg, metrics=metrics, registry=reg, now=now)
    assert h2["components"]["angel_api"]["status"] == "UNHEALTHY"
    assert h2["overall_status"] == "DEGRADED"

    # 2nd component stale (> 1h last success) -> overall UNHEALTHY
    stale_times = {"tavily": now - timedelta(hours=2)}
    h3 = get_system_health(
        settings=cfg,
        metrics=metrics,
        registry=reg,
        now=now,
        last_success_times=stale_times,
    )
    assert h3["components"]["tavily_api"]["status"] == "UNHEALTHY"
    assert h3["overall_status"] == "UNHEALTHY"


def test_uptime_monitor_alerts_on_degradation_and_recovery(tmp_path: Path) -> None:
    sent_alerts: list[str] = []

    class _MockBot:
        async def send_message(self, chat_id: str, text: str, parse_mode: str | None = None):
            sent_alerts.append(text)

    tg = TelegramBotClient(bot_token="123:abc", chat_id="999", bot=_MockBot())
    uptime = UptimeMonitor(log_path=tmp_path / "uptime.log", telegram_client=tg)

    asyncio.run(
        uptime.check_once(
            {"overall_status": "HEALTHY", "uptime_seconds": 10.0, "checked_at": "2026-12-15T10:00:00Z"}
        )
    )
    asyncio.run(
        uptime.check_once(
            {"overall_status": "UNHEALTHY", "uptime_seconds": 20.0, "checked_at": "2026-12-15T10:15:00Z"}
        )
    )
    asyncio.run(
        uptime.check_once(
            {"overall_status": "HEALTHY", "uptime_seconds": 30.0, "checked_at": "2026-12-15T10:30:00Z"}
        )
    )

    assert len(sent_alerts) == 2
    assert "degraded" in sent_alerts[0].lower()
    assert "recovered" in sent_alerts[1].lower()
    assert uptime.uptime_percentage_30d() == round((2 / 3) * 100.0, 2)
