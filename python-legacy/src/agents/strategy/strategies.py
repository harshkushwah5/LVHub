"""Strategy library using Day 9 technical indicators (EMA, RSI, ATR)."""

from __future__ import annotations

from collections.abc import Callable
from typing import Any

import pandas as pd

from src.agents.market_trend.indicators import atr, ema, rsi
from src.schemas.backtest import Signal


def _bar_date(df: pd.DataFrame, idx: int) -> str:
    if "timestamp" in df.columns:
        return str(df.iloc[idx]["timestamp"])[:10]
    return str(idx)


def ema_crossover(data: pd.DataFrame, fast: int = 20, slow: int = 50) -> list[Signal]:
    """Generate BUY/SELL signals on EMA(fast) vs EMA(slow) crossovers."""
    if data.empty or len(data) < 3:
        return []
    close = pd.to_numeric(data["close"], errors="coerce").ffill().bfill()
    if close.nunique() <= 1:
        return []

    ema_f = ema(close, fast)
    ema_s = ema(close, slow)
    signals: list[Signal] = []

    for i in range(1, len(data)):
        prev_f, prev_s = float(ema_f.iloc[i - 1]), float(ema_s.iloc[i - 1])
        cur_f, cur_s = float(ema_f.iloc[i]), float(ema_s.iloc[i])
        dt = _bar_date(data, i)
        if prev_f <= prev_s and cur_f > cur_s:
            signals.append(Signal(date=dt, direction="BUY", reason=f"EMA{fast} crossed above EMA{slow}"))
        elif prev_f >= prev_s and cur_f < cur_s:
            signals.append(Signal(date=dt, direction="SELL", reason=f"EMA{fast} crossed below EMA{slow}"))
    return signals


def rsi_mean_reversion(
    data: pd.DataFrame,
    oversold: float = 30.0,
    overbought: float = 70.0,
    period: int = 14,
) -> list[Signal]:
    """Generate BUY when RSI crosses below oversold and SELL when RSI crosses above overbought."""
    if data.empty or len(data) < period + 1:
        return []
    close = pd.to_numeric(data["close"], errors="coerce").ffill().bfill()
    if close.nunique() <= 1:
        return []

    rsi_s = rsi(close, period=period)
    signals: list[Signal] = []
    for i in range(1, len(data)):
        prev_r, cur_r = float(rsi_s.iloc[i - 1]), float(rsi_s.iloc[i])
        dt = _bar_date(data, i)
        if prev_r >= oversold and cur_r < oversold:
            signals.append(
                Signal(date=dt, direction="BUY", reason=f"RSI{period} oversold ({cur_r:.1f} < {oversold})")
            )
        elif prev_r <= overbought and cur_r > overbought:
            signals.append(
                Signal(
                    date=dt, direction="SELL", reason=f"RSI{period} overbought ({cur_r:.1f} > {overbought})"
                )
            )
    return signals


def trend_following(data: pd.DataFrame, atr_mult: float = 3.0, ema_period: int = 20) -> list[Signal]:
    """Generate BUY on uptrend breakout and SELL on ATR trailing stop breach."""
    if data.empty or len(data) < 3:
        return []
    close = pd.to_numeric(data["close"], errors="coerce").ffill().bfill()
    high = pd.to_numeric(data["high"], errors="coerce").ffill().bfill()
    low = pd.to_numeric(data["low"], errors="coerce").ffill().bfill()
    if close.nunique() <= 1:
        return []

    ema_line = ema(close, ema_period)
    atr_line = atr(high, low, close, period=14)
    signals: list[Signal] = []
    in_trade = False
    peak = 0.0

    for i in range(1, len(data)):
        c = float(close.iloc[i])
        e = float(ema_line.iloc[i])
        a = float(atr_line.iloc[i])
        dt = _bar_date(data, i)

        if not in_trade:
            if c > e and float(close.iloc[i - 1]) <= float(ema_line.iloc[i - 1]):
                signals.append(
                    Signal(date=dt, direction="BUY", reason=f"Close crossed above EMA{ema_period}")
                )
                in_trade = True
                peak = c
        else:
            peak = max(peak, c)
            trail_stop = peak - atr_mult * a
            if c < trail_stop:
                signals.append(
                    Signal(
                        date=dt,
                        direction="SELL",
                        reason=f"ATR trailing stop hit ({c:.2f} < {trail_stop:.2f})",
                    )
                )
                in_trade = False
                peak = 0.0
    return signals


STRATEGY_REGISTRY: dict[str, Callable[..., list[Signal]]] = {
    "ema_crossover": ema_crossover,
    "rsi_mean_reversion": rsi_mean_reversion,
    "trend_following": trend_following,
}


def get_strategy_fn(name: str) -> Callable[..., list[Signal]]:
    key = name.lower().strip()
    if key not in STRATEGY_REGISTRY:
        raise ValueError(f"Unknown strategy '{name}'. Available: {list(STRATEGY_REGISTRY.keys())}")
    return STRATEGY_REGISTRY[key]


__all__ = [
    "STRATEGY_REGISTRY",
    "Any",
    "ema_crossover",
    "get_strategy_fn",
    "rsi_mean_reversion",
    "trend_following",
]
