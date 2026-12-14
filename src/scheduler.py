"""Scheduled daily runner executing LVHub research cycle at 4:00 PM IST."""

from __future__ import annotations

import asyncio
from datetime import datetime, timedelta
from zoneinfo import ZoneInfo

from src.cli import run_all_cmd
from src.core.config import Settings, get_settings
from src.core.logging import configure_logging, get_logger

IST = ZoneInfo("Asia/Kolkata")
logger = get_logger("lvhub.scheduler")


def seconds_until_next_run(
    hour: int = 16,
    minute: int = 0,
    now: datetime | None = None,
) -> float:
    """Compute seconds until the next scheduled run at HH:MM IST."""
    current = now.astimezone(IST) if now is not None else datetime.now(IST)
    target = current.replace(hour=hour, minute=minute, second=0, microsecond=0)
    if target <= current:
        target = target + timedelta(days=1)
    return max(0.0, (target - current).total_seconds())


async def run_daily_job(cfg: Settings | None = None) -> None:
    """Execute one scheduled research cycle and log outcome or failure alert."""
    resolved = cfg or get_settings()
    try:
        result = await run_all_cmd(resolved)
        logger.info("Scheduled research cycle completed: %s", result)
    except Exception as exc:  # noqa: BLE001
        logger.error("ALERT: Scheduled research cycle failed: %s", exc, exc_info=True)


async def start_scheduler_loop(
    hour: int = 16,
    minute: int = 0,
    cfg: Settings | None = None,
    max_runs: int | None = None,
) -> None:
    """Run the daily 4:00 PM IST scheduler loop (APScheduler if installed, else asyncio)."""
    resolved = cfg or get_settings()
    configure_logging(level=resolved.log_level, json_format=True, log_file="data/lvhub_scheduler.log")

    runs = 0
    while max_runs is None or runs < max_runs:
        delay = seconds_until_next_run(hour=hour, minute=minute)
        logger.info("Next scheduled LVHub research run in %.1f seconds (16:00 IST).", delay)
        await asyncio.sleep(delay)
        await run_daily_job(resolved)
        runs += 1


if __name__ == "__main__":
    asyncio.run(start_scheduler_loop())
