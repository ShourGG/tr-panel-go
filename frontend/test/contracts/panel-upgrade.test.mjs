import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
import { createContext, runInContext, runInNewContext } from 'node:vm'
import test from 'node:test'

const require = createRequire(import.meta.url)
const ts = require('typescript')

const read = path => readFileSync(new URL(`../../src/${path}`, import.meta.url), 'utf8')
const transpile = source => ts.transpileModule(source, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText
const loadModule = path => {
  const exports = {}
  runInNewContext(transpile(read(path)), { exports })
  return exports
}
const between = (source, start, end) => {
  const from = source.indexOf(start)
  const to = source.indexOf(end, from)
  assert.ok(from >= 0 && to > from, `cannot slice ${start} .. ${end}`)
  return source.slice(from, to)
}
const loadLocale = path => {
  const exports = {}
  runInNewContext(transpile(read(path)), { exports })
  return exports.default
}

const panelUpgrade = loadModule('features/system/utils/panelUpgrade.ts')
const { buildManualUpgradeCommand, manualUpgradeAssetUrls, compareReleaseVersions, isNewerRelease } = panelUpgrade
const layout = read('views/layout/MainLayoutNew.vue')
const zh = loadLocale('locales/zh-CN.ts')
const en = loadLocale('locales/en-US.ts')

const TAG = 'v1.5.7'
// The running version the update check reports (currentVersion), older than TAG.
const CURRENT = '1.5.6'
const RELEASE = `https://github.com/ShourGG/tr-panel-go/releases/download/${TAG}`
const BINARY = `${RELEASE}/terraria-panel`
const SUMS = `${RELEASE}/SHA256SUMS`
const assetsOf = tag => ({
  downloadUrl: `https://github.com/ShourGG/tr-panel-go/releases/download/${tag}/terraria-panel`,
  checksumsUrl: `https://github.com/ShourGG/tr-panel-go/releases/download/${tag}/SHA256SUMS`,
})

// v1.5.7: the in-panel upgrade refuses a binary that does not match SHA256SUMS;
// the manual fallback shown after such a refusal must verify it as well.
test('the manual upgrade command verifies SHA256SUMS before it replaces the binary', () => {
  const command = buildManualUpgradeCommand(BINARY, SUMS, TAG, CURRENT)
  const steps = command.split(' && ')
  const index = step => {
    const found = steps.findIndex(candidate => candidate.startsWith(step))
    assert.ok(found >= 0, `missing step ${step} in ${command}`)
    return found
  }
  assert.equal(steps[index('wget -O terraria-panel')], `wget -O terraria-panel '${BINARY}'`)
  assert.equal(steps[index('wget -O SHA256SUMS')], `wget -O SHA256SUMS '${SUMS}'`)
  assert.ok(index('sha256sum') > index('wget -O SHA256SUMS'))
  assert.ok(index('sha256sum') > index('wget -O terraria-panel'))
  // The service keeps running until the download is verified.
  assert.ok(index('systemctl stop tr-panel') > index('sha256sum'))
  assert.ok(index('mv -f terraria-panel tr-panel') > index('systemctl stop tr-panel'))
  assert.ok(index('systemctl start tr-panel') > index('mv -f terraria-panel tr-panel'))
  assert.match(steps[index('sha256sum')], /^sha256sum --ignore-missing -c SHA256SUMS$/)
})

// The dialog offers the command exactly when the in-panel upgrade failed, for
// instance because the release JSON (maybe from a proxy) listed assets that
// are not the announced tag's. Assets of another release, an older genuine
// one included, would pass sha256sum -c against that release's own
// SHA256SUMS and downgrade the panel, and /releases/latest/ can be older than
// a running prerelease. So there is a command only for both assets of the
// announced tag, and none otherwise.
test('the manual upgrade command only uses both assets of the announced release', () => {
  const older = 'https://github.com/ShourGG/tr-panel-go/releases/download/v1.5.3'
  for (const [binary, sums, tag] of [
    [BINARY, '', TAG],
    ['', SUMS, TAG],
    [BINARY, 'https://github.com/ShourGG/tr-panel-go/releases/download/v1.5.6/SHA256SUMS', TAG],
    [SUMS, BINARY, TAG],
    [`${BINARY}'; rm -rf /; '`, SUMS, TAG],
    ['https://example.com/ShourGG/tr-panel-go/releases/download/v1.5.7/terraria-panel', SUMS, TAG],
    [undefined, undefined, TAG],
    // An older release's own assets under a newer announced tag.
    [`${older}/terraria-panel`, `${older}/SHA256SUMS`, 'v1.6.0'],
    // No announced tag to compare with.
    [BINARY, SUMS, ''],
    [BINARY, SUMS, undefined],
  ]) {
    assert.equal(buildManualUpgradeCommand(binary, sums, tag, CURRENT), '', `${binary} + ${sums} for ${tag}`)
    assert.equal(manualUpgradeAssetUrls(binary, sums, tag, CURRENT), null, `${binary} + ${sums} for ${tag}`)
  }
  const code = read('features/system/utils/panelUpgrade.ts').replace(/\/\/.*$/gm, '')
  assert.doesNotMatch(code, /releases\/latest/)
  assert.ok(buildManualUpgradeCommand(` ${BINARY} `, SUMS, ` ${TAG}`, CURRENT).includes(`'${BINARY}'`))
})

// v1.5.7 re-review: the failed state stays on screen while later update checks
// (every 30 minutes) replace the announced release. A check that announces an
// older release, with that release's own genuine assets, must not turn the
// command into a downgrade. Releases are ordered like compareVersionTags in
// api/system.go, prereleases included.
test('the manual upgrade command is only built for a release newer than the running version', () => {
  for (const [latest, current, order] of [
    ['v1.5.8', '1.5.7', 1],
    ['v1.6.0', '1.5.10', 1],
    ['v1.5.10', '1.5.9', 1],
    ['v2.0.0', 'v1.99.99', 1],
    ['v1.5.7', '1.5.7', 0],
    ['v1.5.6', '1.5.7', -1],
    ['v1.5.7', '1.5.7-dev.3', 1],
    ['v1.5.7-dev.3', '1.5.7', -1],
    ['v1.5.7-dev.10', '1.5.7-dev.9', 1],
    ['v1.5.7-dev.2', '1.5.7-dev.3', -1],
    ['v1.5.7-dev.3', '1.5.7-dev.3', 0],
    ['v1.5.7-rc.1', '1.5.7-dev.9', 1],
    ['v1.5.7-dev.1', '1.5.7-dev', 1],
    ['v1.5.8-dev.1', '1.5.7', 1],
  ]) {
    assert.equal(compareReleaseVersions(latest, current), order, `${latest} vs ${current}`)
    assert.equal(compareReleaseVersions(current, latest), order === 0 ? 0 : -order, `${current} vs ${latest}`)
    assert.equal(isNewerRelease(latest, current), order === 1, `${latest} newer than ${current}`)
    const { downloadUrl, checksumsUrl } = assetsOf(latest)
    const command = buildManualUpgradeCommand(downloadUrl, checksumsUrl, latest, current)
    if (order === 1) {
      assert.ok(command.includes(`'${downloadUrl}'`), `no command for ${latest} over ${current}`)
    } else {
      assert.equal(command, '', `a command for ${latest} over ${current}`)
      assert.equal(manualUpgradeAssetUrls(downloadUrl, checksumsUrl, latest, current), null, `${latest} over ${current}`)
    }
  }
  // Without a readable running version there is nothing to compare with: no command.
  for (const current of [undefined, '', 'unknown', '1.5', 'dev']) {
    assert.equal(compareReleaseVersions(TAG, current), null, `${TAG} vs ${current}`)
    assert.equal(buildManualUpgradeCommand(BINARY, SUMS, TAG, current), '', `running version ${current}`)
  }
})

test('the update dialog shows the verified manual command of the announced release only', () => {
  assert.match(layout, /<template v-if="manualUpgradeCommand">[\s\S]*?\{\{ manualUpgradeCommand \}\}[\s\S]*?<\/template>/)
  assert.match(layout, /buildManualUpgradeCommand\(updateDownloadUrl\.value, updateChecksumsUrl\.value, updateLatestTag\.value, updateCurrentVersion\.value\)/)
  assert.match(layout, /updateChecksumsUrl\.value = data\.checksumsUrl \|\| ''/)
  assert.match(layout, /updateLatestTag\.value = typeof data\.latestTag === 'string' \? data\.latestTag : ''/)
  assert.doesNotMatch(layout, /wget -O tr-panel\.new/)

  // The backend hands out only the asset URLs SelfUpgrade itself would use:
  // this repository's GitHub URLs of the announced tag (panelReleaseAssetURLs).
  const backendRoot = process.env.TR_PANEL_BACKEND_ROOT
    ? pathToFileURL(`${resolve(process.env.TR_PANEL_BACKEND_ROOT)}/`)
    : new URL('../../../', import.meta.url)
  const systemGo = readFileSync(new URL('api/system.go', backendRoot), 'utf8')
  const start = systemGo.indexOf('func GetUpdateInfo(')
  assert.ok(start >= 0, 'api/system.go has no GetUpdateInfo')
  const body = systemGo.slice(start, systemGo.indexOf('\n}', start))
  assert.match(body, /binaryURL, checksumsURL, err := panelReleaseAssetURLs\(release\); err == nil/)
  assert.match(body, /response\["checksumsUrl"\] = checksumsURL/)
  assert.doesNotMatch(body, /findReleaseAssetDownloadURL/)
})

// Runs the dialog's update check and manual command (MainLayoutNew.vue) with
// the real buildManualUpgradeCommand against a queue of update-info responses.
function loadUpdateCheck(responses) {
  const context = createContext({
    ref: value => ({ value }),
    computed: getter => ({ get value() { return getter() } }),
    t: key => key,
    getUpdateInfo: async () => ({ data: responses.shift() }),
    buildManualUpgradeCommand,
  })
  const script = between(layout, 'const CURRENT_VERSION', 'const reloadAfterUpgrade')
  runInContext(transpile(script), context)
  return expression => runInContext(expression, context)
}

const updateInfo = (latestTag, currentVersion, hasUpdate) => ({
  channel: 'stable',
  currentVersion,
  latestVersion: latestTag.replace(/^v/, ''),
  latestTag,
  hasUpdate,
  ...assetsOf(latestTag),
})

test('a later update check announcing an older release clears the manual command', async () => {
  const evaluate = loadUpdateCheck([
    updateInfo('v1.5.8', '1.5.7', true),
    // An older genuine release, with its own assets (a proxy or a rolled-back latest).
    updateInfo('v1.5.6', '1.5.7', false),
    // The same, with a hasUpdate that does not match the tags: the dialog compares again.
    updateInfo('v1.5.6', '1.5.7', true),
    updateInfo('v1.5.7', '1.5.7', false),
    updateInfo('v1.5.8', '1.5.7', true),
    // On a dev build, an older prerelease of the same version.
    updateInfo('v1.5.8-dev.2', '1.5.8-dev.3', true),
    updateInfo('v1.5.8-dev.4', '1.5.8-dev.3', true),
  ])
  await evaluate('checkForUpdate()')
  evaluate("upgradeStatus.value = 'failed'")
  assert.match(evaluate('manualUpgradeCommand.value'), /releases\/download\/v1\.5\.8\/terraria-panel'/)
  for (const tag of ['v1.5.6', 'v1.5.6', 'v1.5.7']) {
    await evaluate('checkForUpdate()')
    assert.equal(evaluate('updateLatestTag.value'), tag)
    assert.equal(evaluate('upgradeStatus.value'), 'failed')
    assert.equal(evaluate('manualUpgradeCommand.value'), '', `the failed dialog offers a command for ${tag} on 1.5.7`)
  }
  await evaluate('checkForUpdate()')
  assert.match(evaluate('manualUpgradeCommand.value'), /releases\/download\/v1\.5\.8\/terraria-panel'/)
  await evaluate('checkForUpdate()')
  assert.equal(evaluate('manualUpgradeCommand.value'), '', 'a command for an older prerelease')
  await evaluate('checkForUpdate()')
  assert.match(evaluate('manualUpgradeCommand.value'), /releases\/download\/v1\.5\.8-dev\.4\/terraria-panel'/)

  // The running version comes from the update check, not from the bundled constant.
  assert.match(layout, /updateCurrentVersion\.value = typeof data\.currentVersion === 'string' && data\.currentVersion \? data\.currentVersion : CURRENT_VERSION/)
})

// The upgrade's success response says what the binary was checked against.
// When only a mirror's copy of SHA256SUMS could be fetched (GitHub
// unreachable), the dialog says so, naming the mirror, and does not reload
// the page on its own, so the note cannot flash by unread.
function loadUpgradeFlow(response) {
  const timers = []
  let reloads = 0
  const context = createContext({
    ref: value => ({ value }),
    computed: getter => ({ get value() { return getter() } }),
    t: (key, params) => (params ? `${key} ${JSON.stringify(params)}` : key),
    api: { post: async () => response },
    buildManualUpgradeCommand: () => '',
    fetch: async () => ({ ok: true }),
    AbortSignal: { timeout: () => undefined },
    setTimeout: (callback, delay) => { timers.push({ callback, delay }); return timers.length },
    window: { location: { reload: () => { reloads++ } } },
    Date,
    Promise,
  })
  const script = between(layout, "const upgradeError = ref('')", 'const releaseNotesDisplay') +
    between(layout, 'const reloadAfterUpgrade', 'const panelModeLabel')
  runInContext(transpile("const upgradeStatus = ref('idle')\n" + script), context)
  return {
    evaluate: expression => runInContext(expression, context),
    // Runs every pending timer (the restart poll interval, the reload) until none is left.
    async settle() {
      for (let round = 0; round < 20; round++) {
        await new Promise(resolve => setImmediate(resolve))
        const pending = timers.splice(0)
        if (pending.length === 0) return
        for (const timer of pending) timer.callback()
      }
    },
    reloads: () => reloads,
  }
}

test('the update dialog warns and waits when only a mirror copy of SHA256SUMS was checked', async () => {
  const mirror = loadUpgradeFlow({ success: true, upgraded: true, verifiedByGitHub: false, checksumsSource: 'https://ghfast.top/' })
  await mirror.evaluate('handleUpgrade()')
  assert.equal(mirror.evaluate('upgradeStatus.value'), 'restarting')
  assert.equal(mirror.evaluate('upgradeMirrorChecksumsNote.value'), 'nav.upgradeMirrorChecksumsOnly {"source":"https://ghfast.top/"}')
  await mirror.settle()
  assert.equal(mirror.evaluate('upgradeStatus.value'), 'success')
  assert.equal(mirror.reloads(), 0, 'the page reloaded before the user saw the mirror note')
  mirror.evaluate('reloadAfterUpgrade()')
  assert.equal(mirror.reloads(), 1)

  const github = loadUpgradeFlow({ success: true, upgraded: true, verifiedByGitHub: true, checksumsSource: 'GitHub 直连' })
  await github.evaluate('handleUpgrade()')
  assert.equal(github.evaluate('upgradeMirrorChecksumsNote.value'), '')
  await github.settle()
  assert.equal(github.evaluate('upgradeStatus.value'), 'success')
  assert.equal(github.reloads(), 1, 'a GitHub-verified upgrade reloads on its own')

  // The note is shown while restarting and after, with a reload button.
  const status = between(layout, "v-else-if=\"upgradeStatus === 'success'\"", "v-else-if=\"upgradeStatus === 'failed'\"")
  assert.match(status, /v-if="upgradeMirrorChecksumsNote"[\s\S]*?@click="reloadAfterUpgrade"[\s\S]*?t\('nav\.upgradeReloadNow'\)/)
  assert.match(status, /v-if="\(upgradeStatus === 'restarting' \|\| upgradeStatus === 'success'\) && upgradeMirrorChecksumsNote"[\s\S]*?\{\{ upgradeMirrorChecksumsNote \}\}/)
})

test('the upgrade note strings exist in both locales', () => {
  for (const [name, messages] of [['zh-CN', zh], ['en-US', en]]) {
    assert.match(messages.nav.upgradeMirrorChecksumsOnly, /\{source\}/, `${name} names the mirror`)
    assert.ok(messages.nav.upgradeReloadNow, `${name} upgradeReloadNow`)
  }
  assert.match(zh.nav.upgradeMirrorChecksumsOnly, /只能确认下载完整/)
  assert.match(en.nav.upgradeMirrorChecksumsOnly, /not that it is the official GitHub release/)
})
