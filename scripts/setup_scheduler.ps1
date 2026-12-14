<#
.SYNOPSIS
    Register LVHub Daily Research Scheduler in Windows Task Scheduler.
.DESCRIPTION
    Schedules LVHub (`python -m src.scheduler`) to run on weekdays at 3:50 PM IST,
    logging output to data/processed/scheduler.log.
#>

param(
    [string]$TaskName = "LVHub-Daily-Research",
    [string]$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path,
    [string]$TriggerTime = "15:50"
)

$ErrorActionPreference = "Stop"

$PythonExe = Join-Path $RepoRoot ".venv\Scripts\python.exe"
if (-not (Test-Path $PythonExe)) {
    throw "Virtualenv python not found at $PythonExe"
}

$LogDir = Join-Path $RepoRoot "data\processed"
if (-not (Test-Path $LogDir)) {
    New-Item -ItemType Directory -Path $LogDir -Force | Out-Null
}
$LogFile = Join-Path $LogDir "scheduler.log"

$Command = "cd /d `"$RepoRoot`" && `"$PythonExe`" -m src.scheduler >> `"$LogFile`" 2>&1"
$Action = New-ScheduledTaskAction -Execute "cmd.exe" -Argument "/c $Command"
$Trigger = New-ScheduledTaskTrigger -Weekly -DaysOfWeek Monday,Tuesday,Wednesday,Thursday,Friday -At $TriggerTime
$Settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable

Register-ScheduledTask `
    -TaskName $TaskName `
    -Action $Action `
    -Trigger $Trigger `
    -Settings $Settings `
    -Description "LVHub daily research scheduler (3:50 PM IST weekdays)" `
    -Force

Write-Host "Registered Windows Scheduled Task '$TaskName' at $TriggerTime (Mon-Fri). Logs: $LogFile"
