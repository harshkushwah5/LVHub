<#
.SYNOPSIS
    Backs up the LVHub PostgreSQL database, config\frozen_risk.json, and docs\risk_changes.jsonl
    to D:\harsh\backups\lvhub\<yyyy-MM-dd>\ and retains 30 days of backups.
.PARAMETER Verify
    Restores the dump into a temporary scratch database, compares row counts of the main tables
    against the source database, and drops the scratch database.
.PARAMETER RegisterTask
    Attempts to register the daily 16:05 scheduled task "LVHub-Backup".
.PARAMETER BackupRoot
    Destination root directory (default: D:\harsh\backups\lvhub).
.PARAMETER KeepDays
    Number of days of daily backups to retain (default: 30).
#>
[CmdletBinding()]
param(
    [switch]$Verify,
    [switch]$RegisterTask,
    [string]$BackupRoot = "D:\harsh\backups\lvhub",
    [int]$KeepDays = 30
)

$ErrorActionPreference = "Stop"
$repoRoot = Split-Path -Parent $PSScriptRoot

function Find-PgTool([string]$name) {
    $cmd = Get-Command $name -ErrorAction SilentlyContinue
    if ($cmd) { return $cmd.Source }
    $candidates = @(
        Get-ChildItem "C:\Program Files\PostgreSQL\*\bin\$name.exe" -ErrorAction SilentlyContinue |
            Sort-Object FullName -Descending |
            Select-Object -First 1 -ExpandProperty FullName
    )
    if ($candidates.Count -gt 0 -and $candidates[0]) { return $candidates[0] }
    return $null
}

$pgDump    = Find-PgTool "pg_dump"
$pgRestore = Find-PgTool "pg_restore"
$psql      = Find-PgTool "psql"

if (-not $pgDump -or -not $pgRestore -or -not $psql) {
    Write-Error "PostgreSQL client tools (pg_dump / pg_restore / psql) not found. Install PostgreSQL 18 (e.g. 'winget install PostgreSQL.PostgreSQL.18') and re-run."
    exit 1
}

if ($RegisterTask) {
    $scriptPath = Join-Path $PSScriptRoot "backup.ps1"
    $taskName = "LVHub-Backup"
    try {
        $action = New-ScheduledTaskAction `
            -Execute "powershell.exe" `
            -Argument "-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File `"$scriptPath`" -Verify" `
            -WorkingDirectory $repoRoot
        $trigger = New-ScheduledTaskTrigger -Weekly -DaysOfWeek Monday,Tuesday,Wednesday,Thursday,Friday -At 4:05PM
        $settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable
        Register-ScheduledTask -TaskName $taskName -Action $action -Trigger $trigger -Settings $settings `
            -Description "LVHub daily verified database backup at 16:05 IST" -Force | Out-Null
        Write-Host "Registered scheduled task '$taskName' (Mon-Fri 16:05)."
        exit 0
    } catch {
        Write-Warning "Could not register task '$taskName' (may require elevated PowerShell): $($_.Exception.Message)"
        Write-Host "Run as Administrator:"
        Write-Host "  Register-ScheduledTask -TaskName 'LVHub-Backup' -Action (New-ScheduledTaskAction -Execute 'powershell.exe' -Argument '-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File `"$scriptPath`" -Verify' -WorkingDirectory '$repoRoot') -Trigger (New-ScheduledTaskTrigger -Weekly -DaysOfWeek Monday,Tuesday,Wednesday,Thursday,Friday -At 4:05PM) -Settings (New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable) -Force"
        exit 2
    }
}

# Read DATABASE_URL from environment only; if absent, load just that key from .env without printing it.
$dbUrl = $env:DATABASE_URL
if ([string]::IsNullOrWhiteSpace($dbUrl)) {
    $envFile = Join-Path $repoRoot ".env"
    if (Test-Path $envFile) {
        foreach ($line in Get-Content $envFile) {
            $trim = $line.Trim()
            if ($trim -match '^DATABASE_URL=(.+)$') {
                $val = $Matches[1].Trim()
                if (($val.StartsWith('"') -and $val.EndsWith('"')) -or ($val.StartsWith("'") -and $val.EndsWith("'"))) {
                    $val = $val.Substring(1, $val.Length - 2)
                }
                $dbUrl = $val
                break
            }
        }
    }
}
if ([string]::IsNullOrWhiteSpace($dbUrl)) {
    Write-Error "DATABASE_URL is not set in the environment (and not found in .env)."
    exit 1
}

# Parse URI into PG* env vars so credentials never appear on process command lines or output.
$uri = [System.Uri]$dbUrl
$pgHost = $uri.Host
$pgPort = if ($uri.Port -gt 0) { [string]$uri.Port } else { "5432" }
$pgDb   = $uri.AbsolutePath.TrimStart('/')
$userInfo = $uri.UserInfo
$pgUser = ""
$pgPass = ""
if ($userInfo -match '^([^:]+):(.*)$') {
    $pgUser = [System.Uri]::UnescapeDataString($Matches[1])
    $pgPass = [System.Uri]::UnescapeDataString($Matches[2])
} elseif ($userInfo) {
    $pgUser = [System.Uri]::UnescapeDataString($userInfo)
}

$env:PGHOST     = $pgHost
$env:PGPORT     = $pgPort
$env:PGUSER     = $pgUser
$env:PGPASSWORD = $pgPass
$env:PGDATABASE = $pgDb

try {
    $dateStr = (Get-Date).ToString("yyyy-MM-dd")
    $destDir = Join-Path $BackupRoot $dateStr
    New-Item -ItemType Directory -Force -Path $destDir | Out-Null

    $dumpFile = Join-Path $destDir "lvhub.dump"
    & $pgDump -Fc --no-owner --no-acl -f $dumpFile
    if ($LASTEXITCODE -ne 0) {
        throw "pg_dump failed with exit code $LASTEXITCODE"
    }

    foreach ($rel in @("config\frozen_risk.json", "docs\risk_changes.jsonl")) {
        $src = Join-Path $repoRoot $rel
        if (Test-Path $src) {
            Copy-Item -Path $src -Destination $destDir -Force
        } else {
            Write-Warning "Missing expected file: $rel"
        }
    }

    $dumpSize = (Get-Item $dumpFile).Length
    Write-Host "Backup complete: $destDir (lvhub.dump: $dumpSize bytes)"

    # Prune backups older than KeepDays (only yyyy-MM-dd directories)
    $cutoff = (Get-Date).Date.AddDays(-$KeepDays)
    Get-ChildItem -Path $BackupRoot -Directory -ErrorAction SilentlyContinue | ForEach-Object {
        $parsed = [datetime]::MinValue
        if ([datetime]::TryParseExact($_.Name, "yyyy-MM-dd", $null, [System.Globalization.DateTimeStyles]::None, [ref]$parsed)) {
            if ($parsed -lt $cutoff) {
                Remove-Item -Path $_.FullName -Recurse -Force
                Write-Host "Pruned old backup: $($_.Name)"
            }
        }
    }

    if ($Verify) {
        $scratchDb = "lvhub_verify_" + (Get-Date).ToString("yyyyMMddHHmmss")
        $mainTables = @(
            "research_reports",
            "agent_signals",
            "agent_predictions",
            "options_chain_snapshots",
            "options_signals",
            "paper_positions",
            "ops_events",
            "daily_reports",
            "audit_log",
            "schema_migrations"
        )
        $created = $false
        try {
            $env:PGDATABASE = "postgres"
            & $psql -v ON_ERROR_STOP=1 -q -c "CREATE DATABASE `"$scratchDb`";"
            if ($LASTEXITCODE -ne 0) { throw "CREATE DATABASE failed ($LASTEXITCODE)" }
            $created = $true

            $env:PGDATABASE = $scratchDb
            & $pgRestore --no-owner --no-acl -d $scratchDb $dumpFile
            if ($LASTEXITCODE -ne 0) { throw "pg_restore failed ($LASTEXITCODE)" }

            $mismatches = 0
            Write-Host "Verify row counts (source vs restored scratch DB):"
            foreach ($tbl in $mainTables) {
                $env:PGDATABASE = $pgDb
                $srcCnt = (& $psql -t -A -v ON_ERROR_STOP=1 -c "SELECT count(*) FROM `"$tbl`";").Trim()
                if ($LASTEXITCODE -ne 0) { throw "source count failed for $tbl" }

                $env:PGDATABASE = $scratchDb
                $dstCnt = (& $psql -t -A -v ON_ERROR_STOP=1 -c "SELECT count(*) FROM `"$tbl`";").Trim()
                if ($LASTEXITCODE -ne 0) { throw "restored count failed for $tbl" }

                $ok = ($srcCnt -eq $dstCnt)
                if (-not $ok) { $mismatches++ }
                $mark = if ($ok) { "OK" } else { "MISMATCH" }
                Write-Host ("  {0,-26} source={1,8}  restored={2,8}  [{3}]" -f $tbl, $srcCnt, $dstCnt, $mark)
            }
            if ($mismatches -gt 0) {
                throw "Verification failed: $mismatches table row-count mismatch(es)"
            }
            Write-Host "Verify PASSED: all $($mainTables.Count) main table row counts match."
        } finally {
            if ($created) {
                $env:PGDATABASE = "postgres"
                & $psql -q -c "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '$scratchDb' AND pid <> pg_backend_pid();" | Out-Null
                & $psql -q -c "DROP DATABASE IF EXISTS `"$scratchDb`";" | Out-Null
                Write-Host "Dropped scratch database: $scratchDb"
            }
        }
    }
} finally {
    Remove-Item Env:PGHOST,Env:PGPORT,Env:PGUSER,Env:PGPASSWORD,Env:PGDATABASE -ErrorAction SilentlyContinue
}
