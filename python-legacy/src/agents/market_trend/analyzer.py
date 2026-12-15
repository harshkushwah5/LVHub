"""Trend Analysis Engine computing real-data TrendReport and SectorReport."""

from __future__ import annotations

from datetime import UTC, date, datetime, timedelta
from pathlib import Path

import pandas as pd

from src.agents.market_trend.indicators import adx, atr, ema, macd, rsi
from src.data_ingestion.storage import load_market_data
from src.schemas.trend import SectorReport, TrendReport

# Per-(symbol, end_date, resolved_base_dir, lookback_days) daily indicator cache
_TREND_CACHE: dict[tuple[str, str, str, int], TrendReport] = {}


def clear_trend_cache() -> None:
    """Clear the in-memory daily trend & indicator cache."""
    _TREND_CACHE.clear()


def _resolve_date_window(
    target_date: str | None = None,
    lookback_days: int = 90,
) -> tuple[str, str]:
    end_d = date.fromisoformat(target_date[:10]) if target_date else datetime.now(UTC).date()
    start_d = end_d - timedelta(days=lookback_days)
    return start_d.isoformat(), end_d.isoformat()


def analyze_trend(
    symbol: str,
    base_dir: str | Path = Path("data/raw/market"),
    target_date: str | None = None,
    lookback_days: int = 90,
    df: pd.DataFrame | None = None,
) -> TrendReport:
    """Load recent market data for `symbol` and compute a structured TrendReport."""
    sym = symbol.upper().strip()
    start_str, end_str = _resolve_date_window(target_date=target_date, lookback_days=lookback_days)
    cache_key = (sym, end_str, str(Path(base_dir).resolve()), lookback_days)
    if df is None and cache_key in _TREND_CACHE:
        return _TREND_CACHE[cache_key]

    data = df.copy() if df is not None else load_market_data(sym, (start_str, end_str), base_dir=base_dir)
    if data.empty:
        raise ValueError(f"No market data available for {sym} in {start_str}..{end_str}")

    if "timestamp" in data.columns:
        data = data.sort_values("timestamp").drop_duplicates(subset=["timestamp"]).reset_index(drop=True)

    close = pd.to_numeric(data["close"], errors="coerce").dropna()
    high = pd.to_numeric(data["high"], errors="coerce").reindex(close.index).ffill().bfill()
    low = pd.to_numeric(data["low"], errors="coerce").reindex(close.index).ffill().bfill()
    if close.empty:
        raise ValueError(f"Market data for {sym} has no valid close prices")

    ema20_val = float(ema(close, 20).iloc[-1])
    ema50_val = float(ema(close, 50).iloc[-1])
    rsi14_val = float(rsi(close, 14).iloc[-1])
    atr14_val = float(atr(high, low, close, 14).iloc[-1])
    adx14_val = float(adx(high, low, close, 14).iloc[-1])
    _, _, hist_series = macd(close, fast=12, slow=26, signal=9)
    macd_hist_val = float(hist_series.iloc[-1])
    last_close = float(close.iloc[-1])

    # Score alignment across 4 directional signals
    bullish_votes = 0
    bearish_votes = 0
    reasons: list[str] = []

    if ema20_val > ema50_val:
        bullish_votes += 1
        reasons.append(f"EMA20 ({ema20_val:.2f}) > EMA50 ({ema50_val:.2f})")
    elif ema20_val < ema50_val:
        bearish_votes += 1
        reasons.append(f"EMA20 ({ema20_val:.2f}) < EMA50 ({ema50_val:.2f})")

    if last_close > ema20_val:
        bullish_votes += 1
    elif last_close < ema20_val:
        bearish_votes += 1

    if rsi14_val >= 55.0:
        bullish_votes += 1
        reasons.append(f"RSI14 bullish ({rsi14_val:.1f})")
    elif rsi14_val <= 45.0:
        bearish_votes += 1
        reasons.append(f"RSI14 bearish ({rsi14_val:.1f})")
    else:
        reasons.append(f"RSI14 neutral ({rsi14_val:.1f})")

    if macd_hist_val > 0.0:
        bullish_votes += 1
        reasons.append(f"MACD hist positive ({macd_hist_val:.2f})")
    elif macd_hist_val < 0.0:
        bearish_votes += 1
        reasons.append(f"MACD hist negative ({macd_hist_val:.2f})")

    if adx14_val < 18.0 and abs(bullish_votes - bearish_votes) <= 2:
        trend = "SIDEWAYS"
        reasons.append(f"ADX14 weak ({adx14_val:.1f} < 18)")
    elif bullish_votes >= 3 and bullish_votes > bearish_votes:
        trend = "BULLISH"
        reasons.append(f"ADX14={adx14_val:.1f}")
    elif bearish_votes >= 3 and bearish_votes > bullish_votes:
        trend = "BEARISH"
        reasons.append(f"ADX14={adx14_val:.1f}")
    else:
        trend = "SIDEWAYS"
        reasons.append(f"Mixed signals (bull={bullish_votes}, bear={bearish_votes}, ADX14={adx14_val:.1f})")

    # Confidence 0-100 based on indicator alignment + ADX strength
    if trend == "SIDEWAYS":
        alignment_pct = 1.0 - abs(bullish_votes - bearish_votes) / 4.0
        adx_penalty = max(0.0, 25.0 - adx14_val)
        confidence = int(max(25, min(75, round(35 + alignment_pct * 25 + adx_penalty * 0.5))))
    else:
        dominant = max(bullish_votes, bearish_votes)
        adx_boost = min(20.0, max(0.0, adx14_val - 15.0) * 0.8)
        confidence = int(max(40, min(98, round((dominant / 4.0) * 75 + adx_boost))))

    report_date = (
        str(data["timestamp"].iloc[-1])[:10]
        if "timestamp" in data.columns and not data["timestamp"].isna().all()
        else end_str
    )

    report = TrendReport(
        symbol=sym,
        date=report_date,
        trend=trend,
        confidence=confidence,
        ema20=round(ema20_val, 4),
        ema50=round(ema50_val, 4),
        rsi14=round(rsi14_val, 2),
        atr14=round(atr14_val, 4),
        adx14=round(adx14_val, 2),
        macd_histogram=round(macd_hist_val, 4),
        reasoning="; ".join(reasons),
        sector_rotation=None,
    )
    if df is None:
        _TREND_CACHE[cache_key] = report
    return report


def analyze_sector_rotation(
    symbols: list[str] | None = None,
    base_dir: str | Path = Path("data/raw/market"),
    target_date: str | None = None,
    lookback_days: int = 90,
    data_by_symbol: dict[str, pd.DataFrame] | None = None,
) -> SectorReport:
    """Compare NIFTY vs BANKNIFTY vs FINNIFTY trends to identify leading and lagging sectors."""
    target_symbols = [s.upper() for s in (symbols or ["NIFTY", "BANKNIFTY", "FINNIFTY"])]
    _, end_str = _resolve_date_window(target_date=target_date, lookback_days=lookback_days)

    sector_scores: dict[str, float] = {}
    sector_trends: dict[str, str] = {}

    for sym in target_symbols:
        df_override = data_by_symbol.get(sym) if data_by_symbol else None
        try:
            rep = analyze_trend(
                sym,
                base_dir=base_dir,
                target_date=target_date,
                lookback_days=lookback_days,
                df=df_override,
            )
            sign = 1.0 if rep.trend == "BULLISH" else (-1.0 if rep.trend == "BEARISH" else 0.0)
            score = round(sign * rep.confidence + (rep.rsi14 - 50.0) * 0.5, 2)
            sector_scores[sym] = score
            sector_trends[sym] = rep.trend
        except ValueError:
            continue

    if not sector_scores:
        return SectorReport(
            date=end_str,
            leading_sectors=[],
            lagging_sectors=[],
            sector_scores={},
            sector_trends={},
            summary="No sector market data available for rotation analysis.",
        )

    ordered = sorted(sector_scores.keys(), key=lambda s: sector_scores[s], reverse=True)
    bullish_sectors = [s for s in ordered if sector_trends[s] == "BULLISH"]
    if bullish_sectors and len(bullish_sectors) < len(ordered):
        leading = bullish_sectors
        lagging = [s for s in ordered if s not in leading]
    else:
        midpoint = max(1, len(ordered) // 2)
        leading = ordered[:midpoint]
        lagging = [s for s in ordered[midpoint:] if s not in leading] or ordered[-1:]
    summary = f"Leading: {', '.join(leading)} | Lagging: {', '.join(lagging)}"
    return SectorReport(
        date=end_str,
        leading_sectors=leading,
        lagging_sectors=lagging,
        sector_scores=sector_scores,
        sector_trends=sector_trends,
        summary=summary,
    )
