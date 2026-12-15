# ============================================================
# LVHub Windows Task Scheduler setup
# Mirrors LVTrade's scheduler pattern
# Run this ONCE as Administrator
# ============================================================

$taskName = "LVHub-Serve"
$exePath  = "D:\harsh\LVHub\bin\lvhub.exe"
$workDir  = "D:\harsh\LVHub"
$logDir   = "D:\harsh\LVHub\logs"
$logFile  = "$logDir\lvhub-scheduler.log"

# --- 1. Sanity checks ---
if (-not (Test-Path $exePath)) {
    Write-Error "Binary not found at $exePath. Run 'go build -o bin/lvhub.exe ./cmd/lvhub' first."
    exit 1
}
if (-not (Test-Path "$workDir\.env")) {
    Write-Warning "No .env found at $workDir\.env -- LVHub will fail at startup. Create it before next run."
}

# --- 2. Ensure log directory ---
New-Item -ItemType Directory -Force -Path $logDir | Out-Null

# --- 3. Define the action: start lvhub with output tee-d to log file ---
# Hidden window so it doesn't pop up on your desktop
$psCmd = "Set-Location '$workDir'; & '$exePath' serve *>&1 | Tee-Object -FilePath '$logFile' -Append"
$action = New-ScheduledTaskAction `
    -Execute "powershell.exe" `
    -Argument "-NoProfile -WindowStyle Hidden -Command `"$psCmd`"" `
    -WorkingDirectory $workDir

# --- 4. Trigger: weekdays 9:00 AM IST ---
# Note: Windows uses system local time; ensure your laptop is on IST
$trigger = New-ScheduledTaskTrigger `
    -Weekly `
    -DaysOfWeek Monday,Tuesday,Wednesday,Thursday,Friday `
    -At 9:00AM

# --- 5. Settings ---
$settings = New-ScheduledTaskSettingsSet `
    -AllowStartIfOnBatteries `
    -DontStopIfGoingOnBatteries `
    -ExecutionTimeLimit (New-TimeSpan -Hours 7) `
    -StartWhenAvailable `
    -RestartCount 3 `
    -RestartInterval (New-TimeSpan -Minutes 1)

# --- 6. Principal: current user, highest privileges, interactive ---
$principal = New-ScheduledTaskPrincipal `
    -UserId $env:USERNAME `
    -LogonType Interactive `
    -RunLevel Highest

# --- 7. Register (or update if exists) ---
Register-ScheduledTask `
    -TaskName $taskName `
    -Action $action `
    -Trigger $trigger `
    -Settings $settings `
    -Principal $principal `
    -Description "LVHub Go -- research + paper trading; auto-starts weekdays 9 AM IST" `
    -Force | Out-Null

# --- 8. Report ---
Write-Host ""
Write-Host "Scheduled task '$taskName' created successfully." -ForegroundColor Green
Write-Host ""
Write-Host "Next scheduled run: next weekday at 9:00 AM" -ForegroundColor Cyan
Write-Host "Logs will be written to: $logFile" -ForegroundColor Cyan
Write-Host ""
Write-Host "Useful commands:" -ForegroundColor Yellow
Write-Host "  Start now (for testing):"
Write-Host "    Start-ScheduledTask -TaskName $taskName"
Write-Host ""
Write-Host "  Check if running:"
Write-Host "    Get-ScheduledTask -TaskName $taskName | Get-ScheduledTaskInfo"
Write-Host ""
Write-Host "  Tail logs:"
Write-Host "    Get-Content '$logFile' -Tail 50 -Wait"
Write-Host ""
Write-Host "  Stop:"
Write-Host "    Stop-ScheduledTask -TaskName $taskName"
Write-Host ""
Write-Host "  Remove:"
Write-Host "    Unregister-ScheduledTask -TaskName $taskName -Confirm:`$false"
Write-Host ""
Write-Host "  GUI: run 'taskschd.msc' and find '$taskName' in Task Scheduler Library"
