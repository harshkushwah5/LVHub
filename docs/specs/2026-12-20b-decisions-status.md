# LVHub spec — pending-decisions status (2026-12-20b)

Repository: `D:\harsh\LVHub` (Go). This file lives at `docs/specs/2026-12-20b-decisions-status.md`. Read all of it before changing anything. It follows `docs/specs/2026-12-20-scorecard-and-safety.md`, which ran through its Phase 7 (head `73ea250`).

## Why

`docs/DECISIONS.md` lists four decisions that wait for a condition: bridge dry-run, bridge live shadow, retiring LVHub's own paper trader, switching `consensus.mode` to `scored`, and turning scheduled strategy generation back on. Today nobody can see whether a condition is met without reading the database by hand. This adds one read-only command that answers from stored data, so every later change starts from facts.

## Ground rules

1. Paper only. The LVTrade bridge stays disabled. Never read, print, log or commit `.env`.
2. No value under `risk:` changes. `consensus.mode` stays `equal`. Scheduled generation stays off. This spec switches nothing on.
3. Do not run this while the market is open (Mon-Fri 09:00-15:45 IST). No other session may write to this repo while you work.
4. Start: commit this spec file alone (`docs: add decisions-status spec`). `git status` must then be clean. `git tag pre-decisions-status-2026-12-20b`.
5. Finish: `gofmt -l .` prints nothing, `go vet ./...` clean, `go build ./...` and `go test ./...` pass, commit, push.
6. Migrations are additive with a down file and continue the numbering (next is 024). After adding one, build with `scripts/build.ps1` and run `bin\lvhub.exe migrate`. If the binary is locked, stop the `LVHub-Serve` task first and leave it stopped in state Ready.
7. Never guess a number. When the stored data cannot answer, the command prints `CANNOT TELL` and names what is missing.

## The command

`lvhub decisions-status [--json]`. It prints and exits. It must not start the server, the agents or the price feed.

One row per decision: the condition, the current numbers, and `MET`, `NOT MET` or `CANNOT TELL`.

| Decision | Condition | Notes |
|---|---|---|
| Bridge dry-run | at least one full session of agent signals exists since the scorecard spec, **and** `docs/approvals.md` has a line `bridge-dry-run: approved <date>` written by Harsh | A full session is one with at least 60 completed research cycles. The command never writes the approval line. |
| Bridge live shadow | 5 clean dry-run sessions | Clean: bridge enabled in dry-run, at least 60 cycles, no stall incident, no outbound error. |
| Retire LVHub's paper trader | 10 live-shadow sessions in which every signal sent to LVTrade has a fill or a reject callback | |
| `consensus.mode: scored` | at least two agents have the scorecard verdict `skill` for their current `agent_version` on the 30-minute NIFTY horizon | List each agent's verdict and n. |
| Scheduled generation back on | 10 clean sessions of the base loop | Clean: at least 60 cycles, scorecard rows written, no stall incident. |
| Volatility agent (future) | scorecard has 20 sessions; option chain history has 15 sessions | Counts only. |

Stall and agent-failure incidents are sent to Telegram today. If they are not stored anywhere, add a small table (migration 024) and write one row when an incident opens and when it closes, from now on. For sessions before that, the "no stall incident" part is `CANNOT TELL`.

Add the output to the 15:45 daily Telegram message only as one line: how many decisions are `MET`.

## Tests

Against a seeded test store: each decision in each of its three states; a session with 59 cycles is not full; a signal without a callback blocks the paper-trader row; an agent with `skill` on an old `agent_version` does not count; the command opens no listener.

Commit: `feat(ops): pending-decisions status from stored data`

## Final

1. `scripts/build.ps1`, then `bin\lvhub.exe migrate` if a migration was added, then `bin\lvhub.exe decisions-status` once.
2. Leave the `LVHub-Serve` task stopped in state Ready, so Monday's 09:00 trigger starts this binary.
3. Report: commit hash, test and vet results, the command's output, and everything it had to report as `CANNOT TELL`.
