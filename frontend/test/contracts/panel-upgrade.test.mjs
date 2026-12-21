import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
import { runInNewContext } from 'node:vm'
import test from 'node:test'

const require = createRequire(import.meta.url)
const ts = require('typescript')

const read = path => readFileSync(new URL(`../../src/${path}`, import.meta.url), 'utf8')
const loadModule = path => {
  const exports = {}
  const { outputText } = ts.transpileModule(read(path), {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  })
  runInNewContext(outputText, { exports })
  return exports
}

const {
  LATEST_PANEL_BINARY_URL,
  LATEST_PANEL_CHECKSUMS_URL,
  buildManualUpgradeCommand,
} = loadModule('features/system/utils/panelUpgrade.ts')
const layout = read('views/layout/MainLayoutNew.vue')

const RELEASE = 'https://github.com/ShourGG/tr-panel-go/releases/download/v1.5.7'
const BINARY = `${RELEASE}/terraria-panel`
const SUMS = `${RELEASE}/SHA256SUMS`

// v1.5.7: the in-panel upgrade refuses a binary that does not match SHA256SUMS;
// the manual fallback shown after such a refusal must verify it as well.
test('the manual upgrade command verifies SHA256SUMS before it replaces the binary', () => {
  const command = buildManualUpgradeCommand(BINARY, SUMS)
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

test('the manual upgrade command only uses both assets of one release', () => {
  const latest = buildManualUpgradeCommand('', '')
  assert.ok(latest.includes(`'${LATEST_PANEL_BINARY_URL}'`), latest)
  assert.ok(latest.includes(`'${LATEST_PANEL_CHECKSUMS_URL}'`), latest)

  for (const [binary, sums] of [
    [BINARY, ''],
    ['', SUMS],
    [BINARY, 'https://github.com/ShourGG/tr-panel-go/releases/download/v1.5.6/SHA256SUMS'],
    [SUMS, BINARY],
    [`${BINARY}'; rm -rf /; '`, SUMS],
    ['https://example.com/ShourGG/tr-panel-go/releases/download/v1.5.7/terraria-panel', SUMS],
    [undefined, undefined],
  ]) {
    assert.equal(buildManualUpgradeCommand(binary, sums), latest, `${binary} + ${sums}`)
  }
})

test('the update dialog shows the verified manual command from the update check', () => {
  assert.match(layout, /\{\{ manualUpgradeCommand \}\}/)
  assert.match(layout, /buildManualUpgradeCommand\(updateDownloadUrl\.value, updateChecksumsUrl\.value\)/)
  assert.match(layout, /updateChecksumsUrl\.value = data\.checksumsUrl \|\| ''/)
  assert.doesNotMatch(layout, /wget -O tr-panel\.new/)

  const backendRoot = process.env.TR_PANEL_BACKEND_ROOT
    ? pathToFileURL(`${resolve(process.env.TR_PANEL_BACKEND_ROOT)}/`)
    : new URL('../../../', import.meta.url)
  const systemGo = readFileSync(new URL('api/system.go', backendRoot), 'utf8')
  const start = systemGo.indexOf('func GetUpdateInfo(')
  assert.ok(start >= 0, 'api/system.go has no GetUpdateInfo')
  const body = systemGo.slice(start, systemGo.indexOf('\n}', start))
  assert.match(body, /response\["checksumsUrl"\] = findReleaseAssetDownloadURL\(release, panelReleaseChecksumsAsset\)/)
})
