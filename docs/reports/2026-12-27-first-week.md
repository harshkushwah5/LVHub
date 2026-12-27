# First Live Week Review (2026-12-21 to 2026-12-26)

Read-only review generated on 2026-12-27 IST from the LVHub PostgreSQL database (`schema_migrations.version = 24`, `dirty = false`) and `logs\lvhub-scheduler.log` (UTF-16LE, PowerShell `Tee-Object` output). Every number below comes from queries or log parsing run in this session. Where the log or database lacks a field, this report states **cannot tell** and explains what is missing.

> **Security notice:** `logs\lvhub-scheduler.log` contains **11 lines** with an unredacted Telegram bot token inside `Post "https://api.telegram.org/bot<REDACTED>/sendMessage"` HTTP error messages (logged when DNS lookup failed). The token is redacted everywhere in this report and should be rotated via BotFather.

---

## 1. Sessions

NSE was closed on Friday 2026-12-25 (holiday). The `LVHub-Serve` scheduled task uses `StartWhenAvailable = true` with a 7-hour `ExecutionTimeLimit`, which caused a catch-up run on the night of 2026-12-25.

| Date | Start (IST) | Stop (IST) | Build (`ops_events`) | Cycles (`research_manager`) | Fresh `market_trend` cycles | Gaps > 10 min | Notes |
|------|-------------|------------|----------------------|-----------------------------|-----------------------------|---------------|-------|
| 2026-12-21 (Mon) | 09:24:10 (log) / 09:24:13 (`ops_events`) | 15:24:47 (log last line; no graceful shutdown logged) | `381ef0d (2026-12-20T03:49:48Z)` | 73 | 71 (09:24:13–15:24:26) | none > 10 min | Started 24 min after 09:00; nearly full session (~75 expected at 5 min spacing). |
| 2026-12-22 (Tue) | 10:51:14 (log) / 10:51:19 (`ops_events`) | 2026-12-23 01:26:19 (`shutting down gracefully...`) | `381ef0d (2026-12-20T03:49:48Z)` | 40 | 34 (10:51:19–14:01:32) | 30.0 min (13:26:32–13:56:32) | Started late (10:51); DNS/network outage around 13:26–13:56; also recorded an after-hours `research_manager` row at 18:36:21. |
| 2026-12-23 (Wed) | 09:00:02 (log) / 09:00:03 (`ops_events`) | 16:35:19 (`shutting down gracefully...`) | `381ef0d (2026-12-20T03:49:48Z)` | 70 | 70 (09:15:03–15:30:03) | 36.7 min (09:35:03–10:11:44) | Full market window; stall incident opened 10:11:37 and closed 10:11:57; scorecard ran end-of-day (`scored=264`). |
| 2026-12-24 (Thu) | 09:29:11 (log) / 09:29:12 (`ops_events`) | 09:39:26 (log last line; no graceful shutdown logged) | `381ef0d (2026-12-20T03:49:48Z)` | 3 | 3 (09:29:12–09:39:23) | N/A (stopped after 10 min) | Very short session; 3 cycles, none scored yet (`outcome_30m` and `outcome_close` are NULL). |
| 2026-12-25 (Fri, holiday) | 23:48:15 (log) / 23:48:19 (`ops_events`) | 2026-12-26 06:49:08 (`shutting down gracefully...`) | `381ef0d (2026-12-20T03:49:48Z)` | 0 | 0 | N/A | Holiday catch-up run triggered by `StartWhenAvailable`; stopped at 7 h `ExecutionTimeLimit`. |

Note: `logs\lvhub-scheduler.log` prints `HH:MM:SS` without calendar dates. Session-to-date mapping above correlates log startup timestamps against `ops_events.at` (which has full timestamps).

Also recorded in `ops_events` outside the trading week:
- `2026-12-27 21:14:31 IST`: `build: "dev"`, `bridge_enabled: false`, `bridge_dry_run: true`, `consensus_mode: "equal"` (verification start after commit `56dfcb7`).

---

## 2. Start-up lines of each day

Every session from 2026-12-21 through 2026-12-25 logged the same startup pattern:

- **Bridge state:** DISABLED on every single day (`WRN lvtrade_bridge.enabled is false in config.yaml: bridge kept disabled although the environment enables it`, followed by `INF LVTrade bridge disabled — paper-only mode`). Also confirmed in `ops_events`: `bridge_enabled: false`, `bridge_dry_run: true`, `consensus_mode: "equal"`.
- **Frozen-risk check:** **Passed** implicitly on every start. `cmd/lvhub/main.go` calls `checkFrozenRisk(...)` before starting the server and exits fatally if limits or `consensus.mode` differ from `config/frozen_risk.json`; it emits no `INF` line on pass. (`config/frozen_risk.json` was last frozen `2026-12-19T22:08:10Z`, `consensus_mode: "equal"`.)
- **Migration version:** `serve` emits no `INF` line with the migration version. Direct query of `schema_migrations` confirms `version = 24`, `dirty = false`.
- **Start-up warnings (all 5 starts: Dec 21, 22, 23, 24, 25):**
  1. `WRN lvtrade_bridge.enabled is false in config.yaml: bridge kept disabled although the environment enables it` (all 5 starts; indicates the local `.env` still has the bridge enabled, and `config.yaml` is acting as the ceiling).
  2. `security configuration summary`: `admin_emails=0 cf_access_configured=false db_ssl=false env=development service_api_key_set=true telegram_admin_chats=0 telegram_allowed_chats=1`.
  3. Immediate post-start warnings on Dec 21–24 from Angel One DNS timeout / HTTP 403 rate limit and OpenAI HTTP 402.

---

## 3. Agents

### Fresh runs, reused reports, and failures per agent and day

Reused report counts are **cannot tell** from the database or log: `research_reports` for `research_manager` does not store a `reused_agents` array (only `agent_count`, `agree_count`, `avg_confidence`, `consensus_reached`, `direction`), and the log contains zero lines mentioning `reused`. Fresh runs below come from `research_reports` rows; failures come from `agent run failed` log lines.

| Day | Agent | Fresh runs (DB) | Failures (log) | Reused reports | Notes |
|-----|-------|-----------------|----------------|----------------|-------|
| 2026-12-21 | `market_trend` | 71 | 2 | cannot tell | 100% bearish (71/71) |
| 2026-12-21 | `options_chain` (NIFTY) | 53 | 19 (combined NIFTY+BN) | cannot tell | 9 bullish, 7 bearish, 37 neutral |
| 2026-12-21 | `options_chain` (BANKNIFTY) | 54 | (see above) | cannot tell | 1 bullish, 2 bearish, 51 neutral |
| 2026-12-21 | `news_sentiment` | 11 | 1 | cannot tell | 8 bullish, 3 neutral; 11/11 used `keyword_fallback` |
| 2026-12-21 | `strategy_tester` | 1 (09:29:28) | 1 | cannot tell | 1 signal emitted (09:29:28) |
| 2026-12-22 | `market_trend` | 34 | 6 | cannot tell | 100% bearish (34/34) |
| 2026-12-22 | `options_chain` (NIFTY) | 21 | 19 (combined NIFTY+BN) | cannot tell | 4 bullish, 8 bearish, 9 neutral |
| 2026-12-22 | `options_chain` (BANKNIFTY) | 21 | (see above) | cannot tell | 8 bullish, 0 bearish, 13 neutral |
| 2026-12-22 | `news_sentiment` | 6 | 6 | cannot tell | 5 bullish, 1 neutral; 6/6 used `keyword_fallback` |
| 2026-12-22 | `strategy_tester` | 1 (10:51:23) | 1 | cannot tell | 2 strategy signals emitted at same timestamp (10:51:23) |
| 2026-12-23 | `market_trend` | 70 | 0 | cannot tell | 100% bearish (70/70) |
| 2026-12-23 | `options_chain` (NIFTY) | 69 | 1 (combined NIFTY+BN) | cannot tell | 8 bullish, 5 bearish, 56 neutral |
| 2026-12-23 | `options_chain` (BANKNIFTY) | 69 | (see above) | cannot tell | 7 bullish, 5 bearish, 57 neutral |
| 2026-12-23 | `news_sentiment` | 11 | 0 | cannot tell | 3 bullish, 8 neutral; 11/11 used `keyword_fallback` |
| 2026-12-23 | `strategy_tester` | 1 (09:15:08) | 0 | cannot tell | 2 strategy signals emitted at same timestamp (09:15:08) |
| 2026-12-24 | `market_trend` | 3 | 0 | cannot tell | 100% bearish (3/3) |
| 2026-12-24 | `options_chain` (NIFTY) | 3 | 0 | cannot tell | 3 neutral |
| 2026-12-24 | `options_chain` (BANKNIFTY) | 3 | 0 | cannot tell | 1 bullish, 2 neutral |
| 2026-12-24 | `news_sentiment` | 1 | 0 | cannot tell | 1 bearish; 1/1 used `keyword_fallback` |
| 2026-12-24 | `strategy_tester` | 1 (09:34:25) | 1 | cannot tell | 1 signal emitted (09:34:25) |

### Cadence limits
- **`news_sentiment` (min interval 30 min):** One gap slightly under 30 min (1795 s) was found in `research_reports`:
  - `2026-12-22 11:56:49` -> `2026-12-22 12:26:41` (`29.88` min — 7 seconds short of 30 min, likely cycle start jitter vs. report persist timestamp). All other intervals were >= 30 min.
- **`strategy_tester` (min interval 390 min / once per session):** **Respected.** Exactly 1 `research_reports` row per day (Dec 21, 22, 23, 24). (The 2 rows in `agent_signals` on Dec 22 and Dec 23 share the exact same second and represent two ranked strategies from that single run.)

### Paid service calls (Tavily, OpenAI)
Direct outbound HTTP call counters did not exist this week, so **exact call counts including retries are cannot tell**. Lower-bound counts inferred from fresh `news_sentiment` reports plus logged failures:

| Day | OpenAI attempts (inferred from `openai sentiment failed` log lines) | OpenAI outcome | Tavily attempts (inferred: fresh news reports + `no news articles` failures) |
|-----|---------------------------------------------------------------------|----------------|-------------------------------------------------------------------------------|
| 2026-12-21 | 11 | 11/11 HTTP 402 `insufficient_balance_error` | >= 12 (11 succeeded, 1 returned empty/failed) |
| 2026-12-22 | 6 | 6/6 HTTP 402 `insufficient_balance_error` | >= 12 (6 succeeded, 6 returned empty/failed) |
| 2026-12-23 | 11 | 11/11 HTTP 402 `insufficient_balance_error` | >= 11 (11 succeeded, 0 failed) |
| 2026-12-24 | 1 | 1/1 HTTP 402 `insufficient_balance_error` | >= 1 (1 succeeded, 0 failed) |
| 2026-12-25 | 0 | — | 0 |

---

## 4. Decisions

Consensus requires `agree_count >= 3` and `avg_confidence >= 0.6` (`internal/manager/research.go`).

| Day | Consensus direction (`research_manager`) | Cycles | `consensus_reached = true` | Max agreeing agents | Max avg confidence | NIFTY spot first -> last (change) |
|-----|------------------------------------------|--------|----------------------------|---------------------|--------------------|-----------------------------------|
| 2026-12-21 | bearish | 21 | 0 | 2 | 0.667 | 25622.45 -> 25540.45 (-82.00) |
| 2026-12-21 | bullish | 6 | 0 | 2 | 0.451 | — |
| 2026-12-21 | neutral | 46 | 0 | 1 | 0.000 | — |
| 2026-12-22 | bearish | 13 | 0 | 2 | 0.764 | 25449.10 -> 25373.55 (-75.55) |
| 2026-12-22 | bullish | 3 | 0 | 2 | 0.327 | — |
| 2026-12-22 | neutral | 24 | 0 | 1 | 0.000 | — |
| 2026-12-23 | bearish | 46 | 0 | 2 | 0.811 | 25409.60 -> 25459.60 (+50.00) |
| 2026-12-23 | neutral | 24 | 0 | 1 | 0.000 | — |
| 2026-12-24 | bearish | 3 | 0 | 2 | 0.844 | 25450.80 -> 25442.00 (-8.80) |

- **Candidates:** 0 (because `consensus_reached` was `false` on all 186 cycles).
- **Gate rejections:** 0 (no candidate reached the gate; `research_reports` does not persist rejection lists either).
- **Paper positions opened/closed:** **0 opened, 0 closed** (`paper_positions` has 0 rows total).
- **Lot sizes recorded in `options_chain_snapshots` (2026-12-21 to 2026-12-24):** `NIFTY = 65` (all 6,132 rows), `BANKNIFTY = 30` (all 6,174 rows). By contrast, pre-fix rows from 2026-12-16 to 2026-12-18 recorded `NIFTY = 75`, `BANKNIFTY = 15`.
- **Fallback premium / fallback lot size:** **cannot tell** for `options_chain` report metadata (`lot_size_source` and `premium_source` keys are absent from `research_reports.data` for all 293 rows). No paper trade occurred, so no trade-time fallback was executed.

Note on `consensus_scored`: 0 rows exist in `agent_predictions` with `agent LIKE 'consensus%'` (expected while agents have `insufficient sample` verdicts).

---

## 5. Scorecard

Output of `bin\lvhub.exe scorecard --days 30` run on 2026-12-27 IST:

```text
LVHub agent scorecard, last 30 days (non-overlapping predictions only)
agent              version    symbol    hor       n  hits    hit wilson95     flat  unsc  cover  days  bull  bear  verdict
market_trend       2026-12-20 NIFTY     30m      20    14    70% 48%-85%         6     4   100%     3   30%   70%  insufficient sample
                     calibration  conf 0.57-0.69: 83% of 6 | conf 0.73-0.77: 71% of 7 | conf 0.77-0.83: 57% of 7
market_trend       2026-12-20 NIFTY     close     2     1    50% 9%-91%          0     1   100%     3   50%   50%  insufficient sample
mtf                2026-12-20 NIFTY     30m       0     0      - -               0     0     1%     0     -     -  insufficient sample
mtf                2026-12-20 NIFTY     close     0     0      - -               1     0     1%     1     -     -  insufficient sample
news_sentiment     2026-12-20 NIFTY     30m       8     3    38% 14%-69%         3     3    59%     3   38%   62%  insufficient sample
                     calibration  conf 0.22-0.29: 50% of 2 | conf 0.29-0.41: 33% of 3 | conf 0.42-0.60: 33% of 3
news_sentiment     2026-12-20 NIFTY     close     2     1    50% 9%-91%          0     1    59%     3   50%   50%  insufficient sample
options_chain      2026-12-20 BANKNIFTY 30m       7     3    43% 16%-75%         5     2    16%     3   57%   43%  insufficient sample
                     calibration  conf 0.23-0.24: 50% of 2 | conf 0.25-0.28: 0% of 2 | conf 0.30-0.35: 67% of 3
options_chain      2026-12-20 BANKNIFTY close     1     1   100% 21%-100%        0     2    16%     3  100%    0%  insufficient sample
options_chain      2026-12-20 NIFTY     30m      16     9    56% 33%-77%         5     2    28%     3   25%   75%  insufficient sample
                     calibration  conf 0.23-0.33: 60% of 5 | conf 0.34-0.38: 80% of 5 | conf 0.39-0.50: 33% of 6
options_chain      2026-12-20 NIFTY     close     2     1    50% 9%-91%          0     1    28%     3   50%   50%  insufficient sample
Verdicts: n < 100 (30m) or < 40 (close) is an insufficient sample; "skill" needs the Wilson lower bound above 50% and above always-bullish/always-bearish on the same rows.
```

Total ledger rows in `agent_predictions`: **686** across 4 agents (2026-12-21 to 2026-12-24):
- `market_trend` NIFTY: 178 total (175 with `outcome_30m` / `outcome_close` populated, 3 unscored from Dec 24)
- `mtf` NIFTY: 186 total (183 populated, 3 unscored from Dec 24; 185/186 direction `neutral`)
- `news_sentiment` NIFTY: 29 total (28 populated, 1 unscored from Dec 24)
- `options_chain` BANKNIFTY: 147 total (144 populated, 3 unscored from Dec 24)
- `options_chain` NIFTY: 146 total (143 populated, 3 unscored from Dec 24)

With one week of data, **`insufficient sample`** is the expected verdict for every agent and horizon (thresholds are `n >= 100` for `30m` and `n >= 40` for `close`). No statistical conclusion should be drawn from these small counts.

---

## 6. Option chain history

Total rows in `options_chain_snapshots`: **16,706** across **7 sessions** (2026-12-16 to 2026-12-24).

| Date | NIFTY rows (snapshots) | BANKNIFTY rows (snapshots) | Lot sizes (N / BN) | Rows with `iv > 0` | Time window (IST) |
|------|------------------------|----------------------------|--------------------|--------------------|-------------------|
| 2026-12-16 | 66 (66) | 66 (66) | 75 / 15 | 0 | 15:35–18:21 |
| 2026-12-17 | 1628 (1628) | 1628 (1628) | 75 / 15 | 0 | 09:15–15:30 |
| 2026-12-18 | 506 (506) | 506 (506) | 75 / 15 | 0 | 13:40–15:30 |
| 2026-12-21 | 2226 (53) | 2268 (54) | 65 / 30 | 0 | 09:29–15:14 |
| 2026-12-22 | 882 (21) | 882 (21) | 65 / 30 | 0 | 10:51–14:01 |
| 2026-12-23 | 2898 (69) | 2898 (69) | 65 / 30 | 0 | 09:15–15:30 |
| 2026-12-24 | 126 (3) | 126 (3) | 65 / 30 | 0 | 09:29–09:39 |

**`iv > 0` is 0 across all 16,706 rows (`min_iv = 0`, `max_iv = 0`).**

`export-options` verification:
```text
.\bin\lvhub.exe export-options --symbol NIFTY --from 2026-12-21 --to 2026-12-21 --out <temp.csv>
Wrote 2226 option rows for NIFTY, 2026-12-21 to 2026-12-21, to <temp.csv>
```
File size: 264,239 bytes, 2,227 lines (header + 2,226 rows). Columns include `id,symbol,expiry,strike,option_type,oi,volume,iv,ltp,captured_at,change_oi,bid,ask,spread_pct,lot_size,token`.

---

## 7. Health and alerts

Incidents recorded in `ops_events` (2026-12-21 to 2026-12-26):

| Opened (IST) | Closed (IST) | Kind | Subject | Details |
|--------------|--------------|------|---------|---------|
| 2026-12-22 11:46:33 | 2026-12-22 11:51:34 | `agent_failure` | `options_chain` | `no options chain data fetched`, `fails_in_a_row: 3` |
| 2026-12-22 13:41:32 | 2026-12-22 13:56:33 | `agent_failure` | `market_trend` | `fetch NIFTY quote: circuit breaker is open`, `fails_in_a_row: 3` |
| 2026-12-22 13:41:32 | 2026-12-22 13:56:36 | `agent_failure` | `options_chain` | `no options chain data fetched`, `fails_in_a_row: 3` |
| 2026-12-22 13:41:32 | 2026-12-22 13:56:42 | `agent_failure` | `news_sentiment` | `no news articles retrieved from tavily`, `fails_in_a_row: 3` |
| 2026-12-23 10:11:37 | 2026-12-23 10:11:57 | `stall` | — | `LVHub research loop STALLED: no cycle completed for 36 minutes while the market is open (last cycle: 2026-12-23 09:35 IST).` |

Telegram alerts sent: **cannot tell exact delivered count** (no `telegram_sent` table/counter). Logged send failures during Sessions 20–24:
- `ops telegram send failed`: 4 (Dec 21: 1, Dec 22: 2, Dec 23: 1) — DNS lookup failure to `api.telegram.org`.
- `cycle telegram message failed`: 7 (Dec 21: 1, Dec 22: 6, Dec 23: 0) — DNS lookup failure to `api.telegram.org`.

LVTrade bridge traffic: `lvtrade_outbound = 0` rows, `lvtrade_callbacks = 0` rows.

---

## 8. Errors and warnings, grouped by message with counts

Sessions 20–24 (2026-12-21 to 2026-12-26): **0 `ERR`, 0 `FTL`, 0 panics.** Warnings grouped below (top groups):

| Count | Message group (`WRN`, Sessions 20–24) |
|------:|---------------------------------------|
| 1,319 | `get historical candles failed error="angel HTTP 403: Access denied because of exceeding access rate"` |
| 296 | `get historical candles failed error="circuit breaker is open"` |
| 286 | `price feed quote error error="circuit breaker is open"` |
| 58 | `options_chain fetch failed error="circuit breaker is open"` |
| 58 | `price feed quote error error="Post ..."` (DNS / timeout) |
| 54 | `options_chain spot quote fallback to yfinance error="circuit breaker is open"` |
| 48 | `market_trend daily candles fallback to yfinance error="angel HTTP 403..." candles=61` |
| 39 | `agent run failed error="no options chain data fetched" agent=options_chain` |
| 35 | `market_trend daily candles fallback to yfinance error="angel HTTP 403..." candles=62` |
| 29 | `openai sentiment failed, using keyword fallback error="openai HTTP 402: ... insufficient_balance_error"` |
| 28 | `market_trend daily candles fallback to yfinance error="circuit breaker is open" candles=62` |
| 28 | `market_trend NIFTY quote fallback to yfinance error="circuit breaker is open"` |
| 16 | `options_chain spot quote failed error="circuit breaker is open"` |
| 8 | `get historical candles failed error="Post ..."` |
| 7 | `agent run failed error="no news articles retrieved from tavily" agent=news_sentiment` |
| 7 | `agent run failed error="fetch NIFTY quote: circuit breaker is open" agent=market_trend` |
| 7 | `cycle telegram message failed error="Post ..."` (contains unredacted bot token URL in raw log) |
| 5 | `lvtrade_bridge.enabled is false in config.yaml: bridge kept disabled although the environment enables it` |
| 4 | `ops telegram send failed error="Post ..."` (contains unredacted bot token URL in raw log) |
| 3 | `agent run failed error="no strategy backtest results produced" agent=strategy_tester` |
| 3 | `options_chain fetch failed error="Post ..."` |
| 3 | `options_chain spot quote fallback to yfinance error="angel HTTP 403..."` |
| 3 | `get active config failed error="no rows in result set"` |
| 2 | `options_chain fetch failed error="context deadline exceeded..."` |
| 2 | `market_trend NIFTY quote fallback to yfinance error="angel HTTP 403..."` |

For completeness, earlier pre-week runs (Sessions 0–19, before Dec 21) had 8 `FTL` lines (3 missing `LVHUB_SERVICE_API_KEY`, 2 unparseable `lvtrade_bridge_dry_run`, 1 missing `OPENAI_API_KEY`, 1 missing `TAVILY_API_KEY`, 1 Postgres auth error).

---

## 9. Findings (most serious first)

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
