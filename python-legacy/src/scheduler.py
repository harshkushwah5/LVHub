"""Scheduled daily runner executing LVHub research cycle at 4:00 PM IST."""

from __future__ import annotations

import asyncio
import json
import time
import traceback
from collections.abc import Awaitable, Callable
from datetime import datetime, timedelta
from datetime import time as dt_time
from pathlib import Path
from typing import Any, TypeVar
from zoneinfo import ZoneInfo

from src.agents.strategy.agent import StrategyTestingAgentV2
from src.cli import run_all_cmd
from src.core.config import Settings, get_settings
from src.core.logging import configure_logging, get_logger
from src.data_ingestion.daily_pipeline import is_nse_market_closed, run_daily_pipeline
from src.manager.manager import ResearchManagerV2

IST = ZoneInfo("Asia/Kolkata")
logger = get_logger("lvhub.scheduler")
T = TypeVar("T")

MARKET_OPEN_IST = dt_time(9, 15)
MARKET_CLOSE_IST = dt_time(15, 30)


def is_market_hours(now: datetime | None = None) -> bool:
    """Return True if current IST time is within NSE market hours (Mon-Fri, 09:15-15:30 IST)."""
    current = now.astimezone(IST) if now is not None else datetime.now(IST)
    if current.weekday() >= 5:
        return False
    t = current.time()
    return MARKET_OPEN_IST <= t <= MARKET_CLOSE_IST


def seconds_until_next_run(
    hour: int = 16,
    minute: int = 0,
    now: datetime | None = None,
) -> float:
    """Compute seconds until the next scheduled weekday run at HH:MM IST."""
    current = now.astimezone(IST) if now is not None else datetime.now(IST)
    target = current.replace(hour=hour, minute=minute, second=0, microsecond=0)
    if target <= current:
        target = target + timedelta(days=1)
    while target.weekday() >= 5:
        target = target + timedelta(days=1)
    return max(0.0, (target - current).total_seconds())


def append_error_log(
    step_name: str,
    exc: BaseException,
    error_log_path: str | Path = Path("data/processed/errors.log"),
) -> Path:
    """Append an error entry with full traceback to data/processed/errors.log."""
    path = Path(error_log_path)
    path.parent.mkdir(parents=True, exist_ok=True)
    stamp = datetime.now(IST).isoformat()
    tb = traceback.format_exc()
    entry = f"[{stamp}] STEP={step_name} ERROR={exc}\n{tb}\n{'-' * 60}\n"
    with path.open("a", encoding="utf-8") as fh:
        fh.write(entry)
    return path


async def run_with_retry(
    step_name: str,
    fn: Callable[[], Awaitable[T]],
    retry_delay_seconds: float = 300.0,
    error_log_path: str | Path = Path("data/processed/errors.log"),
) -> tuple[T | None, dict[str, Any]]:
    """Run an async step; on failure, retry once after retry_delay_seconds, else log and skip."""
    start = time.perf_counter()
    for attempt in (1, 2):
        try:
            res = await fn()
            return res, {
                "step": step_name,
                "status": "success",
                "attempts": attempt,
                "duration_ms": round((time.perf_counter() - start) * 1000.0, 2),
                "last_run": datetime.now(IST).isoformat(),
            }
        except Exception as exc:
            append_error_log(f"{step_name} (attempt {attempt})", exc, error_log_path=error_log_path)
            logger.error("Step '%s' failed on attempt %d: %s", step_name, attempt, exc)
            if attempt == 1 and retry_delay_seconds > 0:
                await asyncio.sleep(retry_delay_seconds)
            elif attempt == 2:
                return None, {
                    "step": step_name,
                    "status": "failed",
                    "attempts": attempt,
                    "error": str(exc),
                    "duration_ms": round((time.perf_counter() - start) * 1000.0, 2),
                    "last_run": datetime.now(IST).isoformat(),
                }
    return None, {"step": step_name, "status": "failed"}


def notify_telegram_placeholder(summary_text: str) -> None:
    """Placeholder for future Telegram delivery of actionable recommendations."""
    logger.info("[Telegram Placeholder] %s", summary_text)


def save_scheduler_state(
    state: dict[str, Any],
    state_path: str | Path = Path("data/processed/scheduler_state.json"),
) -> Path:
    """Persist scheduler last-run and per-agent telemetry for the CLI health dashboard."""
    path = Path(state_path)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(state, indent=2), encoding="utf-8")
    return path


async def run_daily_job(
    cfg: Settings | None = None,
    retry_delay_seconds: float = 300.0,
    now: datetime | None = None,
    state_path: str | Path | None = None,
    error_log_path: str | Path | None = None,
) -> dict[str, Any]:
    """Execute one scheduled research cycle (blocked during NSE market hours 09:15-15:30 IST)."""
    resolved = cfg or get_settings()
    resolved_state = Path(state_path) if state_path else resolved.processed_data_dir / "scheduler_state.json"
    resolved_err_log = Path(error_log_path) if error_log_path else resolved.processed_data_dir / "errors.log"

    if is_market_hours(now=now):
        msg = "Skipped scheduled run: market hours active (09:15-15:30 IST)."
        logger.warning(msg)
        return {"status": "skipped_market_hours", "message": msg}

    started_at = datetime.now(IST)
    logger.info("Starting scheduled LVHub research cycle at %s", started_at.isoformat())

    result, step_info = await run_with_retry(
        step_name="daily_research_pipeline",
        fn=lambda: run_all_cmd(resolved),
        retry_delay_seconds=retry_delay_seconds,
        error_log_path=resolved_err_log,
    )

    ended_at = datetime.now(IST)
    overall_status = (
        "success"
        if result is not None and not result.get("errors")
        else ("partial" if result is not None else "failed")
    )

    if result is not None:
        gate_status = result.get("gate_status", "")
        if gate_status in ("pending_approval", "approved"):
            action_msg = (
                f"Actionable recommendation for {result.get('symbol')}: "
                f"best_strategy={result.get('best_strategy')}, gate={gate_status}, "
                f"report={result.get('report_path')}"
            )
            print(action_msg)
            notify_telegram_placeholder(action_msg)

    state_payload = {
        "last_run_at": started_at.isoformat(),
        "ended_at": ended_at.isoformat(),
        "duration_seconds": round((ended_at - started_at).total_seconds(), 2),
        "status": overall_status,
        "pipeline_step": step_info,
        "result": result,
    }
    save_scheduler_state(state_payload, state_path=resolved_state)
    logger.info("Finished scheduled LVHub research cycle: status=%s", overall_status)
    return state_payload


async def run_scheduled_research_v2(
    cfg: Settings | None = None,
    now: datetime | None = None,
    state_path: str | Path | None = None,
) -> dict[str, Any]:
    """Run ResearchManagerV2 daily research at 4:30 PM IST (skipping weekends & market hours)."""
    resolved = cfg or get_settings()
    current = now.astimezone(IST) if now is not None else datetime.now(IST)
    if is_nse_market_closed(current) or is_market_hours(current):
        msg = f"Skipped 16:30 IST research: market closed or active ({current.isoformat()})."
        logger.info(msg)
        return {"status": "skipped", "message": msg}

    manager = ResearchManagerV2(settings=resolved)
    res = await manager.run_daily_research(target_date=current.date().isoformat())
    resolved_state = Path(state_path) if state_path else resolved.processed_data_dir / "scheduler_state.json"
    save_scheduler_state(
        {
            "last_run_at": current.isoformat(),
            "status": "success" if res["gate_result"]["gate1_passed"] else "blocked_gate1",
            "brief_path": res["brief_path"],
            "timings_ms": res["timings_ms"],
        },
        state_path=resolved_state,
    )
    return res


def check_research_health(
    cfg: Settings | None = None,
    now: datetime | None = None,
    state_path: str | Path | None = None,
) -> dict[str, Any]:
    """Alert if daily research has not run by 5:00 PM IST on a trading weekday."""
    resolved = cfg or get_settings()
    current = now.astimezone(IST) if now is not None else datetime.now(IST)
    if current.weekday() >= 5 or is_nse_market_closed(current):
        return {"healthy": True, "reason": "weekend_or_holiday"}

    today_str = current.date().isoformat()
    resolved_state = Path(state_path) if state_path else resolved.processed_data_dir / "scheduler_state.json"
    ran_today = False
    if resolved_state.is_file():
        try:
            data = json.loads(resolved_state.read_text(encoding="utf-8"))
            ran_today = str(data.get("last_run_at", "")).startswith(today_str)
        except Exception:
            ran_today = False

    if not ran_today and current.hour >= 17:
        msg = f"ALERT: Daily LVHub research did not run by 5:00 PM IST on {today_str}!"
        logger.error(msg)
        return {"healthy": False, "alert": msg}
    return {"healthy": True, "ran_today": ran_today}


def run_weekly_backtest(cfg: Settings | None = None, symbol: str = "NIFTY") -> dict[str, Any]:
    """Run weekly 6-month strategy backtest comparison (Sundays 5:00 PM IST)."""
    resolved = cfg or get_settings()
    agent = StrategyTestingAgentV2(
        raw_market_dir=Path(resolved.data_dir) / "raw" / "market",
        processed_backtests_dir=resolved.processed_data_dir / "backtests",
    )
    res = agent.run_weekly_comparison(symbol=symbol)
    logger.info("Weekly backtest completed for %s: best=%s", symbol, res.get("best_strategy"))
    return res


def create_apscheduler_if_available(
    cfg: Settings | None = None,
    hour: int = 16,
    minute: int = 30,
) -> Any | None:
    """Build an APScheduler AsyncIOScheduler for 16:00 data pipeline, 16:30 research, and 17:00 check."""
    try:
        from apscheduler.schedulers.asyncio import AsyncIOScheduler  # type: ignore[import-untyped]
        from apscheduler.triggers.cron import CronTrigger  # type: ignore[import-untyped]
    except ImportError:
        return None

    scheduler = AsyncIOScheduler(timezone=IST)
    scheduler.add_job(
        run_daily_pipeline,
        trigger=CronTrigger(day_of_week="mon-fri", hour=16, minute=0, timezone=IST),
        kwargs={"settings": cfg},
        id="lvhub_daily_data_pipeline",
        replace_existing=True,
    )
    scheduler.add_job(
        run_scheduled_research_v2,
        trigger=CronTrigger(day_of_week="mon-fri", hour=hour, minute=minute, timezone=IST),
        kwargs={"cfg": cfg},
        id="lvhub_daily_research",
        replace_existing=True,
    )
    scheduler.add_job(
        check_research_health,
        trigger=CronTrigger(day_of_week="mon-fri", hour=17, minute=0, timezone=IST),
        kwargs={"cfg": cfg},
        id="lvhub_research_health_check",
        replace_existing=True,
    )
    scheduler.add_job(
        run_weekly_backtest,
        trigger=CronTrigger(day_of_week="sun", hour=17, minute=0, timezone=IST),
        kwargs={"cfg": cfg},
        id="lvhub_weekly_backtest",
        replace_existing=True,
    )
    return scheduler


async def start_scheduler_loop(
    hour: int = 16,
    minute: int = 0,
    cfg: Settings | None = None,
    max_runs: int | None = None,
) -> None:
    """Run the daily 4:00 PM IST scheduler loop with graceful Ctrl+C shutdown."""
    resolved = cfg or get_settings()
    log_path = resolved.processed_data_dir / "scheduler.log"
    configure_logging(level=resolved.log_level, json_format=True, log_file=log_path)

    ap_sched = create_apscheduler_if_available(cfg=resolved, hour=hour, minute=minute)
    if ap_sched is not None and max_runs is None:
        ap_sched.start()
        logger.info("APScheduler started for %02d:%02d IST (weekdays).", hour, minute)
        try:
            while True:
                await asyncio.sleep(3600)
        except (KeyboardInterrupt, asyncio.CancelledError):
            ap_sched.shutdown(wait=False)
            logger.info("APScheduler stopped gracefully.")
        return

    runs = 0
    try:
        while max_runs is None or runs < max_runs:
            delay = seconds_until_next_run(hour=hour, minute=minute)
            logger.info(
                "Next scheduled LVHub research run in %.1f seconds (%02d:%02d IST).", delay, hour, minute
            )
            await asyncio.sleep(delay)
            await run_daily_job(resolved)
            runs += 1
    except (KeyboardInterrupt, asyncio.CancelledError):
        logger.info("Scheduler loop stopped gracefully.")


if __name__ == "__main__":
    try:
        asyncio.run(start_scheduler_loop())
    except KeyboardInterrupt:
        logger.info("LVHub scheduler interrupted by user.")
