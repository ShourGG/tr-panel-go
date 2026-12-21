// The manual command the update dialog offers when the in-panel upgrade fails.
// The panel refuses a binary that does not match the release's SHA256SUMS, so
// the copy-paste fallback must not install an unchecked one either: it
// downloads both release assets, runs sha256sum -c and only then stops the
// service and swaps the binary, like tr.sh menu [4].

const RELEASE_ASSET_URL = /^https:\/\/github\.com\/ShourGG\/tr-panel-go\/releases\/download\/([A-Za-z0-9._-]+)\/(terraria-panel|SHA256SUMS)$/
const RELEASE_VERSION = /^v?(\d+)\.(\d+)\.(\d+)(?:-([A-Za-z0-9][A-Za-z0-9.-]*))?$/

type ReleaseVersion = { core: number[]; preLabel: string; preNumber: number | null }

function parseReleaseVersion(value?: string): ReleaseVersion | null {
  const match = RELEASE_VERSION.exec(value?.trim() ?? '')
  if (!match) {
    return null
  }
  const pre = match[4] ? match[4].split('.') : []
  const last = pre.length > 1 ? pre[pre.length - 1] : ''
  return {
    core: [Number(match[1]), Number(match[2]), Number(match[3])],
    preLabel: pre[0] ?? '',
    preNumber: /^\d+$/.test(last) ? Number(last) : null,
  }
}

// Orders release versions ("1.5.7", "v1.5.7-dev.3") like the update check
// does (compareVersionTags in api/system.go): MAJOR.MINOR.PATCH, then a
// release above its prereleases, then the prerelease label, then its last
// number (dev.10 above dev.9). 1, 0 or -1; null when either is not a version.
export function compareReleaseVersions(a?: string, b?: string): number | null {
  const left = parseReleaseVersion(a)
  const right = parseReleaseVersion(b)
  if (!left || !right) {
    return null
  }
  for (let i = 0; i < 3; i++) {
    if (left.core[i] !== right.core[i]) {
      return left.core[i] > right.core[i] ? 1 : -1
    }
  }
  if (!left.preLabel !== !right.preLabel) {
    return left.preLabel ? -1 : 1
  }
  if (left.preLabel !== right.preLabel) {
    return left.preLabel > right.preLabel ? 1 : -1
  }
  if (left.preNumber !== null && right.preNumber !== null) {
    return Math.sign(left.preNumber - right.preNumber)
  }
  if (left.preNumber !== right.preNumber) {
    return left.preNumber !== null ? 1 : -1
  }
  return 0
}

// Whether latestTag is a newer release than the running version. False when
// either cannot be read: no upgrade target is better than a wrong one.
export function isNewerRelease(latestTag?: string, currentVersion?: string) {
  return compareReleaseVersions(latestTag, currentVersion) === 1
}

// The asset URLs of the announced release (latestTag), or null. The dialog
// offers the command exactly when the in-panel upgrade failed, which it does
// when the release JSON (possibly from a proxy) lists assets that are not
// this repository's assets of the announced tag. So both URLs must be GitHub
// release URLs of latestTag itself: assets of another release, an older
// genuine one included, would pass sha256sum -c against that release's own
// SHA256SUMS and downgrade the panel. There is no fallback to
// /releases/latest/ either, which can be older than the running version (a
// prerelease on the dev channel). And latestTag itself must be newer than the
// running version (currentVersion): the dialog keeps the failed state while
// later update checks (every 30 minutes) replace the announced release, and a
// check that announces an older one must not turn the command into a
// downgrade. Without a valid pair of a newer release there is no command.
export function manualUpgradeAssetUrls(downloadUrl?: string, checksumsUrl?: string, latestTag?: string, currentVersion?: string) {
  const tag = latestTag?.trim() ?? ''
  const binary = RELEASE_ASSET_URL.exec(downloadUrl?.trim() ?? '')
  const checksums = RELEASE_ASSET_URL.exec(checksumsUrl?.trim() ?? '')
  if (!isNewerRelease(tag, currentVersion)) {
    return null
  }
  if (tag && binary?.[2] === 'terraria-panel' && checksums?.[2] === 'SHA256SUMS' && binary[1] === tag && checksums[1] === tag) {
    return { binaryUrl: binary[0], checksumsUrl: checksums[0] }
  }
  return null
}

// The manual upgrade command for the announced release, or '' when the update
// check did not return both assets of that release, or the release is not
// newer than the running version (currentVersion).
export function buildManualUpgradeCommand(downloadUrl?: string, checksumsUrl?: string, latestTag?: string, currentVersion?: string) {
  const urls = manualUpgradeAssetUrls(downloadUrl, checksumsUrl, latestTag, currentVersion)
  if (!urls) {
    return ''
  }
  return [
    'cd /opt/tr-panel',
    `wget -O terraria-panel '${urls.binaryUrl}'`,
    `wget -O SHA256SUMS '${urls.checksumsUrl}'`,
    'sha256sum --ignore-missing -c SHA256SUMS',
    'chmod +x terraria-panel',
    'systemctl stop tr-panel',
    'mv -f terraria-panel tr-panel',
    'rm -f SHA256SUMS',
    'systemctl start tr-panel',
  ].join(' && ')
}
