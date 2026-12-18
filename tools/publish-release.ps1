[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [string]$Version,
    [switch]$Stable
)

$ErrorActionPreference = "Stop"
$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$repository = "ShourGG/tr-panel-go"
$checksumsScript = Join-Path $PSScriptRoot "release-checksums.ps1"
if (-not (Test-Path -LiteralPath $checksumsScript -PathType Leaf)) {
    throw "Release checksum helpers are missing: $checksumsScript"
}
. $checksumsScript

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

$binaryHash = (Get-FileHash -LiteralPath $binaryPath -Algorithm SHA256).Hash.ToLowerInvariant()
# Byte-exact check (LF, no CR, no BOM) before upload, so a plain `sha256sum -c SHA256SUMS` works on Linux.
try {
    Assert-ReleaseChecksums -Path $checksumsPath -Sha256 $binaryHash
} catch {
    throw "SHA256SUMS is not valid for the release binary: $($_.Exception.Message) Rebuild the release candidate."
}

$manifest = Get-Content -LiteralPath $manifestPath -Raw | ConvertFrom-Json
if ($manifest.version -cne $Version -or $manifest.gitCommit -ne $tagCommit) {
    throw "Build manifest version or Git commit does not match tag $Version ($tagCommit)."
}
if ($manifest.binarySha256 -ne $binaryHash) {
    throw "Build manifest SHA-256 does not match the release binary."
}
$frontendIndexPath = Join-Path $repoRoot "web/dist/index.html"
$frontendIndexHash = (Get-FileHash -LiteralPath $frontendIndexPath -Algorithm SHA256).Hash
if ($manifest.frontendIndexSha256 -ne $frontendIndexHash) {
    throw "Build manifest SHA-256 does not match web/dist/index.html at $tagCommit."
}

$buildVcs = @{}
foreach ($line in (Invoke-Native "go" @("version", "-m", $binaryPath))) {
    if ($line -match '^\s*build\s+(vcs\.(?:revision|modified))=(\S+)\s*$') {
        $buildVcs[$Matches[1]] = $Matches[2]
    }
}
if ($buildVcs["vcs.revision"] -ne $tagCommit -or $buildVcs["vcs.modified"] -cne "false") {
    throw "Release binary must be built from a clean checkout of $tagCommit. Found vcs.revision='$($buildVcs["vcs.revision"])' and vcs.modified='$($buildVcs["vcs.modified"])'."
}

$remoteTagRef = "refs/tags/$Version"
$remotePeeledTagRef = "$remoteTagRef^{}"
$remoteTagLines = Invoke-Native "git" @(
    "ls-remote", "--exit-code", "--tags",
    "https://github.com/$repository.git", $remoteTagRef, $remotePeeledTagRef
)
$remoteTags = @{}
foreach ($line in $remoteTagLines) {
    if ($line -match '^([0-9a-f]+)\t(.*)$') {
        $remoteTags[$Matches[2]] = $Matches[1]
    }
}
if (-not $remoteTags.ContainsKey($remoteTagRef)) {
    throw "Tag $Version does not exist in $repository."
}
$remoteTagCommit = $remoteTags[$remotePeeledTagRef]
if (-not $remoteTagCommit) {
    $remoteTagCommit = $remoteTags[$remoteTagRef]
}
if ($remoteTagCommit -ne $tagCommit) {
    throw "Remote tag $Version in $repository points at $remoteTagCommit instead of $tagCommit."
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
    "--verify-tag",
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
