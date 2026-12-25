[CmdletBinding()]
param(
    [string]$Version = '',
    [string]$OutputDir = (Join-Path (Split-Path -Parent $PSScriptRoot) 'dist'),
    [string]$Commit = '',
    [string]$GoBinary = 'go'
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
$OutputEncoding = [System.Text.Encoding]::UTF8

$repoRoot = Split-Path -Parent $PSScriptRoot

if ([string]::IsNullOrWhiteSpace($Version)) {
    $Version = $env:D2RRADAR_VERSION
}
if ([string]::IsNullOrWhiteSpace($Version)) {
    if (Get-Command git -ErrorAction SilentlyContinue) {
        Push-Location $repoRoot
        try {
            $tag = (& git describe --tags --abbrev=0 2>$null)
            if ($LASTEXITCODE -eq 0 -and $tag) { $Version = $tag.Trim() }
        } finally {
            Pop-Location
        }
    }
    if ([string]::IsNullOrWhiteSpace($Version)) { $Version = '0.1.0' }
}
$Version = $Version.TrimStart('v')
if ($Version -notmatch '^[0-9A-Za-z](?:[0-9A-Za-z.+-]{0,63})$' -or $Version.Contains('..')) {
    throw "Invalid release version '$Version': expected 1-64 alphanumeric, dot, plus or hyphen characters."
}

if ([string]::IsNullOrWhiteSpace($Commit)) {
    $Commit = $env:D2RRADAR_COMMIT
}
if ([string]::IsNullOrWhiteSpace($Commit)) {
    if (Get-Command git -ErrorAction SilentlyContinue) {
        Push-Location $repoRoot
        try {
            $rev = (& git rev-parse HEAD 2>$null)
            if ($LASTEXITCODE -eq 0 -and $rev) { $Commit = $rev.Trim() }
        } finally {
            Pop-Location
        }
    }
    if ([string]::IsNullOrWhiteSpace($Commit)) { $Commit = 'unknown' }
}
if ($Commit -notmatch '^[0-9a-fA-F]{7,40}$' -and $Commit -ne 'unknown') {
    throw "Invalid git commit identifier."
}

$goVersion = (& $GoBinary version)
if ($LASTEXITCODE -ne 0) { throw "go toolchain not available: $GoBinary" }
$goVersion = $goVersion.Trim()

$baseName = "d2rradar_${Version}_windows_amd64"
$OutputDir = [System.IO.Path]::GetFullPath($OutputDir)
New-Item -ItemType Directory -Path $OutputDir -Force | Out-Null
$stageDir = Join-Path $OutputDir $baseName
$zipPath = Join-Path $OutputDir "$baseName.zip"
$zipHashPath = Join-Path $OutputDir "$baseName.zip.sha256"

# Build in an isolated temp directory on the same volume, then publish zip, sidecar
# and staging directory together (with backups for rollback on failure).
$workDir = Join-Path $OutputDir (".pkg-" + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $workDir | Out-Null
$workStage = Join-Path $workDir $baseName
$workZip = Join-Path $workDir "$baseName.zip"
$workHash = Join-Path $workDir "$baseName.zip.sha256"

try {
    New-Item -ItemType Directory -Path $workStage | Out-Null
    $utf8NoBom = New-Object System.Text.UTF8Encoding($false)
    $exePath = Join-Path $workStage 'd2rradar.exe'

    function Get-Sha256Hex([string]$Path) {
        $stream = [System.IO.File]::OpenRead($Path)
        try {
            $algorithm = [System.Security.Cryptography.SHA256]::Create()
            try { $bytes = $algorithm.ComputeHash($stream) } finally { $algorithm.Dispose() }
        } finally {
            $stream.Dispose()
        }
        return ([System.BitConverter]::ToString($bytes)).Replace('-', '').ToLowerInvariant()
    }

    Push-Location $repoRoot
    $resourceSyso = Join-Path $repoRoot 'cmd\d2rradar\resource.syso'
    $resourceBackup = Join-Path $workDir 'resource.syso.backup'
    $resourceExisted = Test-Path -LiteralPath $resourceSyso -PathType Leaf
    if ($resourceExisted) {
        Copy-Item -LiteralPath $resourceSyso -Destination $resourceBackup -Force
    }
    try {
        $oldCgo = $env:CGO_ENABLED
        $env:CGO_ENABLED = '0'
        try {
            & $GoBinary generate './cmd/d2rradar'
            if ($LASTEXITCODE -ne 0) { throw "go generate failed with exit code $LASTEXITCODE" }
            & $GoBinary build -mod=readonly -trimpath -buildvcs=false -ldflags '-s -w -buildid=' -o $exePath './cmd/d2rradar'
            if ($LASTEXITCODE -ne 0) { throw "go build failed with exit code $LASTEXITCODE" }
        } finally {
            $env:CGO_ENABLED = $oldCgo
        }
    } finally {
        if ($resourceExisted) {
            Copy-Item -LiteralPath $resourceBackup -Destination $resourceSyso -Force
        } else {
            Remove-Item -LiteralPath $resourceSyso -Force -ErrorAction SilentlyContinue
        }
        Pop-Location
    }

    # Include runtime/catalog/schema directories, profiles/, docs/ and scripts/README.md.
    foreach ($sub in @('runtime', 'catalog', 'schema', 'profiles', 'docs', 'scripts')) {
        New-Item -ItemType Directory -Path (Join-Path $workStage $sub) -Force | Out-Null
    }
    Get-ChildItem -LiteralPath (Join-Path $repoRoot 'profiles') -Filter '*.runtime.json' -File | ForEach-Object {
        Copy-Item -LiteralPath $_.FullName -Destination (Join-Path $workStage ('runtime\' + $_.Name))
        Copy-Item -LiteralPath $_.FullName -Destination (Join-Path $workStage ('profiles\' + $_.Name))
    }
    Get-ChildItem -LiteralPath (Join-Path $repoRoot 'profiles') -Filter '*.catalog.json' -File | ForEach-Object {
        Copy-Item -LiteralPath $_.FullName -Destination (Join-Path $workStage ('catalog\' + $_.Name))
        Copy-Item -LiteralPath $_.FullName -Destination (Join-Path $workStage ('profiles\' + $_.Name))
    }
    Copy-Item -LiteralPath (Join-Path $repoRoot 'profiles\schema.json') -Destination (Join-Path $workStage 'schema\schema.json')
    Copy-Item -LiteralPath (Join-Path $repoRoot 'profiles\schema.json') -Destination (Join-Path $workStage 'profiles\schema.json')
    Get-ChildItem -LiteralPath (Join-Path $repoRoot 'docs') -Filter '*.md' -File | ForEach-Object {
        Copy-Item -LiteralPath $_.FullName -Destination (Join-Path $workStage ('docs\' + $_.Name))
    }
    Copy-Item -LiteralPath (Join-Path $repoRoot 'scripts\README.md') -Destination (Join-Path $workStage 'scripts\README.md')
    Copy-Item -LiteralPath (Join-Path $repoRoot 'LICENSE') -Destination (Join-Path $workStage 'LICENSE')

    $profileJson = Get-Content -LiteralPath (Join-Path $repoRoot 'profiles\3.4.95041.runtime.json') -Raw | ConvertFrom-Json
    $metadata = [ordered]@{
        schemaVersion = 1
        name          = 'd2rradar'
        version       = $Version
        commit        = $Commit.ToLowerInvariant()
        goos          = 'windows'
        goarch        = 'amd64'
        goVersion     = $goVersion
        profileBuild  = [string]$profileJson.build
        profiles      = [ordered]@{
            runtime = 'profiles/3.4.95041.runtime.json'
            catalog = 'profiles/3.4.95041.catalog.json'
            schema  = 'profiles/schema.json'
        }
        checksumsFile = 'SHA256SUMS'
    }
    $metaJson = ($metadata | ConvertTo-Json -Depth 5) + "`n"
    [System.IO.File]::WriteAllText((Join-Path $workStage 'version.json'), $metaJson, $utf8NoBom)

    function Get-RelativePosixPaths([string]$root) {
        $items = New-Object System.Collections.Generic.List[string]
        foreach ($f in (Get-ChildItem -LiteralPath $root -Recurse -File)) {
            $rel = $f.FullName.Substring($root.Length).TrimStart('\').Replace('\', '/')
            $items.Add($rel)
        }
        [string[]]$arr = $items.ToArray()
        [Array]::Sort($arr, [StringComparer]::Ordinal)
        return $arr
    }

    $payloadPaths = @(Get-RelativePosixPaths $workStage)
    $sumLines = New-Object System.Collections.Generic.List[string]
    foreach ($rel in $payloadPaths) {
        $full = Join-Path $workStage ($rel.Replace('/', '\'))
        $hash = Get-Sha256Hex $full
        $sumLines.Add("$hash  $rel")
    }
    $sumsText = ($sumLines -join "`n") + "`n"
    $sumsPath = Join-Path $workStage 'SHA256SUMS'
    [System.IO.File]::WriteAllText($sumsPath, $sumsText, $utf8NoBom)

    # Deterministic ZIP: sorted ordinal entry names and fixed 1980-01-01 timestamps.
    Add-Type -AssemblyName System.IO.Compression
    $fixedTime = [DateTimeOffset]::Parse('1980-01-01T00:00:00Z')
    $allPaths = @(Get-RelativePosixPaths $workStage)
    $fs = [System.IO.File]::Open($workZip, [System.IO.FileMode]::CreateNew)
    try {
        $archive = New-Object System.IO.Compression.ZipArchive($fs, [System.IO.Compression.ZipArchiveMode]::Create, $false)
        try {
            foreach ($rel in $allPaths) {
                $entry = $archive.CreateEntry("$baseName/$rel", [System.IO.Compression.CompressionLevel]::Optimal)
                $entry.LastWriteTime = $fixedTime
                $entryStream = $entry.Open()
                try {
                    $full = Join-Path $workStage ($rel.Replace('/', '\'))
                    $inStream = [System.IO.File]::OpenRead($full)
                    try { $inStream.CopyTo($entryStream) } finally { $inStream.Dispose() }
                } finally {
                    $entryStream.Dispose()
                }
            }
        } finally {
            $archive.Dispose()
        }
    } finally {
        $fs.Dispose()
    }

    $zipHash = Get-Sha256Hex $workZip
    [System.IO.File]::WriteAllText($workHash, "$zipHash  $baseName.zip`n", $utf8NoBom)

    $backups = New-Object System.Collections.Generic.List[object]
    try {
        # Stage directory first, then the zip and hash pair.
        $targets = @(
            @{ Kind = 'Dir'; Target = $stageDir; Source = $workStage },
            @{ Kind = 'File'; Target = $zipPath; Source = $workZip },
            @{ Kind = 'File'; Target = $zipHashPath; Source = $workHash }
        )
        foreach ($t in $targets) {
            $hadExisting = Test-Path -LiteralPath $t.Target
            $backup = Join-Path $workDir ('backup-' + $backups.Count)
            if ($t.Kind -eq 'Dir') {
                if ($hadExisting) { Move-Item -LiteralPath $t.Target -Destination $backup }
            }
            $backups.Add(@{ Kind = $t.Kind; Target = $t.Target; Backup = $backup; HadExisting = $hadExisting })

            if ($t.Kind -eq 'Dir') {
                Move-Item -LiteralPath $t.Source -Destination $t.Target
            } elseif ($hadExisting) {
                [System.IO.File]::Replace($t.Source, $t.Target, $backup, $true)
            } else {
                [System.IO.File]::Move($t.Source, $t.Target)
            }
        }
    } catch {
        for ($i = $backups.Count - 1; $i -ge 0; $i--) {
            $b = $backups[$i]
            try {
                if ($b.Kind -eq 'Dir') {
                    if (Test-Path -LiteralPath $b.Target) { Remove-Item -LiteralPath $b.Target -Recurse -Force }
                    if ($b.HadExisting) { Move-Item -LiteralPath $b.Backup -Destination $b.Target }
                } elseif ($b.HadExisting) {
                    [System.IO.File]::Copy($b.Backup, $b.Target, $true)
                } elseif (Test-Path -LiteralPath $b.Target) {
                    Remove-Item -LiteralPath $b.Target -Force
                }
            } catch {
                Write-Warning "Rollback of $($b.Target) failed: $($_.Exception.Message)"
            }
        }
        throw
    }
} finally {
    if (Test-Path -LiteralPath $workDir) { Remove-Item -LiteralPath $workDir -Recurse -Force -ErrorAction SilentlyContinue }
}

Write-Output "Package directory: $stageDir"
Write-Output "Package archive:   $zipPath"
Write-Output "Archive SHA256:    $zipHash"
