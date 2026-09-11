[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [string]$SourceDir,
    [switch]$DiscardBackup
)

$ErrorActionPreference = "Stop"
$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$verifyScript = Join-Path $PSScriptRoot "verify-frontend-dist.ps1"

if (-not (Test-Path -LiteralPath $verifyScript -PathType Leaf)) {
    throw "Frontend manifest verifier is missing: $verifyScript"
}
if (-not (Test-Path -LiteralPath $SourceDir -PathType Container)) {
    throw "Frontend source bundle does not exist: $SourceDir"
}

$source = (Resolve-Path -LiteralPath $SourceDir).Path.TrimEnd([char[]]@('\', '/'))
$targets = @(
    (Join-Path $repoRoot "frontend\dist"),
    (Join-Path $repoRoot "web\dist")
)
foreach ($target in $targets) {
    if ([string]::Equals($source, $target.TrimEnd([char[]]@('\', '/')), [System.StringComparison]::OrdinalIgnoreCase)) {
        throw "SourceDir must be an isolated build output, not a live target: $source"
    }
}

& $verifyScript -ExpectedDir $source -TargetDir @($source)

$stamp = Get-Date -Format "yyyyMMdd-HHmmss"
$nonce = [Guid]::NewGuid().ToString("N").Substring(0, 8)
$backupRoot = Join-Path $repoRoot "dist\frontend-sync-backups\$stamp-$nonce"
$plans = @()

foreach ($target in $targets) {
    $parent = Split-Path -Parent $target
    if (-not (Test-Path -LiteralPath $parent -PathType Container)) {
        throw "Frontend target parent does not exist: $parent"
    }

    $name = Split-Path -Leaf $target
    $stage = Join-Path $parent ".$name.tr-panel-stage-$stamp-$nonce"
    $previous = Join-Path $parent ".$name.tr-panel-previous-$stamp-$nonce"
    if (Test-Path -LiteralPath $stage) { throw "Staging path already exists: $stage" }
    if (Test-Path -LiteralPath $previous) { throw "Rollback path already exists: $previous" }

    New-Item -ItemType Directory -Path $stage | Out-Null
    Copy-Item -Path (Join-Path $source "*") -Destination $stage -Recurse -Force
    $plans += [pscustomobject]@{
        Target = $target
        Stage = $stage
        Previous = $previous
        HadTarget = Test-Path -LiteralPath $target
        Activated = $false
    }
}

try {
    & $verifyScript -ExpectedDir $source -TargetDir $plans.Stage

    foreach ($plan in $plans) {
        if ($plan.HadTarget) {
            Move-Item -LiteralPath $plan.Target -Destination $plan.Previous
        }
        Move-Item -LiteralPath $plan.Stage -Destination $plan.Target
        $plan.Activated = $true
    }

    & $verifyScript -ExpectedDir $source -TargetDir $plans.Target

    $backupPlans = @($plans | Where-Object { $_.HadTarget })
    if ($backupPlans.Count -gt 0) {
        if ($DiscardBackup) {
            foreach ($plan in $backupPlans) {
                Remove-Item -LiteralPath $plan.Previous -Recurse -Force
            }
            Write-Output "frontend bundles synchronized; verified rollback copies were discarded by request"
        } else {
            New-Item -ItemType Directory -Path $backupRoot -Force | Out-Null
            foreach ($plan in $backupPlans) {
                $parentName = Split-Path -Leaf (Split-Path -Parent $plan.Target)
                $archivePath = Join-Path $backupRoot "$parentName-dist"
                Move-Item -LiteralPath $plan.Previous -Destination $archivePath
                $plan.Previous = $archivePath
            }
            Write-Output "frontend bundles synchronized; rollback copies: $backupRoot"
        }
    } else {
        Write-Output "frontend bundles synchronized; no previous bundle existed"
    }
} catch {
    $originalError = $_
    foreach ($plan in @($plans | Sort-Object Target -Descending)) {
        try {
            if ($plan.Activated -and (Test-Path -LiteralPath $plan.Target)) {
                $failedRoot = Join-Path $repoRoot "dist\frontend-sync-failed\$stamp-$nonce"
                New-Item -ItemType Directory -Path $failedRoot -Force | Out-Null
                $parentName = Split-Path -Leaf (Split-Path -Parent $plan.Target)
                Move-Item -LiteralPath $plan.Target -Destination (Join-Path $failedRoot "$parentName-dist")
            }
            if ($plan.HadTarget -and (Test-Path -LiteralPath $plan.Previous)) {
                Move-Item -LiteralPath $plan.Previous -Destination $plan.Target
            }
        } catch {
            Write-Warning "Frontend rollback failed for $($plan.Target): $($_.Exception.Message)"
        }
    }
    throw $originalError
} finally {
    foreach ($plan in $plans) {
        if (Test-Path -LiteralPath $plan.Stage) {
            Remove-Item -LiteralPath $plan.Stage -Recurse -Force
        }
    }
}
