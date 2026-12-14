# LV Trade Researcher Agent — Architecture, Integration & Roadmap

> **Current Implemented State (`v0.1.0`)**:
> - **Core & Persistence**: YAML + `.env` config (`src/config.py`), async PostgreSQL (`asyncpg`) + SQLite store (`src/core/shared_core.py`), rotating JSON logger (`src/core/logging.py`), and API cost tracker (`src/core/cost_tracker.py`).
> - **Agents & Manager**: `BaseAgent`, `HistoricalDataAgent` (read-only LVTrade `trades.db` & `daily_summary`), `StrategyTestingAgent` (60/40 walk-forward across `ema_crossover`, `donchian`, `atr_trailing` + `research/trend_results/summary.csv` loader), `NewsSentimentAgent` (Tavily daily cache + OpenAI `gpt-4o-mini` sentiment), `MarketTrendAgent`, `RiskAgent`, `TradeAnalysisAgent`, and `ResearchManager`.
> - **Release Gate & Feedback**: Two-stage `ReleaseGate` (Gate 1 data quality/Sharpe/PF/significance + Gate 2 Portal/CLI approval + append-only audit log) and passive `FeedbackIngester` + `PerformanceTracker` (`src/feedback/`).
> - **Automation**: CLI (`src/cli.py`), 4:00 PM IST scheduler with market-hours guard & 5-min retry (`src/scheduler.py`), and Windows Task Scheduler setup (`scripts/setup_scheduler.ps1`).

## 1. Objective & Scope

The **LV Trade Researcher Agent** (`LVTrade-Research`) is a dedicated, decoupled research and intelligence service designed to support and continuously improve the **LV Trade Bot**. Rather than embedding heavy data mining, machine learning, and portfolio optimization inside the latency-sensitive execution loop, the researcher agent handles analytical workloads asynchronously and exposes actionable, schema-validated insights to the trading bot.

### Core Capabilities
1. **Market Trend Analysis**: Multi-horizon trend detection, momentum scoring, and market regime classification (`bull_trending`, `bear_trending`, `sideways_range`, `high_volatility`).
2. **Historical Data Mining**: Mining past market feeds and bot trade logs for strategy performance patterns, edge decay, drawdown clusters, and win-rate/expectancy by regime.
3. **Risk Analysis & Position Sizing**: Volatility estimation (EWMA / realized vol), Value-at-Risk (VaR / CVaR), maximum drawdown tracking, and fractional Kelly / volatility-targeted position sizing recommendations.
4. **Sentiment Analysis**: Aggregating and scoring sentiment signals from news headlines and social media streams with decay-weighted confidence.
5. **Continuous Portfolio Optimization**: Mean-variance / risk-parity weight suggestions, correlation awareness, turnover constraints, and rebalancing triggers.

### Out of Scope (Owned by LV Trade Bot)
- Low-latency order routing, exchange WebSocket execution, and order book matching.
- Hard exchange-level kill switches and real-time margin enforcement (though the researcher supplies advisory risk limits).

---

## 2. Why Separate the Researcher Agent?

Decoupling `LVTrade-Research` from the main trading bot provides five structural advantages:

| Principle | Benefit |
| :--- | :--- |
| **Modularity** | Execution logic and research/ML code remain cleanly separated in independent repositories with distinct release cycles. |
| **Scalability** | Research workloads (backtests, feature pipelines, ML training) can scale CPU/GPU and memory independently without risking latency spikes in order execution. |
| **Flexibility** | Data scientists can experiment rapidly with new models, features, and hyperparameters in notebooks without touching production trading code. |
| **Specialization** | Each service uses an optimized runtime stack (lean async execution engine vs. Python data science / ML stack). |
| **Resource Optimization** | Compute-intensive batch jobs run during off-peak/non-trading hours or on spot/preemptible compute, preserving live resources for trading hours. |

---

## 3. System Architecture & Key Components

```mermaid
flowchart LR
    subgraph Sources["Market & Bot Data"]
        MF["Market Feeds (OHLCV / Ticks)"]
        TL["LV Trade Bot Execution Logs"]
        NS["News & Social Streams"]
    end

    subgraph Research["LVTrade-Research"]
        ING["Data Ingestion (src/data_ingestion)"]
        PREP["Preprocessing & Feature Store (src/preprocessing)"]
        NB["Research Notebooks (notebooks/)"]
        ML["Analytics & ML Models (src/analytics, src/ml_models)"]
        API["FastAPI Insights Service (src/api)"]
        MQ["Async Event Bus / Kafka / RabbitMQ (src/messaging)"]
    end

    subgraph Storage["Storage & Orchestration"]
        DATA["Parquet / Model Registry (data/)"]
        SCHED["Workflow Orchestrator (Airflow / Luigi)"]
    end

    BOT["LV Trade Bot"]

    MF --> ING
    TL --> ING
    NS --> ING
    ING --> DATA
    DATA --> PREP --> ML
    DATA --> NB
    NB -.-> ML
    SCHED --> ING
    SCHED --> PREP
    SCHED --> ML
    ML --> API
    ML --> MQ
    BOT <-->|"REST + Pydantic Schemas"| API
    BOT <-->|"Async Events (JSON / MessagePack)"| MQ
```

### Component Breakdown
1. **Data Ingestion & Storage (`src/data_ingestion/`, `data/`)**
   - Connectors for market OHLCV/tick feeds, historical trade logs from the LV Trade Bot, and news/social sentiment items.
   - Partitioned storage layout: `data/raw/` (immutable landing zone), `data/processed/` (cleaned Parquet feature tables), and `data/models/` (serialized model artifacts & metadata).
2. **Preprocessing & Feature Engineering (`src/preprocessing/`)**
   - Timestamp normalization (UTC), missing-bar handling, outlier filtering, technical indicator generation (EMA/SMA slopes, RSI, ATR, realized volatility, rolling Sharpe), and text cleaning.
3. **Analysis & Modeling Notebooks (`notebooks/`)**
   - `data_exploration/`: Exploratory data analysis (EDA), stationarity checks, correlation heatmaps, trade log diagnostics.
   - `feature_engineering/`: Feature importance, collinearity pruning, regime feature validation.
   - `model_training/`: Walk-forward backtesting, cross-validation, hyperparameter sweeps, model export.
4. **Analytics, ML & Visualization (`src/analytics/`, `src/ml_models/`)**
   - Productionized estimators for trend classification, strategy mining, risk/position sizing, sentiment scoring, and portfolio weight optimization.
   - Structured JSON/Markdown reports and chart exports (for notebooks, dashboards, or Streamlit/Grafana visualization).
5. **Serving API & Async Messaging (`src/api/`, `src/messaging/`)**
   - **FastAPI** REST endpoints for synchronous/on-demand queries from the trading bot (e.g., before opening a position or during periodic rebalance).
   - **Message Queue Abstraction** supporting in-memory async pub/sub in PoC/tests and **Apache Kafka** or **RabbitMQ** in production, serializing payloads via **JSON** (with optional **MessagePack** binary framing for high-throughput feeds).

---

## 4. Proposed Tech Stack

| Layer | PoC Implementation | Production Target |
| :--- | :--- | :--- |
| **Language & Typing** | Python 3.11+, Pydantic v2 | Python 3.11+, Pydantic v2, mypy |
| **Data Manipulation** | Pandas, NumPy, PyArrow (Parquet) | Pandas, NumPy, Polars / DuckDB, PyArrow |
| **ML & Optimization** | SciPy, Scikit-Learn | Scikit-Learn, PyTorch, TensorFlow, LightGBM |
| **Serving API** | FastAPI, Uvicorn | FastAPI + Gunicorn/Uvicorn behind TLS gateway |
| **Messaging / Queue** | Async In-Memory Event Bus (JSON/MessagePack codec) | Apache Kafka or RabbitMQ (with Schema Registry) |
| **Orchestration** | CLI / Python batch runner | Apache Airflow (or Luigi) for scheduled DAGs |
| **Visualization & Research** | Jupyter Notebooks, Matplotlib/Altair | JupyterLab, MLflow, Grafana / Streamlit |
| **Packaging & Hosting** | Docker, Docker Compose | Docker containers on AWS EC2 / ECS or GCP VMs / GKE |
| **Testing & CI** | Pytest, FastAPI TestClient | Pytest, GitHub Actions, integration shadow harness |

---

## 5. Integration Touchpoints with LV Trade Bot

### 5.1 Shared Data & Secrets
- **Shared Historical Access**: Read-only access to the trading bot's historical trade execution store and shared market feed archive (S3/GCS Parquet or read-replica DB).
- **Shared Configuration & Secrets**: Centralized via environment variables (`.env` locally; AWS Secrets Manager / GCP Secret Manager / HashiCorp Vault in production) with identical schema/topic version identifiers across both repos.

### 5.2 Data Schemas & Contracts (`src/schemas/contracts.py`)
Every cross-service payload carries a deterministic envelope:
- `schema_version`: Semantic version string (e.g., `"1.0.0"`) for backward-compatible evolution.
- `correlation_id` & `event_id`: End-to-end tracing IDs across bot and researcher logs.
- `generated_at` & `expires_at` (`ttl_seconds`): Enables strict staleness checks by the trading bot.
- `payload`: Typed contract (`TrendSignal`, `RiskSizingRecommendation`, `SentimentInsight`, `PortfolioAllocationSuggestion`, `StrategyMiningInsight`, `MarketEventNotification`).

### 5.3 API Endpoints & Message Topics
| Touchpoint | Direction | Mechanism | Purpose |
| :--- | :--- | :--- | :--- |
| `POST /api/v1/research/trend` | Bot -> Researcher | REST (FastAPI) | Request trend & regime analysis for a symbol/timeframe |
| `POST /api/v1/research/risk-sizing` | Bot -> Researcher | REST (FastAPI) | Request VaR/CVaR & recommended position size for a candidate trade |
| `POST /api/v1/research/sentiment` | Bot -> Researcher | REST (FastAPI) | Score news/social items into normalized sentiment insight |
| `POST /api/v1/research/portfolio/optimize` | Bot -> Researcher | REST (FastAPI) | Compute target weights & rebalance deltas across universe |
| `POST /api/v1/research/mining/trades` | Bot -> Researcher | REST (FastAPI) | Mine historical trade outcomes for strategy diagnostics |
| `POST /api/v1/events/market` | Bot -> Researcher | REST / Queue | Notify researcher of significant market events (vol spike, circuit breaker, large fill) |
| `research.signals.v1` | Researcher -> Bot | Kafka / RabbitMQ | Broadcast newly computed signals and regime transitions |
| `research.risk.alerts.v1` | Researcher -> Bot | Kafka / RabbitMQ | Urgent risk/drawdown/volatility regime alerts |
| `bot.market.events.v1` | Bot -> Researcher | Kafka / RabbitMQ | Real-time trade fills, anomalies, and market shock triggers |

### 5.4 Synchronization, Serialization & Error Handling
- **Serialization**: Standard UTF-8 **JSON** by default for debuggability and REST compatibility, with pluggable **MessagePack** serialization in `src/messaging/serializer.py` for compact queue payloads.
- **Idempotency**: Queue consumers deduplicate by `event_id` within a sliding window so at-least-once broker delivery never corrupts state.
- **Staleness & Timeouts**: Every insight includes `expires_at`. If a response times out or `now > expires_at`, the trading bot **must fall back to conservative local defaults** (e.g., hold / reduced base sizing) rather than blocking execution.
- **Dead-Letter Queue (DLQ) & Retries**: Transient serialization/upstream failures retry with exponential backoff; malformed messages route to a `.dlq` topic with structured error metadata.
- **Graceful Degradation**: API health probes (`/health`, `/ready`) report dependency and model-load status cleanly.

---

## 6. Rollout & Testing Phases

1. **Phase 1 — Development & Unit Testing**
   - Deterministic unit tests (`pytest`) for preprocessing, statistical indicators, risk math (VaR, Kelly fraction), portfolio optimization constraints, schema validation, and message serialization.
   - FastAPI contract tests using synthetic market and trade fixtures.
2. **Phase 2 — Shadow Mode Integration Testing**
   - Deploy `LVTrade-Research` alongside a paper/live LV Trade Bot instance.
   - Bot sends real market events and queries insights asynchronously, **logging** researcher recommendations without acting on them.
   - Measure API latency (p50/p95/p99), queue lag, schema drift, and signal stability.
3. **Phase 3 — Incremental Traffic & A/B Testing**
   - Route a small capital slice (e.g., 5–10% or specific non-correlated symbols) to consume researcher sizing and regime filters.
   - Compare Sharpe ratio, max drawdown, win rate, and turnover against control strategies running without researcher overrides.
4. **Phase 4 — Monitoring, Alerting & Full Rollout**
   - Track operational metrics (service uptime, inference latency, DLQ depth, Airflow DAG failures) and model metrics (feature drift, calibration error, hit-rate decay).
   - Automated alerts (Slack/PagerDuty) on stale signals, NaN outputs, or anomalous drawdown alerts.

---

## 7. Roadmap & Long-Term Enhancements

### Near-Term Execution Roadmap
1. Repository setup, environment config, and shared Pydantic contracts *(covered in PoC)*.
2. Data ingestion and Parquet feature preprocessing pipelines.
3. Core research notebooks (`data_exploration`, `feature_engineering`, `model_training`).
4. Research Insights FastAPI + async event bus integration with LV Trade Bot.
5. Automated test suite, Dockerization, and GitHub Actions CI/CD.
6. Shadow-mode deployment on AWS EC2 / GCP VM with Airflow scheduled batch jobs.
7. Performance lift measurement and iterative model refinement.

### Long-Term Enhancements
- **Cross-Strategy Intelligence**: Expose generalized regime, volatility, and correlation surfaces so multiple future trading bots/strategies (momentum, mean-reversion, market-making) can consume the same research bus.
- **Model Ensembling**: Combine statistical trend estimators, gradient-boosted trees, and sequence models (LSTM/Transformer) via regime-conditional meta-learners / stacking.
- **Expanded Alternative Data Sources**: Integrate L2/L3 order-book imbalance, funding rates & open interest, on-chain whale/exchange flows, macroeconomic event calendars, and implied volatility surfaces.
- **Automated Retraining & Model Registry**: Trigger walk-forward retraining automatically when concept drift is detected, gated by out-of-sample Sharpe and drawdown regression checks before promotion.
