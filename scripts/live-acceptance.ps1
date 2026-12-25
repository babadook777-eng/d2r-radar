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
    [switch]$DryRun,
    [ValidateSet('snapshot', 'multi-pid', 'steam-bnet-steam', 'lobby-game', 'error-code', 'sessions')]
    [string]$Scenario = 'snapshot',
    [string]$ProcessIds = '',
    [string]$ExpectedCharacters = '',
    [int]$SteamPid = 0,
    [int]$BattleNetPid = 0,
    [string]$SteamCharacter = '',
    [string]$BattleNetCharacter = '',
    [string]$ExpectedPhases = 'lobby,game',
    [ValidateSet('', 'process_not_found', 'unsupported_version', 'module_identity_mismatch', 'core_read_failed', 'no_main_player')]
    [string]$ExpectedLastErrorCode = '',
    [switch]$RequireSessions,
    [string]$ExpectedSessionPids = ''
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
$OutputEncoding = [System.Text.Encoding]::UTF8

# Safe lastErrorCode contract shared with the service /health status surface.
$script:SafeLastErrorCodes = @(
    'process_not_found',
    'unsupported_version',
    'module_identity_mismatch',
    'core_read_failed',
    'no_main_player'
)

# ---------------------------------------------------------------------------
# Pure / HTTP-only assertion helpers (dot-sourced by offline unit tests).
# Functions below NEVER start or stop processes and only issue HTTP GET calls.
# ---------------------------------------------------------------------------

function Get-JsonPropertyValue {
    param([AllowNull()][object]$Object, [Parameter(Mandatory = $true)][string]$Name)
    if ($null -eq $Object) { return $null }
    $prop = $Object.PSObject.Properties[$Name]
    if ($null -eq $prop) { return $null }
    return $prop.Value
}

function Assert-SafeLastErrorCode {
    param([AllowNull()][string]$Code, [bool]$AllowEmpty = $true)
    if ($null -eq $Code -or $Code -eq '') {
        if ($AllowEmpty) { return }
        throw "lastErrorCode is missing or empty; expected one of: $($script:SafeLastErrorCodes -join ', ')"
    }
    if ($script:SafeLastErrorCodes -cnotcontains $Code) {
        throw "Unsafe or unknown lastErrorCode '$Code'; expected one of: $($script:SafeLastErrorCodes -join ', ')"
    }
}

function Test-InGameSnapshotState {
    param([AllowNull()][object]$Snapshot, [string]$Character = '')
    if ($null -eq $Snapshot) { return $false }
    if ((Get-JsonPropertyValue $Snapshot 'stale') -ne $false) { return $false }
    $client = Get-JsonPropertyValue $Snapshot 'client'
    if ((Get-JsonPropertyValue $client 'inGame') -ne $true) { return $false }
    $mp = Get-JsonPropertyValue $Snapshot 'mainPlayer'
    if ($null -eq $mp) { return $false }
    $name = [string](Get-JsonPropertyValue $mp 'name')
    if ($name -eq '') { return $false }
    if ($Character -ne '' -and -not $name.Equals($Character, [StringComparison]::OrdinalIgnoreCase)) { return $false }
    return $true
}

function Test-LobbySnapshotState {
    param([AllowNull()][object]$Snapshot, [AllowNull()][object]$Health)
    if ($null -ne $Snapshot) {
        if ((Get-JsonPropertyValue $Snapshot 'stale') -ne $false) { return $false }
        $client = Get-JsonPropertyValue $Snapshot 'client'
        if ($null -eq $client -or $null -eq $client.PSObject.Properties['inGame']) { return $false }
        return ($client.inGame -eq $false)
    }
    $code = Get-JsonPropertyValue $Health 'lastErrorCode'
    return ($null -ne $code -and [string]$code -eq 'no_main_player')
}

function Assert-LiveSnapshotPayload {
    param(
        [AllowNull()][object]$Snapshot,
        [string]$Character = '',
        [string]$ExpectedBuild = '',
        [bool]$RequireInGame = $false
    )
    if ($null -eq $Snapshot) { throw 'Snapshot response was null.' }
    if ((Get-JsonPropertyValue $Snapshot 'stale') -ne $false) { throw 'Snapshot is unexpectedly stale.' }
    $snapBuild = [string](Get-JsonPropertyValue $Snapshot 'build')
    if ($ExpectedBuild -ne '' -and $snapBuild -ne $ExpectedBuild) {
        throw "Build identity mismatch in snapshot: got '$snapBuild', expected '$ExpectedBuild'."
    }
    if ($RequireInGame -and (Get-JsonPropertyValue (Get-JsonPropertyValue $Snapshot 'client') 'inGame') -ne $true) {
        throw 'Snapshot client.inGame is not true while in-game phase was required.'
    }
    $mp = Get-JsonPropertyValue $Snapshot 'mainPlayer'
    if ($null -eq $mp -or [string]::IsNullOrWhiteSpace([string](Get-JsonPropertyValue $mp 'name'))) {
        throw 'Snapshot mainPlayer is null; character could not be resolved.'
    }
    $mpName = [string](Get-JsonPropertyValue $mp 'name')
    if ($Character -ne '' -and -not $mpName.Equals($Character, [StringComparison]::OrdinalIgnoreCase)) {
        throw "Snapshot mainPlayer '$mpName' does not match expected character '$Character'."
    }
}

function Invoke-LobbyGameTransition {
    param(
        [Parameter(Mandatory = $true)][string]$BaseUrl,
        [string]$Character = '',
        [string[]]$ExpectedPhases = @('lobby', 'game'),
        [string]$ExpectedBuild = '',
        [int]$TimeoutSec = 45,
        [int]$PollIntervalMs = 500,
        [int]$MaxPolls = 0
    )
    if ($ExpectedPhases.Count -eq 0) { throw 'ExpectedPhases must contain at least one phase.' }
    foreach ($phaseName in $ExpectedPhases) {
        if ($phaseName -notin @('lobby', 'game')) { throw "Unknown lobby/game phase '$phaseName'." }
    }
    $deadline = [DateTime]::UtcNow.AddSeconds($TimeoutSec)
    $results = New-Object System.Collections.Generic.List[object]
    foreach ($phase in $ExpectedPhases) {
        $matched = $false
        $polls = 0
        while (-not $matched) {
            if ([DateTime]::UtcNow -ge $deadline -or ($MaxPolls -gt 0 -and $polls -ge $MaxPolls)) {
                throw "Timed out after $polls polls waiting for '$phase' phase in lobby/game transition."
            }
            $polls++
            $health = $null
            try { $health = Invoke-RestMethod -Uri "$BaseUrl/health" -Method Get -TimeoutSec 3 } catch { $health = $null }
            $code = Get-JsonPropertyValue $health 'lastErrorCode'
            if ($null -ne $code -and [string]$code -ne '') {
                Assert-SafeLastErrorCode -Code ([string]$code) -AllowEmpty $false
            }
            $snap = $null
            try { $snap = Invoke-RestMethod -Uri "$BaseUrl/api/v1/snapshot" -Method Get -TimeoutSec 5 } catch { $snap = $null }

            if ($phase -eq 'game') {
                $buildOk = ($ExpectedBuild -eq '') -or ($null -ne $snap -and [string](Get-JsonPropertyValue $snap 'build') -eq $ExpectedBuild)
                if ($buildOk -and (Test-InGameSnapshotState -Snapshot $snap -Character $Character)) {
                    Assert-LiveSnapshotPayload -Snapshot $snap -Character $Character -ExpectedBuild $ExpectedBuild -RequireInGame $true
                    $matched = $true
                }
            } else {
                if (Test-LobbySnapshotState -Snapshot $snap -Health $health) { $matched = $true }
            }
            if (-not $matched -and $PollIntervalMs -gt 0) {
                Start-Sleep -Milliseconds $PollIntervalMs
            }
        }
        $results.Add([pscustomobject]@{ phase = $phase; polls = $polls }) | Out-Null
    }
    return [pscustomobject]@{ Phases = @($ExpectedPhases); PhaseResults = $results.ToArray() }
}

function Invoke-LastErrorCodeAssertion {
    param(
        [Parameter(Mandatory = $true)][string]$BaseUrl,
        [Parameter(Mandatory = $true)][string]$ExpectedLastErrorCode,
        [int]$TimeoutSec = 45,
        [int]$PollIntervalMs = 500,
        [int]$MaxPolls = 0
    )
    Assert-SafeLastErrorCode -Code $ExpectedLastErrorCode -AllowEmpty $false
    $deadline = [DateTime]::UtcNow.AddSeconds($TimeoutSec)
    $polls = 0
    while ($true) {
        if ([DateTime]::UtcNow -ge $deadline -or ($MaxPolls -gt 0 -and $polls -ge $MaxPolls)) {
            throw "Timed out after $polls polls waiting for lastErrorCode '$ExpectedLastErrorCode'."
        }
        $polls++
        $health = $null
        try { $health = Invoke-RestMethod -Uri "$BaseUrl/health" -Method Get -TimeoutSec 5 } catch { $health = $null }
        $observed = Get-JsonPropertyValue $health 'lastErrorCode'
        if ($null -ne $observed -and [string]$observed -ne '') {
            Assert-SafeLastErrorCode -Code ([string]$observed) -AllowEmpty $false
            if ([string]$observed -eq $ExpectedLastErrorCode) {
                return [pscustomobject]@{ LastErrorCode = [string]$observed; Polls = $polls }
            }
        }
        if ($PollIntervalMs -gt 0) { Start-Sleep -Milliseconds $PollIntervalMs }
    }
}

function Get-SessionsCollection {
    param([AllowNull()][object]$Response)
    if ($null -eq $Response) { throw 'GET /api/v1/sessions returned null.' }
    if ($Response -is [System.Array]) {
        foreach ($entry in $Response) { Write-Output $entry }
        return
    }
    if ($null -eq $Response.PSObject.Properties['sessions']) {
        throw 'Invalid /api/v1/sessions payload: missing sessions array.'
    }
    $raw = $Response.sessions
    if ($null -ne $raw) {
        foreach ($entry in @($raw)) { Write-Output $entry }
    }
}

function Assert-SessionsPayload {
    param(
        [AllowNull()][object]$Response,
        [int[]]$ExpectedPids = @(),
        [string]$ExpectedCharacter = '',
        [bool]$RequireNonEmpty = $true
    )
    $items = @(Get-SessionsCollection -Response $Response)
    if ($RequireNonEmpty -and $items.Count -eq 0) {
        throw 'GET /api/v1/sessions returned an empty sessions list.'
    }
    $seenPids = New-Object System.Collections.Generic.List[int]
    $primaryCount = 0
    $charMatched = ($ExpectedCharacter -eq '')
    foreach ($item in $items) {
        if ($null -eq $item) { throw 'sessions[] contains a null entry.' }
        $pidVal = Get-JsonPropertyValue $item 'processId'
        if ($null -eq $pidVal -or [int]$pidVal -le 0) { throw 'sessions[] entry has invalid processId.' }
        $seenPids.Add([int]$pidVal) | Out-Null
        $b = [string](Get-JsonPropertyValue $item 'build')
        if ([string]::IsNullOrWhiteSpace($b)) { throw "sessions[] entry for processId $pidVal is missing build." }
        if ($null -eq $item.PSObject.Properties['primary']) { throw "sessions[] entry for processId $pidVal is missing primary." }
        if ($item.primary -eq $true) { $primaryCount++ }
        $snap = Get-JsonPropertyValue $item 'snapshot'
        if ($null -eq $snap) { throw "sessions[] entry for processId $pidVal is missing snapshot." }
        $mp = Get-JsonPropertyValue $snap 'mainPlayer'
        $mpName = if ($null -ne $mp) { [string](Get-JsonPropertyValue $mp 'name') } else { '' }
        if ($ExpectedCharacter -ne '' -and $mpName -ne '' -and $mpName.Equals($ExpectedCharacter, [StringComparison]::OrdinalIgnoreCase)) { $charMatched = $true }
    }
    if ($primaryCount -gt 1) { throw "At most one session may be marked primary=true (found $primaryCount)." }
    $missing = @($ExpectedPids | Where-Object { -not $seenPids.Contains([int]$_) })
    if ($missing.Count -gt 0) {
        throw "Expected PIDs missing from /api/v1/sessions processIds: $($missing -join ', ')"
    }
    if (-not $charMatched) {
        throw "No session snapshot mainPlayer matched expected character '$ExpectedCharacter'."
    }
}

function Invoke-SessionsAssertion {
    param(
        [Parameter(Mandatory = $true)][string]$BaseUrl,
        [int[]]$ExpectedPids = @(),
        [string]$ExpectedCharacter = '',
        [int]$TimeoutSec = 15,
        [int]$PollIntervalMs = 500,
        [int]$MaxPolls = 0
    )
    $deadline = [DateTime]::UtcNow.AddSeconds($TimeoutSec)
    $polls = 0
    $lastReason = 'endpoint not ready'
    while ($true) {
        if ([DateTime]::UtcNow -ge $deadline -or ($MaxPolls -gt 0 -and $polls -ge $MaxPolls)) {
            throw "Timed out asserting GET /api/v1/sessions after $polls polls: $lastReason"
        }
        $polls++
        try {
            $resp = Invoke-RestMethod -Uri "$BaseUrl/api/v1/sessions" -Method Get -TimeoutSec 5
            Assert-SessionsPayload -Response $resp -ExpectedPids $ExpectedPids -ExpectedCharacter $ExpectedCharacter -RequireNonEmpty ($ExpectedPids.Count -gt 0)
            $count = @(Get-SessionsCollection -Response $resp).Count
            return [pscustomobject]@{ SessionCount = $count; Polls = $polls }
        } catch {
            $lastReason = $_.Exception.Message
        }
        if ($PollIntervalMs -gt 0) { Start-Sleep -Milliseconds $PollIntervalMs }
    }
}

function Invoke-SequentialTargetChecks {
    param([object[]]$Targets, [scriptblock]$Runner, [object]$Config = $null)
    $results = New-Object System.Collections.Generic.List[object]
    foreach ($t in $Targets) {
        $results.Add((& $Runner $t $Config)) | Out-Null
    }
    return $results.ToArray()
}

function Assert-SteamSwitchBuilds {
    param([object[]]$Results)
    if ($Results.Count -ne 3) { throw 'Steam -> Battle.net -> Steam sequence must yield 3 results.' }
    if ([string]$Results[0].Build -ne [string]$Results[2].Build -or
        [string]$Results[0].FileVersion -ne [string]$Results[2].FileVersion) {
        throw "Steam build/FileVersion changed after switching away and back: first='$($Results[0].Build)'/$($Results[0].FileVersion) last='$($Results[2].Build)'/$($Results[2].FileVersion)."
    }
}

# ---------------------------------------------------------------------------
# Live child orchestration (invoked only by Invoke-LiveAcceptanceMain).
# Target processes are NEVER stopped; cleanup only stops our d2rradar child.
# ---------------------------------------------------------------------------

function ConvertFrom-IntListString {
    param([string]$Text, [int]$MinCount = 0)
    $list = New-Object System.Collections.Generic.List[int]
    $seen = New-Object System.Collections.Generic.HashSet[int]
    if (-not [string]::IsNullOrWhiteSpace($Text)) {
        foreach ($part in ($Text -split ',')) {
            $token = $part.Trim()
            $n = 0
            if ($token -eq '' -or -not [int]::TryParse($token, [ref]$n) -or $n -le 0) {
                throw "PID list entry '$token' is not a positive integer."
            }
            if (-not $seen.Add($n)) { throw "PID list contains duplicate PID $n." }
            $list.Add($n)
        }
    }
    if ($list.Count -lt $MinCount) {
        throw "Expected at least $MinCount explicit PID(s), got $($list.Count)."
    }
    return $list.ToArray()
}

function ConvertFrom-NameListString {
    param([string]$Text)
    $list = New-Object System.Collections.Generic.List[string]
    if (-not [string]::IsNullOrWhiteSpace($Text)) {
        foreach ($part in ($Text -split ',')) {
            $token = $part.Trim()
            if ($token -eq '') { throw 'List contains an empty entry.' }
            $list.Add($token)
        }
    }
    return $list.ToArray()
}

function Test-ListenPortFree {
    param([int]$Port)
    $probe = New-Object System.Net.Sockets.TcpListener([System.Net.IPAddress]::Loopback, $Port)
    try {
        $probe.Start()
        return $true
    } catch {
        return $false
    } finally {
        $probe.Stop()
    }
}

function Invoke-RadarChildOnce {
    param([object]$Spec, [object]$Config)
    $TargetPid = [int]$Spec.ProcessId
    $targetProc = Get-Process -Id $TargetPid -ErrorAction SilentlyContinue
    $targetWasRunning = ($null -ne $targetProc)
    if (-not $targetWasRunning -and $Spec.ScenarioName -ne 'error-code') {
        throw "Target process PID $TargetPid was not found."
    }

    if (-not (Test-Path -LiteralPath $Config.Binary -PathType Leaf)) {
        throw "d2rradar binary not found at '$($Config.Binary)'. Build it or pass -Binary."
    }
    if ($Config.AutoProfiles) {
        if (-not (Test-Path -LiteralPath $Config.ProfilesDir -PathType Container)) { throw "Profiles directory not found: $($Config.ProfilesDir)" }
    } else {
        if (-not (Test-Path -LiteralPath $Config.ProfilePath -PathType Leaf)) { throw "Profile not found: $($Config.ProfilePath)" }
        if (-not (Test-Path -LiteralPath $Config.CatalogPath -PathType Leaf)) { throw "Catalog not found: $($Config.CatalogPath)" }
    }
    if (-not (Test-ListenPortFree -Port $Config.Port)) { throw "Listen port $($Config.Port) is already in use." }

    $fileVersion = ''
    $expectedBuild = [string]$Config.ProfileBuild
    if ($Config.AutoProfiles) {
        if ($null -ne $targetProc) {
            try { $fileVersion = [string]$targetProc.MainModule.FileVersionInfo.FileVersion } catch { $fileVersion = '' }
        }
        $expectedBuild = $fileVersion
        if ($expectedBuild -eq '' -and $Spec.ScenarioName -ne 'error-code') {
            throw "Could not read target FileVersion for PID $TargetPid."
        }
    }

    $baseUrl = "http://127.0.0.1:$($Config.Port)"
    $tmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("d2rradar-live-" + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $tmpDir | Out-Null
    $stdoutLog = Join-Path $tmpDir 'radar.out.log'
    $stderrLog = Join-Path $tmpDir 'radar.err.log'
    $child = $null
    $result = $null

    try {
        if ($Spec.ScenarioName -ne 'error-code') {
            Write-Host "READ-ONLY live scenario '$($Spec.ScenarioName)' ($($Spec.Label)): target PID=$TargetPid character=$($Spec.Character)"
        } else {
            Write-Host "READ-ONLY error-code scenario: target PID=$TargetPid expected lastErrorCode=$($Spec.ExpectedLastErrorCode)"
        }
        if ($Config.AutoProfiles) {
            $argList = @('-profiles', 'profiles')
        } else {
            $argList = @('-profile', "`"$($Config.ProfilePath)`"", '-catalog', "`"$($Config.CatalogPath)`"")
        }
        $argList += @('-listen', $Config.Listen, '-pid', "$TargetPid")
        if (-not [string]::IsNullOrWhiteSpace([string]$Spec.Character)) {
            $argList += @('-character', "`"$($Spec.Character)`"")
        }
        $child = Start-Process -FilePath (Resolve-Path $Config.Binary).Path -ArgumentList $argList -WorkingDirectory $Config.RepoRoot -PassThru -RedirectStandardOutput $stdoutLog -RedirectStandardError $stderrLog

        $snapshotId = ''
        if ($Spec.ScenarioName -eq 'error-code') {
            $errRes = Invoke-LastErrorCodeAssertion -BaseUrl $baseUrl -ExpectedLastErrorCode $Spec.ExpectedLastErrorCode -TimeoutSec $Config.TimeoutSec
            $snapshotId = "lastErrorCode=$($errRes.LastErrorCode)"
        } elseif ($Spec.ScenarioName -eq 'lobby-game') {
            $tr = Invoke-LobbyGameTransition -BaseUrl $baseUrl -Character $Spec.Character -ExpectedPhases $Spec.ExpectedPhases -ExpectedBuild $expectedBuild -TimeoutSec $Config.TimeoutSec
            $snapshotId = 'phases:' + (($tr.Phases) -join ',')
        } else {
            $deadline = [DateTime]::UtcNow.AddSeconds($Config.TimeoutSec)
            $attached = $false
            while ([DateTime]::UtcNow -lt $deadline) {
                if ($child.HasExited) {
                    $errText = if (Test-Path $stderrLog) { Get-Content -LiteralPath $stderrLog -Raw } else { '' }
                    throw "d2rradar exited early (code $($child.ExitCode)): $errText"
                }
                $health = $null
                try { $health = Invoke-RestMethod -Uri "$baseUrl/health" -Method Get -TimeoutSec 3 } catch { $health = $null }
                if ($null -ne $health) {
                    $hCode = Get-JsonPropertyValue $health 'lastErrorCode'
                    if ($null -ne $hCode -and [string]$hCode -ne '') { Assert-SafeLastErrorCode -Code ([string]$hCode) -AllowEmpty $false }
                    if ($health.attached -eq $true -and $health.stale -eq $false) { $attached = $true; break }
                }
                Start-Sleep -Milliseconds 500
            }
            if (-not $attached) { throw "Timed out after $($Config.TimeoutSec) s waiting for fresh attached snapshot." }

            $profInfo = Invoke-RestMethod -Uri "$baseUrl/api/v1/profile" -Method Get -TimeoutSec 5
            $snap = Invoke-RestMethod -Uri "$baseUrl/api/v1/snapshot" -Method Get -TimeoutSec 5
            if ($Config.AutoProfiles -and [string]$profInfo.build -ne $expectedBuild) {
                throw "Build identity mismatch in /profile: got '$($profInfo.build)', expected '$expectedBuild'."
            }
            if (-not $Config.AutoProfiles -and [string]$profInfo.build -ne [string]$Config.ProfileBuild) {
                throw "Build identity mismatch in /profile: got '$($profInfo.build)', expected '$($Config.ProfileBuild)'."
            }
            Assert-LiveSnapshotPayload -Snapshot $snap -Character $Spec.Character -ExpectedBuild $expectedBuild -RequireInGame $false
            $snapshotId = [string]$snap.snapshotId
        }

        if ($Spec.RequireSessions -or $Spec.ScenarioName -eq 'sessions') {
            $expPids = if ($Spec.ExpectedSessionPids.Count -gt 0) { [int[]]$Spec.ExpectedSessionPids } else { @($TargetPid) }
            $null = Invoke-SessionsAssertion -BaseUrl $baseUrl -ExpectedPids $expPids -ExpectedCharacter $Spec.Character -TimeoutSec $Config.TimeoutSec
        }

        if ($targetWasRunning) {
            $stillRunning = Get-Process -Id $TargetPid -ErrorAction Stop
            if ($null -eq $stillRunning) { throw "Target process $TargetPid is no longer running." }
        }
        $result = [pscustomobject]@{
            TargetPid = $TargetPid
            Build = $expectedBuild
            FileVersion = $fileVersion
            SnapshotId = $snapshotId
            Character = $Spec.Character
        }
    } finally {
        # Cleanup applies ONLY to the d2rradar child spawned above, never a game target.
        if ($null -ne $child) {
            $childRef = Get-Process -Id $child.Id -ErrorAction SilentlyContinue
            if ($null -ne $childRef -and -not $child.HasExited) {
                Stop-Process -Id $childRef.Id -Force -ErrorAction SilentlyContinue
                Wait-Process -Id $childRef.Id -Timeout 5 -ErrorAction SilentlyContinue
            }
        }
        if (Test-Path -LiteralPath $tmpDir) { Remove-Item -LiteralPath $tmpDir -Recurse -Force -ErrorAction SilentlyContinue }
        $freeDeadline = [DateTime]::UtcNow.AddSeconds(5)
        while (-not (Test-ListenPortFree -Port $Config.Port) -and [DateTime]::UtcNow -lt $freeDeadline) {
            Start-Sleep -Milliseconds 200
        }
    }
    return $result
}

function Invoke-LiveAcceptanceMain {
    # Safety gate: explicit opt-in, never interactive, loopback-only listener.
    if (-not $ConfirmLive -and $env:D2RRADAR_LIVE_ACCEPTANCE -ne '1') {
        throw "Live acceptance is opt-in only. Pass -ConfirmLive (or D2RRADAR_LIVE_ACCEPTANCE=1) with -ProcessId and -Character."
    }
    $listenParts = $Listen -split ':'
    if ($listenParts.Count -ne 2 -or $listenParts[0] -notin @('127.0.0.1', 'localhost')) {
        throw "Listen address must be loopback IPv4 host:port (127.0.0.1 or localhost)."
    }
    $port = 0
    if (-not [int]::TryParse($listenParts[1], [ref]$port) -or $port -lt 1 -or $port -gt 65535) {
        throw "Listen port must be an integer in 1..65535."
    }

    $repoRoot = Split-Path -Parent $PSScriptRoot
    if ([string]::IsNullOrWhiteSpace($Binary)) { $Binary = Join-Path $repoRoot 'd2rradar.exe' }
    $autoProfiles = [string]::IsNullOrWhiteSpace($ProfilePath)
    if (-not $autoProfiles -and [string]::IsNullOrWhiteSpace($CatalogPath)) {
        $CatalogPath = $ProfilePath.Replace('.runtime.json', '.catalog.json')
    }
    if ($autoProfiles -and -not [string]::IsNullOrWhiteSpace($CatalogPath)) {
        throw "-CatalogPath requires an explicit -ProfilePath; omit both for automatic version detection."
    }
    $profilesDir = Join-Path $repoRoot 'profiles'
    $profileBuild = ''
    if (-not $autoProfiles -and -not $DryRun) {
        $profileBuild = [string](Get-Content -LiteralPath $ProfilePath -Raw | ConvertFrom-Json).build
    } elseif (-not $autoProfiles -and $DryRun -and (Test-Path -LiteralPath $ProfilePath -PathType Leaf)) {
        $profileBuild = [string](Get-Content -LiteralPath $ProfilePath -Raw | ConvertFrom-Json).build
    }

    $runs = New-Object System.Collections.Generic.List[object]
    $expectedSessionList = @(ConvertFrom-IntListString -Text $ExpectedSessionPids -MinCount 0)

    switch ($Scenario) {
        'snapshot' {
            if ($ProcessId -le 0 -or $ProcessId -gt [int]::MaxValue) { throw "Explicit positive target -ProcessId is required (0 / by-name attachment is not accepted)." }
            if ([string]::IsNullOrWhiteSpace($Character)) { throw "Explicit -Character name is required." }
        }
        'lobby-game' {
            if ($ProcessId -le 0 -or $ProcessId -gt [int]::MaxValue) { throw "Explicit positive target -ProcessId is required (0 / by-name attachment is not accepted)." }
            if ([string]::IsNullOrWhiteSpace($Character)) { throw "Explicit -Character name is required." }
        }
        'error-code' {
            if ($ProcessId -le 0 -or $ProcessId -gt [int]::MaxValue) { throw "Explicit positive target -ProcessId is required (0 / by-name attachment is not accepted)." }
            if ($ExpectedLastErrorCode -eq '') { throw "-ExpectedLastErrorCode is required for -Scenario error-code." }
            Assert-SafeLastErrorCode -Code $ExpectedLastErrorCode -AllowEmpty $false
        }
        'sessions' {
            if ($ProcessId -le 0 -or $ProcessId -gt [int]::MaxValue) { throw "Explicit positive target -ProcessId is required (0 / by-name attachment is not accepted)." }
        }
        'multi-pid' {
            $pidsList = @(ConvertFrom-IntListString -Text $ProcessIds -MinCount 2)
            $charList = @(ConvertFrom-NameListString -Text $ExpectedCharacters)
            if ($charList.Count -gt 0 -and $charList.Count -ne $pidsList.Count) {
                throw '-ExpectedCharacters count must equal -ProcessIds count when supplied.'
            }
            if ($charList.Count -eq 0 -and [string]::IsNullOrWhiteSpace($Character)) {
                throw "Supply -ExpectedCharacters or -Character for multi-pid."
            }
            for ($i = 0; $i -lt $pidsList.Count; $i++) {
                $c = if ($charList.Count -gt 0) { $charList[$i] } else { $Character }
                $runs.Add([pscustomobject]@{
                    Label = "pid-$($pidsList[$i])"; ProcessId = $pidsList[$i]; Character = $c
                    ScenarioName = 'snapshot'; ExpectedLastErrorCode = ''; ExpectedPhases = [string[]]@()
                    RequireSessions = [bool]$RequireSessions; ExpectedSessionPids = $expectedSessionList
                }) | Out-Null
            }
        }
        'steam-bnet-steam' {
            if ($SteamPid -le 0 -or $BattleNetPid -le 0 -or $SteamPid -eq $BattleNetPid) {
                throw 'steam-bnet-steam requires distinct positive -SteamPid and -BattleNetPid.'
            }
            $sc = if (-not [string]::IsNullOrWhiteSpace($SteamCharacter)) { $SteamCharacter } else { $Character }
            $bc = if (-not [string]::IsNullOrWhiteSpace($BattleNetCharacter)) { $BattleNetCharacter } else { $Character }
            if ([string]::IsNullOrWhiteSpace($sc)) { throw "Explicit -SteamCharacter (or -Character fallback) is required." }
            if ([string]::IsNullOrWhiteSpace($bc)) { throw "Explicit -BattleNetCharacter (or -Character fallback) is required." }
            $steps = @(
                [pscustomobject]@{ Label = 'steam-1'; ProcessId = $SteamPid; Character = $sc },
                [pscustomobject]@{ Label = 'bnet'; ProcessId = $BattleNetPid; Character = $bc },
                [pscustomobject]@{ Label = 'steam-2'; ProcessId = $SteamPid; Character = $sc }
            )
            foreach ($s in $steps) {
                $runs.Add([pscustomobject]@{
                    Label = $s.Label; ProcessId = $s.ProcessId; Character = $s.Character
                    ScenarioName = 'snapshot'; ExpectedLastErrorCode = ''; ExpectedPhases = [string[]]@()
                    RequireSessions = [bool]$RequireSessions; ExpectedSessionPids = $expectedSessionList
                }) | Out-Null
            }
        }
    }

    if ($runs.Count -eq 0) {
        $phasesArr = [string[]]@()
        if ($Scenario -eq 'lobby-game') {
            $phasesArr = [string[]](ConvertFrom-NameListString -Text $ExpectedPhases)
            foreach ($ph in $phasesArr) { if ($ph -notin @('lobby', 'game')) { throw "Unknown lobby/game phase '$ph'." } }
        }
        $runs.Add([pscustomobject]@{
            Label = 'target'; ProcessId = $ProcessId; Character = $Character
            ScenarioName = $Scenario; ExpectedLastErrorCode = $ExpectedLastErrorCode
            ExpectedPhases = $phasesArr; RequireSessions = [bool]($RequireSessions -or $Scenario -eq 'sessions')
            ExpectedSessionPids = $expectedSessionList
        }) | Out-Null
        if ($Scenario -eq 'sessions' -and $runs[0].ExpectedSessionPids.Count -eq 0) {
            $runs[0].ExpectedSessionPids = @($ProcessId)
        }
    }

    if ($DryRun) {
        if ($Scenario -eq 'snapshot') {
            $targetProc = Get-Process -Id $ProcessId -ErrorAction Stop
            Write-Output "DRY RUN READ-ONLY plan: target PID=$ProcessId name=$($targetProc.ProcessName) character=$Character"
            Write-Output "Would launch d2rradar with automatic version detection=$autoProfiles; -pid $ProcessId -character $Character -listen $Listen (GET-only HTTP checks; no process kill of target)."
            if ($RequireSessions) { Write-Output "Would also assert GET /api/v1/sessions for expected session PIDs." }
            return
        }
        $desc = @()
        foreach ($r in $runs) {
            $p = Get-Process -Id $r.ProcessId -ErrorAction SilentlyContinue
            $pname = if ($null -ne $p) { $p.ProcessName } else { '<not-running>' }
            $desc += "PID=$($r.ProcessId)($pname)/char=$($r.Character)"
        }
        Write-Output "DRY RUN READ-ONLY scenario=$Scenario targets: $($desc -join ' -> ')"
        if ($Scenario -eq 'lobby-game') { Write-Output "ExpectedPhases=$($runs[0].ExpectedPhases -join ',')" }
        if ($Scenario -eq 'error-code') { Write-Output "ExpectedLastErrorCode=$ExpectedLastErrorCode" }
        if ($RequireSessions -or $Scenario -eq 'sessions') { Write-Output "Would assert GET /api/v1/sessions (explicitly requested; requires endpoint support)." }
        Write-Output "Would launch temporary d2rradar child on $Listen with automatic version detection=$autoProfiles; GET-only HTTP checks; target processes are never stopped."
        return
    }

    $cfg = [pscustomobject]@{
        RepoRoot = $repoRoot; Binary = $Binary; ProfilesDir = $profilesDir
        AutoProfiles = $autoProfiles; ProfilePath = $ProfilePath; CatalogPath = $CatalogPath
        ProfileBuild = $profileBuild; Listen = $Listen; Port = $port; TimeoutSec = $TimeoutSec
    }
    $runner = {
        param($t, $RunConfig)
        Invoke-RadarChildOnce -Spec $t -Config $RunConfig
    }

    $results = @(Invoke-SequentialTargetChecks -Targets $runs.ToArray() -Runner $runner -Config $cfg)
    if ($Scenario -eq 'steam-bnet-steam') {
        Assert-SteamSwitchBuilds -Results $results
    }
    foreach ($res in $results) {
        Write-Output "PASS: scenario=$Scenario read-only ok; PID=$($res.TargetPid) build=$($res.Build) snapshotId=$($res.SnapshotId) character=$($res.Character) targetStillRunning=True"
    }
}

# Dot-sourcing imports functions for offline deterministic tests without executing live checks.
if ($MyInvocation.InvocationName -ne '.') {
    Invoke-LiveAcceptanceMain
}
