# LVHub — Multi-Agent Research System for LVTrade (Blueprint v2)

Dedicated, modular multi-agent research platform supporting **LVTrade** (`D:\harsh\Trade tool`) with a single outbound recommendation path, two-stage Release Gate, independent append-only audit logging, PostgreSQL/SQLite persistence, and a closed execution-feedback loop.

## Architecture Overview
- **Research Manager** (`src/manager/manager.py`, `src/agents/research_manager.py`): Orchestrates specialized agents with checkpointed, resumable tasks (`run_research_cycle`, `resume_task`).
- **Specialized Agents** (`src/agents/`):
  - **Historical Data Agent** (`src/agents/historical/agent.py`): Reads LVTrade's SQLite database in read-only mode, computes win rate, avg P&L, best/worst trades, and per-strategy stats, and stores results in LVHub's database.
  - **Strategy Testing Agent** (`src/agents/strategy/agent.py`): Runs walk-forward backtests, compares parameterizations, and loads existing LVTrade backtest harness results.
  - **Market Trend, News Sentiment, Risk & Trade Analysis Agents**: Full Blueprint v2 coverage.
- **Shared Research Core** (`src/core/database.py`, `src/core/shared_core.py`): Async PostgreSQL (`asyncpg`) and SQLite persistence, live data-quality evaluation (`< 5 min` freshness), and LVTrade execution-feedback tracking.
- **Integrations** (`src/integrations/`): Async Tavily search (`tavily_client.py`) and OpenAI summarization (`openai_client.py`).
- **Release Gate** (`src/gate/release_gate.py`, `src/agents/release_gate.py`): Enforces Gate 1 (data quality, minimum sample size, statistical significance) and Gate 2 (human approval via Portal API or CLI prompt) before any recommendation reaches LVTrade.
- **Log & Audit**: Independent, append-only `LogAuditAnalyzer` and `HealthMonitor`.

## Setup Instructions

```powershell
git clone https://github.com/harshkushwah5/LVHub.git
cd LVHub
python -m venv .venv
.\.venv\Scripts\Activate.ps1
pip install -r requirements.txt
Copy-Item .env.example .env
```

Edit `.env` with your keys and database URL:
```env
DATABASE_URL=postgresql://postgres:YOUR_PASSWORD@localhost:5432/lvhub
TAVILY_API_KEY=tvly-...
OPENAI_API_KEY=sk-...
LVTRADE_DB_PATH=D:/harsh/Trade tool/data/trades.db
```

## How to Run

### Run Tests
```powershell
.\.venv\Scripts\python.exe -m pytest -v
```

### Start the API Service
```powershell
.\.venv\Scripts\python.exe -m uvicorn src.api.app:app --host 0.0.0.0 --port 8000 --reload
```
Open API docs at `http://localhost:8000/docs`.

### Run Agents Programmatically
```python
import asyncio
from src.core.config import get_settings
from src.core.database import SharedResearchCore
from src.agents.historical.agent import HistoricalDataAgent
from src.monitoring.audit_analyzer import LogAuditAnalyzer
from src.monitoring.health_monitor import HealthMonitor

async def main():
    cfg = get_settings()
    core = SharedResearchCore(HealthMonitor(), database_url=cfg.database_url)
    await core.initialize_db()
    agent = HistoricalDataAgent(HealthMonitor(), LogAuditAnalyzer(), core, lvtrade_db_path=cfg.lvtrade_db_path)
    stats = await agent.ingest_lvtrade_history()
    print(stats)

asyncio.run(main())
```

### Run with Docker
```powershell
docker compose up --build
```

## Roadmap
- **Phase 1 (Current)**: Core config (YAML + `.env`), PostgreSQL/SQLite persistence, `BaseAgent`, Historical Data & Strategy Testing agents, Tavily + OpenAI clients, Release Gate.
- **Phase 2**: Live scheduled polling against LVTrade DB, automated daily research reports, Portal UI for Gate 2 approvals.
- **Phase 3**: Full multi-agent orchestration with live execution-feedback tuning and automated strategy ranking.
