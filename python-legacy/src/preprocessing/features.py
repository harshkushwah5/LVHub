"""Technical feature engineering for OHLCV market series."""

from __future__ import annotations

import numpy as np
import pandas as pd

from src.schemas.contracts import OHLCVBar


def bars_to_dataframe(bars: list[OHLCVBar]) -> pd.DataFrame:
    """Convert OHLCVBar records into a sorted, UTC-indexed DataFrame."""
    df = pd.DataFrame([bar.model_dump() for bar in bars])
    df["timestamp"] = pd.to_datetime(df["timestamp"], utc=True)
    df = df.sort_values("timestamp").drop_duplicates(subset=["timestamp"]).reset_index(drop=True)
    return df


def compute_technical_features(
    df: pd.DataFrame,
    fast_span: int = 12,
    slow_span: int = 26,
    vol_window: int = 20,
    periods_per_year: int = 252 * 24,
) -> pd.DataFrame:
    """Compute returns, EMAs, RSI-14, ATR-14, and realized volatility features."""
    out = df.copy()
    close = out["close"].astype(float)
    high = out["high"].astype(float)
    low = out["low"].astype(float)

    out["log_return"] = np.log(close / close.shift(1))
    out["pct_return"] = close.pct_change()
    out["ema_fast"] = close.ewm(span=fast_span, adjust=False).mean()
    out["ema_slow"] = close.ewm(span=slow_span, adjust=False).mean()
    out["ema_spread"] = (out["ema_fast"] - out["ema_slow"]) / out["ema_slow"].replace(0.0, np.nan)

    # RSI-14 via Wilder-style EWM smoothing
    delta = close.diff()
    gain = delta.clip(lower=0.0)
    loss = (-delta).clip(lower=0.0)
    avg_gain = gain.ewm(alpha=1.0 / 14.0, min_periods=14, adjust=False).mean()
    avg_loss = loss.ewm(alpha=1.0 / 14.0, min_periods=14, adjust=False).mean()
    rs = avg_gain / avg_loss.replace(0.0, np.nan)
    rsi = 100.0 - (100.0 / (1.0 + rs))
    # When avg_loss is 0 and avg_gain > 0, RSI is 100; when both are 0, neutral 50
    rsi = rsi.where(avg_loss > 0.0, np.where(avg_gain > 0.0, 100.0, 50.0))
    out["rsi_14"] = rsi.fillna(50.0).clip(0.0, 100.0)

    # ATR-14
    prev_close = close.shift(1)
    tr = pd.concat(
        [
            high - low,
            (high - prev_close).abs(),
            (low - prev_close).abs(),
        ],
        axis=1,
    ).max(axis=1)
    out["atr_14"] = tr.ewm(alpha=1.0 / 14.0, min_periods=1, adjust=False).mean()
    out["atr_pct"] = out["atr_14"] / close.replace(0.0, np.nan)

    # Realized annualized volatility
    rolling_std = out["log_return"].rolling(window=min(vol_window, max(2, len(out))), min_periods=2).std()
    out["realized_volatility"] = (rolling_std * np.sqrt(periods_per_year)).fillna(0.0)

    # Rolling momentum & volume ratio
    out["momentum_5"] = close.pct_change(periods=5).fillna(0.0)
    out["momentum_10"] = close.pct_change(periods=10).fillna(0.0)
    vol_ma = out["volume"].rolling(window=20, min_periods=1).mean().replace(0.0, 1.0)
    out["volume_ratio"] = out["volume"] / vol_ma

    return out
