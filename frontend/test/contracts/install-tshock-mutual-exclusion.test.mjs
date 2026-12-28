import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { createContext, runInContext } from 'node:vm'
import test from 'node:test'

// TShock 5 and TShock 6 share one directory, so only one of them can be
// installed. The install page states that rule in a red banner and turns the
// card of the blocked version red, with its install button disabled and
// relabelled. The leftover contract only covers the amber and neutral notes.
const require = createRequire(import.meta.url)
const ts = require('typescript')
const source = readFileSync(new URL('../../src/features/system/views/Install.vue', import.meta.url), 'utf8')
const zh = readFileSync(new URL('../../src/locales/zh-CN.ts', import.meta.url), 'utf8')
const en = readFileSync(new URL('../../src/locales/en-US.ts', import.meta.url), 'utf8')

const between = (start, end) => {
  const from = source.indexOf(start)
  const to = source.indexOf(end, from)
  assert.ok(from >= 0 && to > from, `cannot slice ${start} .. ${end}`)
  return source.slice(from, to)
}

const destructiveTokens = ['border-destructive/30', 'bg-destructive/10', 'text-destructive', 'dark:text-red-400']
const conflictNoteClass = 'border border-destructive/30 bg-destructive/10 text-destructive dark:text-red-400 text-sm font-semibold'
const conflictMessage = '当前检测到 TShock 5，此卡片对应 TShock 6；两个版本共享同一目录，只能安装一个，请先在 TShock 5 卡片上卸载。'

function cards(tshock5, tshock6) {
  const base = { installed: false, version: '-', size: '-', path: '' }
  return { value: { vanilla: { ...base }, tmodloader: { ...base }, tshock5: { ...base, ...tshock5 }, tshock6: { ...base, ...tshock6 } } }
}

// Runs the real card helpers, from getConflictText to getInstallButtonText.
function loadCardLogic(gameInfo) {
  const { outputText } = ts.transpileModule(between('const getConflictText = ', 'const getUpdateButtonText = '), {
    compilerOptions: { target: ts.ScriptTarget.ES2022 }
  })
  const context = createContext({
    gameInfo,
    t: key => key,
    activeInstallCount: { value: 0 },
    installing: { value: {} },
    updating: { value: {} },
    repairing: { value: {} },
    progress: { value: {} },
    selectedVanillaVersionCode: { value: '1449' },
    selectedVanillaVersionLabel: { value: '1.4.4.9' },
    selectedTModLoaderVersionLabel: { value: 'v2026.06.3.6' },
    vanillaCatalogNote: { value: '' }
  })
  runInContext(outputText, context)
  return expression => runInContext(expression, context)
}

test('the catalog states the TShock 5/6 rule in a destructive banner', () => {
  const catalog = between('<section class="surface-panel catalog-panel', '<div class="install-list')
  const banner = catalog.match(/<div class="([^"]*)">\s*<AlertCircle[^>]*\/>\s*<span>\{\{ t\('install\.guideMutualDesc'\) \}\}<\/span>\s*<\/div>/)
  assert.ok(banner, 'the install.guideMutualDesc banner is missing above the server cards')
  const classes = banner[1].split(/\s+/)
  for (const token of destructiveTokens) {
    assert.ok(classes.includes(token), `banner classes ${banner[1]} are missing ${token}`)
  }
  assert.ok(!classes.some(token => token.includes('amber')), 'the banner is not a warning-coloured note')
})

test('a backend-reported conflict card is red, disabled and offers the uninstall label', () => {
  const gameInfo = cards(
    { installed: true, installationState: 'installed', detectedVersion: '5' },
    { installationState: 'conflict', detectedVersion: '5', detectionMessage: conflictMessage }
  )
  const evaluate = loadCardLogic(gameInfo)

  assert.equal(evaluate("getCardNote({ key: 'tshock6', title: 'TShock 6', info: gameInfo.value.tshock6, installHint: 'hint' })"), conflictMessage)
  assert.equal(evaluate("getCardNoteClass('tshock6')"), conflictNoteClass)
  assert.equal(evaluate("isInstallDisabled('tshock6')"), true)
  assert.equal(evaluate("getInstallButtonText('tshock6', 'TShock 6')"), 'install.uninstallConflict')

  // The installed side of the pair is not in conflict.
  const installedClass = evaluate("getCardNoteClass('tshock5')")
  assert.ok(!installedClass.includes('destructive'), `installed card class ${installedClass} must not be destructive`)
  assert.equal(evaluate("isInstallDisabled('tshock5')"), false)
})

test('an installed TShock blocks the other major on its card', () => {
  for (const [installed, blocked, key] of [['tshock6', 'tshock5', 'install.conflict5'], ['tshock5', 'tshock6', 'install.conflict6']]) {
    const gameInfo = cards({}, {})
    gameInfo.value[installed] = { ...gameInfo.value[installed], installed: true, installationState: 'installed' }
    gameInfo.value[blocked] = { ...gameInfo.value[blocked], installationState: 'not-installed', detectedVersion: installed.slice(-1) }
    const evaluate = loadCardLogic(gameInfo)

    assert.equal(evaluate(`getCardNote({ key: '${blocked}', title: 'TShock', info: gameInfo.value.${blocked}, installHint: 'hint' })`), key)
    assert.equal(evaluate(`getCardNoteClass('${blocked}')`), conflictNoteClass)
    assert.equal(evaluate(`isInstallDisabled('${blocked}')`), true)
    assert.equal(evaluate(`getInstallButtonText('${blocked}', 'TShock')`), 'install.uninstallConflict')
  }
})

test('the conflict styling wins over the amber runtime-repair note', () => {
  const gameInfo = cards(
    { installed: true, installationState: 'installed', detectedVersion: '5' },
    { installationState: 'conflict', detectedVersion: '5', detectionMessage: conflictMessage, runtimeHealth: { needsRepair: true, message: 'repair' } }
  )
  const evaluate = loadCardLogic(gameInfo)
  assert.equal(evaluate("getCardNoteClass('tshock6')"), conflictNoteClass)
  assert.equal(evaluate("getInstallButtonText('tshock6', 'TShock 6')"), 'install.uninstallConflict')
  assert.equal(evaluate("isInstallDisabled('tshock6')"), true)
})

// GET /api/game/install-info when dotnet --list-runtimes timed out for a
// verified TShock 6: neither card may point at an uninstall that the page does
// not offer, or offer an install the backend refuses.
test('a TShock whose runtime check timed out is explained in amber, not offered for removal or install', () => {
  const timeoutMessage = '检测到 TShock 6（版本 6.2.1），但 .NET 9.0 Runtime 检查超时：dotnet --list-runtimes 没有及时返回，暂时无法确认运行时是否就绪（这不表示缺少运行时）。'
  const otherCardMessage = '当前检测到 TShock 6，此卡片对应 TShock 5；两个版本共享同一目录，只能安装一个。TShock 6 的 .NET 运行时检查暂时超时，请稍后刷新页面；检查恢复后可在 TShock 6 卡片上卸载。'
  const gameInfo = cards(
    { installationState: 'conflict', detectedVersion: '6', detectionMessage: otherCardMessage },
    { installationState: 'runtime-check-timeout', detectedVersion: '6', detectionMessage: timeoutMessage }
  )
  const evaluate = loadCardLogic(gameInfo)

  assert.equal(evaluate("getCardNote({ key: 'tshock6', title: 'TShock 6', info: gameInfo.value.tshock6, installHint: 'hint' })"), timeoutMessage)
  assert.equal(evaluate("getCardNoteClass('tshock6')"), 'bg-amber-500/10 text-amber-600 dark:text-amber-500')
  assert.equal(evaluate("getTShockLeftoverUninstallType('tshock6')"), '', 'a TShock that may be fine is not offered for removal')
  assert.equal(evaluate("isInstallDisabled('tshock6')"), true, 'the backend refuses the install until the check answers')
  assert.equal(evaluate("getInstallButtonText('tshock6', 'TShock 6')"), '安装 TShock 6')

  // The other card keeps the red conflict, which no longer sends the user to
  // an uninstall button the TShock 6 card does not show.
  assert.equal(evaluate("getCardNote({ key: 'tshock5', title: 'TShock 5', info: gameInfo.value.tshock5, installHint: 'hint' })"), otherCardMessage)
  assert.equal(evaluate("getCardNoteClass('tshock5')"), conflictNoteClass)
  assert.equal(evaluate("isInstallDisabled('tshock5')"), true)
  assert.equal(evaluate("getTShockLeftoverUninstallType('tshock5')"), '')

  // A .NET repair stays possible from that card.
  gameInfo.value.tshock6.runtimeHealth = { needsRepair: true, message: 'repair' }
  assert.equal(evaluate("isInstallDisabled('tshock6')"), false)
  assert.equal(evaluate("getInstallButtonText('tshock6', 'TShock 6')"), 'install.repairDotnetBtn')
})

test('without a conflict the TShock cards stay installable and neutral', () => {
  const evaluate = loadCardLogic(cards(
    { installationState: 'not-installed', detectedVersion: 'unknown' },
    { installationState: 'not-installed', detectedVersion: 'unknown' }
  ))
  for (const type of ['tshock5', 'tshock6']) {
    const noteClass = evaluate(`getCardNoteClass('${type}')`)
    for (const token of destructiveTokens) {
      assert.ok(!noteClass.split(/\s+/).includes(token), `${type} class ${noteClass} must not contain ${token}`)
    }
    assert.equal(evaluate(`isInstallDisabled('${type}')`), false)
    assert.equal(evaluate(`getInstallButtonText('${type}', 'TShock')`), '安装 TShock')
  }
})

test('the card template uses the conflict helpers for the note and the install button', () => {
  const card = between('<article', '</article>')
  assert.match(card, /<div class="note [^"]*" :class="getCardNoteClass\(game\.key\)">/)
  const installButton = between('<template v-if="!game.info.installed">', '</Button>')
  assert.match(installButton, /:disabled="isInstallDisabled\(game\.key\)[^"]*"/)
  assert.match(installButton, /\{\{ getInstallButtonText\(game\.key, game\.title\) \}\}/)
})

test('the mutual-exclusion texts exist in both locales', () => {
  for (const [locale, text] of [['zh-CN', zh], ['en-US', en]]) {
    for (const key of ['guideMutualDesc', 'uninstallConflict', 'conflict5', 'conflict6']) {
      assert.match(text, new RegExp(`\\b${key}: '[^']+'`), `${locale} is missing install.${key}`)
    }
  }
  assert.match(zh, /guideMutualDesc: '[^']*TShock 5[^']*TShock 6[^']*卸载[^']*'/)
  assert.match(zh, /uninstallConflict: '卸载冲突版本'/)
})
