# LVHub — Multi-Agent Research Platform for LVTrade (`v0.2.0`)

**LVHub** is a decoupled, multi-agent quantitative research platform supporting **LVTrade** (`D:\harsh\Trade tool`). It connects real NSE market data (Angel One SmartAPI), real market news (Tavily + OpenAI `gpt-4o-mini`), read-only LVTrade execution feedback, a two-stage Release Gate, and a live web dashboard.

---

## Architecture Diagram

```text
+---------------------------------------------------------------------------------+
|                              LVHub (v0.2.0)                                     |
|                                                                                 |
|  [16:00 IST] Daily Data Pipeline (src/data_ingestion/daily_pipeline.py)         |
|    ├── AngelOneFetcher (SmartAPI, 1 req/s) ──> data/raw/market/{date}/*.csv     |
|    └── TavilyNewsClient (URL dedup)        ──> data/raw/news/{date}/*.json      |
|                                                                                 |
|  [16:30 IST] ResearchManagerV2 (src/manager/manager.py)                         |
|    ├── MarketTrendAgentV2 (EMA/RSI/ATR/ADX/MACD + Sector Rotation)              |
|    ├── NewsSentimentAgentV2 (Batch gpt-4o-mini + keyword fallback)              |
|    ├── FeedbackIngester + PerformanceTracker (Read-only LVTrade trades.db)      |
|    └── DailyBriefSynthesizer (gpt-4o-mini) ──> DailyBrief                       |
|                                                 |                               |
|                                                 v                               |
|                              ReleaseGateV2 (src/gate/release_gate.py)           |
|                                ├── Gate 1: Freshness (<4h), Conf>30, No Errors  |
|                                └── Gate 2: Human Approval / Telegram Ready      |
|                                                 |                               |
|                                                 v                               |
|                   FastAPI + Vanilla HTML/Chart.js Dashboard (GET /)             |
+---------------------------------------------------------------------------------+
```

---

## Setup Instructions (Real API Keys)

1. **Clone & Create Virtual Environment**
   ```powershell
   git clone https://github.com/harshkushwah5/LVHub.git
   cd LVHub
   python -m venv .venv
   .\.venv\Scripts\Activate.ps1
   pip install -r requirements.txt
   ```

2. **Configure `.env`**
   ```powershell
   Copy-Item .env.example .env
   ```
   Fill in required keys in `.env` (never commit `.env`):
   - **PostgreSQL**: `DATABASE_URL=postgresql://postgres:YOUR_PASSWORD@localhost:5432/lvhub`
   - **Angel One (Read-Only)**: `LVTRADE_ENV_PATH=D:/harsh/Trade tool/.env` (reuses `ANGEL_API_KEY`, `ANGEL_CLIENT_CODE`, `ANGEL_MPIN`, `ANGEL_TOTP_SECRET` without copying secrets)
   - **Tavily Search**: `TAVILY_API_KEY=tvly-...`
   - **OpenAI**: `OPENAI_API_KEY=sk-...` (`OPENAI_MODEL=gpt-4o-mini`)
   - **LVTrade DB (Read-Only)**: `LVTRADE_DB_PATH=D:/harsh/Trade tool/data/trades.db`

3. **Run with Docker**
   ```powershell
   docker compose up --build
   ```

---

## CLI Commands Reference

Run via `python -m src.cli <command>`:

| Command | Description |
|---|---|
| `run [--symbol NIFTY]` | Run full `ResearchManagerV2` pipeline now (Data → Trend → Sentiment → Feedback → Synthesis → Gate). |
| `brief` | Print the latest `DailyBrief` JSON (`data/processed/briefs/latest.json`). |
| `gate status` | Show latest `ReleaseGateV2` status (also `gate approve --brief-id ID` / `gate reject --brief-id ID --reason TEXT`). |
| `trend [--symbol NIFTY] [--all]` | Run `MarketTrendAgentV2` on real stored OHLCV CSVs + sector rotation. |
| `sentiment [--verbose]` | Run `NewsSentimentAgentV2` on cached/live NSE news. |
| `run-historical` | Mine LVTrade `trades.db` & `daily_summary` read-only. |
| `run-strategy [--symbol SYM]` | 60/40 walk-forward comparison across EMA crossover, Donchian, and ATR trailing. |
| `run-all [--symbol SYM] [--approve]` | Legacy Day 2–6 pipeline + Markdown/CSV daily report. |
| `status` / `dashboard` | Agent health status and full CLI telemetry dashboard. |

---

## API Endpoints Reference (`src/api/app.py`)

Start server:
```powershell
.\.venv\Scripts\python.exe -m uvicorn src.api.app:app --host 0.0.0.0 --port 8000 --reload
```

- **Dashboard UI**: `GET /` (auto-refreshes every 5 minutes)
- **System**: `GET /api/health`, `GET /api/status`
- **Trend**: `GET /api/trend/latest`, `GET /api/trend/history?days=7`
- **Sentiment**: `GET /api/sentiment/latest`, `GET /api/sentiment/history?days=7`
- **Brief**: `GET /api/brief/latest`, `GET /api/brief/history?days=7`, `POST /api/brief/run`
- **Feedback**: `GET /api/feedback/recent`, `GET /api/feedback/performance`, `GET /api/feedback/accuracy`, `POST /api/feedback/ingest`
- **Gate**: `GET /api/gate/status`, `POST /api/gate/approve`
- **CSV Export**: `GET /api/export/csv?type=trend|sentiment|feedback&days=30`

---

## Dashboard Preview

> *Dashboard Screenshot Placeholder (`GET /` — System Health, Market Trend Chart, News Sentiment, Daily Brief, Trade Feedback P&L Chart, and Release Gate Status)*

---

## Phase 2 Completion Notes (`v0.2.0`)
- Real market data fetcher (`AngelOneFetcher`) with 1 req/sec rate limiting and CSV storage (`data/raw/market/`).
- Real NSE/stock news fetcher (`TavilyNewsClient`) with URL deduplication and JSON archiving (`data/raw/news/`).
- Real-data `MarketTrendAgentV2` (EMA20/50, RSI14, ATR14, ADX14, MACD, sector rotation).
- Batch `gpt-4o-mini` `NewsSentimentAgentV2` with keyword fallback, impact ranking, and sector breakdown.
- Read-only LVTrade `TradeReader` + `FeedbackIngester` (`data/feedback/feedback.db`) + `PerformanceTracker`.
- `ResearchManagerV2` + `DailyBriefSynthesizer` + `ReleaseGateV2` + 4:30 PM IST scheduler + 5:00 PM IST health alert.
- Full-stack HTML/Chart.js dashboard and `/api/*` + CSV export endpoints.

## Phase 3 Roadmap Preview
- Live Telegram Bot notifications for Gate 1/Gate 2 approvals.
- Interactive Gate 2 approval workflow directly inside the web dashboard.
- Automated Oracle Cloud deployment + multi-symbol NSE equity screener integration.
- Controlled LVTrade parameter promotion from Gate-2-approved briefs.
