import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { createContext, runInContext } from 'node:vm'
import test from 'node:test'

// Issue #2 P2-10: a verified TShock whose .NET runtime is missing is not
// "installed", yet it blocks the other TShock card. The card it belongs to must
// offer an uninstall entry and explain the state.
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

function loadViewLogic(start, end, globals) {
  const { outputText } = ts.transpileModule(between(start, end), { compilerOptions: { target: ts.ScriptTarget.ES2022 } })
  const context = createContext(globals)
  runInContext(outputText, context)
  return expression => runInContext(expression, context)
}

const runtimeMissingMessage = '检测到 TShock 5（版本 5.2.4，通过官方程序包 ServerPlugins/TShockAPI.deps.json），但缺少 .NET 6.0 Runtime，安装尚未完成。'
const conflictMessage = '当前检测到 TShock 5，此卡片对应 TShock 6；两个版本共享同一目录，只能安装一个，请先在 TShock 5 卡片上卸载。'
const dataKeptMessage = '检测到保留的 TShock 数据（配置、数据库、地图或插件），没有 TShock 程序文件；安装 TShock 5 或 6 时会继续使用这些数据。'

function cards(tshock5, tshock6) {
  const base = { installed: false, version: '-', size: '-', path: '' }
  return { value: { vanilla: { ...base }, tmodloader: { ...base }, tshock5: { ...base, ...tshock5 }, tshock6: { ...base, ...tshock6 } } }
}

function loadLeftoverLogic(gameInfo) {
  return loadViewLogic('const TSHOCK_LEFTOVER_STATES', 'const getCardNote = ', { gameInfo, t: key => key })
}

test('a runtime-missing TShock offers uninstall only on its own card', () => {
  const evaluate = loadLeftoverLogic(cards(
    { installationState: 'runtime-missing', detectedVersion: '5', detectionMessage: runtimeMissingMessage },
    { installationState: 'conflict', detectedVersion: '5', detectionMessage: conflictMessage }
  ))
  assert.equal(evaluate("getTShockLeftoverUninstallType('tshock5')"), 'tshock5')
  assert.equal(evaluate("getTShockLeftoverUninstallType('tshock6')"), '')
  assert.equal(evaluate("getTShockLeftoverUninstallType('vanilla')"), '')
  assert.equal(evaluate("getUninstallName({ key: 'tshock5', title: 'TShock 5' })"), 'TShock 5')
})

test('leftovers of unknown version use the generic TShock uninstall on both cards', () => {
  const evaluate = loadLeftoverLogic(cards(
    { installationState: 'unverified', detectedVersion: 'unknown' },
    { installationState: 'incomplete', detectedVersion: 'unknown' }
  ))
  assert.equal(evaluate("getTShockLeftoverUninstallType('tshock5')"), 'tshock')
  assert.equal(evaluate("getTShockLeftoverUninstallType('tshock6')"), 'tshock')
  assert.equal(evaluate("getUninstallName({ key: 'tshock6', title: 'TShock 6' })"), 'install.tshockLeftoverName')
})

// Issue #2 P2-10 review: after the recommended keep-data uninstall the TShock
// directory holds only the user's data, and on a fresh panel only the folders
// the panel creates at startup. Neither may be offered for removal.
test('kept data and the panel folders are not leftovers on either card', () => {
  const dataKept = loadLeftoverLogic(cards(
    { installationState: 'data-kept', detectedVersion: 'unknown', detectionMessage: dataKeptMessage },
    { installationState: 'data-kept', detectedVersion: 'unknown', detectionMessage: dataKeptMessage }
  ))
  for (const type of ['tshock5', 'tshock6']) {
    assert.equal(dataKept(`getTShockLeftoverUninstallType('${type}')`), '')
    assert.equal(dataKept(`isTShockLeftover('${type}')`), false)
    assert.equal(dataKept(`isTShockDataKept('${type}')`), true)
  }

  const fresh = loadLeftoverLogic(cards(
    { installationState: 'not-installed', detectedVersion: 'unknown', detectionMessage: '未检测到 TShock 安装：目录中没有 TShock 程序文件' },
    { installationState: 'not-installed', detectedVersion: 'unknown', detectionMessage: '未检测到 TShock 安装：目录中没有 TShock 程序文件' }
  ))
  for (const type of ['tshock5', 'tshock6']) {
    assert.equal(fresh(`getTShockLeftoverUninstallType('${type}')`), '')
    assert.equal(fresh(`isTShockLeftover('${type}')`), false)
    assert.equal(fresh(`isTShockDataKept('${type}')`), false)
  }
})

test('card notes: leftovers warn, kept data is explained neutrally, a fresh panel shows the install hint', () => {
  const gameInfo = cards(
    { installationState: 'runtime-missing', detectedVersion: '5', detectionMessage: runtimeMissingMessage },
    { installationState: 'conflict', detectedVersion: '5', detectionMessage: conflictMessage }
  )
  const evaluate = loadViewLogic('const TSHOCK_LEFTOVER_STATES', 'const isInstallDisabled = ', {
    gameInfo,
    t: key => key,
    getConflictText: type => gameInfo.value[type].installationState === 'conflict' ? gameInfo.value[type].detectionMessage : '',
    installing: { value: {} },
    updating: { value: {} },
    repairing: { value: {} },
    progress: { value: {} },
    hasRuntimeRepairIssue: () => false,
    isActionLocked: () => false,
    vanillaCatalogNote: { value: '' }
  })
  const amber = 'bg-amber-500/10 text-amber-600 dark:text-amber-500'
  const neutral = 'bg-muted/50 text-muted-foreground'
  const note = type => evaluate(`getCardNote({ key: '${type}', info: gameInfo.value.${type}, installHint: 'hint' })`)

  assert.equal(note('tshock5'), runtimeMissingMessage)
  assert.equal(evaluate("getCardNoteClass('tshock5')"), amber)

  gameInfo.value.tshock5 = { ...gameInfo.value.tshock5, installationState: 'data-kept', detectedVersion: 'unknown', detectionMessage: dataKeptMessage }
  gameInfo.value.tshock6 = { ...gameInfo.value.tshock6, installationState: 'data-kept', detectedVersion: 'unknown', detectionMessage: dataKeptMessage }
  for (const type of ['tshock5', 'tshock6']) {
    assert.equal(note(type), dataKeptMessage)
    assert.equal(evaluate(`getCardNoteClass('${type}')`), neutral)
  }

  gameInfo.value.tshock5 = { ...gameInfo.value.tshock5, installationState: 'not-installed', detectionMessage: '未检测到 TShock 安装：目录中没有 TShock 程序文件' }
  assert.equal(note('tshock5'), 'hint')
  assert.equal(evaluate("getCardNoteClass('tshock5')"), neutral)
})

// The backend sends the same "reinstall or uninstall the leftovers" message to
// both cards, but only the card of the detected major has the uninstall entry.
test('the other-major card points to the card that can uninstall the leftovers', () => {
  const incompleteMessage = '检测到 TShock 目录残留，但缺少或无效的核心文件：TShock.Server.dll。请重新安装或卸载残留目录。'
  const gameInfo = cards(
    { installationState: 'incomplete', detectedVersion: '5', detectionMessage: incompleteMessage },
    { installationState: 'incomplete', detectedVersion: '5', detectionMessage: incompleteMessage }
  )
  const evaluate = loadViewLogic('const TSHOCK_LEFTOVER_STATES', 'const isInstallDisabled = ', {
    gameInfo,
    t: (key, named) => named ? `${key}|${JSON.stringify(named)}` : key,
    getConflictText: () => '',
    installing: { value: {} },
    updating: { value: {} },
    repairing: { value: {} },
    progress: { value: {} },
    hasRuntimeRepairIssue: () => false,
    isActionLocked: () => false,
    vanillaCatalogNote: { value: '' }
  })
  const note = (type, title) => evaluate(`getCardNote({ key: '${type}', title: '${title}', info: gameInfo.value.${type}, installHint: 'hint' })`)
  assert.equal(note('tshock5', 'TShock 5'), incompleteMessage, 'the owning card keeps the backend message next to its uninstall button')
  assert.equal(note('tshock6', 'TShock 6'), 'install.tshockOtherMajorLeftover|{"version":"5","name":"TShock 6"}')
  assert.equal(evaluate("getCardNoteClass('tshock6')"), 'bg-amber-500/10 text-amber-600 dark:text-amber-500')

  // Leftovers of unknown version have the generic uninstall on both cards.
  gameInfo.value.tshock6 = { ...gameInfo.value.tshock6, detectedVersion: 'unknown' }
  assert.equal(note('tshock6', 'TShock 6'), incompleteMessage)

  for (const [locale, text] of [['zh-CN', zh], ['en-US', en]]) {
    const line = text.split('\n').find(entry => entry.trim().startsWith('tshockOtherMajorLeftover:'))
    assert.ok(line, `${locale} install.tshockOtherMajorLeftover is missing`)
    assert.match(line, /\{version\}[\s\S]*\{version\}[\s\S]*\{name\}/, `${locale} names the owning card and this card`)
  }
})

test('installed, absent or other-major leftovers add no extra entry', () => {
  const evaluate = loadLeftoverLogic(cards(
    { installed: true, installationState: 'installed', detectedVersion: '5' },
    { installationState: 'not-installed', detectedVersion: 'unknown' }
  ))
  assert.equal(evaluate("getTShockLeftoverUninstallType('tshock5')"), '')
  assert.equal(evaluate("getTShockLeftoverUninstallType('tshock6')"), '')

  // TShock 5 residue seen from the TShock 6 card: installing 6 replaces it,
  // removing it belongs to the TShock 5 card.
  const partial = loadLeftoverLogic(cards(
    { installationState: 'incomplete', detectedVersion: '5' },
    { installationState: 'incomplete', detectedVersion: '5' }
  ))
  assert.equal(partial("getTShockLeftoverUninstallType('tshock5')"), 'tshock5')
  assert.equal(partial("getTShockLeftoverUninstallType('tshock6')"), '')
})

test('the not-installed actions render the leftover uninstall button', () => {
  const actions = between('<div class="action-group', '<template v-else>')
  assert.match(actions, /<template v-if="!game\.info\.installed">/)
  const button = actions.slice(actions.indexOf('v-if="getTShockLeftoverUninstallType(game.key)"'))
  assert.ok(button.length < actions.length, 'missing leftover uninstall button')
  assert.match(button, /@click="handleUninstall\(game\.key, getUninstallName\(game\)\)"/)
  assert.match(button, /t\('install\.uninstallGame', \{ name: getUninstallName\(game\) \}\)/)
})

test('confirming the dialog sends the uninstall type the files belong to', async () => {
  const requests = []
  const gameInfo = cards(
    { installationState: 'runtime-missing', detectedVersion: '5', detectionMessage: runtimeMissingMessage },
    { installationState: 'unverified', detectedVersion: 'unknown' }
  )
  const leftovers = loadLeftoverLogic(gameInfo)
  const uninstallTShockDialog = { visible: false, type: 'vanilla', requestType: '', gameName: '', mode: 'full' }
  const evaluate = loadViewLogic('const handleUninstall = ', 'const handlePluginModeAfterInstall = ', {
    gameInfo,
    uninstallTShockDialog,
    uninstallSimpleDialog: {},
    uninstalling: { value: {} },
    getTShockLeftoverUninstallType: type => leftovers(`getTShockLeftoverUninstallType('${type}')`),
    uninstallGame: async (...args) => { requests.push(args); return { success: true } },
    loadGameInfo: () => {},
    message: { success() {}, error(text) { throw new Error(text) } },
    t: key => key
  })

  // Leftovers may sit beside the user's data: their dialog starts on keep-data.
  evaluate("handleUninstall('tshock5', 'TShock 5')")
  assert.equal(uninstallTShockDialog.visible, true)
  assert.equal(uninstallTShockDialog.mode, 'keep-data')
  await evaluate('confirmUninstallTShock()')

  evaluate("handleUninstall('tshock6', 'install.tshockLeftoverName')")
  assert.equal(uninstallTShockDialog.gameName, 'install.tshockLeftoverName')
  assert.equal(uninstallTShockDialog.mode, 'keep-data')
  uninstallTShockDialog.mode = 'full'
  await evaluate('confirmUninstallTShock()')

  gameInfo.value.tshock6 = { ...gameInfo.value.tshock6, installed: true, installationState: 'installed', detectedVersion: '6' }
  evaluate("handleUninstall('tshock6', 'TShock 6')")
  assert.equal(uninstallTShockDialog.mode, 'full')
  await evaluate('confirmUninstallTShock()')

  assert.deepEqual(requests, [['tshock5', 'keep-data'], ['tshock', 'full'], ['tshock6', 'full']])
})

test('the card explains a leftover state with the detection message', () => {
  const evaluate = loadViewLogic('const getCardNote = ', 'const getCardNoteClass = ', {
    getConflictText: () => '',
    installing: { value: {} },
    updating: { value: {} },
    repairing: { value: {} },
    hasRuntimeRepairIssue: () => false,
    isActionLocked: () => false,
    isTShockLeftover: type => type === 'tshock5',
    isTShockDataKept: () => false,
    // The leftover belongs to this card (it has the uninstall entry).
    getTShockLeftoverUninstallType: type => type === 'tshock5' ? 'tshock5' : '',
    t: key => key,
    vanillaCatalogNote: { value: '' }
  })
  const getCardNote = evaluate('getCardNote')
  const info = { installed: false, installationState: 'runtime-missing', detectionMessage: runtimeMissingMessage }
  assert.equal(getCardNote({ key: 'tshock5', info, installHint: 'hint' }), runtimeMissingMessage)
  assert.equal(getCardNote({ key: 'tshock6', info: { installed: false }, installHint: 'hint' }), 'hint')
})

test('the leftover label exists in both locales', () => {
  assert.ok(/tshockLeftoverName: 'TShock 残留目录'/.test(zh), 'zh-CN is missing install.tshockLeftoverName')
  assert.ok(/tshockLeftoverName: '[^']+'/.test(en), 'en-US is missing install.tshockLeftoverName')
})
