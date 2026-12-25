[CmdletBinding()]
param(
    [switch]$ConfirmLive,
    [Alias('Pid')]
    [int]$ProcessId = 0,
    [string]$Character = '',
    [string]$Listen = '127.0.0.1:18765',
    [string]$Binary = '',
    [string]$ProfilePath = '',
    [string]$CatalogPath = '',
    [ValidateRange(5, 600)]
    [int]$TimeoutSec = 45,
    [switch]$DryRun
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
$OutputEncoding = [System.Text.Encoding]::UTF8

$repoRoot = Split-Path -Parent $PSScriptRoot

# Safety gate: explicit opt-in plus explicit non-zero PID and character. Never prompts interactively.
if (-not $ConfirmLive -and $env:D2RRADAR_LIVE_ACCEPTANCE -ne '1') {
    throw "Live acceptance is opt-in only. Pass -ConfirmLive (or D2RRADAR_LIVE_ACCEPTANCE=1) with -ProcessId and -Character."
}
if ($ProcessId -le 0 -or $ProcessId -gt [int]::MaxValue) {
    throw "Explicit positive target -ProcessId is required (0 / by-name attachment is not accepted)."
}
if ([string]::IsNullOrWhiteSpace($Character)) {
    throw "Explicit -Character name is required."
}

# Loopback-only listener validation.
$listenParts = $Listen -split ':'
if ($listenParts.Count -ne 2 -or $listenParts[0] -notin @('127.0.0.1', 'localhost')) {
    throw "Listen address must be loopback IPv4 host:port (127.0.0.1 or localhost)."
}
$port = 0
if (-not [int]::TryParse($listenParts[1], [ref]$port) -or $port -lt 1 -or $port -gt 65535) {
    throw "Listen port must be an integer in 1..65535."
}

if ([string]::IsNullOrWhiteSpace($Binary)) { $Binary = Join-Path $repoRoot 'd2rradar.exe' }
$autoProfiles = [string]::IsNullOrWhiteSpace($ProfilePath)
if (-not $autoProfiles -and [string]::IsNullOrWhiteSpace($CatalogPath)) {
    $CatalogPath = $ProfilePath.Replace('.runtime.json', '.catalog.json')
}
if ($autoProfiles -and -not [string]::IsNullOrWhiteSpace($CatalogPath)) {
    throw "-CatalogPath requires an explicit -ProfilePath; omit both for automatic version detection."
}
$profilesDir = Join-Path $repoRoot 'profiles'

# Read-only query of target process metadata. The target process is NEVER stopped or killed by this script.
$targetProc = Get-Process -Id $ProcessId -ErrorAction Stop

if ($DryRun) {
    Write-Output "DRY RUN READ-ONLY plan: target PID=$ProcessId name=$($targetProc.ProcessName) character=$Character"
    Write-Output "Would launch d2rradar with automatic version detection=$autoProfiles; -pid $ProcessId -character $Character -listen $Listen (GET-only HTTP checks; no process kill of target)."
    return
}

if (-not (Test-Path -LiteralPath $Binary -PathType Leaf)) {
    throw "d2rradar binary not found at '$Binary'. Build it or pass -Binary."
}
if ($autoProfiles) {
    if (-not (Test-Path -LiteralPath $profilesDir -PathType Container)) { throw "Profiles directory not found: $profilesDir" }
} else {
    if (-not (Test-Path -LiteralPath $ProfilePath -PathType Leaf)) { throw "Profile not found: $ProfilePath" }
    if (-not (Test-Path -LiteralPath $CatalogPath -PathType Leaf)) { throw "Catalog not found: $CatalogPath" }
}

# Refuse to start if the chosen loopback port is already bound by another server.
$probe = New-Object System.Net.Sockets.TcpListener([System.Net.IPAddress]::Loopback, $port)
try {
    $probe.Start()
} catch {
    throw "Listen port $port is already in use."
} finally {
    $probe.Stop()
}

$baseUrl = "http://127.0.0.1:$port"
$tmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("d2rradar-live-" + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $tmpDir | Out-Null
$stdoutLog = Join-Path $tmpDir 'radar.out.log'
$stderrLog = Join-Path $tmpDir 'radar.err.log'
$child = $null

try {
    Write-Output "READ-ONLY live acceptance: target PID=$ProcessId ($($targetProc.ProcessName)), character=$Character"
    if ($autoProfiles) {
        $argList = @('-profiles', 'profiles')
    } else {
        $argList = @(
            '-profile', "`"$ProfilePath`"",
            '-catalog', "`"$CatalogPath`""
        )
    }
    $argList += @(
        '-listen', $Listen,
        '-pid', "$ProcessId",
        '-character', "`"$Character`""
    )
    $child = Start-Process -FilePath (Resolve-Path $Binary).Path -ArgumentList $argList -WorkingDirectory $repoRoot -PassThru -RedirectStandardOutput $stdoutLog -RedirectStandardError $stderrLog

    $deadline = [DateTime]::UtcNow.AddSeconds($TimeoutSec)
    $attached = $false
    while ([DateTime]::UtcNow -lt $deadline) {
        if ($child.HasExited) {
            $errText = if (Test-Path $stderrLog) { Get-Content -LiteralPath $stderrLog -Raw } else { '' }
            throw "d2rradar exited early (code $($child.ExitCode)): $errText"
        }
        try {
            $health = Invoke-RestMethod -Uri "$baseUrl/health" -Method Get -TimeoutSec 3
            if ($health.attached -eq $true -and $health.stale -eq $false) {
                $attached = $true
                break
            }
        } catch {
            # HTTP not ready yet.
        }
        Start-Sleep -Milliseconds 500
    }
    if (-not $attached) { throw "Timed out after $TimeoutSec s waiting for fresh attached snapshot." }

    $profInfo = Invoke-RestMethod -Uri "$baseUrl/api/v1/profile" -Method Get -TimeoutSec 5
    $snap = Invoke-RestMethod -Uri "$baseUrl/api/v1/snapshot" -Method Get -TimeoutSec 5
    $expectedBuild = if ($autoProfiles) {
        [string]$targetProc.MainModule.FileVersionInfo.FileVersion
    } else {
        [string](Get-Content -LiteralPath $ProfilePath -Raw | ConvertFrom-Json).build
    }
    if ([string]$profInfo.build -ne [string]$expectedBuild -or [string]$snap.build -ne [string]$expectedBuild) {
        throw "Build identity mismatch in /profile or /snapshot."
    }
    if ($snap.stale -ne $false) { throw "Snapshot is unexpectedly stale." }
    if ($null -eq $snap.mainPlayer -or [string]::IsNullOrWhiteSpace([string]$snap.mainPlayer.name)) {
        throw "Snapshot mainPlayer is null; character could not be resolved."
    }
    if (-not ([string]$snap.mainPlayer.name).Equals($Character, [StringComparison]::OrdinalIgnoreCase)) {
        throw "Snapshot mainPlayer '$($snap.mainPlayer.name)' does not match expected character '$Character'."
    }
    # Confirm target process was never terminated during observation.
    $stillRunning = Get-Process -Id $ProcessId -ErrorAction Stop
    Write-Output "PASS: read-only snapshot ok; snapshotId=$($snap.snapshotId) character=$($snap.mainPlayer.name) targetStillRunning=$([bool]($null -ne $stillRunning))"
} finally {
    # Cleanup applies ONLY to the d2rradar child process spawned by this script, never the target game process.
    if ($null -ne $child) {
        $childRef = Get-Process -Id $child.Id -ErrorAction SilentlyContinue
        if ($null -ne $childRef -and -not $child.HasExited) {
            Stop-Process -Id $childRef.Id -Force -ErrorAction SilentlyContinue
            Wait-Process -Id $childRef.Id -Timeout 5 -ErrorAction SilentlyContinue
        }
    }
    if (Test-Path -LiteralPath $tmpDir) { Remove-Item -LiteralPath $tmpDir -Recurse -Force -ErrorAction SilentlyContinue }
}
