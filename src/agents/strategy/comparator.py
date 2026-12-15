"""Strategy comparator ranking multiple strategies by risk-adjusted return."""

from __future__ import annotations

from datetime import UTC, date, datetime, timedelta
from pathlib import Path
from typing import Any

import pandas as pd

from src.agents.strategy.backtest_engine import run_backtest
from src.agents.strategy.strategies import STRATEGY_REGISTRY
from src.schemas.backtest import BacktestResult, ComparisonReport


def compare_strategies(
    strategies: list[str] | None = None,
    symbol: str = "NIFTY",
    period: tuple[str, str] | None = None,
    capital: float = 100_000.0,
    base_dir: str | Path = Path("data/raw/market"),
    data: pd.DataFrame | None = None,
) -> ComparisonReport:
    """Run multiple strategies on the same market data and rank by risk-adjusted return."""
    strat_names = strategies or list(STRATEGY_REGISTRY.keys())
    if period is None:
        end_d = datetime.now(UTC).date()
        start_d = end_d - timedelta(days=180)
        start_str, end_str = start_d.isoformat(), end_d.isoformat()
    else:
        start_str, end_str = period

    results: list[BacktestResult] = [
        run_backtest(
            strategy=name,
            symbol=symbol,
            start=start_str,
            end=end_str,
            capital=capital,
            base_dir=base_dir,
            data=data,
        )
        for name in strat_names
    ]

    ranked_results = sorted(
        results,
        key=lambda r: (r.sharpe_ratio, r.net_pnl, -r.max_drawdown),
        reverse=True,
    )
    rankings: list[dict[str, Any]] = [
        {
            "strategy_name": r.strategy_name,
            "total_return_pct": round(r.net_pnl / capital, 4) if capital > 0 else 0.0,
            "net_pnl": r.net_pnl,
            "sharpe_ratio": r.sharpe_ratio,
            "max_drawdown": r.max_drawdown,
            "win_rate": r.win_rate,
            "total_trades": r.total_trades,
        }
        for r in ranked_results
    ]
    best = ranked_results[0].strategy_name if ranked_results else "none"
    return ComparisonReport(
        symbol=symbol.upper(),
        period=f"{start_str}..{end_str}",
        best_strategy=best,
        rankings=rankings,
        results=ranked_results,
    )


__all__ = ["compare_strategies", "date"]
