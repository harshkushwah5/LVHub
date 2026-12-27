You are working in D:\harsh\LVHub (Go). Read this whole prompt before changing anything. First save it, exactly as given, as docs/specs/2026-12-27-review-and-week6.md, commit that file alone ("docs: add spec 2026-12-27"), set the tag pre-spec-2026-12-27, then work through the parts in order.

WHY
LVHub ran its first live market sessions in the week of 21 December 2026. Nobody has reviewed them. This prompt reviews that week, closes what is still open from 20 December, adds a backup, and starts two measurements that only record and score. Nothing here gives new code a vote or a trade.

GROUND RULES (they override everything below)
1. Paper only. The LVTrade bridge stays disabled. Never read, print, log or commit .env or any secret.
2. No value under `risk:` changes. `consensus.mode` stays `equal`. Scheduled strategy generation stays off.
3. Agents, consensus, the gate, strike selection, paper sizing and exits behave exactly as before. Golden tests prove it: if the repository has none for these, add them in Part 0 and make sure they pass before any other change.
4. Names that something outside the code depends on stay as they are: routes, JSON fields, config keys, environment variable names, tables, columns, existing migration files, metric names, Telegram commands, CLI commands.
5. Not during market hours (09:00-15:45 IST on a trading day). One writer: if git status shows a change you did not make, stop and report.
6. One part at a time. After each: `gofmt -l .` prints nothing, `go vet ./...`, `go build ./...`, `go test ./...`, then commit with the message given and push. Migrations are additive, with a down file, and continue the numbering. Never weaken a test. Never rewrite history.
7. Do not invent data. When something cannot be measured, write "cannot tell" and say what is missing. Every number in a report comes from a command or query you ran in this session.
8. If a part cannot be finished, stop at the last green commit and do the END section, and say so at the top of the final report.

PART 0 - WHERE THINGS STAND
Print, and keep for the final report:
- the last 30 commits (hash, date, subject) and all tags
- whether docs/specs/2026-12-20c-cleanup.md ran to the end, and which of its phases are committed. If it did not run, do not run it now, except its Phase 3 (admin routes), which Part 2.2 covers.
- the result of go test ./...
- the output of `bin\lvhub.exe decisions-status`
- the build version inside bin\lvhub.exe against the current commit
No commit, unless golden tests had to be added ("test: golden decisions").

PART 1 - REVIEW OF THE FIRST LIVE WEEK
Write docs/reports/2026-12-27-first-week.md from the database and logs\lvhub-scheduler.log (the log is UTF-16). Read-only. Sections:
1. Sessions. For each trading day since 21 December (25 December was an NSE holiday): when the service started and stopped, which build ran, how many research cycles completed (a full session at 5-minute spacing is about 75), and any stall.
2. Start-up lines of each day: the bridge state (it must be disabled), the frozen-risk check, the migration version, every warning.
3. Agents. Per agent and day: fresh runs, reused reports, failures. Were the limits respected (news at most once in 30 minutes, strategy tester once a session)? Number of calls to paid services (Tavily, OpenAI) per day.
4. Decisions. Per day: consensus outcomes (bullish, bearish, none), candidates, gate rejections by reason, paper positions opened and closed with their result, the lot sizes used, and any use of a fallback premium or a fallback lot size.
5. Scorecard. The output of `lvhub scorecard`; ledger rows per agent and horizon; the verdicts. With one week of data "insufficient sample" is the expected verdict: say so rather than reading meaning into small numbers.
6. Option chain history: sessions recorded, and that `export-options` works for one date.
7. Health and alerts: incidents and the Telegram alerts sent.
8. Errors, grouped by message with counts.
9. Findings: what is wrong or doubtful, most serious first, each with its evidence.
Commit: docs: review of the first live week

PART 2 - STILL OPEN FROM 20 DECEMBER
2.1 Bridge. Show from the start-up line of every day that the bridge was disabled, and that a test covers the rule "runs only when both config.yaml and the environment enable it".
2.2 Admin routes. If this is not already done: every route that changes state passes through the admin check (POST /api/watchlist did not). When neither Cloudflare Access nor admin emails are configured, the admin check allows a request only if it comes from the loopback address and carries no CF-Connecting-IP or X-Forwarded-For header; anything else gets 403 and an audit record. With Cloudflare Access or admin emails configured, behaviour is unchanged. Remove the unused AdminMiddleware. Tests: loopback allowed, a LAN address refused, loopback with a forwarding header refused, the configured-email path unchanged. Read-only routes and /api/health stay open to this machine.
Commit: fix(api): admin routes need a local caller when no access control is configured

PART 3 - SAFEGUARDS
3.1 Backup. Add scripts\backup.ps1: a pg_dump of the LVHub database into D:\harsh\backups\lvhub\<date>\ (the connection comes from the environment and is never printed), together with config\frozen_risk.json and docs\risk_changes.jsonl. Keep 30 days. `-Verify` restores the dump into a scratch database, compares the row counts of the main tables with the source, and drops the scratch database. Register a daily task at 16:05; if that needs elevation, print the command for Harsh. If pg_dump is not installed, say so and give the install step; do not build a substitute. Run it once and show the verify output.
3.2 No secret in git. Search the tracked files, and the file names in the history, for keys, tokens, passwords and connection strings. Print file names and line numbers only, never a value. If one is found, stop and report it; do not try to remove it from history.
3.3 Paid calls made visible. The 15:45 daily Telegram report gains one line: the number of Tavily calls and OpenAI calls that day. Counts only.
Commit: ops: verified database backup; daily count of paid API calls

PART 4 - TWO MEASUREMENTS THAT ONLY RECORD (ledger rows; no vote, no trade)
Write each definition into docs/DECISIONS.md and commit it before writing any code for it.
4.1 Volatility forecast in shadow. At each research cycle, for the next 30 minutes of NIFTY:
- implied move = spot x ATM implied volatility x sqrt(30 / (252 x 375))
- forecast move = exponentially weighted mean (half-life 6 periods) of the absolute 30-minute moves over the last 20 completed 30-minute periods, taken from the current session and the one before
- prediction: "larger" if the forecast move is above the implied move, otherwise "smaller"
- outcome: the absolute move of NIFTY over the next 30 minutes against the implied move
Ledger agent name: volatility_shadow. Sampling without overlap, as for the other agents. Three baselines are scored beside it: always larger, always smaller, same as the previous period. The scorecard's verdict rules are unchanged. It never appears in consensus, in the weights of the scored consensus, or in any report as a signal. When the ATM implied volatility is missing or stale, no row is written and the reason is counted.
4.2 Day type. At the first cycle of a session store the day type: expiry day (the nearest NIFTY expiry is today), event day (a tagged day in LVTrade's calendar file, read from a configured path), other. If the calendar cannot be read, store "unknown" and never guess. The scorecard output gains a breakdown by day type.
4.3 `decisions-status` gains two rows: the sample size and verdict of volatility_shadow, and the number of scored sessions per day type.
Tests for the arithmetic of 4.1 with fixed inputs, for each day type, and that neither measurement can reach consensus or the gate.
Commits: "docs: definitions of the shadow measurements", then "feat(scorecard): volatility forecast and day type recorded in shadow"

END (always)
1. Copy the current bin\lvhub.exe to bin\lvhub-before-2026-12-27.exe (not tracked by git), then scripts\build.ps1. If the binary is locked, stop the LVHub-Serve task first.
2. Run `bin\lvhub.exe migrate` if a migration was added, then `bin\lvhub.exe decisions-status`.
3. Start test: run `bin\lvhub.exe serve` by hand for 90 seconds, then stop it. Confirm in its output: no ERR, FTL or panic; the bridge is reported disabled; the frozen-risk check passed; migrations are at the latest version; GET /api/health answers with this build. If it does not start cleanly, fix the cause or put it at the top of the report.
4. Leave the LVHub-Serve task stopped, in state Ready, so the next 09:00 trigger starts this binary.

FINAL REPORT
1. The state found in Part 0.
2. Commit hash per part; anything skipped, with the reason.
3. The findings section of the first-week review, in full.
4. Part 2: evidence for the bridge and for the admin routes, with the list of state-changing routes and their check.
5. The backup's verify output and the result of the task registration.
6. Part 4: the two definitions as committed, and the first rows written if a session has run.
7. The start test's result.
8. Tests before and after (counts).
9. Everything Harsh must do by hand, and everything that could not be verified.
Write the same report to docs/reports/2026-12-27-final-report.md and commit it, so it can be pasted elsewhere.
