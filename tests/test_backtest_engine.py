"""Tests for real-data BacktestEngine, CNC charges, comparator, CLI, and /api/backtest/*."""

from __future__ import annotations

import json
from datetime import date, timedelta
from pathlib import Path

import pandas as pd
from fastapi.testclient import TestClient

from src.agents.strategy.backtest_engine import calculate_cnc_charges, run_backtest
from src.agents.strategy.comparator import compare_strategies
from src.api.app import create_app
from src.cli import main as cli_main
from src.config import Settings
from src.data_ingestion.storage import save_market_data
from src.messaging.event_bus import InMemoryEventBus
from src.schemas.backtest import BacktestResult, Signal


def _make_df(closes: list[float], start_date: str = "2026-10-01") -> pd.DataFrame:
    d0 = date.fromisoformat(start_date)
    rows = []
    for i, c in enumerate(closes):
        d = (d0 + timedelta(days=i)).isoformat()
        rows.append(
            {
                "timestamp": f"{d}T15:30:00+05:30",
                "open": c,
                "high": c + 5.0,
                "low": c - 5.0,
                "close": c,
                "volume": 10000,
            }
        )
    return pd.DataFrame(rows)


def test_cnc_charges_and_known_single_trade_backtest() -> None:
    charges = calculate_cnc_charges(buy_value=10_000.0, sell_value=12_000.0)
    assert charges > 20.0  # > 0.1% STT on 22,000

    df = _make_df([100.0, 100.0, 100.0, 120.0, 120.0])

    def _single_trade(data: pd.DataFrame) -> list[Signal]:
        return [
            Signal(date=str(data.iloc[0]["timestamp"])[:10], direction="BUY", reason="entry"),
            Signal(date=str(data.iloc[2]["timestamp"])[:10], direction="SELL", reason="exit"),
        ]

    res = run_backtest(
        _single_trade, "NIFTY", "2026-10-01", "2026-10-05", capital=10_000.0, slippage_bps=0.0, data=df
    )
    assert isinstance(res, BacktestResult)
    assert res.total_trades == 1
    assert res.win_rate == 1.0
    assert res.gross_pnl > 0.0
    assert res.net_pnl < res.gross_pnl  # CNC charges deducted
    assert res.avg_holding_days == 2.0


def test_backtest_no_trades_edge_case() -> None:
    df = _make_df([100.0] * 10)
    res = run_backtest("ema_crossover", "NIFTY", "2026-10-01", "2026-10-10", data=df)
    assert res.total_trades == 0
    assert res.net_pnl == 0.0
    assert res.win_rate == 0.0


def test_comparator_cli_and_backtest_api(tmp_path: Path, capsys) -> None:
    raw_dir = tmp_path / "raw"
    proc_dir = tmp_path / "processed"
    closes = [100.0 - i * 0.5 for i in range(25)] + [88.0 + i * 2.0 for i in range(40)]
    df = _make_df(closes, start_date="2026-10-01")
    save_market_data("NIFTY", "2026-12-15", df, base_dir=raw_dir / "market")

    comp = compare_strategies(
        symbol="NIFTY", period=("2026-10-01", "2026-12-15"), base_dir=raw_dir / "market"
    )
    assert len(comp.results) == 3
    assert comp.best_strategy in ("ema_crossover", "rsi_mean_reversion", "trend_following")

    cfg = Settings(
        app_env="development",
        data_dir=tmp_path,
        raw_data_dir=raw_dir,
        processed_data_dir=proc_dir,
        lvhub_db_path=tmp_path / "lvhub.db",
    )
    assert cli_main(["backtest", "--strategy", "ema_crossover", "--symbol", "NIFTY"], settings=cfg) == 0
    bt_out = json.loads(capsys.readouterr().out)
    assert bt_out["strategy_name"] == "ema_crossover"

    app = create_app(settings=cfg, event_bus=InMemoryEventBus())
    client = TestClient(app)

    run_resp = client.post("/api/backtest/run?symbol=NIFTY")
    assert run_resp.status_code == 200
    assert "best_strategy" in run_resp.json()

    latest_resp = client.get("/api/backtest/latest")
    assert latest_resp.status_code == 200
    assert latest_resp.json()["symbol"] == "NIFTY"

    hist_resp = client.get("/api/backtest/history")
    assert hist_resp.status_code == 200
    assert len(hist_resp.json()["history"]) >= 1
