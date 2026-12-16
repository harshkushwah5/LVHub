# LVHub Operations Runbook + Known Issues Log

**Last updated:** 2026-12-16 (Day 1 live)

Single source of truth for current state, known issues, diagnostics, and priorities. Consolidates the 15-hour build sprint (Dec 15 night) plus Day 1 live observations (Dec 16).

---

## 1. System snapshot

### Repos
- **LVHub** (Go) — `D:\harsh\LVHub`, main head `1b27032`
- **LVTrade** (Python) — `D:\harsh\Trade tool`, main head `fd95c1f`

### Status

| Component | Status |
|---|---|
| LVHub Postgres DB | ✅ Connected |
| LVHub Fiber :8080 + Dashboard | ✅ Working when alive |
| LVHub Telegram bot | ✅ Responding |
| LVHub Scheduler task | ✅ Registered |
| LVHub price feed (Angel) | ✅ HTTP/1.1 + transient retry applied (`1b27032`) |
| LVHub research cycles | ⚠️ Check ticker / baseline seed |
| LVTrade Paper Bot | ✅ Live |
| LVTrade Stock Shadow | ✅ Live |
| LVTrade NIFTY Options Shadow | ✅ Live + profitable |
| LVTrade Dashboard 8000/8001 | ✅ Working |

### LVTrade Day 1 results
- Start capital: ₹15,000 → +₹3,280.75 realized
- 9 trades closed, 0 / 3 open
- Risk gate: ₹1,306 correctly REJECTED (>₹750 limit) ✅
- Data: yfinance (^NSEI) + Angel NFO

---

## 2. Known issues

### Issue 1 — HIGH — Angel API intermittent (wsarecv aborted)
Windows Defender / antivirus / network stack killing idle Angel TLS connections.
- Code fix applied in `1b27032`: HTTP/1.1 transport, 30s idle timeout, 15s keepalive, single fresh-connection retry on transient `wsarecv`/`EOF`/`connection reset`.
- Optional Windows Defender exclusion (run as Admin):
```powershell
Add-MpPreference -ExclusionPath "D:\harsh\LVHub"
Add-MpPreference -ExclusionProcess "lvhub.exe"
Test-NetConnection apiconnect.angelone.in -Port 443
```
Permanent fallback: yfinance fallback (D1).

### Issue 2 — HIGH — LVHub process dying silently
Scheduler's 3 retries exhausted. Manual restart needed.
Fix: `Stop-ScheduledTask` → `Start-ScheduledTask`
Permanent: watchdog (D3).

### Issue 3 — MEDIUM — Research cycles never fire
Check `generated_strategies` seed and `serve` research cycle ticker.

### Issue 4 — LOW — Dashboard stale data when process dead
JS blank-out on fetch fail (D4).

### Issue 5 — LOW — UTF-16 log encoding
PowerShell Tee artifact. Edit scheduler (D5).

### Issue 6 — RESOLVED — LVTrade Options Shadow files lost
Restored from dangling commit, re-committed `fd95c1f`.

### Issue 7 — RESOLVED — LVHub secrets strict validation
OpenAI, Tavily, LVHUB_SERVICE_API_KEY, DATABASE_URL all set.

### Issue 8 — RESOLVED — Angel AB1012 X-MACaddress header
Added 6 headers via `setDefaultHeaders`. Commit `b4596d6`.

---

## 3. Diagnostic cheat sheet

```powershell
# Process
Get-Process lvhub -ErrorAction SilentlyContinue

# Scheduler
Get-ScheduledTask -TaskName LVHub-Serve | Get-ScheduledTaskInfo

# Logs
Get-Content D:\harsh\LVHub\logs\lvhub-scheduler.log -Tail 50
Get-Content D:\harsh\LVHub\logs\lvhub-scheduler.log -Tail 20 -Wait

# Restart
Stop-ScheduledTask -TaskName LVHub-Serve
Start-Sleep -Seconds 5
Start-ScheduledTask -TaskName LVHub-Serve

# Health
Invoke-WebRequest http://localhost:8080/api/health

# Angel reachable
Test-NetConnection apiconnect.angelone.in -Port 443

# LVTrade shadow
Get-Content "D:\harsh\Trade tool\data\nifty_options_shadow.log" -Tail 50
```

---

## 4. Pending work

| ID | Item | Priority | Effort | Blocked on |
|---|---|---|---|---|
| D1 | yfinance fallback for LVHub price feed | HIGH | 1-2h | — |
| D2 | Baseline strategies seed verification | HIGH | 15min | — |
| D3 | Process watchdog / auto-restart | HIGH | 30-60min | — |
| D4 | Dashboard stale-data indicator | LOW | 10min | — |
| D5 | UTF-16 log encoding fix | LOW | 5min | — |
| D6 | Cloudflare deployment | — | 2-3h | Domain purchase |
| D7 | LVTrade bridge activation | — | 1h | 2+ weeks stable data |
| D8 | Composer auto-promote | — | 5min | 4-6 weeks data |
