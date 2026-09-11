[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [string]$Version,
    [switch]$Stable
)

$ErrorActionPreference = "Stop"
$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$repository = "ShourGG/tr-panel-go"

function Invoke-Native {
    param(
        [Parameter(Mandatory = $true)]
        [string]$File,
        [string[]]$Arguments,
        [string]$WorkingDirectory = $repoRoot
    )

    Push-Location $WorkingDirectory
    try {
        $output = & $File @Arguments 2>&1
        if ($LASTEXITCODE -ne 0) {
            throw "$File failed with exit code ${LASTEXITCODE}: $($output -join "`n")"
        }
        return $output
    } finally {
        Pop-Location
    }
}

if (-not $Version.StartsWith("v")) {
    $Version = "v$Version"
}

$releaseDir = Join-Path $repoRoot "dist\release\$Version"
$binaryPath = Join-Path $releaseDir "terraria-panel"
$checksumsPath = Join-Path $releaseDir "SHA256SUMS"
$notesPath = Join-Path $releaseDir "release-notes.md"
$manifestPath = Join-Path $releaseDir "build-manifest.json"
foreach ($path in @($binaryPath, $checksumsPath, $notesPath, $manifestPath)) {
    if (-not (Test-Path -LiteralPath $path -PathType Leaf)) {
        throw "Release file is missing: $path. Run tools/build-release.ps1 first."
    }
}

$status = (& git -C $repoRoot status --porcelain)
if ($LASTEXITCODE -ne 0) {
    throw "Unable to inspect the Git working tree."
}
if ($status) {
    throw "Working tree is not clean. Commit the tested changes before publishing a release."
}

$headCommit = (Invoke-Native "git" @("rev-parse", "HEAD")).Trim()
$tagCommit = (Invoke-Native "git" @("rev-parse", "$Version^{commit}")).Trim()
if ($tagCommit -ne $headCommit) {
    throw "Tag $Version must point at HEAD ($headCommit), but points at $tagCommit."
}

Invoke-Native "git" @("ls-remote", "--exit-code", "--tags", "origin", "refs/tags/$Version") | Out-Null

$expectedChecksum = ((Get-FileHash -LiteralPath $binaryPath -Algorithm SHA256).Hash.ToLowerInvariant() + "  terraria-panel")
$publishedChecksum = (Get-Content -LiteralPath $checksumsPath -Raw).Trim()
if ($publishedChecksum -ne $expectedChecksum) {
    throw "SHA256SUMS does not match the release binary. Rebuild the release candidate."
}

& gh release view $Version --repo $repository *> $null
if ($LASTEXITCODE -eq 0) {
    throw "GitHub Release $Version already exists. Refusing to overwrite it."
}

$flags = @(
    "release", "create", $Version,
    $binaryPath, $checksumsPath, $manifestPath,
    "--repo", $repository,
    "--title", "TR Panel $Version",
    "--notes-file", $notesPath
)
if (-not $Stable) {
    $flags += "--prerelease"
}

Write-Host "Publishing $Version from $headCommit..." -ForegroundColor Cyan
& gh @flags
if ($LASTEXITCODE -ne 0) {
    throw "GitHub release creation failed with exit code $LASTEXITCODE"
}
