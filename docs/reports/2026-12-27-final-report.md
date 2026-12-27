# LVHub Review and Week 6 — Final Report (2026-12-27)

Executed outside market hours (Sunday 2026-12-27 ~22:48–23:00 IST). Paper-only throughout. LVTrade bridge remained disabled. No value under `risk:` changed. `consensus.mode` remained `equal`. Scheduled strategy generation remained off. No `.env` or secret value was read, printed, logged, or committed.

---

## 1. State Found in Part 0

- **Branch / HEAD before start:** `main` at `56dfcb7` (`2026-12-27T21:14:28+05:30 fix(api): fail closed on service-to-service routes and expose service_api_key_set in health`), working tree clean.
- **Last 30 commits (before adding the 2026-12-27 spec):**
  - `56dfcb7` 2026-12-27 fix(api): fail closed on service-to-service routes and expose service_api_key_set in health
  - `381ef0d` 2026-12-20 docs: one architecture document that matches the code
  - `8f3c25a` 2026-12-20 refactor: log or justify every ignored error
  - `e0aa395` 2026-12-20 refactor: split the largest files by area
  - `f02c7bc` 2026-12-20 refactor: name files, types and tests for what they do
  - `a936c76` 2026-12-20 fix(api): admin routes need a local caller when no access control is configured
  - `c23acc1` 2026-12-20 refactor: remove code nothing reaches
  - `a51d4d9` 2026-12-20 chore: remove the Python version; CI builds and tests the Go service
  - `ab2cb07` 2026-12-20 test: golden decisions and route list
  - `42e58a1` 2026-12-20 docs: add cleanup spec
  - `88b87e1` 2026-12-20 fix(config): config.yaml lvtrade_bridge is a ceiling on the env switches
  - `9db96a0` 2026-12-20 feat(ops): pending-decisions status from stored data
  - `4604543` 2026-12-20 docs: add decisions-status spec
  - `73ea250` 2026-12-20 docs: decisions with their preconditions
  - `82dcc0f` 2026-12-20 feat(consensus): score-weighted consensus computed in shadow
  - `8d83349` 2026-12-20 feat(history): indexed option chain history with dated export
  - `e86709d` 2026-12-20 feat(safety): proposals instead of self-applied changes, scheduled generation off, frozen risk limits
  - `a597e0c` 2026-12-20 feat(scorecard): prediction ledger, horizon scoring, calibration and verdict per agent
  - `a7e187e` 2026-12-20 feat(ops): real health status, build version, start, stall and agent-failure alerts
  - `edad4b4` 2026-12-20 fix: one-lot paper sizing within gate limits, real lot sizes everywhere, tester stops voting, agent cadence
  - `76db69e` 2026-12-20 docs: add scorecard-and-safety spec
  - `8d12dfc` 2026-12-20 fix(options-chain): real lot sizes, symmetric scoring, OI-flow buildup, risk-aware strike selection
  - `e19a440` 2026-12-20 style: gofmt
  - `b94ae9d` 2026-12-20 docs: rewrite README for the Go service
  - `2885c71` 2026-12-20 build: use the go.mod Go version in Docker and govulncheck
  - `7c80172` 2026-12-20 ci: point Python job at python-legacy/, add Go vet/test job
  - `b5a0b9c` 2026-12-20 fix(research): price candidates only from fresh matching option signals
  - `334dc8c` 2026-12-20 fix(gate): reduce option size in whole lots, reject when one lot breaks the cap
  - `4168df2` 2026-12-20 fix(bridge): send LVHUB_SERVICE_API_KEY to LVTrade, label fills as shadow
  - `145e491` 2026-12-19 feat(bridge): full-loop outbound request with strike/expiry (disabled by default)
- **Tags before this session:** `v0.1.0`, `v0.2.0`, `v0.3.0`, `pre-scorecard-2026-12-20`, `pre-decisions-status-2026-12-20b`, `pre-cleanup-2026-12-20c`. (Added `pre-spec-2026-12-27` on `b8fb6ee`.)
- **`docs/specs/2026-12-20c-cleanup.md` status:** **Completed in full.** All phases 0–7 are committed (`ab2cb07`, `a51d4d9`, `c23acc1`, `a936c76`, `f02c7bc`, `e0aa395`, `8f3c25a`, `381ef0d`).
- **Golden tests:** Already present and passing (`internal/agents`, `internal/api/testdata/routes.golden`, `internal/gate`, `internal/manager`, `internal/paper`, `internal/scorecard`). No new golden-test commit needed.
- **`go test ./...` baseline:** `PASS=128 FAIL=0 SKIP=4`.
- **Build inside `bin\lvhub.exe` vs current commit:** `vcs.revision=56dfcb7afcf6473d422299faa5b1854c903fe737`, `vcs.modified=false`, embedded build time `2026-12-27T15:44:28Z`, matching commit `56dfcb7`.
- **`bin\lvhub.exe decisions-status` baseline:** `0 of 6 MET` (full sessions: 2 of 4; clean dry-run: 0 of 5; live shadow: 0 of 10; agents with skill: 0 of 2; clean base-loop: 1 of 10; scorecard sessions: 4 of 20; option chain history sessions: 7 of 15).

---

## 2. Commit Hash per Part (and Anything Skipped)

| Part | Commit | Message / Status |
|------|--------|------------------|
| Spec + tag | `b8fb6ee` | `docs: add spec 2026-12-27` (tag: `pre-spec-2026-12-27`) |
| Part 0 | — | No commit required (golden tests already existed and passed) |
| Part 1 | `27754fc` | `docs: review of the first live week` (`docs/reports/2026-12-27-first-week.md`) |
| Part 2.1 | `88b87e1` (prior) | Already implemented & tested (`TestBridgeCeiling`) |
| Part 2.2 | `a936c76` (prior) | Already implemented & tested (`requireLocalCaller`, `AdminMiddleware` removed); service routes also closed in `56dfcb7` |
| Part 3 | `6b2288e` | `ops: verified database backup; daily count of paid API calls` |
| Part 4 (docs) | `0049857` | `docs: definitions of the shadow measurements` |
| Part 4 (code) | `8812836` | `feat(scorecard): volatility forecast and day type recorded in shadow` |
| Final report | (this commit) | `docs: final report 2026-12-27` |

Skipped / blocked items:
- **Part 3.1 `-Verify` DB restore:** `pg_dump` succeeded (`2,470,927` bytes; `pg_restore --list` confirms 60 `TABLE DATA` entries). Automated scratch-database restore failed with `ERROR: permission denied to create database` because the DB role lacks `CREATEDB`. Did not attempt to bypass DB permissions; documented for Harsh below.

---

## 3. First-Week Review — Findings (in full)

From `docs/reports/2026-12-27-first-week.md`:

1. **Telegram bot token leaked in plaintext inside `logs\lvhub-scheduler.log` (Critical security).**
   - Evidence: 11 log lines (`ops telegram send failed` x4, `cycle telegram message failed` x7) include `Post "https://api.telegram.org/bot<REDACTED>/sendMessage"` when DNS lookup failed. `logging.NewSecretRedactor()` did not catch the token embedded in the URL path.
   - Action needed: Harsh should rotate the bot token via BotFather and delete/scrub the old log file; redaction should add a regex for `bot\d+:[A-Za-z0-9_-]+`.

2. **OpenAI account has zero balance; 100% of `news_sentiment` runs fell back to keywords.**
   - Evidence: 29/29 OpenAI calls returned HTTP 402 `insufficient_balance_error`; all 29 stored `news_sentiment` reports contain `"fallback": true, "key_themes": ["keyword_fallback"]`.
   - Impact: `news_sentiment` is not running LLM sentiment analysis at all; its scores are deterministic keyword matches.

3. **All 16,706 `options_chain_snapshots` rows have `iv = 0.00`.**
   - Evidence: `SELECT min(iv), max(iv), count(*) FILTER (WHERE iv > 0) FROM options_chain_snapshots` returns `min_iv=0, max_iv=0, iv_pos=0, total=16706`.
   - Impact: `volatility_shadow` (Part 4.1) cannot compute implied moves until IV is populated in `options_chain_snapshots` or derived from option LTPs. Every cycle will record zero rows and increment the missing-IV skip counter until fixed.

4. **Angel One API rate limiting (`HTTP 403`) dominates operational noise and causes agent outages.**
   - Evidence: 1,319 `angel HTTP 403: Access denied because of exceeding access rate` warnings in Dec 21–24, cascading into 296 candle circuit-breaker errors, 286 price-feed errors, 58 options-chain errors, 39 `options_chain` agent failures, and 7 `market_trend` agent failures.
   - Impact: Heavy reliance on `yfinance` fallback (133 `INF price feed using yfinance fallback` lines) and missing options chain snapshots (only 21 snapshots on Dec 22, 53–54 on Dec 21, 69 on Dec 23).

5. **`market_trend` was 100% bearish (178/178) and `mtf` was 99.5% neutral (185/186), preventing consensus.**
   - Evidence: `agent_predictions` shows `market_trend` predicted `bearish` on every cycle across all 4 days (even on 2026-12-23 when NIFTY rose +50.00 points from 25409.60 to 25459.60). `mtf` produced `neutral` (`confluence: 0.2`) on 185 of 186 cycles. With `agree_count >= 3` required, `consensus_reached` was `false` on all 186 cycles, so 0 candidates and 0 paper trades occurred.

6. **`.env` enables the LVTrade bridge, relying solely on `config.yaml` as the ceiling.**
   - Evidence: Every single startup (Dec 21, 22, 23, 24, 25) logged `WRN lvtrade_bridge.enabled is false in config.yaml: bridge kept disabled although the environment enables it`. While safe as designed, the environment flag should be set to `false` too so defense-in-depth matches intent.

7. **Task Scheduler `StartWhenAvailable` ran LVHub on a holiday night (2026-12-25 23:48 -> 2026-12-26 06:49), and PowerShell `Tee-Object` corrupts log structure.**
   - Evidence: `LVHub-Serve` runs via PowerShell `Tee-Object`, producing UTF-16LE with wrapped lines and no dates on log timestamps. It also ran all night on Dec 25/26 until the 7 h timeout.

8. **2026-12-24 stopped after 10 minutes (3 cycles), and 2026-12-22 ran late and logged an after-hours cycle at 18:36:21.**
   - Evidence: `agent_predictions` shows only 3 cycles on Dec 24 (09:29–09:39, all unscored); `research_reports` has a `research_manager` row at `2026-12-22 18:36:21 IST`. No graceful shutdown was logged on Dec 21 or Dec 24.

9. **Observability gaps:**
   - Log lines lack calendar dates (`HH:MM:SS` only).
   - `serve` does not log the migration version or frozen-risk pass message at startup.
   - `research_reports` for `research_manager` does not store `reused_agents`, candidates, or gate rejection reasons.
   - `options_chain` reports do not record `lot_size_source` / `premium_source` fallback flags.
   - Outbound Tavily and OpenAI call counts were not tracked (addressed for daily report in Part 3.3).
   - `daily_reports` on Dec 23 (`pnl = -1297.3`) pulls from `strategy_results` (backtest rows), not `paper_positions` (which is empty).

10. **Minor: `news_sentiment` ran 29.88 min apart once (Dec 22 11:56:49 -> 12:26:41).**
    - Evidence: 7 seconds under 30 min due to timestamping after run completion vs. cycle start.

11. **Minor: Unrelated old `lvhub.exe` exists at repository root (`D:\harsh\LVHub\lvhub.exe`, 2026-12-15 16:48).**
    - It is unused by `LVHub-Serve` (which runs `D:\harsh\LVHub\bin\lvhub.exe`) and left untouched.

---

## 4. Part 2 Evidence — Bridge and Admin Routes

### 2.1 Bridge
- Every start from 2026-12-21 through 2026-12-25 logged `INF LVTrade bridge disabled — paper-only mode` (preceded by `WRN lvtrade_bridge.enabled is false in config.yaml: bridge kept disabled although the environment enables it`) and recorded `bridge_enabled: false, bridge_dry_run: true` in `ops_events`.
- `lvtrade_outbound` = 0 rows, `lvtrade_callbacks` = 0 rows.
- Unit test `TestBridgeCeiling` in `internal/config/bridge_test.go` verifies `applyBridgeCeiling` enforces that the bridge runs only when **both** `config.yaml` and the environment enable it, and stays in dry run when either asks for dry run.

### 2.2 Admin Routes and State-Changing Routes
Already implemented in `a936c76` (`requireLocalCaller` in `internal/api/auth.go`, unused `AdminMiddleware` removed) and `56dfcb7` (fail-closed `APIKeyMiddleware` on service-to-service routes). Verified tests in `internal/api/auth_test.go`: `TestAdminRoutesWithoutAccessControlNeedALocalCaller` (loopback allowed, LAN refused, loopback with `X-Forwarded-For` refused, loopback with `CF-Connecting-IP` refused) and `TestAdminEmailPathUnchanged`.

All 21 state-changing routes (from `internal/api/testdata/routes.golden` and `internal/api/server.go`):

| Method & Path | Middleware |
|---------------|------------|
| `POST /api/signals/incoming` | `serviceMW` (`APIKeyMiddleware`, fail-closed 503/401) |
| `POST /api/lvtrade/callback` | `serviceMW` (`APIKeyMiddleware`, fail-closed 503/401) |
| `POST /api/watchlist` | `adminMW` (`requireLocalCaller` / `requireAdminEmail`) |
| `DELETE /api/watchlist/:symbol` | `adminMW` |
| `POST /api/risk/killswitch/reset` | `adminMW` |
| `POST /api/paper/positions/:id/close` | `adminMW` |
| `POST /api/composer/strategies` | `adminMW` |
| `POST /api/composer/strategies/:id/mutate` | `adminMW` |
| `POST /api/composer/strategies/:id/promote` | `adminMW` |
| `POST /api/composer/strategies/:id/retire` | `adminMW` |
| `POST /api/composer/controls/pause` | `adminMW` |
| `POST /api/composer/controls/resume` | `adminMW` |
| `POST /api/composer/controls/enable-auto-promote` | `adminMW` |
| `POST /api/composer/controls/disable-auto-promote` | `adminMW` |
| `POST /api/backfill/jobs` | `adminMW` |
| `POST /api/backfill/jobs/:id/retry` | `adminMW` |
| `POST /api/backfill/lvtrade-import` | `adminMW` |
| `POST /api/bridge/enable` | `adminMW` |
| `POST /api/bridge/disable` | `adminMW` |
| `POST /api/bridge/live` | `adminMW` |
| `POST /api/bridge/dryrun` | `adminMW` |

Also protected by `adminMW`: `GET /api/audit`. Read-only routes and `GET /api/health` remain open to this machine.

---

## 5. Part 3 — Backup Verify Output, Task Registration, Secret Scan, Paid Call Counts

- **Tools found:** `psql.exe`, `pg_dump.exe`, `pg_restore.exe` at `C:\Program Files\PostgreSQL\18\bin\`.
- **Backup executed:** `powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\backup.ps1 -Verify`
  - Output:
    ```text
    Backup complete: D:\harsh\backups\lvhub\2026-12-27 (lvhub.dump: 2470927 bytes)
    ERROR:  permission denied to create database
    CREATE DATABASE failed (1)
    ```
  - Files created in `D:\harsh\backups\lvhub\2026-12-27\`: `lvhub.dump` (2,470,927 bytes), `frozen_risk.json` (395 bytes), `risk_changes.jsonl` (875 bytes).
  - `pg_restore --list` sanity check passed: custom format, gzip compressed, dumped from PostgreSQL 18.6 (`dbname: lvtrade`), 499 TOC entries, **60 `TABLE DATA` entries**.
- **Scheduled task registration:** `Register-ScheduledTask` succeeded **without elevation**:
  - Task `LVHub-Backup`: `Ready`, next run `2026-12-28 16:05:00` (Mon–Fri 16:05 IST).
- **Secret scan (Part 3.2):**
  - Suspicious filenames in git history: **0**.
  - Tracked file pattern hits (file:line only, never values): `.env.example:1`, `internal/logging/redact.go:35`, `internal/logging/redact_test.go:21`, `internal/logging/redact_test.go:24` — all confirmed placeholders, regex patterns, or test fixtures.
- **Paid API call counts (Part 3.3):**
  - Added IST-day outbound counters on `TavilyClient` and `OpenAIClient` (`CallsOn(date)`), wired into the 15:45 daily Telegram report as `Paid API calls: Tavily=<n>, OpenAI=<n>`.

---

## 6. Part 4 — Shadow Measurement Definitions and First Rows

Committed in `0049857` (`docs/DECISIONS.md` sections 5 and 6) before implementing code (`8812836`):

- **`volatility_shadow`:**
  - `implied_move = spot × ATM_IV × sqrt(30 / (252 × 375))` using mean decimal IV of nearest-expiry ATM CE/PE rows in `options_chain_snapshots` within 15 minutes (`iv > 0`).
  - `forecast_move` = EWMA (half-life = 6 periods, decay `0.5^(1/6)`) of `|last - first|` over the last 20 completed non-overlapping 30-minute blocks (09:30–15:00 IST) from the current and previous session.
  - Prediction: `"larger"` if `forecast_move > implied_move`, else `"smaller"`.
  - Outcome: actual `|spot_30m - spot|` against `implied_move` (30m horizon, ±3 min window). Scored beside `always larger`, `always smaller`, and `same as previous period`.
  - Verdict rules unchanged (`n < 100` -> `insufficient sample`; `skill` needs Wilson 95% lower bound > 50% and above all three baselines).
  - Missing/stale IV writes no row and increments `shadow_skip_counts` (`missing_atm_iv`, `stale_atm_iv`, `insufficient_history`). Never enters `ScoredAgents`, consensus, gate, or directional reports.
- **`session_day_types` (migration 025):**
  - Recorded once per IST session at the first cycle: `expiry` (nearest NIFTY expiry is today), `event` (tagged date in `calendar.path` / `LVTRADE_CALENDAR_PATH`), `other` (neither, calendar readable), or `unknown` (not expiry and calendar unreadable/unconfigured; never guess).
  - `lvhub scorecard` shows the `volatility_shadow` table and the day-type breakdown.
  - `lvhub decisions-status` appends both rows with status `SHADOW` (keeping `0 of 6 MET` unchanged).
- **First rows after migration 025:** No trading session has run since deployment, so `volatility_shadow` has `n=0` (`insufficient sample`) and `session_day_types` is empty (the 3 previously scored sessions appear as `unknown: 3`, `n=51`, `hits=29`, `hit=57%`).

---

## 7. END — Rebuild, Migration, and 90-Second Start Test

- Previous binary copied to `bin\lvhub-before-2026-12-27.exe` (untracked).
- Rebuilt via `scripts\build.ps1`: `built bin\lvhub.exe  build 8812836  at 2026-12-27T17:27:42Z`.
- `bin\lvhub.exe migrate`: `PostgreSQL migrations completed` (migration `025`).
- `bin\lvhub.exe decisions-status`: `0 of 6 MET`, plus `volatility_shadow SHADOW (n=0, verdict=insufficient sample)` and `Scored sessions by day type SHADOW (expiry: 0, event: 0, other: 0, unknown: 3)`.
- **90-second manual start test (`bin\lvhub.exe serve`, 22:57:54–22:59:24 IST):**
  - `GET http://127.0.0.1:8080/api/health`: `status: "healthy"`, `postgres_ok: true`, `build: "8812836 (2026-12-27T17:27:42Z)"`, `bridge_enabled: false`, `bridge_dry_run: true`, `consensus_mode: "equal"`, `service_api_key_set: true`, `cycles_today: 0`, `market_open: false`.
  - Log checks: `has_ERR=False`, `has_FTL=False`, `has_panic=False`, `bridge_disabled=True`.
  - Frozen-risk check passed (no fatal exit on startup).
  - Process remained running cleanly for the full 90 seconds and was stopped cleanly.
- **Scheduled task states:** `LVHub-Serve` is `Ready` (next run `28-12-2026 09:00:00`); `LVHub-Backup` is `Ready` (next run `28-12-2026 16:05:00`).

---

## 8. Tests Before and After

- **Before (Part 0, `56dfcb7`):** `PASS=128 FAIL=0 SKIP=4`
- **After (Part 4, `8812836`):** `PASS=142 FAIL=0 SKIP=4` (+14 new tests across `internal/clients`, `internal/reports`, `internal/scorecard`, `internal/manager`, `internal/decisions`; 0 weakened, 0 deleted, all golden tests and route guard passing)
- `gofmt -l .`: empty. `go vet ./...`: clean. `go build ./...`: clean.

---

## 9. Actions Required by Harsh & Items Not Verified

1. **Rotate the Telegram bot token** via BotFather (it appeared unredacted on 11 lines of `logs\lvhub-scheduler.log`), update `.env`, scrub/delete the old log file, and add a `bot\d+:[A-Za-z0-9_-]+` rule to `internal/logging/redact.go`.
2. **Enable `-Verify` restore checks on `LVHub-Backup`:** Either grant `CREATEDB` to the backup DB role or run `scripts\backup.ps1 -Verify` with a Postgres role permitted to create/drop temporary scratch databases.
3. **Populate IV in `options_chain_snapshots`** (all 16,706 existing rows have `iv = 0.00`), otherwise `volatility_shadow` will skip every cycle with `missing_atm_iv`.
4. **Configure `calendar.path` / `LVTRADE_CALENDAR_PATH`** pointing to LVTrade's event calendar file so non-expiry sessions are classified as `event` / `other` instead of `unknown`.
5. **Top up OpenAI API balance** (all 29 calls this week failed with HTTP 402 `insufficient_balance_error`).
6. **Set `LVTRADE_BRIDGE_ENABLED=false` in `.env`** so it matches `config.yaml` instead of relying solely on the YAML ceiling.
7. **Fix Angel One API rate-limiting** (1,319 HTTP 403 warnings) and **investigate `market_trend` being 100% bearish / `mtf` being 99.5% neutral**.
8. **Update `LVHub-Serve` scheduled task action** (optional): avoid PowerShell `Tee-Object` UTF-16 line wrapping and reconsider `StartWhenAvailable` so holiday catch-up runs do not start overnight.
9. **Not verified in this session:**
   - Full scratch-database restore comparison (`-Verify`) due to `permission denied to create database`.
   - Live session rows for `volatility_shadow` and `session_day_types` (next trading session starts Monday 2026-12-28 09:00 IST).
   - Exact Telegram messages delivered during the week (no outbound delivery counter exists).
   - Exact historical Tavily/OpenAI call counts including retries before Part 3.3.
