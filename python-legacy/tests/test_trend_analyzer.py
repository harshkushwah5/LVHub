"""Tests for Trend Analysis Engine, MarketTrendAgentV2, sector rotation, and CLI trend."""

from __future__ import annotations

import json
from datetime import date, timedelta
from pathlib import Path

from src.agents.market_trend.agent import MarketTrendAgentV2
from src.agents.market_trend.analyzer import analyze_sector_rotation, analyze_trend
from src.cli import main as cli_main
from src.core.config import Settings
from src.data_ingestion.storage import save_market_data
from src.schemas.trend import TrendReport


def _make_candles(
    start_price: float,
    step: float,
    n_days: int = 65,
    end_date: str = "2026-12-15",
) -> list[dict]:
    end_d = date.fromisoformat(end_date)
    start_d = end_d - timedelta(days=n_days - 1)
    rows: list[dict] = []
    for i in range(n_days):
        d = (start_d + timedelta(days=i)).isoformat()
        close = round(start_price + i * step, 2)
        rows.append(
            {
                "timestamp": f"{d}T15:30:00+05:30",
                "open": round(close - step * 0.4, 2),
                "high": round(close + 15.0, 2),
                "low": round(close - 15.0, 2),
                "close": close,
                "volume": 100000 + i * 500,
            }
        )
    return rows


def test_trend_detection_bullish_bearish_sideways(tmp_path: Path) -> None:
    market_dir = tmp_path / "market"

    save_market_data("NIFTY", "2026-12-15", _make_candles(22000.0, 40.0), base_dir=market_dir)
    bull = analyze_trend("NIFTY", base_dir=market_dir, target_date="2026-12-15")
    assert isinstance(bull, TrendReport)
    assert bull.trend == "BULLISH"
    assert 60 <= bull.confidence <= 100
    assert bull.ema20 > bull.ema50

    save_market_data("BANKNIFTY", "2026-12-15", _make_candles(52000.0, -70.0), base_dir=market_dir)
    bear = analyze_trend("BANKNIFTY", base_dir=market_dir, target_date="2026-12-15")
    assert bear.trend == "BEARISH"
    assert 60 <= bear.confidence <= 100
    assert bear.ema20 < bear.ema50

    # Flat prices -> SIDEWAYS
    save_market_data("FINNIFTY", "2026-12-15", _make_candles(24000.0, 0.0), base_dir=market_dir)
    side = analyze_trend("FINNIFTY", base_dir=market_dir, target_date="2026-12-15")
    assert side.trend == "SIDEWAYS"


def test_sector_rotation_and_agent_persistence_with_trend_change(tmp_path: Path) -> None:
    market_dir = tmp_path / "raw" / "market"
    trends_dir = tmp_path / "processed" / "trends"

    save_market_data("NIFTY", "2026-12-15", _make_candles(22000.0, 35.0), base_dir=market_dir)
    save_market_data("BANKNIFTY", "2026-12-15", _make_candles(50000.0, 90.0), base_dir=market_dir)
    save_market_data("FINNIFTY", "2026-12-15", _make_candles(24000.0, -30.0), base_dir=market_dir)

    sector = analyze_sector_rotation(
        symbols=["NIFTY", "BANKNIFTY", "FINNIFTY"],
        base_dir=market_dir,
        target_date="2026-12-15",
    )
    assert "BANKNIFTY" in sector.leading_sectors
    assert "FINNIFTY" in sector.lagging_sectors

    # Write previous day's trend as SIDEWAYS to verify trend change logging
    trends_dir.mkdir(parents=True, exist_ok=True)
    (trends_dir / "2026-12-14.json").write_text(
        json.dumps({"reports": {"NIFTY": {"trend": "SIDEWAYS"}}}),
        encoding="utf-8",
    )

    agent = MarketTrendAgentV2(raw_market_dir=market_dir, processed_trends_dir=trends_dir)
    res = agent.run_all(symbols=["NIFTY", "BANKNIFTY", "FINNIFTY"], target_date="2026-12-15")
    assert Path(res["output_path"]).is_file()
    assert "NIFTY: SIDEWAYS -> BULLISH" in res["trend_changes"]


def test_cli_trend_command(tmp_path: Path, capsys) -> None:
    raw_dir = tmp_path / "raw"
    proc_dir = tmp_path / "processed"
    save_market_data("NIFTY", "2026-12-15", _make_candles(22000.0, 40.0), base_dir=raw_dir / "market")
    save_market_data("BANKNIFTY", "2026-12-15", _make_candles(50000.0, -50.0), base_dir=raw_dir / "market")

    cfg = Settings(
        raw_data_dir=raw_dir,
        processed_data_dir=proc_dir,
        market_symbols=["NIFTY", "BANKNIFTY"],
    )
    assert cli_main(["trend", "--symbol", "NIFTY"], settings=cfg) == 0
    single_out = json.loads(capsys.readouterr().out)
    assert single_out["symbol"] == "NIFTY"
    assert single_out["trend"] == "BULLISH"

    assert cli_main(["trend", "--all"], settings=cfg) == 0
    all_out = json.loads(capsys.readouterr().out)
    assert "NIFTY" in all_out["reports"]
    assert "BANKNIFTY" in all_out["reports"]
    assert Path(all_out["output_path"]).is_file()
