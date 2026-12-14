# LVTrade-Research — LV Trade Researcher Agent (Architecture Blueprint v2)

Dedicated, modular multi-agent research platform supporting the **LV Trade Bot** with a single outbound recommendation path, two-stage Release Gate, independent append-only audit logging, and a closed execution-feedback loop.

## Key Features
- **Strict Integration Contracts ([src/schemas/](src/schemas/))**: Versioned Pydantic v2 contracts (`contracts.py`, `multi_agent.py`) for signals, risk sizing, sentiment, portfolio optimization, backtesting, Release Gate approvals, and execution feedback.
- **Data Ingestion & Cleaning ([src/data_ingestion/](src/data_ingestion/), [src/preprocessing/](src/preprocessing/))**: CSV/Parquet OHLCV loaders (`market_loader.py`), async Tavily live news connector (`tavily_news.py`), social stream normalizer (`social_loader.py`), OHLCV/text cleaning (`cleaning.py`), and technical feature engineering (`features.py`).
- **Analytics & ML Engines ([src/analytics/](src/analytics/), [src/ml_models/](src/ml_models/))**:
  - Trend & Regime Classifier (`trend_analyzer.py`, `trend_classifier.py`)
  - Walk-Forward Strategy Backtester (`strategy_tester.py`)
  - Historical Trade Data Miner (`trade_miner.py`)
  - Risk & Fractional Kelly Position Sizing (`risk_sizing.py`)
  - Sentiment Analyzer (`sentiment_analyzer.py`)
  - Constrained Mean-Variance Portfolio Optimizer (`portfolio_optimizer.py`)
- **Blueprint v2 Multi-Agent Core ([src/agents/](src/agents/), [src/core/](src/core/), [src/monitoring/](src/monitoring/))**:
  - `ResearchManager` directly orchestrating all 6 specialized leaf agents (coordinators removed) with checkpointed, resumable tasks (`resume_task`)
  - `SharedResearchCore` publishing live data-quality status (`< 5 min` freshness, completeness, source health) and storing live `LVTrade` execution feedback (`fills`, `slippage`, `realized P&L`, `rejects`)
  - `ReleaseGate` enforcing Gate 1 (Data Quality) + Gate 2 (Human Approval in User Portal) before any recommendation reaches external `LVTrade`
  - `HealthMonitor` and independent, append-only `LogAuditAnalyzer` reporting exclusively to the User Portal
- **Research, Portal & LVTrade APIs ([src/api/app.py](src/api/app.py))**: FastAPI service exposing `/health`, `/ready`, `/api/v1/research/*` (including `/backtest`, `/orchestrate`, `/tasks/{task_id}/resume`), `/api/v1/portal/{status,audit,audit/entries,reports,approvals}`, and `/api/v1/lvtrade/{recommendations,feedback}`.
- **Documentation & CI/CD**: [ARCHITECTURE_BLUEPRINT.md](docs/ARCHITECTURE_BLUEPRINT.md), [ARCHITECTURE_AND_ROADMAP.md](docs/ARCHITECTURE_AND_ROADMAP.md), [WORKSTREAMS_PLAN.md](docs/WORKSTREAMS_PLAN.md), GitHub Actions workflow in [.github/workflows/ci.yml](.github/workflows/ci.yml), and starter notebooks in `notebooks/`.

## Quickstart

### Local Python Setup
```powershell
python -m venv --system-site-packages .venv
.\.venv\Scripts\Activate.ps1
pip install -r requirements.txt
```

### Run Tests
```powershell
.\.venv\Scripts\python.exe -m pytest -v
```

### Start the API Service
```powershell
.\.venv\Scripts\python.exe -m uvicorn src.api.app:app --host 0.0.0.0 --port 8000 --reload
```
Open API docs at `http://localhost:8000/docs`.

### Run with Docker
```powershell
docker compose up --build
```
