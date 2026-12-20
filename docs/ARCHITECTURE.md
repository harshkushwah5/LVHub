# LVHub architecture

LVHub is one Go service, `lvhub`, that researches NIFTY and Bank NIFTY options for LVTrade
(`D:\harsh\Trade tool`). It runs a research cycle every five minutes while the market is open,
turns an agreed direction into one option candidate, checks it against fixed risk limits, keeps its
own paper book, and can pass approved candidates to LVTrade's paper shadow book. Nothing in LVHub
places a real order.

LVHub and LVTrade stay separate services: LVHub does the slow research work (data pulls, news,
scoring, strategy search) and LVTrade owns execution. Every candidate that leaves LVHub has passed
the release gate first, and LVTrade applies its own risk checks on top.

## Packages

| Package | What it owns |
| :--- | :--- |
| `cmd/lvhub` | The binary. `main.go` parses flags, loads config, checks the frozen risk limits and migrates; each subcommand has its own file: `serve.go` (and `run`), `backfill.go`, `scorecard.go`, `export_options.go`, `decisions_status.go`, `freeze_risk.go` |
| `internal/agents` | The four research agents behind the `Agent` interface: `market_trend` (index trend, VIX, 20-EMA regime), `news_sentiment` (Tavily search plus an OpenAI-compatible model), `strategy_tester` (configured strategies on recent candles) and `options_chain` (chain analysis, strike selection within the risk budget, option chain history) |
| `internal/manager` | `ResearchManager.RunCycle`: runs the agents, builds consensus (`equal` live, `scored` in shadow), prices the candidate, asks the gate, opens the paper position and calls the bridge |
| `internal/gate` | `ReleaseGate`: market hours, daily loss, open positions, per-position size in whole lots, risk per trade |
| `internal/paper` | `Trader`: the paper book. Applies the gate's limits again at entry, follows every price tick, exits through `internal/exit` |
| `internal/exit`, `internal/entry` | Smart exit rules (trailing stop, IV crush, time decay, partial exits, delta drift) and smart entry filters |
| `internal/risk` | `risk.Manager`: kill switch (daily loss, consecutive losses, drawdown), quarter-Kelly sizing, daily risk state |
| `internal/riskfreeze` | The frozen copy of the risk limits and consensus mode, and the start-up check against it |
| `internal/bridge` | `LVTradeBridge`: records each outbound signal, then POSTs it to LVTrade's `/api/shadow-signal`; enabled and dry-run switches |
| `internal/scorecard` | The agent scorecard: every fresh agent call is stored and scored 30 minutes later and at the close |
| `internal/decisions` | `decisions-status`: whether each precondition in `docs/DECISIONS.md` is met, from stored data only |
| `internal/composer` | Strategy composer: rule-based strategies evaluated each cycle, promotion review, genetic generation (off), attribution, overfitting and rollback checks |
| `internal/learning` | Pattern tracker, parameter tuner and A/B tester. The daily review only proposes |
| `internal/timeframe` | Multi-timeframe confluence (1m, 5m, 15m, daily) |
| `internal/realtime` | Quote polling (price ticks) and the 5-minute OI change monitor |
| `internal/correlation`, `internal/session`, `internal/greeks` | Rolling index correlations and the VIX regime, intraday session profiles, Black-Scholes Greeks |
| `internal/backfill` | Historical candles, NSE bhavcopy, VIX, sectors, implied volatility, and the import of LVTrade's local data |
| `internal/reports` | Daily and weekly reports, CSV exports |
| `internal/watchlist` | Watchlist kept in the database |
| `internal/api` | Fiber HTTP API, server-sent events and the static dashboard; admin and service-key middleware |
| `internal/bot` | Telegram commands (one file per command group) |
| `internal/ops` | Health, build stamp, stall and agent-failure alerts, `ops_events` |
| `internal/eventbus` | In-process pub/sub (and a PostgreSQL NOTIFY publisher) |
| `internal/audit` | Append-only `audit_log` |
| `internal/clients` | Angel One SmartAPI (rate limited, circuit breaker), NFO scrip master, Tavily, OpenAI, Telegram, Yahoo Finance |
| `internal/storage` | PostgreSQL store and migrations, one file per area |
| `internal/config`, `internal/logging`, `internal/monitoring`, `internal/circuit`, `internal/ratelimit` | Config loading, secret-redacting logs, Prometheus metrics, circuit breaker, token bucket |

## The research cycle

`serve` runs `RunCycle` at start and then every five minutes, Monday to Friday 09:15-15:30 IST.
One cycle:

1. If the risk manager's kill switch is active, the cycle stops here.
2. The four agents run concurrently. An agent that ran fresh within its
   `agents.<name>.min_interval_minutes` is not run again: its last fresh report is reused. One agent failing does not fail the cycle.
3. Consensus: in `equal` mode every agent has one vote. The score-weighted rule is computed in
   shadow and recorded; it decides nothing unless `consensus.mode` is `scored`, which is frozen.
4. The scorecard ledger records each fresh agent call and scores calls that have matured.
5. The consensus report is stored, and active composer strategies are evaluated (their signals are
   added to the cycle; the cost guard throttles them if they are slow).
6. If consensus is reached, the candidate is an option: priced only from a fresh, unexpired
   `options_chain` signal of the same option type. The gate then checks it against the limits in
   `config.yaml` and reduces it to the largest whole number of lots that fits, or rejects it.
7. Only an approved, properly priced candidate opens a paper position, and only then, when the
   bridge is enabled, is it sent to LVTrade (in dry run it is logged, not sent).
8. A one-line summary goes to Telegram off the cycle's path.

Around the cycle, `serve` also runs the quote feed (price ticks feed the paper book and smart exits),
the OI monitor, the multi-timeframe analysis, the ops monitor (every minute), the Telegram bot and
the HTTP API. After the close it runs, on weekdays: scorecard at 15:35, daily report at 15:45,
session profiles at 15:50, attribution at 15:55, correlations at 16:00, composer promotion review at
16:05; the weekly report on Friday at 16:00 and the overfitting scan on Sunday at 17:30. Composer generation (16:10 daily, Sunday 17:00) and
auto-promotion (16:15) only act when switched on in `composer_controls`; they are off.

LVTrade answers each signal through `POST /api/lvtrade/callback` (service key): `ack`, `fill`,
`reject` and `close`. A close updates the outbound row, closes the linked paper position with
LVTrade's numbers, and updates the daily risk state.

## Where state lives

| Where | What |
| :--- | :--- |
| PostgreSQL (`DATABASE_URL`) | Everything the service records. Research: `research_reports`, `agent_signals`, `agent_predictions`, `multi_tf_analysis`. Options: `options_chain_snapshots`, `options_signals`, `greeks_snapshots`, `oi_changes`. Paper and risk: `paper_positions`, `paper_position_ticks`, `risk_state`. Bridge: `lvtrade_outbound`, `lvtrade_callbacks`. Composer and learning: `generated_strategies`, `strategy_evaluations`, `composer_controls`, `pattern_observations`, `param_configs`, `ab_tests`. History: `historical_*`, `backfill_jobs`. Operations: `ops_events`, `audit_log` (append-only). Migrations in `internal/storage/migrations` run on every start except `decisions-status` |
| `config.yaml` | Non-secret settings: risk limits, consensus mode, agent intervals, composer, bridge ceiling |
| `.env` | Secrets. Never read by anything but the service, never committed |
| `config/frozen_risk.json` | The frozen risk limits and consensus mode the start-up check compares against |
| `docs/risk_changes.jsonl` | One line per `freeze-risk` |
| `docs/approvals.md` | Human approvals that `decisions-status` reads (for example the bridge dry-run approval) |
| `data/nfo_scrip_master.json` | Cached Angel One NFO scrip master (lot sizes, option tokens) |
| `bin\lvhub.exe`, `logs\` | The build that the `LVHub-Serve` task runs, and its log |

## Safety rails

- Paper only. `ALLOW_LIVE` stays false, and the bridge only ever reaches LVTrade's paper shadow book.
- The bridge needs `lvtrade_bridge.enabled` in `config.yaml` and `LVTRADE_BRIDGE_ENABLED` in the
  environment; either one asking for dry run keeps it in dry run. `config.yaml` can only turn it off.
- A risk limit looser than `config/frozen_risk.json` stops the service from starting.
- State-changing HTTP routes need an admin: Cloudflare Access with an admin email when configured,
  otherwise a direct loopback caller (no forwarding headers). LVTrade's callback and incoming signals
  use the service API key.
- Nothing changes itself: learning and promotion reviews propose, generation is off, and going live
  is a human command.
