"""15-minute uptime monitor with Telegram transition alerts and uptime.log."""

from __future__ import annotations

import asyncio
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

from src.core.logging import get_logger
from src.integrations.telegram_client import TelegramBotClient
from src.monitoring.health import get_system_health

logger = get_logger("lvhub.uptime")


class UptimeMonitor:
    """Checks system health every 15 minutes, logs to uptime.log, and alerts on transitions."""

    def __init__(
        self,
        log_path: str | Path = Path("data/metrics/uptime.log"),
        telegram_client: TelegramBotClient | None = None,
    ) -> None:
        self.log_path = Path(log_path)
        self.telegram_client = telegram_client
        self.previous_status: str | None = None

    def _append_log(self, health: dict[str, Any]) -> None:
        self.log_path.parent.mkdir(parents=True, exist_ok=True)
        line = (
            f"{health['checked_at']} | overall={health['overall_status']} | "
            f"uptime={health['uptime_seconds']}s\n"
        )
        with self.log_path.open("a", encoding="utf-8") as fh:
            fh.write(line)

    def uptime_percentage_30d(self) -> float:
        """Compute uptime percentage from recorded checks in uptime.log."""
        if not self.log_path.is_file():
            return 100.0
        lines = [ln for ln in self.log_path.read_text(encoding="utf-8").splitlines() if ln.strip()]
        if not lines:
            return 100.0
        healthy_or_deg = sum(1 for ln in lines if "overall=UNHEALTHY" not in ln)
        return round((healthy_or_deg / len(lines)) * 100.0, 2)

    async def check_once(self, health_override: dict[str, Any] | None = None) -> dict[str, Any]:
        """Run a single uptime check, log it, and send Telegram alert on state change."""
        health = health_override or get_system_health()
        current = str(health["overall_status"])
        self._append_log(health)

        if self.previous_status == "HEALTHY" and current in ("DEGRADED", "UNHEALTHY"):
            msg = f"LVHub health degraded: {self.previous_status} -> {current}"
            logger.warning(msg)
            if self.telegram_client is not None:
                await self.telegram_client.send_alert(
                    title="LVHub Uptime Alert",
                    body=msg,
                    level="CRITICAL" if current == "UNHEALTHY" else "WARNING",
                )
        elif self.previous_status in ("DEGRADED", "UNHEALTHY") and current == "HEALTHY":
            msg = f"LVHub health recovered: {self.previous_status} -> HEALTHY"
            logger.info(msg)
            if self.telegram_client is not None:
                await self.telegram_client.send_alert(
                    title="LVHub Recovered",
                    body=msg,
                    level="INFO",
                )

        self.previous_status = current
        return health

    async def run_loop(self, interval_seconds: float = 900.0, max_checks: int | None = None) -> None:
        """Run uptime checks every 15 minutes (900s)."""
        count = 0
        while max_checks is None or count < max_checks:
            await self.check_once()
            count += 1
            if max_checks is None or count < max_checks:
                await asyncio.sleep(interval_seconds)


def compute_uptime_summary() -> dict[str, Any]:
    """Convenience helper returning uptime % and check count."""
    mon = UptimeMonitor()
    return {"uptime_30d_pct": mon.uptime_percentage_30d(), "checked_at": datetime.now(UTC).isoformat()}
