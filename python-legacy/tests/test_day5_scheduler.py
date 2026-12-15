"""Day 5 tests for market-hours guard, retry + errors.log, scheduler config, and CLI dashboard."""

from __future__ import annotations

import asyncio
import json
from datetime import datetime
from pathlib import Path
from zoneinfo import ZoneInfo

from src.cli import main as cli_main
from src.core.config import Settings
from src.scheduler import (
    is_market_hours,
    run_daily_job,
    run_with_retry,
    seconds_until_next_run,
)

IST = ZoneInfo("Asia/Kolkata")


def test_market_hours_guard_and_weekday_next_run() -> None:
    # Wednesday 11:00 AM IST -> market hours
    wed_open = datetime(2026, 12, 16, 11, 0, tzinfo=IST)
    assert is_market_hours(wed_open) is True

    # Wednesday 4:00 PM IST -> after market close
    wed_close = datetime(2026, 12, 16, 16, 0, tzinfo=IST)
    assert is_market_hours(wed_close) is False

    # Saturday 11:00 AM IST -> weekend (not market hours)
    sat = datetime(2026, 12, 19, 11, 0, tzinfo=IST)
    assert is_market_hours(sat) is False

    # Friday 16:30 IST -> next run skips Sat/Sun to Monday 16:00 IST
    fri_late = datetime(2026, 12, 18, 16, 30, tzinfo=IST)
    delay = seconds_until_next_run(hour=16, minute=0, now=fri_late)
    assert delay > 2 * 86400

    skipped = asyncio.run(run_daily_job(now=wed_open))
    assert skipped["status"] == "skipped_market_hours"


def test_retry_logic_and_error_log(tmp_path: Path) -> None:
    attempts = 0
    err_log = tmp_path / "errors.log"

    async def _flaky() -> str:
        nonlocal attempts
        attempts += 1
        if attempts == 1:
            raise RuntimeError("transient glitch")
        return "ok"

    res, info = asyncio.run(
        run_with_retry("flaky_step", _flaky, retry_delay_seconds=0.0, error_log_path=err_log)
    )
    assert res == "ok"
    assert info["status"] == "success"
    assert info["attempts"] == 2
    assert err_log.is_file()

    async def _always_fail() -> str:
        raise ValueError("persistent failure")

    res2, info2 = asyncio.run(
        run_with_retry("bad_step", _always_fail, retry_delay_seconds=0.0, error_log_path=err_log)
    )
    assert res2 is None
    assert info2["status"] == "failed"
    assert "persistent failure" in err_log.read_text(encoding="utf-8")


def test_cli_dashboard_output(tmp_path: Path, capsys) -> None:
    processed = tmp_path / "processed"
    processed.mkdir(parents=True)
    today_ist = datetime.now(IST).strftime("%Y-%m-%d")
    (processed / "api_costs.csv").write_text(
        f"date,tavily_calls,openai_tokens,estimated_cost\n{today_ist},4,512,0.004500\n",
        encoding="utf-8",
    )
    (processed / "scheduler_state.json").write_text(
        json.dumps(
            {"last_run_at": "2026-12-16T16:00:00+05:30", "status": "success", "duration_seconds": 4.2}
        ),
        encoding="utf-8",
    )

    cfg = Settings(
        lvhub_db_path=tmp_path / "lvhub.db",
        lvtrade_db_path=tmp_path / "missing.db",
        raw_data_dir=tmp_path / "raw",
        processed_data_dir=processed,
    )
    assert cli_main(["dashboard"], settings=cfg) == 0
    dash = json.loads(capsys.readouterr().out)
    assert dash["last_run"]["status"] == "success"
    assert dash["api_usage_today"]["tavily_calls"] == 4
    assert dash["api_usage_today"]["openai_tokens"] == 512
    assert len(dash["agents"]) == 6
    assert "next_scheduled_run_ist" in dash
