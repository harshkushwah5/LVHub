"""Market data, historical trade log, and synthetic PoC data loaders."""

from __future__ import annotations

from datetime import datetime, timedelta, timezone
from pathlib import Path

import numpy as np
import pandas as pd

from src.schemas.contracts import MarketRegime, OHLCVBar, TradeRecord


def load_ohlcv_file(path: Path) -> list[OHLCVBar]:
    """Load OHLCV bars from a CSV or Parquet file into validated contracts."""
    if not path.exists():
        raise FileNotFoundError(f"Market data file not found: {path}")

    df = pd.read_parquet(path) if path.suffix.lower() == ".parquet" else pd.read_csv(path)
    df["timestamp"] = pd.to_datetime(df["timestamp"], utc=True)
    df = df.sort_values("timestamp").drop_duplicates(subset=["timestamp"])

    return [
        OHLCVBar(
            timestamp=row.timestamp.to_pydatetime(),
            open=float(row.open),
            high=float(row.high),
            low=float(row.low),
            close=float(row.close),
            volume=float(row.volume),
        )
        for row in df.itertuples(index=False)
    ]


def save_ohlcv_parquet(bars: list[OHLCVBar], path: Path) -> Path:
    """Persist validated OHLCV bars to Parquet."""
    path.parent.mkdir(parents=True, exist_ok=True)
    df = pd.DataFrame([bar.model_dump() for bar in bars])
    df.to_parquet(path, index=False)
    return path


def generate_synthetic_ohlcv(
    n_bars: int = 120,
    start_price: float = 100.0,
    drift: float = 0.001,
    volatility: float = 0.015,
    seed: int = 42,
    timeframe_minutes: int = 60,
) -> list[OHLCVBar]:
    """Generate deterministic synthetic OHLCV bars for testing and PoC demos."""
    rng = np.random.default_rng(seed)
    start_time = datetime(2026, 1, 1, tzinfo=timezone.utc)
    bars: list[OHLCVBar] = []
    price = start_price

    for idx in range(n_bars):
        ret = float(rng.normal(drift, volatility))
        open_p = price
        close_p = max(0.01, open_p * float(np.exp(ret)))
        wick_up = abs(float(rng.normal(0.0, volatility * 0.5)))
        wick_down = abs(float(rng.normal(0.0, volatility * 0.5)))
        high_p = max(open_p, close_p) * (1.0 + wick_up)
        low_p = max(0.005, min(open_p, close_p) * (1.0 - wick_down))
        volume = float(rng.uniform(500.0, 5000.0))

        bars.append(
            OHLCVBar(
                timestamp=start_time + timedelta(minutes=idx * timeframe_minutes),
                open=round(open_p, 6),
                high=round(high_p, 6),
                low=round(low_p, 6),
                close=round(close_p, 6),
                volume=round(volume, 2),
            )
        )
        price = close_p

    return bars


def generate_synthetic_trades(n_trades: int = 30, seed: int = 7) -> list[TradeRecord]:
    """Generate sample historical trade logs for mining diagnostics."""
    rng = np.random.default_rng(seed)
    symbols = ["BTCUSDT", "ETHUSDT", "SOLUSDT"]
    regimes = [
        MarketRegime.BULL_TRENDING,
        MarketRegime.SIDEWAYS_RANGE,
        MarketRegime.HIGH_VOLATILITY,
    ]
    base_time = datetime(2026, 1, 1, tzinfo=timezone.utc)
    trades: list[TradeRecord] = []

    for idx in range(n_trades):
        sym = symbols[idx % len(symbols)]
        regime = regimes[idx % len(regimes)]
        entry_p = float(rng.uniform(80.0, 200.0))
        # Slightly better expectancy in bull_trending for realistic mining output
        edge = 0.012 if regime == MarketRegime.BULL_TRENDING else -0.003
        ret = float(rng.normal(edge, 0.025))
        exit_p = max(0.1, entry_p * (1.0 + ret))
        qty = float(rng.uniform(1.0, 5.0))
        fees = round(entry_p * qty * 0.001, 4)
        pnl = round((exit_p - entry_p) * qty - fees, 4)
        entry_t = base_time + timedelta(hours=idx * 4)
        exit_t = entry_t + timedelta(hours=2)

        trades.append(
            TradeRecord(
                trade_id=f"trd-{idx + 1:04d}",
                symbol=sym,
                side="buy",
                entry_time=entry_t,
                exit_time=exit_t,
                entry_price=round(entry_p, 4),
                exit_price=round(exit_p, 4),
                quantity=round(qty, 4),
                pnl=pnl,
                fees=fees,
                strategy_id="momentum-v1",
                regime_at_entry=regime,
            )
        )

    return trades
