"""Tests for Angel One fetcher, external .env loading, rate limiting, and storage layer."""

from __future__ import annotations

import asyncio
from datetime import UTC, datetime, timedelta
from pathlib import Path

import pytest

from src.core.config import Settings
from src.data_ingestion.angel_fetcher import (
    AngelCredentialsError,
    AngelOneFetcher,
    load_angel_credentials,
)
from src.data_ingestion.storage import (
    is_data_fresh,
    load_market_data,
    load_news_data,
    save_market_data,
    save_news_data,
)


def test_load_external_lvtrade_env_credentials(tmp_path: Path) -> None:
    ext_env = tmp_path / "lvtrade.env"
    ext_env.write_text(
        "ANGEL_API_KEY=key123\n"
        "ANGEL_CLIENT_CODE=C9999\n"
        "ANGEL_MPIN=4321\n"
        "ANGEL_TOTP_SECRET=JBSWY3DPEHPK3PXP\n",
        encoding="utf-8",
    )
    creds = load_angel_credentials(ext_env)
    assert creds["api_key"] == "key123"
    assert creds["client_code"] == "C9999"
    assert creds["mpin"] == "4321"
    assert creds["totp_secret"] == "JBSWY3DPEHPK3PXP"

    bad_env = tmp_path / "incomplete.env"
    bad_env.write_text("ANGEL_API_KEY=only_key\n", encoding="utf-8")
    with pytest.raises(AngelCredentialsError):
        load_angel_credentials(bad_env)

    cfg = Settings(lvtrade_env_path=ext_env)
    assert cfg.lvtrade_env_path == ext_env
    assert cfg.pipeline_schedule_hour == 16
    assert cfg.pipeline_schedule_minute == 0


def test_angel_fetcher_rate_limiting_and_mock_candles(tmp_path: Path) -> None:
    sleep_calls: list[float] = []
    fake_now = 100.0

    def _clock() -> float:
        return fake_now

    async def _sleep(secs: float) -> None:
        nonlocal fake_now
        sleep_calls.append(secs)
        fake_now += secs

    class _MockSmartAPI:
        def getCandleData(self, params):
            return {
                "status": True,
                "data": [
                    ["2026-12-15T09:15:00+05:30", 24500.0, 24600.0, 24450.0, 24580.0, 120000],
                    ["2026-12-16T09:15:00+05:30", 24580.0, 24650.0, 24520.0, 24610.0, 135000],
                ],
            }

    fetcher = AngelOneFetcher(
        raw_market_dir=tmp_path / "market",
        min_interval_seconds=1.0,
        smartapi_client=_MockSmartAPI(),
        sleep_fn=_sleep,
        clock_fn=_clock,
    )
    res = asyncio.run(fetcher.fetch_indices(symbols=["NIFTY", "BANKNIFTY", "IT"], target_date="2026-12-16"))
    assert res["fetched_count"] == 3
    assert res["errors"] == []
    # 3 sequential requests with 1.0s min_interval -> at least 2 throttle sleeps of 1.0s
    assert len(sleep_calls) == 2
    assert all(s >= 1.0 for s in sleep_calls)

    df = load_market_data("NIFTY", "2026-12-16", base_dir=tmp_path / "market")
    assert len(df) == 2
    assert list(df.columns) == ["timestamp", "open", "high", "low", "close", "volume"]
    assert float(df.iloc[-1]["close"]) == 24610.0


def test_storage_layer_range_and_freshness(tmp_path: Path) -> None:
    market_dir = tmp_path / "raw" / "market"
    news_dir = tmp_path / "raw" / "news"

    save_market_data(
        "NIFTY",
        "2026-12-14",
        [
            {
                "timestamp": "2026-12-14T15:30:00",
                "open": 100,
                "high": 105,
                "low": 99,
                "close": 104,
                "volume": 10,
            }
        ],
        base_dir=market_dir,
    )
    save_market_data(
        "NIFTY",
        "2026-12-15",
        [
            {
                "timestamp": "2026-12-15T15:30:00",
                "open": 104,
                "high": 108,
                "low": 103,
                "close": 107,
                "volume": 12,
            }
        ],
        base_dir=market_dir,
    )
    combined = load_market_data("NIFTY", ("2026-12-14", "2026-12-15"), base_dir=market_dir)
    assert len(combined) == 2

    assert is_data_fresh("NIFTY", max_age_minutes=30, base_dir=market_dir) is True
    future_now = datetime.now(UTC) + timedelta(minutes=45)
    assert is_data_fresh("NIFTY", max_age_minutes=30, base_dir=market_dir, now=future_now) is False

    save_news_data("2026-12-15", [{"url": "https://a.com/1", "title": "Headline 1"}], base_dir=news_dir)
    loaded_news = load_news_data(("2026-12-15", "2026-12-15"), base_dir=news_dir)
    assert len(loaded_news) == 1
    assert loaded_news[0]["title"] == "Headline 1"
