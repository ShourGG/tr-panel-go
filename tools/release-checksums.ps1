# SHA256SUMS helpers shared by build-release.ps1 (step 8) and publish-release.ps1.
# Dot-source this file; it only defines functions. Tested by test-release-checksums.ps1.
#
# SHA256SUMS is read on Linux by tr.sh and by a plain `sha256sum -c SHA256SUMS`, so it must be
# exactly "<lowercase sha256><two spaces><file name>" followed by an LF: no CR (sha256sum would
# look for a file named "terraria-panel<CR>") and no byte-order mark. Set-Content writes CRLF on
# Windows, so it is not used here. tr.sh still strips a trailing CR because releases up to
# v1.5.4 were published with CRLF.

function Get-ReleaseChecksumsText {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Sha256,
        [Parameter(Mandatory = $true)]
        [string]$FileName
    )

    # \z, not $: in .NET, $ also matches before a final newline.
    if ($Sha256 -cnotmatch '^[0-9a-f]{64}\z') {
        throw "Invalid SHA-256 for ${FileName}: expected 64 lowercase hexadecimal characters."
    }
    if ($FileName -cnotmatch '^[A-Za-z0-9._-]+\z') {
        throw "Invalid release asset name for SHA256SUMS: '$FileName'."
    }
    return "$Sha256  $FileName`n"
}

function Write-ReleaseChecksums {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Path,
        [Parameter(Mandatory = $true)]
        [string]$Sha256,
        [string]$FileName = "terraria-panel"
    )

    $text = Get-ReleaseChecksumsText -Sha256 $Sha256 -FileName $FileName
    $fullPath = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Path)
    [System.IO.File]::WriteAllBytes($fullPath, [System.Text.Encoding]::ASCII.GetBytes($text))
}

function Assert-ReleaseChecksums {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Path,
        [Parameter(Mandatory = $true)]
        [string]$Sha256,
        [string]$FileName = "terraria-panel"
    )

    $expected = Get-ReleaseChecksumsText -Sha256 $Sha256 -FileName $FileName
    $fullPath = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Path)
    $bytes = [System.IO.File]::ReadAllBytes($fullPath)
    if ($bytes.Length -ge 3 -and $bytes[0] -eq 0xEF -and $bytes[1] -eq 0xBB -and $bytes[2] -eq 0xBF) {
        throw "$Path starts with a UTF-8 byte-order mark; sha256sum -c on Linux cannot parse it."
    }
    if ($bytes -contains [byte]13) {
        throw "$Path contains a carriage return (CRLF line ending); sha256sum -c on Linux would look for '$FileName' followed by CR."
    }
    if ([System.Text.Encoding]::ASCII.GetString($bytes) -cne $expected) {
        throw "$Path must contain exactly one line '<sha256>  $FileName' ending in LF, with SHA-256 $Sha256."
    }
}
