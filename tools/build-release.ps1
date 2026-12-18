[CmdletBinding()]
param(
    [string]$Version = "",
    [string]$FrontendDir = "",
    [switch]$PrepareFrontend
)

$ErrorActionPreference = "Stop"
$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$syncScript = Join-Path $PSScriptRoot "sync-frontend-dist.ps1"
$verifyScript = Join-Path $PSScriptRoot "verify-frontend-dist.ps1"
$checksumsScript = Join-Path $PSScriptRoot "release-checksums.ps1"

function Invoke-Native {
    param(
        [Parameter(Mandatory = $true)]
        [string]$File,
        [string[]]$Arguments,
        [string]$WorkingDirectory = $repoRoot
    )

    Push-Location $WorkingDirectory
    try {
        & $File @Arguments
        if ($LASTEXITCODE -ne 0) {
            throw "$File failed with exit code $LASTEXITCODE"
        }
    } finally {
        Pop-Location
    }
}

if (-not (Test-Path -LiteralPath $syncScript -PathType Leaf)) {
    throw "Frontend synchronization script is missing: $syncScript"
}
if (-not (Test-Path -LiteralPath $verifyScript -PathType Leaf)) {
    throw "Frontend verification script is missing: $verifyScript"
}
if (-not (Test-Path -LiteralPath $checksumsScript -PathType Leaf)) {
    throw "Release checksum helpers are missing: $checksumsScript"
}
. $checksumsScript

if ([string]::IsNullOrWhiteSpace($FrontendDir)) {
    $FrontendDir = $env:TR_PANEL_FRONTEND_DIR
}
if ([string]::IsNullOrWhiteSpace($FrontendDir)) {
    $FrontendDir = Join-Path $repoRoot "frontend"
}
if (-not (Test-Path -LiteralPath (Join-Path $FrontendDir "package.json") -PathType Leaf)) {
    throw "Frontend source was not found. Pass -FrontendDir <path> or restore frontend/package.json."
}
$FrontendDir = (Resolve-Path -LiteralPath $FrontendDir).Path

$package = Get-Content -LiteralPath (Join-Path $FrontendDir "package.json") -Raw | ConvertFrom-Json
if ([string]::IsNullOrWhiteSpace($Version)) {
    $Version = "v$($package.version)"
}
if (-not $Version.StartsWith("v")) {
    $Version = "v$Version"
}
$versionNumber = $Version.Substring(1)
if ($package.version -ne $versionNumber) {
    throw "frontend/package.json version ($($package.version)) must match release version ($versionNumber)."
}

$releaseDir = Join-Path $repoRoot "dist\release\$Version"
if (-not $PrepareFrontend -and (Test-Path -LiteralPath $releaseDir)) {
    throw "Release directory already exists: $releaseDir. Refusing to overwrite a prior candidate."
}

$binaryPath = Join-Path $releaseDir "terraria-panel"
$checksumsPath = Join-Path $releaseDir "SHA256SUMS"
$notesPath = Join-Path $releaseDir "release-notes.md"
$manifestPath = Join-Path $releaseDir "build-manifest.json"
$tempRoot = (Resolve-Path -LiteralPath ([System.IO.Path]::GetTempPath())).Path
$stagingDir = Join-Path $tempRoot "tr-panel-frontend-$([Guid]::NewGuid().ToString('N'))"

if (-not $PrepareFrontend) {
    $status = @(Invoke-Native "git" @("status", "--porcelain", "--untracked-files=all"))
    if ($status.Count -ne 0) {
        throw "Working tree is not clean. Run with -PrepareFrontend and commit the release inputs before building."
    }
    $gitCommit = (Invoke-Native "git" @("rev-parse", "HEAD")).Trim()
}

Write-Host "== TR Panel release build $Version ==" -ForegroundColor Cyan
Write-Host "Repository: $repoRoot"
Write-Host "Frontend:   $FrontendDir"

try {
    Write-Host "[1/9] Go test and vet" -ForegroundColor Yellow
    $oldCgo = $env:CGO_ENABLED
    $oldGoos = $env:GOOS
    $oldGoarch = $env:GOARCH
    $oldJwtSecret = $env:JWT_SECRET
    try {
        $env:CGO_ENABLED = "0"
        $env:GOOS = "windows"
        $env:GOARCH = "amd64"
        $env:JWT_SECRET = "test-only-jwt-secret-for-local-build-validation-32"
        Invoke-Native "go" @("test", "-count=1", "./...") $repoRoot
        Invoke-Native "go" @("vet", "./...") $repoRoot
    } finally {
        $env:CGO_ENABLED = $oldCgo
        $env:GOOS = $oldGoos
        $env:GOARCH = $oldGoarch
        $env:JWT_SECRET = $oldJwtSecret
    }

    Write-Host "[2/9] Git whitespace gate" -ForegroundColor Yellow
    Invoke-Native "git" @("diff", "--check") $repoRoot

    Write-Host "[3/9] Reproducible frontend install" -ForegroundColor Yellow
    Invoke-Native "npm.cmd" @("ci") $FrontendDir

    Write-Host "[4/9] Frontend contracts and dependency audit" -ForegroundColor Yellow
    Invoke-Native "npm.cmd" @("run", "test:contracts") $FrontendDir
    Invoke-Native "npm.cmd" @("audit", "--audit-level=low") $FrontendDir

    Write-Host "[5/9] Isolated frontend production build" -ForegroundColor Yellow
    New-Item -ItemType Directory -Path $stagingDir | Out-Null
    Invoke-Native "npm.cmd" @("run", "build", "--", "--outDir", $stagingDir, "--emptyOutDir") $FrontendDir
    if (-not (Test-Path -LiteralPath (Join-Path $stagingDir "index.html") -PathType Leaf)) {
        throw "Frontend build did not produce index.html in the isolated staging directory."
    }

    if ($PrepareFrontend) {
        Write-Host "[6/9] Transactional frontend synchronization" -ForegroundColor Yellow
        & $syncScript -SourceDir $stagingDir
        Write-Host "Frontend prepared. Commit the source and both frontend bundles before running the release build."
        return
    }

    Write-Host "[6/9] Verify committed frontend bundles" -ForegroundColor Yellow
    & $verifyScript -ExpectedDir $stagingDir

    Write-Host "[7/9] Linux amd64 build" -ForegroundColor Yellow
    New-Item -ItemType Directory -Path $releaseDir | Out-Null
    $oldCgo = $env:CGO_ENABLED
    $oldGoos = $env:GOOS
    $oldGoarch = $env:GOARCH
    try {
        $env:CGO_ENABLED = "0"
        $env:GOOS = "linux"
        $env:GOARCH = "amd64"
        Invoke-Native "go" @("build", "-buildvcs=true", "-trimpath", "-ldflags=-s -w -X terraria-panel/buildinfo.Version=$versionNumber", "-o", $binaryPath, ".") $repoRoot
    } finally {
        $env:CGO_ENABLED = $oldCgo
        $env:GOOS = $oldGoos
        $env:GOARCH = $oldGoarch
    }

    Write-Host "[8/9] Artifact verification and checksums" -ForegroundColor Yellow
    $bytes = [System.IO.File]::ReadAllBytes($binaryPath)
    if ($bytes.Length -lt 4 -or $bytes[0] -ne 0x7f -or $bytes[1] -ne 0x45 -or $bytes[2] -ne 0x4c -or $bytes[3] -ne 0x46) {
        throw "Build output is not an ELF binary: $binaryPath"
    }
    $buildInfo = (Invoke-Native "go" @("version", "-m", $binaryPath)) -join "`n"
    if ($buildInfo -notmatch "(?m)^\s*build\s+vcs\.revision=$gitCommit\s*$" -or
        $buildInfo -notmatch '(?m)^\s*build\s+vcs\.modified=false\s*$') {
        throw "The binary must record commit $gitCommit and a clean worktree."
    }
    if ((Invoke-Native "git" @("rev-parse", "HEAD")).Trim() -ne $gitCommit -or
        @(Invoke-Native "git" @("status", "--porcelain", "--untracked-files=all")).Count -ne 0) {
        throw "The worktree changed during the build."
    }
    $hash = (Get-FileHash -LiteralPath $binaryPath -Algorithm SHA256).Hash.ToLowerInvariant()
    # LF, no BOM: Linux users verify with a plain `sha256sum -c SHA256SUMS`.
    Write-ReleaseChecksums -Path $checksumsPath -Sha256 $hash
    Assert-ReleaseChecksums -Path $checksumsPath -Sha256 $hash
    $frontendIndexHash = (Get-FileHash -LiteralPath (Join-Path $stagingDir "index.html") -Algorithm SHA256).Hash.ToLowerInvariant()
    $buildManifest = [ordered]@{
        version = $Version
        gitCommit = $gitCommit
        builtAtUtc = [DateTime]::UtcNow.ToString("o")
        frontendSource = $FrontendDir
        frontendIndexSha256 = $frontendIndexHash
        binarySha256 = $hash
    }
    $buildManifest | ConvertTo-Json | Set-Content -LiteralPath $manifestPath -Encoding utf8

    $notes = @(
        "## $Version"
        ""
        "- Built from commit $gitCommit after Go tests, Go vet, frontend contract tests, a clean npm audit, and an exact embedded-bundle manifest check."
        "- The release binary embeds the synchronized frontend bundle from this repository."
        ""
        "SHA-256: $hash"
    ) -join "`n"
    Set-Content -LiteralPath $notesPath -Value $notes -Encoding utf8

    Write-Host "[9/9] Build complete" -ForegroundColor Green
    Write-Host "Binary:   $binaryPath"
    Write-Host "SHA256:   $hash"
    Write-Host "Manifest: $manifestPath"
} finally {
    if (Test-Path -LiteralPath $stagingDir) {
        $resolvedStage = (Resolve-Path -LiteralPath $stagingDir).Path
        if ((Split-Path -Parent $resolvedStage) -eq $tempRoot -and (Split-Path -Leaf $resolvedStage) -match '^tr-panel-frontend-[a-f0-9]{32}$') {
            Remove-Item -LiteralPath $resolvedStage -Recurse -Force
        }
    }
}
