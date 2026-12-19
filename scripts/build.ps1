# Builds bin\lvhub.exe with the git short hash and build time baked in (shown by /api/health
# and the Telegram start message). Run from anywhere: powershell -File scripts\build.ps1
$ErrorActionPreference = "Stop"
Set-Location (Split-Path -Parent $PSScriptRoot)

$hash = (git rev-parse --short HEAD).Trim()
if (git status --porcelain --untracked-files=no) { $hash = "$hash-dirty" }
$time = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
$pkg = "github.com/harshkushwah5/LVHub/internal/ops"

go build -ldflags "-X $pkg.Version=$hash -X $pkg.BuildTime=$time" -o bin\lvhub.exe .\cmd\lvhub
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
Write-Host "built bin\lvhub.exe  build $hash  at $time"
