<#
.SYNOPSIS
    Builds YaWMS: the web front end, then server\bin\yawms.exe.

.DESCRIPTION
    server\bin\yawms.exe is the one binary everybody runs, including the
    instance you are running now. The binary contains the web files, so the
    web front end is built first.

    Windows does not let anyone overwrite a running .exe, but it does let them
    rename it. If YaWMS is running, the running file is moved aside
    (server\bin\yawms-old-<time>.exe) and the new build takes its place. The
    running processes keep their code until YaWMS is restarted
    (.\bin\yawms.exe stop, then .\bin\yawms.exe dad). Until then, Children
    that Mum starts for new sessions already run the new file. Old files are
    deleted by a later build, once nothing runs them any more.

.PARAMETER SkipWeb
    Build only the server, with the web files from the last web build.

.EXAMPLE
    .\build.ps1
#>
param([switch]$SkipWeb)

$ErrorActionPreference = 'Stop'
$bin = Join-Path $PSScriptRoot 'server\bin'
$exe = Join-Path $bin 'yawms.exe'
$new = Join-Path $bin 'yawms-new.exe'

if (-not $SkipWeb) {
    Push-Location (Join-Path $PSScriptRoot 'web')
    # npm writes to stderr even when it succeeds; where that output is
    # captured, Windows PowerShell 5.1 would stop on it. The exit code says
    # whether it failed.
    $eap = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try {
        npm run build
        if ($LASTEXITCODE -ne 0) { throw 'The web build failed.' }
    } finally {
        $ErrorActionPreference = $eap
        Pop-Location
    }
}

# The version the app shows: the commit (git describe: a tag if there is
# one), "-dirty" with uncommitted changes; such a build also gets its time,
# so two builds of the same changes can be told apart.
$version = 'dev'
try {
    $described = (git -C $PSScriptRoot describe --tags --always --dirty 2>$null)
    if ($LASTEXITCODE -eq 0 -and $described) { $version = "$described".Trim() }
} catch { }
if ($version -like '*-dirty') { $version += '.' + (Get-Date -Format 'yyyyMMdd-HHmm') }

Push-Location (Join-Path $PSScriptRoot 'server')
try {
    go build -ldflags "-X main.version=$version" -o $new ./cmd/yawms
    if ($LASTEXITCODE -ne 0) { throw 'The server build failed.' }
    # The scenario test runner (docs/DEV_SETUP.md, "yawmstest"); it runs
    # server\bin\yawms.exe, next to it.
    go build -o (Join-Path $bin 'yawmstest.exe') ./cmd/yawmstest
    if ($LASTEXITCODE -ne 0) { throw 'The yawmstest build failed.' }
} finally { Pop-Location }

# Binaries moved aside by earlier builds, as far as nothing runs them any more.
Get-ChildItem $bin -Filter 'yawms-old-*.exe' | ForEach-Object {
    try { Remove-Item $_.FullName -ErrorAction Stop } catch { }
}

$running = @(Get-CimInstance Win32_Process -Filter "Name='yawms.exe'" |
    Where-Object { $_.ExecutablePath -eq $exe })
if (Test-Path $exe) {
    try {
        Remove-Item $exe -ErrorAction Stop
    } catch {
        # In use: move it aside.
        Rename-Item $exe ('yawms-old-{0:yyyyMMdd-HHmmss}.exe' -f (Get-Date))
    }
}
Rename-Item $new 'yawms.exe'

Write-Host "Built $exe ($version)"
if ($running.Count -gt 0) {
    Write-Host ("YaWMS is running the previous build ({0} processes). Restart it to use the new one:" -f $running.Count) -ForegroundColor Yellow
    Write-Host '  .\server\bin\yawms.exe stop' -ForegroundColor Yellow
    Write-Host '  .\server\bin\yawms.exe dad' -ForegroundColor Yellow
}
