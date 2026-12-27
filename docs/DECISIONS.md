# Decisions and their preconditions

Each decision below is taken only when its condition is true. Until then the current state stays.
Record the date and the evidence here when a condition is met and the decision is carried out.

Agent weights and thresholds in LVHub are heuristics, not a validated edge. The agent scorecard
(`lvhub scorecard`, `GET /api/scorecard`) is how that is measured; nothing here assumes an edge.

## 1. LVTrade bridge

- **Now:** disabled.
- **Dry-run** only after the scorecard-and-safety spec (2026-12-20) is applied **and** a person has
  read one full session of agent signals.
- **Live shadow** only after 5 clean dry-run sessions.
- Paper only throughout. Nothing here enables real orders.

## 2. One executor

- **Now:** both run: LVHub's own paper trader and LVTrade's `lvhub_shadow_positions` book, so no
  signal is left without a paper record.
- **Retire LVHub's paper trader** in favour of LVTrade's `lvhub_shadow_positions` book only after
  10 live-shadow sessions in which every LVHub signal has a matching LVTrade fill or reject.
- **Why:** one executor and one risk gate, instead of two copies that drift apart. The 75-versus-65
  NIFTY lot size is what that drift looks like.

## 3. `consensus.mode: scored`

- **Now:** `equal`. The scored decision is computed in shadow every cycle (ledger agent
  `consensus_scored`) and changes nothing.
- **Switch** only when at least two agents have the scorecard verdict `skill` for their current
  `agent_version`. The switch is a config change Harsh makes, recorded with
  `bin\lvhub.exe freeze-risk --reason "<why>" --allow-looser-risk`, and announced in the Telegram
  start message.

## 4. Scheduled strategy generation

- **Now:** off (migration 022, 2026-12-20). On-demand generation through the API or Telegram is
  unchanged.
- **Back on** after two clean weeks of the base loop (research cycles, scorecard, paper trader and
  alerts running without a stall or an unexplained failure).

## 5. Volatility forecast in shadow (`volatility_shadow`)

- **Now:** measurement only (no vote, no weight in `consensus_scored`, no trade, no signal in any report).
- **Ledger row:** written to `agent_predictions` with `agent = "volatility_shadow"`, `symbol = "NIFTY"`,
  `agent_version = "2026-12-27"`.
- **Formula (for the next 30 minutes of NIFTY at each research cycle):**
  - `implied_move = spot × ATM_IV × sqrt(30 / (252 × 375))`, where `ATM_IV` is the mean decimal implied
    volatility of the nearest-expiry ATM CE and PE rows in `options_chain_snapshots` captured within
    15 minutes of `cycle_at` (`iv > 0`).
  - `forecast_move` = exponentially weighted mean (half-life = 6 periods, decay `0.5^(1/6)`) of the
    absolute 30-minute spot moves (`|end - start|`) over the last 20 completed non-overlapping 30-minute
    periods (09:30–15:00 IST) taken from the current session and the previous session.
  - **Prediction:** `"larger"` if `forecast_move > implied_move`, otherwise `"smaller"`.
  - **Outcome (30m horizon only, ±3 min window):** actual absolute move `|spot_30m - spot|` compared
    against `implied_move`. Correct when `(actual > implied_move)` matches `(prediction == "larger")`,
    wrong when opposite, flat when `actual == implied_move`, unscored when no spot exists in the window.
- **Sampling & baselines:** non-overlapping 30-minute blocks (09:30–15:00 IST), identical to the other
  agents. Three baselines are scored alongside `volatility_shadow` on the exact same decisive rows:
  `always larger`, `always smaller`, and `same as previous period` (previous completed period's actual
  move against its own implied move).
- **Verdict rules:** unchanged (`n < 100` is `insufficient sample`; `skill` requires the Wilson 95% lower
  bound above 50% and above the best baseline on the same rows).
- **Missing or stale IV:** when ATM IV is absent, zero, or older than 15 minutes (or when fewer than 1
  completed 30-minute move is available), no row is written and the skip reason (`missing_atm_iv`,
  `stale_atm_iv`, `insufficient_history`) is counted.
- **Isolation:** `volatility_shadow` is never added to `ScoredAgents`, consensus, the release gate, or
  any directional report.

## 6. Session day type (`session_day_types`)

- **Now:** measurement metadata only (no vote, no trade, no effect on consensus or the gate).
- **Recorded once per IST session** at the first research cycle, into `session_day_types`:
  - `expiry`: the nearest NIFTY expiry in `options_chain_snapshots` is today (IST date).
  - `event`: today's IST date is tagged as an event day in LVTrade's calendar file (configured via
    `calendar.path` / `LVTRADE_CALENDAR_PATH`).
  - `other`: neither expiry nor event, and the calendar file was read successfully.
  - `unknown`: today is not an expiry day and the calendar file could not be read or is unconfigured.
    Never guess.
- **Reporting:** `lvhub scorecard` shows a breakdown by day type, and `lvhub decisions-status` shows
  the number of scored sessions per day type.
