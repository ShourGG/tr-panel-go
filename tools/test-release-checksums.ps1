# Exercises tools/release-checksums.ps1, the SHA256SUMS writer and check used by
# build-release.ps1 (step 8) and publish-release.ps1, without building a release.
# Usage: pwsh -NoProfile -File tools/test-release-checksums.ps1
#        (Windows PowerShell 5.1: powershell -NoProfile -ExecutionPolicy Bypass -File ...)
# Uses only fake binaries; writes nothing outside a temporary directory.
[CmdletBinding()]
param()

$ErrorActionPreference = "Stop"
$helpers = Join-Path $PSScriptRoot "release-checksums.ps1"
. $helpers

$script:failures = 0
$script:skipped = 0

function Write-TestFailure([string]$Message) {
    Write-Host "FAIL: $Message" -ForegroundColor Red
    $script:failures++
}

function Write-TestPass([string]$Message) {
    Write-Host "ok - $Message"
}

function Write-TestSkip([string]$Message) {
    Write-Host "SKIP: $Message" -ForegroundColor Yellow
    $script:skipped++
}

function Assert-Throws([string]$What, [string]$Pattern, [scriptblock]$Action) {
    $message = $null
    try {
        & $Action
    } catch {
        $message = $_.Exception.Message
    }
    if ($null -eq $message) {
        Write-TestFailure "${What}: did not throw"
    } elseif ($message -notmatch $Pattern) {
        Write-TestFailure "${What}: threw '$message', want /$Pattern/"
    }
}

function Write-TestBytes([string]$Path, [string]$Text, [byte[]]$Prefix = @()) {
    [System.IO.File]::WriteAllBytes($Path, [byte[]]($Prefix + [System.Text.Encoding]::ASCII.GetBytes($Text)))
}

$tmp = Join-Path ([System.IO.Path]::GetTempPath()) "tr-panel-checksums-test-$([Guid]::NewGuid().ToString('N'))"
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
    $binary = Join-Path $tmp "terraria-panel"
    $sums = Join-Path $tmp "SHA256SUMS"
    [System.IO.File]::WriteAllBytes($binary, [System.Text.Encoding]::ASCII.GetBytes("fake release binary`n"))
    $hash = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash.ToLowerInvariant()
    $expected = "$hash  terraria-panel`n"

    # (1) The writer produces exactly "<sha256>  terraria-panel" + LF: ASCII, no CR, no BOM.
    Write-ReleaseChecksums -Path $sums -Sha256 $hash
    $bytes = [System.IO.File]::ReadAllBytes($sums)
    if ($bytes -contains [byte]13) {
        Write-TestFailure "SHA256SUMS contains a CR"
    }
    if ($bytes.Length -ge 3 -and $bytes[0] -eq 0xEF -and $bytes[1] -eq 0xBB -and $bytes[2] -eq 0xBF) {
        Write-TestFailure "SHA256SUMS starts with a byte-order mark"
    }
    if ($bytes.Length -ne 81 -or $bytes[$bytes.Length - 1] -ne 10) {
        Write-TestFailure "SHA256SUMS is $($bytes.Length) bytes or does not end in LF, want 81 bytes ending in LF"
    }
    if ([System.Text.Encoding]::ASCII.GetString($bytes) -cne $expected) {
        Write-TestFailure "SHA256SUMS content is '$([System.Text.Encoding]::ASCII.GetString($bytes))'"
    }
    try {
        Assert-ReleaseChecksums -Path $sums -Sha256 $hash
    } catch {
        Write-TestFailure "the check rejected the writer's own output: $($_.Exception.Message)"
    }
    # A path relative to the PowerShell location resolves there, not in the process directory.
    Push-Location $tmp
    try {
        Write-ReleaseChecksums -Path "SHA256SUMS.relative" -Sha256 $hash
        Assert-ReleaseChecksums -Path "SHA256SUMS.relative" -Sha256 $hash
    } catch {
        Write-TestFailure "relative path: $($_.Exception.Message)"
    } finally {
        Pop-Location
    }
    Write-TestPass "Write-ReleaseChecksums writes '<sha256>  terraria-panel' with LF and no BOM"

    # (2) The check rejects what earlier builds or editors could produce.
    Write-TestBytes $sums "$hash  terraria-panel`r`n"
    Assert-Throws "CRLF file" "carriage return" { Assert-ReleaseChecksums -Path $sums -Sha256 $hash }
    Write-TestBytes $sums "$hash  terraria-panel`n" ([byte[]](0xEF, 0xBB, 0xBF))
    Assert-Throws "UTF-8 BOM" "byte-order mark" { Assert-ReleaseChecksums -Path $sums -Sha256 $hash }
    if ([Environment]::NewLine -eq "`r`n") {
        # The v1.5.4 writer, verbatim: on Windows it ends the line with CRLF.
        Set-Content -LiteralPath $sums -Value "$hash  terraria-panel" -Encoding ascii
        Assert-Throws "Set-Content output (v1.5.4 writer)" "carriage return" { Assert-ReleaseChecksums -Path $sums -Sha256 $hash }
    }
    $otherHash = "0123456789abcdef" * 4
    $badContents = [ordered]@{
        "another hash"          = "$otherHash  terraria-panel`n"
        "upper-case hash"       = "$($hash.ToUpperInvariant())  terraria-panel`n"
        "one space"             = "$hash terraria-panel`n"
        "binary-mode marker"    = "$hash *terraria-panel`n"
        "another file name"     = "$hash  terraria-panel.exe`n"
        "no final LF"           = "$hash  terraria-panel"
        "a second line"         = "$hash  terraria-panel`n$hash  other`n"
        "an empty file"         = ""
    }
    foreach ($case in $badContents.GetEnumerator()) {
        Write-TestBytes $sums $case.Value
        Assert-Throws "SHA256SUMS with $($case.Key)" "must contain exactly one line" { Assert-ReleaseChecksums -Path $sums -Sha256 $hash }
    }
    Assert-Throws "missing SHA256SUMS" "." { Assert-ReleaseChecksums -Path (Join-Path $tmp "missing") -Sha256 $hash }
    Write-TestPass "Assert-ReleaseChecksums rejects CR, BOM and any other content"

    # (3) Only a lower-case SHA-256 and a plain asset name are written.
    foreach ($badHash in @($hash.ToUpperInvariant(), $hash.Substring(1), "$hash`n", " $hash")) {
        Assert-Throws "hash '$badHash'" "SHA-256" { Write-ReleaseChecksums -Path $sums -Sha256 $badHash }
    }
    # Rejected by parameter binding; the message is localized, so only the failure is checked.
    Assert-Throws "empty hash" "." { Write-ReleaseChecksums -Path $sums -Sha256 "" }
    Assert-Throws "asset name with a space" "asset name" { Write-ReleaseChecksums -Path $sums -Sha256 $hash -FileName "terraria panel" }
    Write-TestPass "Write-ReleaseChecksums refuses malformed input"

    # (4) The release scripts use the helpers instead of Set-Content.
    $build = Get-Content -LiteralPath (Join-Path $PSScriptRoot "build-release.ps1") -Raw
    $publish = Get-Content -LiteralPath (Join-Path $PSScriptRoot "publish-release.ps1") -Raw
    if ($build -notmatch '(?m)^\s*Write-ReleaseChecksums -Path \$checksumsPath -Sha256 \$hash\s*$' -or
        $build -notmatch '(?m)^\s*Assert-ReleaseChecksums -Path \$checksumsPath -Sha256 \$hash\s*$') {
        Write-TestFailure "build-release.ps1 does not write and check SHA256SUMS with the helpers"
    }
    if ($build -match 'Set-Content[^\r\n]*\$checksumsPath') {
        Write-TestFailure "build-release.ps1 still writes SHA256SUMS with Set-Content"
    }
    if ($publish -notmatch 'Assert-ReleaseChecksums -Path \$checksumsPath -Sha256 \$binaryHash') {
        Write-TestFailure "publish-release.ps1 does not check SHA256SUMS before uploading"
    }
    Write-TestPass "build-release.ps1 and publish-release.ps1 use the SHA256SUMS helpers"

    # (5) End to end with GNU sha256sum, as a Linux user would verify the release.
    $sha256sum = Get-Command sha256sum -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($null -eq $sha256sum) {
        Write-TestSkip "sha256sum -c: sha256sum is not on PATH (run from Git Bash or Linux to include this check)"
    } else {
        Write-ReleaseChecksums -Path $sums -Sha256 $hash
        Push-Location $tmp
        # sha256sum reports on stderr; Windows PowerShell 5.1 turns redirected native stderr
        # into a terminating error under "Stop", so check $LASTEXITCODE instead.
        $ErrorActionPreference = "Continue"
        try {
            $output = & $sha256sum.Source -c SHA256SUMS 2>&1
            if ($LASTEXITCODE -ne 0) {
                Write-TestFailure "sha256sum -c rejected the written file: $($output -join ' ')"
            }
            Write-TestBytes $sums "$hash  terraria-panel`r`n"
            $output = & $sha256sum.Source -c SHA256SUMS 2>&1
            if ($LASTEXITCODE -eq 0) {
                Write-TestFailure "sha256sum -c accepted a CRLF file; the CR check guards nothing"
            }
        } finally {
            $ErrorActionPreference = "Stop"
            Pop-Location
        }
        Write-TestPass "sha256sum -c accepts the written file and rejects a CRLF one"
    }
} finally {
    Remove-Item -LiteralPath $tmp -Recurse -Force
}

if ($script:failures -ne 0) {
    Write-Host "$($script:failures) assertion(s) failed, $($script:skipped) check(s) skipped" -ForegroundColor Red
    exit 1
}
if ($script:skipped -ne 0) {
    Write-Host "all release checksum checks passed, $($script:skipped) check(s) skipped (see SKIP lines)"
} else {
    Write-Host "all release checksum checks passed"
}
