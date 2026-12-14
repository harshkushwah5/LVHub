# LVHub Architecture (Blueprint v2)

LVHub is a decoupled multi-agent research platform supporting **LVTrade** (`D:\harsh\Trade tool`).

## Core Components
- **Research Manager** (`src/manager/manager.py`, `src/agents/research_manager.py`): Orchestrates specialized research agents with checkpointed, resumable execution.
- **Agents** (`src/agents/`):
  - `HistoricalDataAgent` (`src/agents/historical/agent.py`): Reads LVTrade trade history read-only, computes per-strategy stats, and stores results in LVHub's database.
  - `StrategyTestingAgent` (`src/agents/strategy/agent.py`): Runs backtests, compares strategy parameterizations, and loads LVTrade backtest harness outputs.
  - `MarketTrendAgent`, `NewsSentimentAgent`, `RiskAgent`, `TradeAnalysisAgent`: Additional Blueprint v2 specialized agents.
- **Shared Research Core** (`src/core/database.py`, `src/core/shared_core.py`): Async PostgreSQL (`asyncpg`) / SQLite connector, live data-quality status, and LVTrade execution-feedback store.
- **Release Gate** (`src/gate/release_gate.py`, `src/agents/release_gate.py`): Enforces Gate 1 (data quality + sample size + statistical significance) and Gate 2 (human approval via Portal API or CLI prompt).
- **Integrations** (`src/integrations/`): Async Tavily search (`tavily_client.py`) and OpenAI summarization (`openai_client.py`).
