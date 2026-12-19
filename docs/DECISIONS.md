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
