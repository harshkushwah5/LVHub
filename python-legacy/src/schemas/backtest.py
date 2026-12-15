"""Dataclass schemas for Day 18 Backtest Engine and Strategy Comparison."""

from __future__ import annotations

from dataclasses import asdict, dataclass
from typing import Any


@dataclass
class Signal:
    """Trading signal emitted by a strategy on a specific bar date."""

    date: str
    direction: str  # BUY / SELL
    reason: str

    def to_dict(self) -> dict[str, Any]:
        return asdict(self)


@dataclass
class BacktestResult:
    """Detailed backtest performance output for one strategy."""

    strategy_name: str
    symbol: str
    period: str
    total_trades: int
    win_rate: float
    gross_pnl: float
    net_pnl: float  # after charges
    max_drawdown: float
    sharpe_ratio: float
    avg_holding_days: float
    equity_curve: list[float]
    trades: list[dict[str, Any]]

    def to_dict(self) -> dict[str, Any]:
        return asdict(self)


@dataclass
class ComparisonReport:
    """Ranked comparison across multiple backtested strategies."""

    symbol: str
    period: str
    best_strategy: str
    rankings: list[dict[str, Any]]
    results: list[BacktestResult]

    def to_dict(self) -> dict[str, Any]:
        return {
            "symbol": self.symbol,
            "period": self.period,
            "best_strategy": self.best_strategy,
            "rankings": self.rankings,
            "results": [r.to_dict() for r in self.results],
        }
