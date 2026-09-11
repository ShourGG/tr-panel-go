[CmdletBinding()]
param(
    [string]$ExpectedDir = "",
    [string[]]$TargetDir = @()
)

$ErrorActionPreference = "Stop"
$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path

function Resolve-Directory {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Path,
        [string]$Label
    )

    if (-not (Test-Path -LiteralPath $Path -PathType Container)) {
        throw "$Label does not exist or is not a directory: $Path"
    }
    return (Resolve-Path -LiteralPath $Path).Path.TrimEnd([char[]]@('\', '/'))
}

function Get-TreeHash {
    param([string[]]$Records)

    $bytes = [System.Text.Encoding]::UTF8.GetBytes(($Records -join "`n"))
    $hasher = [System.Security.Cryptography.SHA256]::Create()
    try {
        return [System.Convert]::ToHexString($hasher.ComputeHash($bytes)).ToLowerInvariant()
    } finally {
        $hasher.Dispose()
    }
}

function Get-DistManifest {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Directory,
        [string]$Label
    )

    $root = Resolve-Directory -Path $Directory -Label $Label
    $indexPath = Join-Path $root "index.html"
    if (-not (Test-Path -LiteralPath $indexPath -PathType Leaf)) {
        throw "$Label does not contain index.html: $root"
    }

    $files = @(Get-ChildItem -LiteralPath $root -File -Recurse -Force | Sort-Object FullName)
    if ($files.Count -eq 0) {
        throw "$Label contains no files: $root"
    }

    $manifest = @{}
    foreach ($file in $files) {
        if (($file.Attributes -band [System.IO.FileAttributes]::ReparsePoint) -ne 0) {
            throw "$Label contains a reparse-point file: $($file.FullName)"
        }
        $relative = $file.FullName.Substring($root.Length).TrimStart([char[]]@('\', '/')).Replace("\\", "/")
        $manifest[$relative] = (Get-FileHash -LiteralPath $file.FullName -Algorithm SHA256).Hash.ToLowerInvariant()
    }

    $records = @($manifest.Keys | Sort-Object | ForEach-Object { "$_ $($manifest[$_])" })
    return [pscustomobject]@{
        Directory = $root
        Files = $manifest
        FileCount = $manifest.Count
        TreeHash = Get-TreeHash -Records $records
    }
}

if ([string]::IsNullOrWhiteSpace($ExpectedDir)) {
    $ExpectedDir = Join-Path $repoRoot "web\dist"
}
if ($TargetDir.Count -eq 0) {
    $TargetDir = @(
        (Join-Path $repoRoot "frontend\dist"),
        (Join-Path $repoRoot "web\dist")
    )
}

$expected = Get-DistManifest -Directory $ExpectedDir -Label "Expected frontend bundle"
$failures = @()

foreach ($targetDirPath in $TargetDir) {
    $target = Get-DistManifest -Directory $targetDirPath -Label "Frontend bundle target"
    $missing = @($expected.Files.Keys | Where-Object { -not $target.Files.ContainsKey($_) } | Sort-Object)
    $extra = @($target.Files.Keys | Where-Object { -not $expected.Files.ContainsKey($_) } | Sort-Object)
    $changed = @($expected.Files.Keys | Where-Object {
        $target.Files.ContainsKey($_) -and $target.Files[$_] -ne $expected.Files[$_]
    } | Sort-Object)

    if ($missing.Count -gt 0 -or $extra.Count -gt 0 -or $changed.Count -gt 0) {
        $details = @()
        if ($missing.Count -gt 0) { $details += "missing=$(@($missing | Select-Object -First 8) -join ',')" }
        if ($extra.Count -gt 0) { $details += "extra=$(@($extra | Select-Object -First 8) -join ',')" }
        if ($changed.Count -gt 0) { $details += "changed=$(@($changed | Select-Object -First 8) -join ',')" }
        $failures += "$($target.Directory): $($details -join '; ')"
        continue
    }

    Write-Output "frontend bundle verified: $($target.Directory) ($($target.FileCount) files, tree=$($target.TreeHash))"
}

if ($failures.Count -gt 0) {
    throw "Frontend bundle manifests differ from $($expected.Directory):`n$($failures -join "`n")"
}
