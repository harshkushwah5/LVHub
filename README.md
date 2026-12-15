# LVHub — Multi-Agent Research System (`v0.3.0`)

LVHub is an autonomous multi-agent market research, backtesting, and execution-feedback system built for **LVTrade**. It collects real NSE market data and news, runs technical trend and sentiment analysis, evaluates strategies, tracks paper-trading feedback in read-only mode, validates outputs through a Release Gate, and delivers briefs via Telegram and a web dashboard.

---

## Architecture Overview

```text
Angel One SmartAPI ──► Data Pipeline ──► MarketTrendAgentV2 ──┐
Tavily Search API  ──► Data Pipeline ──► NewsSentimentAgentV2 ┼─► ResearchManagerV2 ─► ReleaseGateV2 ─► Telegram / UI
LVTrade trades.db  ──► TradeReader (RO) ─► Feedback & Portfolio┘         ▲
                                                                   StrategyAgentV2 (Weekly Backtest)
```

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for full component, data-flow, agent-interaction, and database schema diagrams.

---

## Quick Start (Local)

```bash
git clone https://github.com/harshkushwah5/LVHub.git
cd LVHub
python -m venv .venv
.venv\Scripts\activate      # Windows (or source .venv/bin/activate on Linux/macOS)
pip install -r requirements.txt
copy .env.example .env      # Fill in API keys
uvicorn src.api.app:app --reload --port 8000
```

Open the dashboard at `http://127.0.0.1:8000/`.

---

## CLI Commands Reference

```bash
# Run full daily research pipeline (Data -> Trend -> Sentiment -> Feedback -> Gate)
python -m src.cli run

# View latest Daily Brief or Release Gate status
python -m src.cli brief
python -m src.cli gate status

# Technical trend analysis (single symbol or all indices + sector rotation)
python -m src.cli trend --symbol NIFTY
python -m src.cli trend --all

# News sentiment analysis
python -m src.cli sentiment --verbose

# Strategy backtesting
python -m src.cli backtest --strategy ema_crossover --symbol NIFTY

# Watchlist management
python -m src.cli watchlist
python -m src.cli watchlist add RELIANCE --token 2885 --sector ENERGY --reason "High ATR"
python -m src.cli watchlist remove RELIANCE

# System health & scheduler
python -m src.cli dashboard
python -m src.cli status
```

---

## API Endpoints Reference

| Method | Endpoint | Description | Sample Response |
| :--- | :--- | :--- | :--- |
| `GET` | `/` | Single-page HTML Dashboard | `200 text/html` |
| `GET` | `/api/health` | Overall system health & agents | `{"status": "healthy", "agents": [...]}` |
| `GET` | `/api/health/circuits` | Circuit breaker states | `{"circuits": {"angel": {"state": "CLOSED"}}}` |
| `GET` | `/api/monitoring/summary` | Full health, 24h API calls, error rates, uptime, costs | `{"uptime_30d_pct": 100.0, "costs": {...}}` |
| `GET` | `/api/costs` | Daily & monthly OpenAI / Tavily / Angel cost breakdown | `{"daily": {"cost_inr": 1.25}, "monthly": {...}}` |
| `GET` | `/api/trend/latest` | Latest NIFTY `TrendReport` | `{"symbol": "NIFTY", "trend": "BULLISH", "confidence": 82}` |
| `GET` | `/api/sentiment/latest` | Latest `SentimentReport` | `{"overall_sentiment": "POSITIVE", "overall_score": 0.45}` |
| `GET` | `/api/brief/latest` | Latest `DailyBrief` | `{"date": "2026-12-21", "synthesis": "...", "recommendations": [...]}` |
| `POST` | `/api/brief/run` | Trigger daily research pipeline | `{"brief": {...}, "gate": {...}}` |
| `GET` | `/api/feedback/performance` | 30-day LVTrade performance summary | `{"total_trades": 12, "net_pnl": 4500.0}` |
| `GET` | `/api/watchlist` | Configured watchlist + latest analysis | `{"count": 10, "items": [...], "latest_analysis": {...}}` |
| `POST` | `/api/watchlist/add` | Add symbol to `config/watchlist.yaml` | `{"status": "added", "item": {...}}` |
| `DELETE` | `/api/watchlist/{symbol}` | Remove symbol from watchlist | `{"status": "removed", "symbol": "MCX"}` |
| `GET` | `/api/watchlist/report` | Watchlist breakout/reversal/volume ranking | `{"analyzed_count": 10, "stocks": [...]}` |
| `GET` | `/api/portfolio` | Read-only open positions, sector exposure, risk warnings | `{"position_count": 3, "unrealized_pnl": 1800.0}` |
| `GET` | `/api/backtest/latest` | Latest strategy comparison report | `{"best_strategy": "ema_crossover", "results": [...]}` |

---

## Telegram Setup Guide

1. Message `@BotFather` on Telegram and run `/newbot` to obtain `TELEGRAM_BOT_TOKEN`.
2. Send a message to your bot, then query `https://api.telegram.org/bot<TOKEN>/getUpdates` to get your `TELEGRAM_CHAT_ID`.
3. Add both values to `.env`:
   ```env
   TELEGRAM_BOT_TOKEN=123456789:ABC...
   TELEGRAM_CHAT_ID=987654321
   ```
4. In production (`LVHUB_ENV=prod`), `TELEGRAM_ENABLED=True` is enabled automatically.

---

## Deployment Guide

### Docker Compose (Local / Dev)
```bash
docker compose up -d --build
```

### Oracle Cloud (Production)
1. Provision an Ubuntu VM and run the idempotent setup script:
   ```bash
   sudo bash deploy/setup.sh
   ```
2. Edit `/opt/lvhub/.env` with `LVHUB_ENV=prod` and your API keys.
3. Configure Cloudflare Tunnel + Access using `deploy/cloudflared/setup.sh` (see `docs/deployment.md`), or run production Docker Compose:
   ```bash
   docker compose -f docker-compose.yml -f docker-compose.prod.yml up -d --build
   ```
4. Schedule daily backups via cron (`0 2 * * * /opt/lvhub/deploy/backup.sh`) and pull updates with `bash deploy/update.sh`.

---

## Troubleshooting

- **`DuplicateRunError: Pipeline lock already held`**: A previous run crashed without releasing `data/pipeline.lock`. Verify no `lvhub` process is active and remove `data/pipeline.lock`; `PipelineStateMachine` will resume from the last completed step.
- **OpenAI Rate Limit / Timeout**: LVHub automatically falls back to deterministic keyword sentiment scoring and template synthesis while logging a warning.
- **`trades.db` Locked / Missing**: `TradeReader` opens LVTrade's SQLite DB in read-only mode and degrades gracefully with empty results if locked or absent.
- **Angel One Rate Limits**: `angel_fetcher.py` enforces a 1 req/sec rate gate; if Angel API is down, `ResearchManagerV2` falls back to cached market data (< 24h) marked `STALE`.

---

## Contributing

1. Create a feature branch from `main` (`git checkout -b feature/my-change`).
2. Keep `.env` and API keys out of git commits.
3. Add type hints, docstrings, and unit tests for all new code.
4. Run `ruff check src/ tests/`, `ruff format src/ tests/`, and `pytest -q` before opening a PR.
