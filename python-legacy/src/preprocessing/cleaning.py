"""Data cleaning and sanitization utilities for market series and text streams."""

from __future__ import annotations

import html
import re

import numpy as np
import pandas as pd

_URL_RE = re.compile(r"https?://\S+|www\.\S+")
_WHITESPACE_RE = re.compile(r"\s+")
_CONTROL_RE = re.compile(r"[\x00-\x1f\x7f]")


def clean_ohlcv_dataframe(
    df: pd.DataFrame,
    max_bar_return: float = 0.50,
) -> pd.DataFrame:
    """Sort, deduplicate, repair OHLC bounds, and flag extreme return outliers."""
    if df.empty:
        out = df.copy()
        out["outlier_clipped"] = pd.Series(dtype=bool)
        return out

    out = df.copy()
    out["timestamp"] = pd.to_datetime(out["timestamp"], utc=True)
    out = out.sort_values("timestamp").drop_duplicates(subset=["timestamp"]).reset_index(drop=True)

    for col in ("open", "high", "low", "close"):
        out[col] = pd.to_numeric(out[col], errors="coerce")
    out["volume"] = pd.to_numeric(out["volume"], errors="coerce").fillna(0.0).clip(lower=0.0)

    # Drop bars with unusable close/open and forward-fill isolated interior NaNs
    out[["open", "high", "low", "close"]] = out[["open", "high", "low", "close"]].ffill()
    out = out[(out["open"] > 0.0) & (out["close"] > 0.0) & (out["high"] > 0.0) & (out["low"] > 0.0)].copy()

    # Enforce OHLC geometric consistency
    out["high"] = np.maximum(out["high"], np.maximum(out["open"], out["close"]))
    out["low"] = np.minimum(out["low"], np.minimum(out["open"], out["close"]))

    # Clip extreme anomalous single-bar close jumps while recording flag
    prev_close = out["close"].shift(1)
    pct_move = (out["close"] - prev_close) / prev_close.replace(0.0, np.nan)
    is_outlier = pct_move.abs() > max_bar_return
    out["outlier_clipped"] = is_outlier.fillna(False)

    if out["outlier_clipped"].any():
        clipped_close = prev_close * (1.0 + np.clip(pct_move, -max_bar_return, max_bar_return))
        out.loc[out["outlier_clipped"], "close"] = clipped_close[out["outlier_clipped"]]
        out["high"] = np.maximum(out["high"], out["close"])
        out["low"] = np.minimum(out["low"], out["close"])

    return out.reset_index(drop=True)


def clean_text(text: str) -> str:
    """Normalize news/social text by stripping URLs, HTML entities, and extra whitespace."""
    unescaped = html.unescape(text)
    no_urls = _URL_RE.sub(" ", unescaped)
    no_ctrl = _CONTROL_RE.sub(" ", no_urls)
    return _WHITESPACE_RE.sub(" ", no_ctrl).strip()
