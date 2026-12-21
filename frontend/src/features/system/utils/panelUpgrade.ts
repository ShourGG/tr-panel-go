// The manual command the update dialog offers when the in-panel upgrade fails.
// The panel refuses a binary that does not match the release's SHA256SUMS, so
// the copy-paste fallback must not install an unchecked one either: it
// downloads both release assets, runs sha256sum -c and only then stops the
// service and swaps the binary, like tr.sh menu [4].

const PANEL_RELEASES = 'https://github.com/ShourGG/tr-panel-go/releases'
const RELEASE_ASSET_URL = /^https:\/\/github\.com\/ShourGG\/tr-panel-go\/releases\/download\/([A-Za-z0-9._-]+)\/(terraria-panel|SHA256SUMS)$/

export const LATEST_PANEL_BINARY_URL = `${PANEL_RELEASES}/latest/download/terraria-panel`
export const LATEST_PANEL_CHECKSUMS_URL = `${PANEL_RELEASES}/latest/download/SHA256SUMS`

// The asset URLs of one release, or the latest stable release when the update
// check did not return both assets of the same release. Anything else is
// ignored, so the command never quotes an unexpected URL.
export function manualUpgradeAssetUrls(downloadUrl?: string, checksumsUrl?: string) {
  const binary = RELEASE_ASSET_URL.exec(downloadUrl?.trim() ?? '')
  const checksums = RELEASE_ASSET_URL.exec(checksumsUrl?.trim() ?? '')
  if (binary?.[2] === 'terraria-panel' && checksums?.[2] === 'SHA256SUMS' && binary[1] === checksums[1]) {
    return { binaryUrl: binary[0], checksumsUrl: checksums[0] }
  }
  return { binaryUrl: LATEST_PANEL_BINARY_URL, checksumsUrl: LATEST_PANEL_CHECKSUMS_URL }
}

export function buildManualUpgradeCommand(downloadUrl?: string, checksumsUrl?: string) {
  const urls = manualUpgradeAssetUrls(downloadUrl, checksumsUrl)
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
