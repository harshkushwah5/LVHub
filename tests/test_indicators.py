"""Known-value and edge-case tests for technical indicators (EMA, RSI, ATR, ADX, MACD)."""

from __future__ import annotations

import numpy as np
import pandas as pd
import pytest

from src.agents.market_trend.indicators import adx, atr, ema, macd, rsi


def test_ema_known_values() -> None:
    # Manual 3-period EMA (alpha = 2 / (3 + 1) = 0.5) on [10, 12, 14, 16]:
    # e0 = 10.0
    # e1 = 0.5*12 + 0.5*10 = 11.0
    # e2 = 0.5*14 + 0.5*11 = 12.5
    # e3 = 0.5*16 + 0.5*12.5 = 14.25
    s = pd.Series([10.0, 12.0, 14.0, 16.0])
    out = ema(s, period=3)
    assert out.tolist() == pytest.approx([10.0, 11.0, 12.5, 14.25], abs=1e-6)


def test_rsi_known_values_monotone_and_flat() -> None:
    up = pd.Series([100.0 + i for i in range(20)])
    rsi_up = rsi(up, period=14)
    assert float(rsi_up.iloc[-1]) == pytest.approx(100.0, abs=1e-4)

    flat = pd.Series([100.0] * 20)
    rsi_flat = rsi(flat, period=14)
    assert float(rsi_flat.iloc[-1]) == pytest.approx(50.0, abs=1e-4)

    down = pd.Series([120.0 - i for i in range(20)])
    rsi_down = rsi(down, period=14)
    assert float(rsi_down.iloc[-1]) < 5.0


def test_atr_and_adx_known_behavior() -> None:
    # Constant bar range of 4.0 (high - low = 4.0, close = mid) -> ATR converges to 4.0
    n = 30
    high = pd.Series([102.0 + i for i in range(n)])
    low = pd.Series([98.0 + i for i in range(n)])
    close = pd.Series([100.0 + i for i in range(n)])

    atr_out = atr(high, low, close, period=14)
    assert float(atr_out.iloc[-1]) == pytest.approx(4.0, abs=1e-4)

    adx_out = adx(high, low, close, period=14)
    # Consistent strong uptrend -> ADX approaches 100
    assert float(adx_out.iloc[-1]) > 75.0


def test_macd_known_relationship() -> None:
    s = pd.Series([100.0 + i * 1.5 for i in range(40)])
    macd_line, signal_line, hist = macd(s, fast=12, slow=26, signal=9)
    assert len(macd_line) == len(s)
    assert float(macd_line.iloc[-1]) > 0.0
    assert float(hist.iloc[-1]) == pytest.approx(
        float(macd_line.iloc[-1] - signal_line.iloc[-1]),
        abs=1e-6,
    )


def test_indicators_edge_cases_empty_single_and_nan() -> None:
    empty = pd.Series([], dtype=float)
    assert ema(empty, 5).empty
    assert rsi(empty, 14).empty
    assert atr(empty, empty, empty, 14).empty
    assert adx(empty, empty, empty, 14).empty
    m, sig, h = macd(empty)
    assert m.empty and sig.empty and h.empty

    single = pd.Series([42.0])
    assert float(ema(single, 5).iloc[0]) == 42.0
    assert float(rsi(single, 14).iloc[0]) == 50.0
    assert float(adx(single, single, single, 14).iloc[0]) == 0.0

    with_nan = pd.Series([100.0, np.nan, 102.0, 104.0])
    out_nan = ema(with_nan, 3)
    assert not out_nan.isna().all()
