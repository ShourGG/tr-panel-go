import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { createContext, runInContext } from 'node:vm'
import test from 'node:test'

const require = createRequire(import.meta.url)
const ts = require('typescript')
const view = new URL('../../src/features/system/views/Install.vue', import.meta.url)
const source = readFileSync(process.env.TRQA_INSTALL_VIEW || view, 'utf8')
const selectionState = source.match(/^const (?:vanillaVersionOverride|selectedVanillaVersionCode) = ref\([^\r\n]+\)$/m)[0]
const selectionLogic = source.slice(source.indexOf('const vanillaVersionOptions'), source.indexOf('const selectedTModLoaderVersionLabel'))
const { outputText } = ts.transpileModule(selectionState + '\n' + selectionLogic, {
  compilerOptions: { target: ts.ScriptTarget.ES2022 }
})

function setupSelection() {
  const vanilla = {}
  const context = createContext({
    gameInfo: { value: { vanilla, tmodloader: {} } },
    ref: value => ({ value }),
    computed: options => typeof options === 'function' ? { get value() { return options() } } : {
      get value() { return options.get() },
      set value(value) { options.set(value) }
    },
    t: key => key,
  })
  runInContext(outputText, context)
  const current = runInContext('selectedVanillaVersionCode', context)
  const setCatalog = (version, code) => {
    vanilla.availableVersions = [{ version, code, recommended: true }, { version: '1.4.5.6', code: '1456' }]
    vanilla.recommendedVersionCode = code
  }
  return { current, setCatalog }
}

test('new Vanilla installs follow the API recommendation on load and refresh', () => {
  const { current, setCatalog } = setupSelection()
  assert.equal(current.value, '')
  setCatalog('1.4.6.2', '1462')
  assert.equal(current.value, '1462')
  setCatalog('1.4.6.3', '1463')
  assert.equal(current.value, '1463')
})

test('refreshing the Vanilla catalog preserves an explicitly selected old version', () => {
  const { current, setCatalog } = setupSelection()
  setCatalog('1.4.6.2', '1462')
  current.value = '1456'
  setCatalog('1.4.6.3', '1463')
  assert.equal(current.value, '1456')
})

function loadViewLogic(start, end, globals) {
  const { outputText } = ts.transpileModule(source.slice(source.indexOf(start), source.indexOf(end)), {
    compilerOptions: { target: ts.ScriptTarget.ES2022 }
  })
  const context = createContext(globals)
  runInContext(outputText, context)
  return expression => runInContext(expression, context)
}

test('the Vanilla update request uses the version displayed when opening the dialog', async () => {
  const requests = []
  const info = { installedVersion: '1.4.6.1', latestVersion: '1.4.6.2', recommendedVersionCode: '1462' }
  const updateDialog = {}
  const evaluate = loadViewLogic('const handleUpdate = ', 'const handleUninstall = ', {
    info,
    updateDialog,
    t: key => key,
    setTaskDisplayState: () => {},
    message: { success() {} },
    updateGame: async (...args) => { requests.push(args); return { success: true } }
  })
  evaluate("handleUpdate('vanilla', 'Terraria', info)")
  assert.equal(updateDialog.nextVersion, '1.4.6.2')
  info.latestVersion = '1.4.6.3'
  info.recommendedVersionCode = '1463'
  await evaluate('confirmUpdate()')
  assert.deepEqual(requests, [['vanilla', true, '1462']])
})

test('an installed Vanilla server with no recognized version is not shown as up to date', () => {
  const evaluate = loadViewLogic('const getCardNote = ', 'const getCardNoteClass = ', {
    getConflictText: () => '',
    installing: { value: {} },
    updating: { value: {} },
    repairing: { value: {} },
    hasRuntimeRepairIssue: () => false,
    isActionLocked: () => false,
    isTShockLeftover: () => false,
    isTShockDataKept: () => false,
    t: key => key,
    vanillaCatalogNote: { value: '' }
  })
  const getCardNote = evaluate('getCardNote')
  for (const installedVersion of [undefined, 'unknown']) {
    assert.equal(getCardNote({ key: 'vanilla', info: { installed: true, installedVersion } }), 'install.vanillaInstalledVersionUnknown')
  }
  assert.equal(getCardNote({ key: 'vanilla', info: { installed: true, installedVersion: '1.4.6.2' } }), 'install.upToDate')
})
