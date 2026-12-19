# LVHub spec — agent scorecard, correctness and safety (2026-12-20)

Repository: `D:\harsh\LVHub` (Go). This file lives at `docs/specs/2026-12-20-scorecard-and-safety.md`. Read all of it before changing anything, then work through the phases in order.

## Why this work exists

LVHub runs four research agents every 5 minutes during NSE hours (`market_trend`, `news_sentiment`, `strategy_tester`, `options_chain`), combines their votes into a consensus, passes a candidate through the release gate, and paper trades it. It has never completed a live session with its current code. The first is Monday 2026-12-21.

The larger aim: LVHub should be the part of the system that **keeps score**. Today every agent's vote counts the same and nothing records whether an agent was right, so the system cannot learn which of its inputs are worth anything. A handful of paper trades per week will never answer that. Scoring every agent prediction against what the market did next gives hundreds of scored cases per week.

A code check on 2026-12-20 (after commit `8d12dfc`) also found things that are wrong as built:

1. **The paper trader cannot open a position.** `internal/paper/trader.go` sizes with `RiskManagerV2.CalculatePositionSize("options", ...)`. No edge is ever registered for `"options"`, so the defaults apply (win rate 0.55, payoff 1.5 → Kelly 0.25). Quarter Kelly on capital 15,000 is 937.50, below the 1,000 floor in `KellyPositionValue`, so the size is 0 and every entry fails with "risk sizing returned zero quantity". If it did return a value, the quantity is value / premium (units) and is stored as `Lots`.
2. **Lot size 75 is still a fallback** in `internal/paper/trader.go`, `internal/storage/postgres.go` (two places) and `internal/storage/week4_postgres.go` (two places). The real sizes are NIFTY 65, BANKNIFTY 30.
3. **`strategy_tester` votes a market direction from the sign of a backtest's average P&L** ("bullish" when the top strategy made money). That says nothing about direction, yet it is one of four votes in a 3-of-4 rule.
4. **Every cycle repeats expensive work.** `news_sentiment` calls Tavily and OpenAI every 5 minutes (about 75 times a session). `strategy_tester` refetches 20 sessions of candles for three strategies and inserts their summaries into `strategy_results` each time, about 225 near-identical rows a day.
5. **The daily self-optimizer reports changes that change nothing.** `learning.SelfOptimizer.RunDailyCycle` (15:45 IST) feeds those repeated backtest rows into pattern statistics as if they were trade outcomes, then "promotes" parameter configs and concludes A/B tests. No code outside `internal/learning` and `internal/storage` reads the active config.
6. **`/api/health` always says healthy** with a hard-coded version. A stalled research loop looks the same as a working one. LVHub was once down for hours unnoticed.
7. **Scheduled strategy generation is on by default** (`composer_controls.auto_generation_enabled`), adding 2-3 strategies a day before the base loop has run once. Each extra strategy is another chance to look good by luck.

## Ground rules

These override anything below.

1. Paper only. The LVTrade bridge stays disabled. Never read, print, log or commit `.env`. Never print a token or key.
2. Do not change any value under `risk:` in `config.yaml`. The release gate is not to be loosened in any way.
3. Every scoring weight and threshold in the agents is a heuristic, not a validated edge. Say so in comments. Do not describe anything as proven.
4. Do not run this while the market is open (Mon-Fri 09:00-15:45 IST). No other session may write to this repo while you work: if `git status` ever shows a change you did not make, stop and report.
5. Start: commit this spec file alone (`docs: add scorecard-and-safety spec`). `git status` must then be clean. `git tag pre-scorecard-2026-12-20`.
6. One phase at a time. After each: `gofmt -l .` prints nothing, `go vet ./...` is clean, `go build ./...` and `go test ./...` pass. Then commit with the message given and `git push`. Do not weaken or delete a test to get green; when an expected value changes because the rule changed, keep the test and show the arithmetic in a comment.
7. Migrations are additive, have a down file, and continue the numbering in `internal/storage/migrations` (next is 021). Every subcommand runs migrations at start and exits if one fails, so a bad migration would stop Monday's start. After each phase that adds one, build and run `bin\lvhub.exe migrate` against the local database. If the binary is locked because LVHub is running, stop the `LVHub-Serve` scheduled task first and leave it stopped.
8. A recording or alerting step must never block or change a research cycle. Failures there are logged and the cycle continues.
9. If it is later than 20:00 IST on Sunday 2026-12-20 when a phase ends, skip to the Final section and report. Remaining phases can run in a later session.

---

## Phase 1 — correctness

### 1a. One source for lot size
- Put the fallback in one function in `internal/clients` (65 for NIFTY, 30 for BANKNIFTY; `agents.LotSizeForSymbol` calls it). No other non-test code may contain a lot-size literal.
- Remove every 75. A paper position or snapshot whose lot size is missing takes it from the scrip master, then the fallback function, with a warning.

### 1b. Paper sizing: one lot, checked against the same limits as the gate
- A paper entry is exactly one lot. Units = the signal's lot size.
- Reject, with a logged reason, when: the kill switch is active (keep `CheckKillSwitch`); premium <= 0; stop <= 0 or stop >= premium; premium x lot > `risk.max_per_position`; (premium - stop) x lot > `risk.max_risk_per_trade`.
- Kelly sizing is not used for paper entries. A Kelly fraction needs a measured win rate and payoff; the defaults are assumptions. Leave `KellyPositionValue` available to the API and say in its comment that nothing sizes with it.
- Each paper position records `source` in its metadata: `consensus` or `composer:<strategy name>` (keep `strategy_id`). Open-position limits apply per source: consensus up to `risk.max_positions`, composer strategies up to `paper_trading.max_concurrent_positions`, so generated strategies cannot crowd out the consensus track.
- Tests with the shipped limits (15,000 / 6,500 / 750): premium 30, stop 21, lot 65 → opens 1 lot, 65 units, risk 585; premium 120, stop 84 → rejected for `max_risk_per_trade` (2,340); premium 110, stop 105 → rejected for `max_per_position` (7,150); kill switch active → rejected. Check that P&L and exposure arithmetic elsewhere reads lots x lot size correctly with one lot.

### 1c. `strategy_tester` stops voting
- Its signals carry direction `neutral`. Rankings, win rate and average P&L stay in the report data.
- In `EvaluateConsensus`, the consensus confidence is the mean confidence of the agents that voted for the majority direction (it was the mean over all reports, including non-voters). The numbers stay: at least 3 agreeing and mean confidence >= 0.6. The multi-timeframe check keeps its present role.
- With three voting agents all three must agree, so consensus will be rare. That is accepted: evidence about the agents comes from the scorecard in Phase 3, not from trade count.

### 1d. Agent cadence
- `agents.news_sentiment.min_interval_minutes` (default 30) and `agents.strategy_tester.min_interval_minutes` (default 390, once a session). Between runs the manager reuses the agent's last report for consensus, marked reused with its age.
- A reused report is not stored again: no new `research_reports`, `signals` or `strategy_results` rows, and no scorecard row.

Commit: `fix: one-lot paper sizing within gate limits, real lot sizes everywhere, tester stops voting, agent cadence`

## Phase 2 — LVHub can be seen from outside

- Build version: `scripts/build.ps1` builds with `-ldflags` setting the git short hash and build time. Update the README build line.
- `/api/health` (still unauthenticated, no secrets): `status` (`healthy`, or `degraded` when the market is open and no cycle has completed for 12 minutes), `build`, `started_at`, `market_open`, `last_cycle_at`, `last_cycle_age_seconds`, `cycles_today`, `last_cycle_error`, per agent last success time and last error, `postgres_ok`, `bridge_enabled`, `bridge_dry_run`, `consensus_mode`. LVTrade's watchdog polls this.
- Telegram, through the existing client:
  - one message at start: build, bridge state, consensus mode, risk limits
  - "first research cycle completed" once a day
  - a stall alert when the market is open and no cycle has completed for 12 minutes, once per incident, and a recovery message
  - an agent that fails three fresh runs in a row: one alert per agent per day, with the error
- Telegram being off or unreachable never blocks a cycle.

Tests with an injected clock and sender.
Commit: `feat(ops): real health status, build version, start, stall and agent-failure alerts`

## Phase 3 — the agent scorecard

### Ledger
Migration: table `agent_predictions` with `cycle_at`, `agent`, `agent_version`, `build`, `symbol`, `direction`, `confidence`, `spot`, `details` (jsonb), then per horizon `spot_30m`, `move_30m_pct`, `outcome_30m`, `spot_close`, `move_close_pct`, `outcome_close`, and `scored_at`. Unique on (agent, symbol, cycle_at); index on (agent, cycle_at).

Each cycle, after the agents finish, write one row per **fresh** report:
- `market_trend`, `news_sentiment`, `options_chain` for NIFTY, with the cycle's live NIFTY spot (`options_chain` also for BANKNIFTY with its own spot)
- `mtf`, with its direction and confluence
- `consensus`, only in cycles where consensus was reached
- neutral predictions are stored too
- a cycle without a live spot stores `spot` NULL; those rows stay unscored

`agent_version` is a string constant per agent, bumped whenever that agent's logic changes. Start all at `2026-12-20`.

### Scoring (rules fixed here; do not tune them)
- Two horizons: 30 minutes, and the session close.
- 30 minutes: the spot recorded by the cycle closest to `cycle_at` + 30 min, within 3 minutes either way. Close: the last cycle spot between 15:20 and 15:30 IST that day. Nothing in the window → `unscored`. Never use a price from outside the window.
- `move` = (later spot - spot) / spot. Flat when |move| < 0.05% (30 minutes) or < 0.10% (close). Otherwise `correct` when the sign matches the direction, else `wrong`. Neutral predictions get no outcome.
- Matured rows are scored at the end of each cycle; a job at 15:35 IST finishes the day.

### Scorecard
Predictions 5 minutes apart with a 30-minute horizon overlap almost entirely, so counting all of them overstates the sample. The headline uses non-overlapping rows only:
- 30 minutes: per agent, the first non-neutral prediction in each half-hour block from 09:30 to 15:00
- close: per agent, the first non-neutral prediction at or after 10:00 each day

Per (agent, agent_version, symbol, horizon): n, hits, hit rate with a Wilson 95% interval, flat and unscored counts, coverage (share of cycles that were non-neutral), days covered, the hit rate of "always bullish" and "always bearish" on the same rows, calibration (hit rate by tercile of the agent's own confidence), and a verdict:
- `insufficient sample`: n < 100 (30 minutes) or n < 40 (close)
- `skill`: the Wilson lower bound is above both 50% and the better always-one-side hit rate
- `no evidence of skill`: everything else

### Outputs
- `GET /api/scorecard?days=30`
- `lvhub scorecard [--days N]`: a new subcommand that prints the table and exits. It must not start the server or the agents.
- The 15:45 daily Telegram message gains one line per agent for the 30-minute NIFTY horizon.

Tests: both scoring windows and their unscored paths, the flat bands, non-overlap sampling, Wilson bounds against known values, the baseline comparison, each verdict, and that a reused report adds no row.
Commit: `feat(scorecard): prediction ledger, horizon scoring, calibration and verdict per agent`

## Phase 4 — nothing changes itself without a human yes

- `learning.SelfOptimizer.RunDailyCycle`: no automatic `EvaluateAndPromote` and no automatic `ConcludeTest`. It may compute what it would do and report it as a proposal. The Telegram text must say that nothing was applied.
- Pattern and parameter statistics take closed paper positions only, each once (track by position id). Backtest summary rows from `strategy_results` are not trade outcomes and are no longer fed in.
- Scheduled strategy generation is off by default: a migration sets the column default to FALSE and sets the existing row to FALSE with `paused_reason` "scheduled generation off until the base loop has two clean weeks (2026-12-20)". If the row was last changed by a person, leave it and say so in the report. Generation on demand through the existing API or Telegram command is unchanged.
- The promoter may still retire a strategy or mark it `recommend_live`. `PromoteToLive` and `ConfirmPromote` stay human-only, as they are. Each such action goes to the audit log.
- Risk freeze, mirroring LVTrade:
  - `config/frozen_risk.json` (values, date, reason) and append-only `docs/risk_changes.jsonl`
  - `lvhub freeze-risk --reason "<text>"`; a looser value also needs `--allow-looser-risk`
  - at start, compare the effective limits (after environment overrides) with the frozen ones: any of `max_capital`, `max_per_position`, `max_positions`, `max_risk_per_trade`, `daily_loss_limit`, `paper_trading.max_concurrent_positions` higher than frozen → refuse to start, send a Telegram alert, print the command. Any other difference → start, warn, send one Telegram message.
  - create the first entry at the end of this phase from the limits as shipped, reason "initial freeze 2026-12-20"

Commit: `feat(safety): proposals instead of self-applied changes, scheduled generation off, frozen risk limits`

## Phase 5 — option chain history

`options_chain` already writes one `options_chain_snapshots` row per fetched contract per run, with one `captured_at` per cycle. That table is the only option price history the project has.

- Confirm a row is written for every fetched contract on every fresh run, including runs whose signal is WAIT.
- Add an index on (symbol, captured_at) if there is none.
- `lvhub export-options --symbol NIFTY --from <date> --to <date> --out <file.csv>`, extending `reports.ExportOptionsSnapshots` with a date range.
- A test that two consecutive cycles join on (expiry, strike, option type).

Commit: `feat(history): indexed option chain history with dated export`

## Phase 6 — scored consensus, in shadow only

- `consensus.mode`: `equal` (default) or `scored`.
- An agent's weight is its 30-minute NIFTY Wilson lower bound minus 0.50 when its verdict for the current `agent_version` is `skill`, otherwise 0.
- Scored decision per cycle: S = sum of weight x direction (+1 bullish, -1 bearish, 0 neutral). Direction is the sign of S. It is reached when at least two agents with positive weight agree with it and no agent with positive weight disagrees.
- In `equal` mode, compute the scored decision every cycle and, when reached, write it to the ledger as `consensus_scored`. It has no effect on candidates, the gate or paper trades. With no agent showing skill it is never reached, which is the expected state for the first weeks.
- `scored` mode makes it the live rule. Do not switch it on. Switching is a config change Harsh makes; it is logged like a risk change and announced on Telegram at start.

Tests, including all-zero weights.
Commit: `feat(consensus): score-weighted consensus computed in shadow`

## Phase 7 — written decisions (no code)

`docs/DECISIONS.md`, each entry with the condition that must be true first:

- **Bridge.** Dry-run only after this spec is applied and a person has read one full session of agent signals. Live shadow after 5 clean dry-run sessions.
- **One executor.** LVHub's own paper trader is retired in favour of LVTrade's `lvhub_shadow_positions` book after 10 live-shadow sessions in which every LVHub signal has a matching LVTrade fill or reject. Until then both run, so no signal is left without a paper record. Reason: one executor and one risk gate, instead of two copies that drift apart (the 75-versus-65 lot size is what drift looks like).
- **`consensus.mode: scored`.** Only when at least two agents have the verdict `skill`.
- **Scheduled generation.** Back on after two clean weeks of the base loop.

Commit: `docs: decisions with their preconditions`

---

## Final

1. `scripts/build.ps1`, then `bin\lvhub.exe migrate`.
2. Smoke start: run `bin\lvhub.exe serve` for about 60 seconds (market closed, so no cycles are expected), fetch `/api/health`, stop it. A refusal from the risk check or a migration error here must be fixed now, not on Monday.
3. Leave the `LVHub-Serve` task stopped and confirm its state is Ready, so Monday's 09:00 trigger starts the new binary.
4. Report:
   - commit hash per phase, and any phase not done with the reason
   - test and vet results
   - migrations applied
   - the health JSON from the smoke start
   - LVHub's risk limits next to the limits in `D:\harsh\Trade tool\config\options_shadow.yaml` (read that file only), with every difference listed
   - count of composer strategies by status in the database (read-only query), and whether the generation row had been changed by a person
   - everything that could not be verified without a live market session
