[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [string]$ScriptPath
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

# Dot-sourcing must load functions only and never execute live acceptance.
. $ScriptPath

$script:passed = 0

function Assert-True {
    param([bool]$Condition, [string]$Message)
    if (-not $Condition) { throw "ASSERT TRUE failed: $Message" }
}

function Assert-Equal {
    param($Expected, $Actual, [string]$Message)
    if ([string]$Expected -ne [string]$Actual) {
        throw "ASSERT EQUAL failed: $Message (expected='$Expected', actual='$Actual')"
    }
}

function Assert-Throws {
    param([scriptblock]$Action, [string]$Pattern, [string]$Message)
    $threw = $false
    $errText = ''
    try {
        & $Action | Out-Null
    } catch {
        $threw = $true
        $errText = $_.Exception.Message
    }
    if (-not $threw) { throw "ASSERT THROWS failed: $Message (nothing thrown)" }
    if ($Pattern -and $errText -notmatch $Pattern) {
        throw "ASSERT THROWS failed: $Message (error '$errText' did not match '$Pattern')"
    }
}

function Invoke-TestCase {
    param([string]$Name, [scriptblock]$Body)
    & $Body
    $script:passed++
    Write-Output "PASS: $Name"
}

function New-GameSnap {
    param([string]$Name = 'SteamHero', [string]$Build = '3.4.95041', [int]$Area = 1, [bool]$InGame = $true)
    $mp = $null
    if ($InGame) {
        $mp = [pscustomobject]@{ name = $Name; area = $Area; life = 100 }
    }
    return [pscustomobject]@{
        snapshotId = [uint64]7
        build = $Build
        stale = $false
        client = [pscustomobject]@{ inGame = $InGame }
        mainPlayer = $mp
    }
}

Invoke-TestCase 'safe lastErrorCode allowlist accepts exactly the five codes' {
    $allowed = @('process_not_found', 'unsupported_version', 'module_identity_mismatch', 'core_read_failed', 'no_main_player')
    Assert-Equal 5 $script:SafeLastErrorCodes.Count 'five safe codes exported'
    foreach ($code in $allowed) {
        Assert-SafeLastErrorCode -Code $code -AllowEmpty $false
    }
    Assert-SafeLastErrorCode -Code $null -AllowEmpty $true
    Assert-SafeLastErrorCode -Code '' -AllowEmpty $true
}

Invoke-TestCase 'safe lastErrorCode rejects unknown or raw text codes' {
    foreach ($bad in @('boom', 'PROCESS_NOT_FOUND', 'read failed at C:\games\d2r', 'process_exited')) {
        Assert-Throws { Assert-SafeLastErrorCode -Code $bad -AllowEmpty $false } 'lastErrorCode' "reject $bad"
    }
    Assert-Throws { Assert-SafeLastErrorCode -Code $null -AllowEmpty $false } 'lastErrorCode' 'null rejected when required'
}

Invoke-TestCase 'snapshot payload assertions preserve character/build/freshness checks' {
    $snap = New-GameSnap -Name 'SteamHero' -Build '3.4.95041'
    Assert-LiveSnapshotPayload -Snapshot $snap -Character 'steamhero' -ExpectedBuild '3.4.95041' -RequireInGame $false
    Assert-LiveSnapshotPayload -Snapshot $snap -Character 'SteamHero' -ExpectedBuild '3.4.95041' -RequireInGame $true
    Assert-Throws { Assert-LiveSnapshotPayload -Snapshot $snap -Character 'OtherHero' -ExpectedBuild '3.4.95041' } 'mainPlayer' 'wrong character rejected'
    Assert-Throws { Assert-LiveSnapshotPayload -Snapshot $snap -Character 'SteamHero' -ExpectedBuild '3.4.95032' } 'Build' 'wrong build rejected'
    $stale = New-GameSnap
    $stale.stale = $true
    Assert-Throws { Assert-LiveSnapshotPayload -Snapshot $stale -Character 'SteamHero' -ExpectedBuild '3.4.95041' } 'stale' 'stale snapshot rejected'
    $lobbySnap = New-GameSnap -InGame $true
    $lobbySnap.client.inGame = $false
    Assert-LiveSnapshotPayload -Snapshot $lobbySnap -Character '' -ExpectedBuild '3.4.95041' -RequireInGame $false
    Assert-Throws { Assert-LiveSnapshotPayload -Snapshot $lobbySnap -Character '' -ExpectedBuild '3.4.95041' -RequireInGame $true } 'inGame' 'inGame required'
    $nullMp = New-GameSnap -InGame $false
    Assert-Throws { Assert-LiveSnapshotPayload -Snapshot $nullMp -Character '' -ExpectedBuild '3.4.95041' } 'mainPlayer' 'default check still requires mainPlayer'
}

Invoke-TestCase 'lobby snapshot state distinguishes in-game, lobby and no_main_player health' {
    $inGame = New-GameSnap -InGame $true
    $lobby = New-GameSnap -InGame $false
    $healthLobby = [pscustomobject]@{ lastErrorCode = 'no_main_player' }
    $healthOther = [pscustomobject]@{ lastErrorCode = 'process_not_found' }
    Assert-True (Test-LobbySnapshotState -Snapshot $lobby -Health $null) 'fresh inGame=false is lobby'
    Assert-True (-not (Test-LobbySnapshotState -Snapshot $inGame -Health $healthLobby)) 'inGame=true is not lobby'
    Assert-True (Test-LobbySnapshotState -Snapshot $null -Health $healthLobby) '503/null snapshot with no_main_player is lobby'
    Assert-True (-not (Test-LobbySnapshotState -Snapshot $null -Health $healthOther)) 'process_not_found is not lobby'
    Assert-True (-not (Test-LobbySnapshotState -Snapshot $null -Health $null)) 'unavailable without no_main_player is not lobby'
}

Invoke-TestCase 'lobby-game transition polls GET-only and observes phases in order' {
    $script:mockCalls = New-Object System.Collections.Generic.List[string]
    $script:phasePoll = 0
    function global:Invoke-RestMethod {
        param([string]$Uri, [string]$Method, [int]$TimeoutSec)
        if ($Method -ne 'Get') { throw "non-GET method attempted: $Method" }
        $script:mockCalls.Add("$Method $Uri") | Out-Null
        if ($Uri -like '*/health') {
            return [pscustomobject]@{ attached = $true; stale = $false; lastErrorCode = $null }
        }
        if ($Uri -like '*/api/v1/snapshot') {
            $script:phasePoll++
            if ($script:phasePoll -le 2) { return (New-GameSnap -InGame $false) }
            return (New-GameSnap -Name 'SteamHero' -InGame $true)
        }
        throw "unexpected URI $Uri"
    }
    try {
        $res = Invoke-LobbyGameTransition -BaseUrl 'http://127.0.0.1:18765' -Character 'SteamHero' -ExpectedPhases @('lobby', 'game') -ExpectedBuild '3.4.95041' -PollIntervalMs 0 -MaxPolls 4
        Assert-Equal 2 $res.Phases.Count 'two phases completed'
        Assert-True ($script:phasePoll -eq 3) "expected third poll for game phase, got $script:phasePoll"
        foreach ($call in $script:mockCalls) { Assert-True ($call -match '^GET ') 'only GET requests' }
    } finally {
        Remove-Item Function:\global:Invoke-RestMethod -ErrorAction SilentlyContinue
    }
}

Invoke-TestCase 'lobby-game transition stops deterministically when phase never matches' {
    function global:Invoke-RestMethod {
        param([string]$Uri, [string]$Method, [int]$TimeoutSec)
        if ($Uri -like '*/health') { return [pscustomobject]@{ attached = $true; stale = $false } }
        return (New-GameSnap -Name 'SteamHero' -InGame $true)
    }
    try {
        Assert-Throws {
            Invoke-LobbyGameTransition -BaseUrl 'http://127.0.0.1:18765' -Character 'SteamHero' -ExpectedPhases @('lobby', 'game') -PollIntervalMs 0 -MaxPolls 3
        } 'Timed out|phase|lobby' 'never-entered lobby fails within MaxPolls'
    } finally {
        Remove-Item Function:\global:Invoke-RestMethod -ErrorAction SilentlyContinue
    }
}

Invoke-TestCase 'error-code polling accepts safe codes and rejects unsafe codes fast' {
    $script:errPoll = 0
    function global:Invoke-RestMethod {
        param([string]$Uri, [string]$Method, [int]$TimeoutSec)
        if ($Method -ne 'Get') { throw 'must be GET' }
        $script:errPoll++
        if ($script:errPoll -lt 3) { return [pscustomobject]@{ lastErrorCode = 'core_read_failed' } }
        return [pscustomobject]@{ lastErrorCode = 'no_main_player' }
    }
    try {
        $ok = Invoke-LastErrorCodeAssertion -BaseUrl 'http://127.0.0.1:18765' -ExpectedLastErrorCode 'no_main_player' -PollIntervalMs 0 -MaxPolls 5
        Assert-Equal 'no_main_player' $ok.LastErrorCode 'observed expected code'
    } finally {
        Remove-Item Function:\global:Invoke-RestMethod -ErrorAction SilentlyContinue
    }

    function global:Invoke-RestMethod {
        param([string]$Uri, [string]$Method, [int]$TimeoutSec)
        return [pscustomobject]@{ lastErrorCode = 'C:\secret\path error'; lastError = 'raw detail' }
    }
    try {
        Assert-Throws {
            Invoke-LastErrorCodeAssertion -BaseUrl 'http://127.0.0.1:18765' -ExpectedLastErrorCode 'core_read_failed' -PollIntervalMs 0 -MaxPolls 5
        } 'lastErrorCode' 'unsafe lastErrorCode rejected immediately'
        Assert-Equal 1 1 'placeholder'
    } finally {
        Remove-Item Function:\global:Invoke-RestMethod -ErrorAction SilentlyContinue
    }
}

Invoke-TestCase 'sessions payload assertions validate PIDs, primary uniqueness and fields' {
    $s1 = [pscustomobject]@{ processId = 101; build = '3.4.95041'; fileVersion = '3.4.95041.0'; primary = $true; snapshot = (New-GameSnap -Name 'SteamHero' -Build '3.4.95041') }
    $s2 = [pscustomobject]@{ processId = 202; build = '3.4.95032'; fileVersion = '3.4.95032.0'; primary = $false; snapshot = (New-GameSnap -Name 'BnetHero' -Build '3.4.95032') }
    $payload = [pscustomobject]@{ sessions = @($s1, $s2) }
    Assert-SessionsPayload -Response $payload -ExpectedPids @(101, 202) -ExpectedCharacter 'BnetHero'
    Assert-Throws { Assert-SessionsPayload -Response $payload -ExpectedPids @(303) } 'processId|PIDs|expected' 'missing expected PID rejected'
    $dupPrimary = [pscustomobject]@{ sessions = @($s1, $s1) }
    Assert-Throws { Assert-SessionsPayload -Response $dupPrimary -ExpectedPids @(101) } 'primary' 'multiple primary flags rejected'
    $noSnap = [pscustomobject]@{ sessions = @([pscustomobject]@{ processId = 101; build = '3.4.95041'; primary = $true }) }
    Assert-Throws { Assert-SessionsPayload -Response $noSnap -ExpectedPids @(101) } 'snapshot' 'missing snapshot rejected'
    Assert-Throws { Assert-SessionsPayload -Response ([pscustomobject]@{ sessions = @() }) -ExpectedPids @(101) } 'empty|expected' 'empty sessions rejected when PIDs expected'
}

Invoke-TestCase 'sessions assertion performs GET on /api/v1/sessions' {
    $script:seenUri = ''
    function global:Invoke-RestMethod {
        param([string]$Uri, [string]$Method, [int]$TimeoutSec)
        if ($Method -ne 'Get') { throw 'only GET permitted' }
        $script:seenUri = $Uri
        return [pscustomobject]@{
            sessions = @([pscustomobject]@{
                processId = 77
                build = '3.4.95041'
                fileVersion = '3.4.95041.0'
                primary = $true
                snapshot = (New-GameSnap -Name 'SteamHero' -Build '3.4.95041')
            })
        }
    }
    try {
        $r = Invoke-SessionsAssertion -BaseUrl 'http://127.0.0.1:18765' -ExpectedPids @(77) -ExpectedCharacter 'SteamHero' -PollIntervalMs 0 -MaxPolls 2
        Assert-Equal 'http://127.0.0.1:18765/api/v1/sessions' $script:seenUri 'exact sessions endpoint requested'
        Assert-Equal 1 $r.SessionCount 'one session summarized'
    } finally {
        Remove-Item Function:\global:Invoke-RestMethod -ErrorAction SilentlyContinue
    }
}

Invoke-TestCase 'sequential runner preserves explicit PID order and Steam-Bnet-Steam cycle' {
    $script:seenTargets = New-Object System.Collections.Generic.List[string]
    $fakeRunner = {
        param($Target, $Config)
        if ($Config.Marker -ne 'cfg-ok') { throw "Config not forwarded: $($Config.Marker)" }
        $script:seenTargets.Add("$($Target.ProcessId):$($Target.Character)") | Out-Null
        $b = if ($Target.Label -eq 'bnet') { '3.4.95032' } else { '3.4.95041' }
        return [pscustomobject]@{ Build = $b; FileVersion = "$b.1" }
    }
    $targets = @(
        [pscustomobject]@{ Label = 'steam-1'; ProcessId = 11; Character = 'SHero' },
        [pscustomobject]@{ Label = 'bnet'; ProcessId = 22; Character = 'BHero' },
        [pscustomobject]@{ Label = 'steam-2'; ProcessId = 11; Character = 'SHero' }
    )
    $res = @(Invoke-SequentialTargetChecks -Targets $targets -Runner $fakeRunner -Config ([pscustomobject]@{ Marker = 'cfg-ok' }))
    Assert-Equal 3 $res.Count 'three runs returned'
    Assert-Equal '11:SHero,22:BHero,11:SHero' ($script:seenTargets -join ',') 'order steam -> bnet -> steam preserved'
    Assert-SteamSwitchBuilds -Results $res

    $bad = @(
        [pscustomobject]@{ Build = '3.4.95041'; FileVersion = 'a' },
        [pscustomobject]@{ Build = '3.4.95032'; FileVersion = 'b' },
        [pscustomobject]@{ Build = '3.4.95032'; FileVersion = 'b' }
    )
    Assert-Throws { Assert-SteamSwitchBuilds -Results $bad } 'Steam|build' 'mismatched Steam return build rejected'
}

Write-Output "OFFLINE UNIT PASS: $script:passed tests"
