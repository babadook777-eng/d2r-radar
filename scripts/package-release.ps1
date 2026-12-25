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

if (Test-Path -LiteralPath $stageDir) { Remove-Item -LiteralPath $stageDir -Recurse -Force }
if (Test-Path -LiteralPath $zipPath) { Remove-Item -LiteralPath $zipPath -Force }
New-Item -ItemType Directory -Path $stageDir | Out-Null

$utf8NoBom = New-Object System.Text.UTF8Encoding($false)
$exePath = Join-Path $stageDir 'd2rradar.exe'

Push-Location $repoRoot
try {
    $oldCgo = $env:CGO_ENABLED
    $env:CGO_ENABLED = '0'
    try {
        & $GoBinary build -mod=readonly -trimpath -buildvcs=false -ldflags '-s -w -buildid=' -o $exePath './cmd/d2rradar'
        if ($LASTEXITCODE -ne 0) { throw "go build failed with exit code $LASTEXITCODE" }
    } finally {
        $env:CGO_ENABLED = $oldCgo
    }
} finally {
    Pop-Location
}

# Include runtime/catalog/schema directories and profiles/ so binary defaults work from the package root.
foreach ($sub in @('runtime', 'catalog', 'schema', 'profiles', 'docs')) {
    New-Item -ItemType Directory -Path (Join-Path $stageDir $sub) -Force | Out-Null
}
Get-ChildItem -LiteralPath (Join-Path $repoRoot 'profiles') -Filter '*.runtime.json' -File | ForEach-Object {
    Copy-Item -LiteralPath $_.FullName -Destination (Join-Path $stageDir ('runtime\' + $_.Name))
    Copy-Item -LiteralPath $_.FullName -Destination (Join-Path $stageDir ('profiles\' + $_.Name))
}
Get-ChildItem -LiteralPath (Join-Path $repoRoot 'profiles') -Filter '*.catalog.json' -File | ForEach-Object {
    Copy-Item -LiteralPath $_.FullName -Destination (Join-Path $stageDir ('catalog\' + $_.Name))
    Copy-Item -LiteralPath $_.FullName -Destination (Join-Path $stageDir ('profiles\' + $_.Name))
}
Copy-Item -LiteralPath (Join-Path $repoRoot 'profiles\schema.json') -Destination (Join-Path $stageDir 'schema\schema.json')
Copy-Item -LiteralPath (Join-Path $repoRoot 'profiles\schema.json') -Destination (Join-Path $stageDir 'profiles\schema.json')
Get-ChildItem -LiteralPath (Join-Path $repoRoot 'docs') -Filter '*.md' -File | ForEach-Object {
    Copy-Item -LiteralPath $_.FullName -Destination (Join-Path $stageDir ('docs\' + $_.Name))
}
Copy-Item -LiteralPath (Join-Path $repoRoot 'LICENSE') -Destination (Join-Path $stageDir 'LICENSE')

$profileJson = Get-Content -LiteralPath (Join-Path $repoRoot 'profiles\95041.runtime.json') -Raw | ConvertFrom-Json
$metadata = [ordered]@{
    schemaVersion = 1
    name          = 'd2rradar'
    version       = $Version
    commit        = $Commit.ToLowerInvariant()
    goos          = 'windows'
    goarch        = 'amd64'
    goVersion     = $goVersion
    profileBuild  = [int]$profileJson.build
    profiles      = [ordered]@{
        runtime = 'profiles/95041.runtime.json'
        catalog = 'profiles/95041.catalog.json'
        schema  = 'profiles/schema.json'
    }
    checksumsFile = 'SHA256SUMS'
}
$metaJson = ($metadata | ConvertTo-Json -Depth 5) + "`n"
[System.IO.File]::WriteAllText((Join-Path $stageDir 'version.json'), $metaJson, $utf8NoBom)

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

$payloadPaths = @(Get-RelativePosixPaths $stageDir)
$sumLines = New-Object System.Collections.Generic.List[string]
foreach ($rel in $payloadPaths) {
    $full = Join-Path $stageDir ($rel.Replace('/', '\'))
    $hash = (Get-FileHash -Algorithm SHA256 -LiteralPath $full).Hash.ToLowerInvariant()
    $sumLines.Add("$hash  $rel")
}
$sumsText = ($sumLines -join "`n") + "`n"
$sumsPath = Join-Path $stageDir 'SHA256SUMS'
[System.IO.File]::WriteAllText($sumsPath, $sumsText, $utf8NoBom)

# Deterministic ZIP: sorted ordinal entry names and fixed 1980-01-01 timestamps.
Add-Type -AssemblyName System.IO.Compression
$fixedTime = [DateTimeOffset]::Parse('1980-01-01T00:00:00Z')
$allPaths = @(Get-RelativePosixPaths $stageDir)
$fs = [System.IO.File]::Open($zipPath, [System.IO.FileMode]::CreateNew)
try {
    $archive = New-Object System.IO.Compression.ZipArchive($fs, [System.IO.Compression.ZipArchiveMode]::Create, $false)
    try {
        foreach ($rel in $allPaths) {
            $entry = $archive.CreateEntry("$baseName/$rel", [System.IO.Compression.CompressionLevel]::Optimal)
            $entry.LastWriteTime = $fixedTime
            $entryStream = $entry.Open()
            try {
                $full = Join-Path $stageDir ($rel.Replace('/', '\'))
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

$zipHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $zipPath).Hash.ToLowerInvariant()
[System.IO.File]::WriteAllText($zipHashPath, "$zipHash  $baseName.zip`n", $utf8NoBom)
Write-Output "Package directory: $stageDir"
Write-Output "Package archive:   $zipPath"
Write-Output "Archive SHA256:    $zipHash"
