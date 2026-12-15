"""Technical indicators (EMA, RSI, ATR, ADX, MACD) using pandas Series."""

from __future__ import annotations

import numpy as np
import pandas as pd


def _to_float_series(series: pd.Series) -> pd.Series:
    if series.empty:
        return pd.Series(dtype=float, index=series.index)
    return pd.to_numeric(series, errors="coerce").astype(float)


def ema(series: pd.Series, period: int) -> pd.Series:
    """Compute Exponential Moving Average (EMA) over `period` bars."""
    if period < 1:
        raise ValueError("period must be >= 1")
    s = _to_float_series(series)
    if s.empty:
        return s
    return s.ewm(span=period, adjust=False).mean()


def rsi(series: pd.Series, period: int = 14) -> pd.Series:
    """Compute Relative Strength Index (RSI) using Wilder smoothing."""
    if period < 1:
        raise ValueError("period must be >= 1")
    s = _to_float_series(series)
    if s.empty:
        return s
    if len(s) == 1:
        return pd.Series([50.0], index=s.index, dtype=float)

    delta = s.diff()
    gains = delta.clip(lower=0.0).fillna(0.0)
    losses = (-delta.clip(upper=0.0)).fillna(0.0)

    avg_gain = gains.ewm(alpha=1.0 / period, adjust=False).mean()
    avg_loss = losses.ewm(alpha=1.0 / period, adjust=False).mean()

    rs = avg_gain / avg_loss.replace(0.0, np.nan)
    rsi_vals = 100.0 - (100.0 / (1.0 + rs))
    # Where avg_loss == 0 and avg_gain > 0 -> 100.0; both 0 -> 50.0
    rsi_vals = rsi_vals.where(avg_loss > 0, np.where(avg_gain > 0, 100.0, 50.0))
    rsi_vals.iloc[0] = 50.0
    return rsi_vals.clip(0.0, 100.0)


def atr(
    high: pd.Series,
    low: pd.Series,
    close: pd.Series,
    period: int = 14,
) -> pd.Series:
    """Compute Average True Range (ATR) using Wilder smoothing."""
    if period < 1:
        raise ValueError("period must be >= 1")
    hi = _to_float_series(high)
    lo = _to_float_series(low)
    cl = _to_float_series(close)
    if cl.empty:
        return cl

    prev_c = cl.shift(1).fillna(cl)
    tr = pd.concat(
        [
            (hi - lo).abs(),
            (hi - prev_c).abs(),
            (lo - prev_c).abs(),
        ],
        axis=1,
    ).max(axis=1)
    return tr.ewm(alpha=1.0 / period, adjust=False).mean()


def adx(
    high: pd.Series,
    low: pd.Series,
    close: pd.Series,
    period: int = 14,
) -> pd.Series:
    """Compute Average Directional Index (ADX) with Wilder smoothing."""
    if period < 1:
        raise ValueError("period must be >= 1")
    hi = _to_float_series(high)
    lo = _to_float_series(low)
    cl = _to_float_series(close)
    if cl.empty:
        return cl
    if len(cl) == 1:
        return pd.Series([0.0], index=cl.index, dtype=float)

    up_move = hi.diff()
    down_move = -lo.diff()

    plus_dm = pd.Series(
        np.where((up_move > down_move) & (up_move > 0), up_move, 0.0),
        index=cl.index,
        dtype=float,
    )
    minus_dm = pd.Series(
        np.where((down_move > up_move) & (down_move > 0), down_move, 0.0),
        index=cl.index,
        dtype=float,
    )

    atr_series = atr(hi, lo, cl, period=period).replace(0.0, np.nan)
    plus_di = 100.0 * (plus_dm.ewm(alpha=1.0 / period, adjust=False).mean() / atr_series)
    minus_di = 100.0 * (minus_dm.ewm(alpha=1.0 / period, adjust=False).mean() / atr_series)

    di_sum = (plus_di + minus_di).replace(0.0, np.nan)
    dx = (100.0 * (plus_di - minus_di).abs() / di_sum).fillna(0.0)
    return dx.ewm(alpha=1.0 / period, adjust=False).mean().clip(0.0, 100.0)


def macd(
    series: pd.Series,
    fast: int = 12,
    slow: int = 26,
    signal: int = 9,
) -> tuple[pd.Series, pd.Series, pd.Series]:
    """Compute MACD line, signal line, and histogram."""
    if fast < 1 or slow < 1 or signal < 1:
        raise ValueError("MACD periods must be >= 1")
    s = _to_float_series(series)
    if s.empty:
        return s, s.copy(), s.copy()

    macd_line = ema(s, fast) - ema(s, slow)
    signal_line = ema(macd_line, signal)
    histogram = macd_line - signal_line
    return macd_line, signal_line, histogram
