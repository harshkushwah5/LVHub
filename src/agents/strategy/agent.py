"""Strategy Testing Agent module (v1 StrategyTestingAgent + Day 18 StrategyTestingAgentV2)."""

from __future__ import annotations

import json
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any

from src.agents.leaf_agents import StrategyTestingAgent
from src.agents.strategy.backtest_engine import run_backtest
from src.agents.strategy.comparator import compare_strategies
from src.agents.strategy.strategies import STRATEGY_REGISTRY


class StrategyTestingAgentV2:
    """Weekly real-data backtesting agent comparing strategies over 6 months of OHLCV data."""

    def __init__(
        self,
        raw_market_dir: str | Path = Path("data/raw/market"),
        processed_backtests_dir: str | Path = Path("data/processed/backtests"),
    ) -> None:
        self.raw_market_dir = Path(raw_market_dir)
        self.processed_backtests_dir = Path(processed_backtests_dir)

    def run_single(
        self,
        strategy: str = "ema_crossover",
        symbol: str = "NIFTY",
        lookback_days: int = 180,
        target_date: str | None = None,
    ) -> dict[str, Any]:
        """Run a single strategy backtest over `lookback_days` and persist result."""
        end_d = datetime.strptime(target_date, "%Y-%m-%d").date() if target_date else datetime.now(UTC).date()
        start_d = end_d - timedelta(days=lookback_days)
        res = run_backtest(
            strategy=strategy,
            symbol=symbol,
            start=start_d.isoformat(),
            end=end_d.isoformat(),
            base_dir=self.raw_market_dir,
        )
        return res.to_dict()

    def run_weekly_comparison(
        self,
        symbol: str = "NIFTY",
        strategies: list[str] | None = None,
        lookback_days: int = 180,
        target_date: str | None = None,
    ) -> dict[str, Any]:
        """Backtest all strategies on latest 6 months of data and save ComparisonReport JSON."""
        end_d = datetime.strptime(target_date, "%Y-%m-%d").date() if target_date else datetime.now(UTC).date()
        start_d = end_d - timedelta(days=lookback_days)
        date_str = end_d.isoformat()

        comp = compare_strategies(
            strategies=strategies or list(STRATEGY_REGISTRY.keys()),
            symbol=symbol,
            period=(start_d.isoformat(), date_str),
            base_dir=self.raw_market_dir,
        )
        payload = {
            "date": date_str,
            "generated_at": datetime.now(UTC).isoformat(),
            **comp.to_dict(),
        }
        self.processed_backtests_dir.mkdir(parents=True, exist_ok=True)
        out_path = self.processed_backtests_dir / f"{date_str}.json"
        out_path.write_text(json.dumps(payload, indent=2), encoding="utf-8")
        (self.processed_backtests_dir / "latest.json").write_text(
            json.dumps(payload, indent=2), encoding="utf-8"
        )
        return {**payload, "output_path": str(out_path)}


__all__ = ["StrategyTestingAgent", "StrategyTestingAgentV2"]
