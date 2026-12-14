# LVTrade-Research — Phased Workstreams Plan (WS1–WS4)

This document maps the 4-workstream delivery plan onto the `LVTrade-Research` codebase and defines concrete milestones, ownership boundaries, and exit criteria.

---

## Workstream 1: Single Agent MVP *(Completed in PoC)*

| Deliverable | Implementation | Status |
| :--- | :--- | :--- |
| Finalize single-agent architecture & contracts | `docs/ARCHITECTURE_AND_ROADMAP.md`, `src/schemas/contracts.py` | Done |
| Set up dev environment & CI/CD pipeline | `.venv`, `requirements.txt`, `.github/workflows/ci.yml` | Done |
| Data ingestion scripts (market, news, social) | `src/data_ingestion/market_loader.py`, `tavily_news.py`, `social_loader.py` | Done |
| Data cleaning & preprocessing modules | `src/preprocessing/cleaning.py`, `features.py` | Done |
| Starter analysis notebooks | `notebooks/{data_exploration,feature_engineering,model_training}/*.ipynb` | Done |
| Integrate Tavily API for news sentiment | `TavilyNewsClient` + `POST /api/v1/research/sentiment/live` | Done |
| Unit/integration tests & documentation | `tests/*.py`, `README.md`, `docs/` | Done |

**Milestone**: Single agent MVP ready with end-to-end analysis, FastAPI serving, and automated CI tests.

---

## Workstream 2: Microservices Refactoring *(Next)*

### Objectives
- Split the monolithic FastAPI service into independently deployable services while keeping `src/schemas/contracts.py` as the shared contract layer:
  1. `ingestion-service`: Market feeds, Tavily news polling, social stream normalization.
  2. `analytics-service`: Trend/regime classification, risk & position sizing, portfolio optimization.
  3. `backtest-service`: Walk-forward backtesting & historical trade-mining diagnostics.
- Replace `InMemoryEventBus` with `KafkaEventBusAdapter` (or RabbitMQ) backed by Docker Compose broker containers.
- Expose per-service Dockerfiles and multi-service `docker-compose.yml` with healthchecks and dead-letter topics.

### Exit Criteria
- Each microservice runs in its own container and communicates asynchronously via Kafka/RabbitMQ.
- Backtesting module computes out-of-sample Sharpe, max drawdown, turnover, and expectancy lift.
- Integration tests verify broker message passing and DLQ behavior.

---

## Workstream 3: Multi-Agent POC

### Objectives
- Formalize inter-agent protocol (`InsightEnvelope` with `correlation_id`, `producer`, `ttl_seconds`, `schema_version`).
- Launch 2 specialized agents operating over the shared event bus:
  1. **News & Sentiment Agent** (Tavily + social streams → `research.signals.v1`)
  2. **Technical Trend & Regime Agent** (OHLCV features + ML classifier → `research.signals.v1`)
- Add orchestrator/aggregator + structured monitoring (latency, freshness, agreement/disagreement rate).
- Pilot on a subset of symbols in shadow mode alongside LV Trade Bot and measure lift.

### Exit Criteria
- 2-agent POC passes shadow-mode trials with < 500ms p95 internal signal aggregation and zero unhandled schema failures.

---

## Workstream 4: Multi-Agent Scale Out

### Objectives
- Add specialized **Risk & Position Sizing Agent** and **Portfolio Optimization Agent** (4+ specialized agents total).
- Implement circuit breakers, TTL staleness fallbacks, and automatic failover/recovery when an agent degrades.
- Connect consolidated research outputs into the live LV Trade Bot execution loop via A/B capital slicing.
- Benchmark throughput, end-to-end latency, and trading performance lift (Sharpe, drawdown, profit factor).

### Exit Criteria
- Stable 4+ agent system running in production with automated alerting, failover, and measurable trading lift.

---

## Cross-Workstream Engineering Guardrails
1. **Loose Coupling**: Agents communicate strictly via versioned contracts (`src/schemas/contracts.py`) and topics; no shared mutable in-memory state.
2. **Failure Isolation**: Stale or unavailable agent outputs expire via `ttl_seconds` and trigger conservative fallback sizing in the trading bot.
3. **Observability**: Track `/health`, `/ready`, DLQ depth, inference latency, and model drift per agent.
4. **Anti-Feature-Creep**: Keep each agent focused on one analytical responsibility; add new data sources via dedicated ingestion adapters.
