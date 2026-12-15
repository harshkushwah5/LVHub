"""Agent and Manager module import & contract tests."""

from __future__ import annotations

from src.agents.base_agent import BaseAgent
from src.agents.historical.agent import HistoricalDataAgent
from src.agents.strategy.agent import StrategyTestingAgent
from src.core.database import SharedResearchCore
from src.integrations.openai_client import OpenAISummarizer
from src.integrations.tavily_client import TavilyNewsClient
from src.manager.manager import ALL_AGENT_KEYS, ResearchManager
from src.monitoring.audit_analyzer import LogAuditAnalyzer
from src.monitoring.health_monitor import HealthMonitor


def test_modular_agent_and_integration_exports() -> None:
    monitor = HealthMonitor()
    audit = LogAuditAnalyzer()
    core = SharedResearchCore(health_monitor=monitor)

    hist = HistoricalDataAgent(monitor, audit, core)
    strat = StrategyTestingAgent(monitor, audit, shared_core=core)

    assert isinstance(hist, BaseAgent)
    assert isinstance(strat, BaseAgent)
    assert "historical_data" in ALL_AGENT_KEYS
    assert "strategy_testing" in ALL_AGENT_KEYS
    assert ResearchManager is not None
    assert TavilyNewsClient is not None
    assert OpenAISummarizer is not None
