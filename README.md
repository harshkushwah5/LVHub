# LVHub

LVHub is the research and signal hub for **LVTrade**. It is a single Go service (`lvhub`) that pulls NSE market data from Angel One, scores news, runs a multi-agent research cycle, sizes every candidate through a release gate, keeps its own paper book, and can pass approved signals to LVTrade's paper shadow book.

> **Paper only.** Live trading stays locked: `ALLOW_LIVE=false`, and LVTrade receives LVHub signals only in its paper shadow book.

---

## Layout

| Path | What it holds |
| :--- | :--- |
| `cmd/lvhub/` | The `lvhub` binary: `main.go` plus one file per subcommand |
| `internal/manager/` | Research cycle: agent consensus, option pricing, gate, paper entry, bridge |
| `internal/gate/` | Release gate (capital, per-position, risk-per-trade, daily-loss, position limits) |
| `internal/bridge/` | LVTrade bridge: outbound signals and inbound callbacks |
| `internal/api/` | Fiber HTTP API and dashboard (`internal/api/static`) |
| `internal/storage/` | PostgreSQL storage and migrations |
| `internal/composer/`, `internal/learning/` | Strategy composer and learning loop |
| `internal/paper/`, `internal/risk/`, `internal/exit/` | Paper trader, risk manager, smart exits |
| `internal/agents/`, `internal/scorecard/`, `internal/decisions/` | Research agents, agent scorecard, pending-decision status |
| `internal/bot/` | Telegram commands |
| `config.yaml` | Non-secret settings: risk limits, server port, realtime feeds |
| `.env` | Secrets (gitignored). Start from `.env.example` |
| `deploy/`, `scripts/` | Server setup, systemd, backups, Windows Task Scheduler setup |

The packages, the research cycle and where state lives are described in [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

---

## Quick start (local)

Needs Go (version from `go.mod`) and PostgreSQL.

```bash
git clone https://github.com/harshkushwah5/LVHub.git
cd LVHub
cp .env.example .env            # fill in DATABASE_URL and API keys
go build -o bin/lvhub ./cmd/lvhub
./bin/lvhub migrate             # create / update the database schema
./bin/lvhub serve               # API + dashboard on http://localhost:8080
```

On Windows, build with `powershell -File scripts\build.ps1`. It writes `bin\lvhub.exe` with the git short hash and build time, which `/api/health` (`build`) and the Telegram start message show; a plain `go build` reports `dev`. The `LVHub-Serve` Task Scheduler task runs `bin\lvhub.exe serve` and appends to `logs\lvhub-scheduler.log`; `scripts/setup_scheduler.ps1` creates it.

### Commands

| Command | What it does |
| :--- | :--- |
| `lvhub serve` | Starts realtime feeds, smart exits, report scheduler, Telegram bot and the API on `server.port` (8080) |
| `lvhub run` | Runs one research cycle and prints the consensus and gate decision as JSON |
| `lvhub migrate` | Applies database migrations |
| `lvhub backfill -type candles\|bhavcopy\|vix\|sector\|iv-compute\|all\|lvtrade-import` | Historical backfill (`-symbol`, `-tf`, `-from`, `-to`, `-lvtrade-path`) |
| `lvhub scorecard [--days N]` | Prints the agent scorecard |
| `lvhub export-options --symbol S --from D --to D --out F` | Writes stored option chain snapshots to CSV |
| `lvhub decisions-status [--json]` | Says whether each pending decision's precondition is met (reads only) |
| `lvhub freeze-risk --reason TEXT [--allow-looser-risk]` | Freezes the current risk limits and consensus mode |

Health check: `GET http://localhost:8080/api/health` (no login, no secrets) returns `status` (`healthy`, or `degraded` when the market is open and no research cycle has completed for 12 minutes), `build`, `started_at`, `market_open`, `last_cycle_at`, `last_cycle_age_seconds`, `cycles_today`, `last_cycle_error`, per-agent last success and last error, `postgres_ok`, `bridge_enabled`, `bridge_dry_run` and `consensus_mode`. LVTrade's watchdog polls it.

Agent scorecard: every cycle writes each fresh agent call to `agent_predictions` and scores it against the cycle spot 30 minutes later and at the 15:20-15:30 close (rules in `internal/scorecard`). See it with `lvhub scorecard --days 30` or `GET /api/scorecard?days=30`. Only non-overlapping predictions count, and an agent shows "insufficient sample" until it has 100 decisive 30-minute calls (40 at the close). Agent weights and thresholds are heuristics until the scorecard says otherwise.

Option chain history: every fresh `options_chain` run stores one `options_chain_snapshots` row per fetched contract (WAIT cycles included), all with the cycle's `captured_at`. Export a date range with `bin\lvhub.exe export-options --symbol NIFTY --from 2026-12-18 --to 2026-12-18 --out nifty.csv` (IST dates, inclusive) or `GET /api/export/options?symbol=NIFTY&from=...&to=...`. Cycles join on (expiry, strike, option type).

Consensus: `consensus.mode: equal` (one vote per agent) is the live rule. A score-weighted consensus (weight = an agent's 30-minute NIFTY Wilson lower bound minus 0.50, only with a "skill" verdict for its current version) is computed every cycle in shadow and recorded as `consensus_scored`; with no agent showing skill it is never reached. Switching to `scored` is frozen with the risk limits (see below).

Pending decisions: `bin\lvhub.exe decisions-status [--json]` reads stored data only and says, for each decision in `docs/DECISIONS.md`, whether its precondition is `MET`, `NOT MET` or `CANNOT TELL` (with what is missing). It never writes; the bridge dry-run approval is a line `bridge-dry-run: approved <date>` that Harsh adds to `docs/approvals.md`. Starts, bridge mode changes and stall / agent-failure incidents are stored in `ops_events` from 2026-12-20 on. The 15:45 Telegram message carries one line with the count of `MET`.

The LVTrade bridge needs both `lvtrade_bridge.enabled: true` in `config.yaml` and `LVTRADE_BRIDGE_ENABLED=true` in the environment; it runs in dry run if either asks for dry run. `config.yaml` can only turn it off, never on.

Risk limits are frozen in `config/frozen_risk.json`; every freeze is appended to `docs/risk_changes.jsonl`. At start, a limit under `risk:` or `paper_trading.max_concurrent_positions` that is higher than the frozen value stops LVHub from starting (with a Telegram alert); a lower one starts with a warning. To change limits on purpose, edit `config.yaml` and run `bin\lvhub.exe freeze-risk --reason "<why>"` (add `--allow-looser-risk` for a higher value).

Nothing changes itself: the 15:45 learning review only proposes parameter promotions and A/B conclusions, scheduled strategy generation is off (turn it on with the composer resume command once the base loop has two clean weeks), and the promoter's automatic retire / recommend_live changes go to the audit log. Going live stays a human command.

Telegram (best effort, never blocks a cycle): one message at start (build, bridge, consensus mode, risk limits), "first research cycle completed" once a day, a stall alert once per incident plus a recovery message, and one alert per agent per day when an agent fails three fresh runs in a row.

---

## Configuration

`.env` holds secrets and is never committed. The keys are listed in `.env.example`. The main ones:

| Key | Purpose |
| :--- | :--- |
| `DATABASE_URL` | PostgreSQL connection string |
| `ANGEL_API_KEY`, `ANGEL_CLIENT_CODE`, `ANGEL_MPIN`, `ANGEL_TOTP_SECRET` | Angel One SmartAPI market data |
| `TAVILY_API_KEY` | News search |
| `OPENAI_API_KEY`, `OPENAI_BASE_URL`, `OPENAI_MODEL` | LLM for sentiment and synthesis (any OpenAI-compatible API) |
| `TELEGRAM_BOT_TOKEN`, `TELEGRAM_CHAT_ID`, `TELEGRAM_ALLOWED_CHAT_IDS` | Telegram briefs and commands |
| `LVHUB_SERVICE_API_KEY` | Shared key between LVHub and LVTrade. LVHub sends it as `X-API-Key`; LVTrade rejects `/api/shadow-signal` without it |
| `LVTRADE_BASE_URL`, `LVTRADE_CALLBACK_URL` | Where LVTrade listens, and where it calls back |
| `LVTRADE_BRIDGE_ENABLED`, `LVTRADE_BRIDGE_DRY_RUN` | Bridge switches. With `DRY_RUN=false`, signals reach LVTrade's paper shadow book |
| `ALLOW_LIVE` | Must stay `false` |
| `APP_ENV` | `development` or `production` |

Risk limits live in `config.yaml` under `risk:` (`max_capital`, `max_per_position`, `max_positions`, `max_risk_per_trade`, `daily_loss_limit`). The release gate enforces them on every candidate; options are sized in whole lots, and a candidate whose single lot breaks a limit is rejected.

More detail: [docs/CONFIGURATION.md](docs/CONFIGURATION.md), [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md), [docs/OPERATIONS_RUNBOOK.md](docs/OPERATIONS_RUNBOOK.md), [docs/security.md](docs/security.md).

---

## API

All routes are under `/api`. A few useful ones:

| Method | Route | Description |
| :--- | :--- | :--- |
| `GET` | `/api/health` | Service and database health |
| `GET` | `/api/signals` | Recent signals |
| `GET` | `/api/options/signals` | Recent options signals |
| `GET` | `/api/paper/positions`, `/api/paper/pnl` | Paper book |
| `GET` | `/api/risk/state` | Risk manager state |
| `GET` | `/api/bridge/status` | LVTrade bridge state; `/api/bridge/outbound`, `/api/bridge/callbacks` for history |
| `POST` | `/api/lvtrade/callback` | Fill / close callbacks from LVTrade (needs `X-API-Key`) |
| `GET` | `/api/composer/leaderboard` | Strategy composer leaderboard |
| `GET` | `/api/reports/daily`, `/api/reports/weekly` | Reports |
| `GET` | `/api/events/stream` | Server-sent events |

See `internal/api/server.go` for the full list. State-changing routes need an admin: Cloudflare Access with an admin email when it is configured, otherwise a direct loopback caller.

---

## Tests and CI

```bash
gofmt -l .
go vet ./...
go test ./...
```

The golden tests (`internal/{agents,manager,gate,paper,scorecard}/golden_test.go`) pin the decisions, and `internal/api/routes_test.go` pins the route list; a change to either shows up as a failing test.

CI (`.github/workflows/ci.yml`) checks `gofmt`, then runs `go vet`, `go build`, `go test` and `staticcheck`, and builds the Docker image after they pass. `.github/workflows/security.yml` runs `govulncheck`.

---

## Deployment

```bash
docker compose up -d --build                                              # local
docker compose -f docker-compose.yml -f docker-compose.prod.yml up -d --build   # production
```

The image builds `lvhub` from `Dockerfile` and runs `lvhub serve` on port 8080. Server setup, systemd unit, Cloudflare tunnel and backups are in `deploy/`; see [docs/deployment.md](docs/deployment.md).

---

## Contributing

1. Branch from `main`.
2. Keep `.env`, keys, databases and logs out of git.
3. Add tests with any change, and run `go vet ./...` and `go test ./...` before pushing.
