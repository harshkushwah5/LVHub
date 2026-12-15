"""Watchlist-wide technical trend analyzer ranking stocks and flagging breakouts/volume."""

from __future__ import annotations

import json
from datetime import UTC, date, datetime, timedelta
from pathlib import Path
from typing import Any

import pandas as pd

from src.agents.market_trend.analyzer import analyze_trend
from src.core.watchlist import WatchlistManager
from src.data_ingestion.storage import load_market_data


def analyze_watchlist(
    watchlist_path: str | Path = Path("config/watchlist.yaml"),
    raw_market_dir: str | Path = Path("data/raw/market"),
    processed_watchlist_dir: str | Path | None = Path("data/processed/watchlist"),
    target_date: str | None = None,
    lookback_days: int = 90,
) -> dict[str, Any]:
    """Run trend analysis on each watchlist stock, rank by strength/momentum/volume, and flag signals."""
    items = WatchlistManager(watchlist_path).get_watchlist()
    end_d = date.fromisoformat(target_date[:10]) if target_date else datetime.now(UTC).date()
    start_d = end_d - timedelta(days=lookback_days)
    date_str = end_d.isoformat()

    stocks: list[dict[str, Any]] = []
    breakouts: list[str] = []
    reversals: list[str] = []
    unusual_volume: list[str] = []
    errors: list[str] = []

    for item in items:
        df = load_market_data(item.symbol, (start_d.isoformat(), date_str), base_dir=raw_market_dir)
        if df.empty or len(df) < 5:
            errors.append(f"{item.symbol}: insufficient market data")
            continue

        try:
            rep = analyze_trend(item.symbol, base_dir=raw_market_dir, target_date=date_str, df=df)
        except Exception as exc:
            errors.append(f"{item.symbol}: {exc}")
            continue

        closes = pd.to_numeric(df["close"], errors="coerce").dropna()
        vols = pd.to_numeric(df["volume"], errors="coerce").dropna()
        last_close = float(closes.iloc[-1]) if not closes.empty else 1.0
        atr_pct = round((rep.atr14 / last_close) * 100.0, 2) if last_close > 0 else 0.0

        last_vol = float(vols.iloc[-1]) if not vols.empty else 0.0
        avg_vol = float(vols.tail(20).mean()) if not vols.empty else 0.0
        vol_ratio = round(last_vol / avg_vol, 2) if avg_vol > 0 else 1.0

        prev_20_high = float(closes.iloc[:-1].tail(20).max()) if len(closes) > 1 else last_close
        is_breakout = last_close > prev_20_high and rep.trend == "BULLISH"
        is_reversal = abs(rep.ema20 - rep.ema50) / max(last_close, 1.0) < 0.005 and rep.rsi14 > 50
        is_unusual_vol = vol_ratio >= 1.8

        flags: list[str] = []
        if is_breakout:
            flags.append("BREAKOUT")
            breakouts.append(item.symbol)
        if is_reversal:
            flags.append("REVERSAL")
            reversals.append(item.symbol)
        if is_unusual_vol:
            flags.append("UNUSUAL_VOLUME")
            unusual_volume.append(item.symbol)

        rank_score = round(rep.confidence + rep.adx14 * 0.5 + vol_ratio * 10.0, 2)
        stocks.append(
            {
                "symbol": item.symbol,
                "sector": item.sector,
                "token": item.token,
                "trend": rep.trend,
                "confidence": rep.confidence,
                "rsi14": rep.rsi14,
                "atr14": rep.atr14,
                "atr_pct": atr_pct,
                "adx14": rep.adx14,
                "volume": int(last_vol),
                "volume_ratio": vol_ratio,
                "signal": ", ".join(flags) if flags else rep.trend,
                "flags": flags,
                "rank_score": rank_score,
                "trend_report": rep.to_dict(),
            }
        )

    ranked = sorted(stocks, key=lambda s: s["rank_score"], reverse=True)
    report = {
        "date": date_str,
        "total_watchlist": len(items),
        "analyzed_count": len(ranked),
        "breakouts": breakouts,
        "reversals": reversals,
        "unusual_volume": unusual_volume,
        "stocks": ranked,
        "errors": errors,
    }

    if processed_watchlist_dir is not None:
        out_dir = Path(processed_watchlist_dir)
        out_dir.mkdir(parents=True, exist_ok=True)
        (out_dir / f"{date_str}.json").write_text(json.dumps(report, indent=2), encoding="utf-8")
        (out_dir / "latest.json").write_text(json.dumps(report, indent=2), encoding="utf-8")

    return report
