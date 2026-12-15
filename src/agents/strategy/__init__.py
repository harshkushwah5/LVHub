"""Strategy Testing Agent package."""

from src.agents.strategy.agent import StrategyTestingAgent, StrategyTestingAgentV2
from src.agents.strategy.backtest_engine import run_backtest
from src.agents.strategy.comparator import compare_strategies

__all__ = [
    "StrategyTestingAgent",
    "StrategyTestingAgentV2",
    "compare_strategies",
    "run_backtest",
]
