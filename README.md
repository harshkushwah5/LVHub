# LVHub — Multi-Agent Research Platform for LVTrade (v0.1.0)

**LVHub** is a decoupled, multi-agent quantitative research platform supporting **LVTrade** (`D:\harsh\Trade tool`). It separates research, backtesting, news/sentiment analysis, and passive execution-feedback learning from live order execution, enforcing a strict two-stage **Release Gate** before any recommendation reaches LVTrade.

---

## Architecture Diagram

```text
+-----------------------------------------------------------------------------+
|                                  LVHub                                      |
|                                                                             |
|  +-----------------------+        +--------------------------------------+  |
|  |   Research Manager    |------->|        Shared Research Core          |  |
|  | (src/manager/         |        |  - PostgreSQL (asyncpg) / SQLite     |  |
|  |  manager.py)          |        |  - Freshness & Quality (<5 min)      |  |
|  +-----------+-----------+        |  - Execution Feedback & Confidence   |  |
|              |                    +------------------+-------------------+  |
|    +---------+---------+                             ^                      |
|    v         v         v                             | (read-only)          |
|  +-----+  +------+  +--------+               +-------+-------------------+  |
|  |Hist.|  |News/ |  |Strategy|               |   LVTrade (Separate Repo) |  |
|  |Data |  |Sent. |  |Testing |               |  - trades.db, fii_dii.csv |  |
|  +--+--+  +--+---+  +---+----+               |  - trend_results/         |  |
|     |        |          |                    +---------------------------+  |
|     +--------+----------+                                                   |
|              |                                                              |
|              v                                                              |
|  +-----------------------------------------------------------------------+  |
|  |                 Release Gate (src/gate/release_gate.py)               |  |
|  |  Gate 1: Data Quality + Min Sample Size + Sharpe/PF + Significance    |  |
|  |  Gate 2: Human Approval (Portal API or CLI Prompt)                    |  |
|  +----------------------------------+------------------------------------+  |
|                                     |                                       |
|                                     v                                       |
|                    Daily Reports (data/processed/reports/)                  |
|                    Append-Only Audit Log (LogAuditAnalyzer)                 |
+-----------------------------------------------------------------------------+
```

---

## Step-by-Step Setup Guide

1. **Clone the repository**
   ```powershell
   git clone https://github.com/harshkushwah5/LVHub.git
   cd LVHub
   ```
2. **Create and activate a virtual environment**
   ```powershell
   python -m venv .venv
   .\.venv\Scripts\Activate.ps1
   ```
3. **Install dependencies**
   ```powershell
   pip install -r requirements.txt
   ```
4. **Configure environment variables**
   ```powershell
   Copy-Item .env.example .env
   ```
   Edit `.env` (never commit `.env`):
   ```env
   DATABASE_URL=postgresql://postgres:YOUR_PASSWORD@localhost:5432/lvhub
   TAVILY_API_KEY=tvly-...
   OPENAI_API_KEY=sk-...
   LVTRADE_DB_PATH=D:/harsh/Trade tool/data/trades.db
   ```
5. **Verify installation**
   ```powershell
   .\.venv\Scripts\python.exe -m pytest -q
   ```

---

## CLI Commands Reference

Run commands via `python -m src.cli <command>`:

| Command | Description |
|---|---|
| `run-historical [--db-path PATH]` | Run `HistoricalDataAgent` against LVTrade's read-only DB (or sample bars) and store stats. |
| `run-strategy [--symbol SYM]` | Run 60/40 walk-forward validation across EMA crossover, Donchian, and ATR trailing; output MD & CSV reports. |
| `run-tavily [--query Q] [--symbol SYM]` | Search Tavily, print top 3 results, and save raw JSON to `data/raw/`. |
| `run-all [--symbol SYM] [--approve]` | Run full pipeline: Historical → News/Sentiment → Strategy → Release Gate → Feedback → Daily Report + Cost CSV. |
| `status` | Display runtime health status for all 6 agents and persistence backend. |
| `dashboard` | Show last run status, agent health, today's API usage, DB sizes, and next scheduled 16:00 IST run. |

---

## Configuration Guide (`config/settings.yaml`)

Settings load with precedence: **`os.environ` > `.env` > `config/settings.yaml` > field defaults**. See [docs/CONFIGURATION.md](docs/CONFIGURATION.md) for the full reference.

Key `config/settings.yaml` fields:
- `app_env`: `development` or `production` (enforces `X-API-Key` in production).
- `log_level`: Logging verbosity (`INFO`, `DEBUG`, `WARNING`).
- `lvhub_db_path`: Local SQLite fallback path (`data/lvhub_research.db`).
- `min_sample_size` / `min_significance_p_value`: Gate 1 statistical thresholds (`20` / `0.05`).
- `polling_interval_seconds`: Scheduler polling interval (`60`).
- `openai_model`: Default model for news summarization & sentiment (`gpt-4o-mini`).

---

## API Endpoints (`src/api/app.py`)

Start the FastAPI service:
```powershell
.\.venv\Scripts\python.exe -m uvicorn src.api.app:app --host 0.0.0.0 --port 8000 --reload
```

- `GET /health` & `GET /ready` — Liveness & readiness probes
- `POST /api/v1/research/trend` — Market trend & regime signal
- `POST /api/v1/research/risk-sizing` — VaR/CVaR & fractional Kelly sizing
- `POST /api/v1/research/sentiment` & `POST /api/v1/research/sentiment/live` — News/social & live Tavily sentiment
- `POST /api/v1/research/portfolio/optimize` — Constrained mean-variance weights
- `POST /api/v1/research/mining/trades` — Historical trade diagnostics
- `POST /api/v1/research/backtest` — Strategy backtest endpoint
- `POST /api/v1/research/orchestrate` & `POST /api/v1/research/tasks/{task_id}/resume` — Full Research Manager cycle & checkpoint resume
- `GET /api/v1/portal/{status,audit,audit/entries,reports,approvals}` & `POST /api/v1/portal/approvals/{release_id}` — User Portal & Gate 2 approvals
- `GET /api/v1/lvtrade/recommendations` & `POST /api/v1/lvtrade/feedback` — Approved recommendations & execution feedback

---

## Troubleshooting

- **`TavilyNotConfiguredError` / 503 on `/sentiment/live`**: Set `TAVILY_API_KEY` in `.env`.
- **`OpenAINotConfiguredError`**: Set `OPENAI_API_KEY` in `.env`; the pipeline automatically falls back to lexicon sentiment when unset.
- **PostgreSQL `socket.gaierror` or auth error**: Verify PostgreSQL 18 is running on `localhost:5432`, database `lvhub` exists, and `DATABASE_URL` in `.env` has the right password.
- **`LVTrade database not found`**: Check `LVTRADE_DB_PATH` in `.env` points to `D:/harsh/Trade tool/data/trades.db`.
- **Scheduler skipped run**: Agents are blocked during NSE market hours (`09:15–15:30 IST` Mon–Fri) by design; runs occur at `16:00 IST`.

---

## Roadmap
- **v0.1.0 (Complete)**: Core config, PostgreSQL/SQLite persistence, Historical/Strategy/News agents, Release Gate, CLI & 4 PM IST scheduler, passive Execution Feedback Loop.
- **Phase 2**: See [docs/PHASE2_PLAN.md](docs/PHASE2_PLAN.md).
