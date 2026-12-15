"""Tests for Day 18 strategy library (ema_crossover, rsi_mean_reversion, trend_following)."""

from __future__ import annotations

from datetime import date, timedelta

import pandas as pd

from src.agents.strategy.strategies import (
    ema_crossover,
    rsi_mean_reversion,
    trend_following,
)


def _series_to_df(closes: list[float]) -> pd.DataFrame:
    d0 = date(2026, 10, 1)
    rows = []
    for i, c in enumerate(closes):
        d = (d0 + timedelta(days=i)).isoformat()
        rows.append(
            {
                "timestamp": f"{d}T15:30:00+05:30",
                "open": c,
                "high": c + 4.0,
                "low": c - 4.0,
                "close": c,
                "volume": 50000,
            }
        )
    return pd.DataFrame(rows)


def test_flat_data_produces_no_signals() -> None:
    flat_df = _series_to_df([100.0] * 60)
    assert ema_crossover(flat_df) == []
    assert rsi_mean_reversion(flat_df) == []
    assert trend_following(flat_df) == []


def test_strategies_emit_valid_directional_signals() -> None:
    # Downtrend then strong uptrend -> BUY signals on crossover / oversold / breakout
    closes = [200.0 - i * 2.5 for i in range(30)] + [125.0 + i * 3.0 for i in range(45)]
    df = _series_to_df(closes)

    ema_sigs = ema_crossover(df, fast=10, slow=25)
    assert any(s.direction == "BUY" for s in ema_sigs)

    rsi_sigs = rsi_mean_reversion(df, oversold=35.0, overbought=65.0)
    assert any(s.direction == "BUY" for s in rsi_sigs)

    tf_sigs = trend_following(df, atr_mult=2.5, ema_period=15)
    assert any(s.direction == "BUY" for s in tf_sigs)
