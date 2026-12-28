import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { runInNewContext } from 'node:vm'
import test from 'node:test'

const require = createRequire(import.meta.url)
const ts = require('typescript')
const vue = require('vue')
const source = readFileSync(new URL('../../src/shared/composables/useSteamCMDSetup.ts', import.meta.url), 'utf8')
const { outputText } = ts.transpileModule(source, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
})

const setupStatus = (step, fields = {}) => ({
  running: true, step, total: 4, stepName: 'Preparing SteamCMD', done: false,
  success: false, error: '', ...fields,
})
const response = (setup, ready = false) => ({
  success: true,
  data: {
    os: 'linux', installed: ready, ready, deps_installed: true, downloaded_mods: 2,
    path: '/test/steamcmd', setup,
  },
})

function mountSetup(statuses, installResult = { success: true, data: setupStatus(1) }) {
  const timers = new Map()
  const calls = { status: 0, install: 0 }
  const lifecycle = {}
  const exports = {}
  const api = {
    async getSteamCMDStatus() {
      assert.ok(calls.status < statuses.length, 'unexpected status request')
      const result = statuses[calls.status++]
      if (result instanceof Error) throw result
      return result
    },
    async installSteamCMD() {
      calls.install++
      return installResult
    },
  }
  runInNewContext(outputText, {
    exports,
    Error,
    require: id => id === 'vue' ? {
      ...vue,
      onMounted: callback => { lifecycle.mount = callback },
      onUnmounted: callback => { lifecycle.unmount = callback },
    } : api,
    setTimeout(callback, delay) {
      const timer = Symbol()
      timers.set(timer, { callback, delay })
      return timer
    },
    clearTimeout(timer) { timers.delete(timer) },
  })

  return {
    state: exports.useSteamCMDSetup(),
    calls,
    mount: () => lifecycle.mount(),
    unmount: () => lifecycle.unmount(),
    delays: () => [...timers.values()].map(timer => timer.delay),
    async tick() {
      assert.equal(timers.size, 1)
      const [timer, { callback }] = timers.entries().next().value
      timers.delete(timer)
      await callback()
    },
  }
}

test('a dropped poll retains the running step, recovers automatically and keeps polling', async () => {
  const error = new Error('network unavailable')
  const flow = mountSetup([response(setupStatus(2)), error, error, response(setupStatus(3)), error,
    response(setupStatus(4, { running: false, done: true, success: true }), true)])
  await flow.mount()
  await flow.tick()
  assert.equal(flow.state.statusKnown.value, true)
  assert.equal(flow.state.setup.value.step, 2)
  assert.equal(flow.state.steamcmdStatus.value.downloadedMods, 2)
  assert.equal(flow.state.installingSteamCMD.value, true)
  assert.equal(flow.state.statusRetrying.value, true)
  assert.deepEqual(flow.delays(), [1500])

  await flow.tick()
  assert.deepEqual(flow.delays(), [3000])
  await flow.tick()
  assert.equal(flow.state.statusError.value, '')
  assert.equal(flow.state.setup.value.step, 3)
  assert.deepEqual(flow.delays(), [1500])

  await flow.tick()
  assert.deepEqual(flow.delays(), [1500])
  await flow.tick()
  assert.equal(flow.state.steamcmdReady.value, true)
  assert.equal(flow.state.installingSteamCMD.value, false)
  assert.equal(flow.state.statusRetrying.value, false)
  assert.deepEqual(flow.delays(), [])
  assert.equal(flow.calls.install, 0)
  flow.unmount()
})

test('five retries are bounded and manual refresh starts a fresh retry budget', async () => {
  const error = new Error('status unavailable')
  const flow = mountSetup([response(undefined), ...Array(6).fill(error), error, response(undefined)])
  await flow.mount()
  await flow.state.loadSteamCMDStatus()
  for (const delay of [1500, 3000, 6000, 12000, 24000]) {
    assert.deepEqual(flow.delays(), [delay])
    await flow.tick()
  }
  assert.deepEqual(flow.delays(), [])
  assert.equal(flow.state.statusRetrying.value, false)
  assert.ok(flow.state.statusError.value)
  assert.equal(flow.state.statusKnown.value, true)
  assert.equal(flow.state.canStartSteamCMDSetup.value, false)
  await flow.state.startSteamCMDSetup()
  assert.equal(flow.calls.install, 0)

  await flow.state.loadSteamCMDStatus()
  assert.deepEqual(flow.delays(), [1500])
  await flow.tick()
  assert.equal(flow.state.statusError.value, '')
  assert.equal(flow.state.canStartSteamCMDSetup.value, true)
  flow.unmount()
})

test('an install submits once even if the follow-up status initially fails', async () => {
  const flow = mountSetup([response(undefined), new Error('network unavailable'), response(setupStatus(2))])
  await flow.mount()
  await flow.state.startSteamCMDSetup()
  assert.equal(flow.calls.install, 1)
  assert.equal(flow.state.setup.value.step, 1)
  assert.equal(flow.state.installingSteamCMD.value, true)
  await flow.tick()
  assert.equal(flow.state.setup.value.step, 2)
  assert.equal(flow.calls.install, 1)
  flow.unmount()
  assert.deepEqual(flow.delays(), [])
})

test('unmount discards an in-flight status response and refreshes share one active request', async () => {
  let resolveStatus
  const pending = new Promise(resolve => { resolveStatus = resolve })
  const flow = mountSetup([response(setupStatus(1)), pending])
  await flow.mount()
  const status = flow.tick()
  await flow.state.loadSteamCMDStatus()
  assert.equal(flow.calls.status, 2)

  flow.unmount()
  resolveStatus(response(setupStatus(3)))
  await status
  assert.equal(flow.state.setup.value.step, 1)
  assert.deepEqual(flow.delays(), [])
});

// Issue #2 recheck: SteamCMD with a ready marker on a server without the 32-bit
// libraries. The setup button must install them instead of doing nothing.
test('a ready SteamCMD without its 32-bit libraries offers and runs the dependency-only setup', async () => {
  const depsMissing = {
    success: true,
    data: {
      os: 'linux', installed: true, ready: true, launcher_exists: true, deps_installed: false,
      deps_commands: ['sudo apt-get install -y lib32gcc-s1 lib32stdc++6'], setup_action: 'dependencies',
      downloaded_mods: 0, path: '/test/steamcmd',
    },
  }
  const installing = { success: true, data: { ...depsMissing.data, setup: setupStatus(2, { total: 4 }) } }
  const finished = {
    success: true,
    data: {
      ...depsMissing.data, deps_installed: true, deps_commands: undefined, setup_action: 'none',
      setup: setupStatus(4, { total: 4, running: false, done: true, success: true }),
    },
  }
  const flow = mountSetup([depsMissing, installing, finished], { success: true, data: setupStatus(1, { total: 4 }) })
  await flow.mount()
  assert.equal(flow.state.steamcmdStatus.value.installed, true)
  assert.equal(flow.state.steamcmdReady.value, false)
  assert.equal(flow.state.dependenciesOnlySetup.value, true)
  assert.equal(flow.state.canStartSteamCMDSetup.value, true)

  await flow.state.startSteamCMDSetup()
  assert.equal(flow.calls.install, 1)
  assert.equal(flow.state.installingSteamCMD.value, true)
  assert.equal(flow.state.setup.value.total, 4)
  await flow.tick()
  assert.equal(flow.state.steamcmdReady.value, true)
  assert.equal(flow.state.dependenciesOnlySetup.value, false)
  assert.deepEqual(flow.delays(), [])
  flow.unmount()
})

test('the full setup is not labelled as a dependency-only setup', async () => {
  const flow = mountSetup([response(undefined)])
  await flow.mount()
  assert.equal(flow.state.dependenciesOnlySetup.value, false)
  assert.equal(flow.state.canStartSteamCMDSetup.value, true)
  flow.unmount()
})

test('the install page names the dependency-only setup in zh-CN and en-US', () => {
  const view = readFileSync(new URL('../../src/features/system/views/Install.vue', import.meta.url), 'utf8')
  assert.match(view, /t\(dependenciesOnlySetup \? 'install\.installSteamcmdDeps' : 'install\.installSteamcmd'\)/)
  for (const locale of ['zh-CN', 'en-US']) {
    const messages = readFileSync(new URL(`../../src/locales/${locale}.ts`, import.meta.url), 'utf8')
    assert.match(messages, /\n {4}installSteamcmdDeps: '[^']+',/, locale)
  }
})

// While the dependency-only setup ran, the summary said SteamCMD itself was
// being prepared, next to the button that had just promised it would not be.
test('the install page summary of a running dependency-only setup does not mention downloading SteamCMD', () => {
  const view = readFileSync(new URL('../../src/features/system/views/Install.vue', import.meta.url), 'utf8')
  const stateText = view.match(/const workshopStateText = computed\(\(\) => \{([\s\S]*?)\n\}\)/)
  assert.ok(stateText, 'Install.vue has no workshopStateText')
  assert.match(stateText[1],
    /if \(installingSteamCMD\.value\) return t\(dependenciesOnlySetup\.value \? 'install\.steamcmdDepsSetupDesc' : 'install\.steamcmdSetupDesc'\)/)
  const loadLocale = locale => {
    const { outputText: localeOutput } = ts.transpileModule(
      readFileSync(new URL(`../../src/locales/${locale}.ts`, import.meta.url), 'utf8'),
      { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } })
    const exports = {}
    runInNewContext(localeOutput, { exports })
    return exports.default.install
  }
  const zh = loadLocale('zh-CN')
  const en = loadLocale('en-US')
  assert.match(zh.steamcmdDepsSetupDesc, /32 位运行库/)
  assert.match(zh.steamcmdDepsSetupDesc, /不会重新下载 SteamCMD/)
  assert.match(en.steamcmdDepsSetupDesc, /32-bit libraries/)
  assert.match(en.steamcmdDepsSetupDesc, /not downloaded again/)

  // v1.5.7: a package source unrelated to the 32-bit libraries that cannot be
  // refreshed (a broken third-party repository) no longer stops either setup;
  // the panel log names it.
  for (const key of ['steamcmdSetupDesc', 'steamcmdDepsSetupDesc']) {
    assert.match(zh[key], /无关的软件源无法更新/, key)
    assert.match(zh[key], /面板日志/, key)
    assert.match(en[key], /unrelated to/, key)
    assert.match(en[key], /panel log/, key)
  }
})

// The Workshop page offers the same setup button when SteamCMD blocks it; in
// the dependency-only state it must not promise to set SteamCMD up again.
test('the workshop page names the dependency-only setup like the install page', () => {
  const view = readFileSync(new URL('../../src/features/mods/views/Workshop.vue', import.meta.url), 'utf8')
  assert.match(view, /\bdependenciesOnlySetup\b[^}]*\}\s*=\s*useSteamCMDSetup\(\)/)
  const setupButton = view.match(/<Button[^>]*@click="startSteamCMDSetup"[^>]*>([\s\S]*?)<\/Button>/)
  assert.ok(setupButton, 'Workshop.vue has no SteamCMD setup button')
  assert.match(setupButton[1], /t\(dependenciesOnlySetup \? 'install\.installSteamcmdDeps' : 'install\.installSteamcmd'\)/)
})

// v1.5.6 QA: with only the 32-bit libraries missing, the blocked Workshop page
// still said tModLoader or the prerequisites were not installed.
test('the blocked workshop page explains a dependency-only setup in zh-CN and en-US', () => {
  const view = readFileSync(new URL('../../src/features/mods/views/Workshop.vue', import.meta.url), 'utf8')
  const blocked = view.slice(view.indexOf('<div v-if="workshopBlocked" class="surface-panel'))
  const description = blocked.match(/<h2[^>]*>\{\{ t\('workshop\.workshopUnavailable'\) \}\}<\/h2>\s*<p[^>]*>\{\{ (.*?) \}\}<\/p>/)
  assert.ok(description, 'Workshop.vue has no blocked description')
  const shown = dependenciesOnly => runInNewContext(description[1], { dependenciesOnlySetup: dependenciesOnly, t: key => key })
  assert.equal(shown(true), 'workshop.workshopDepsOnlyDesc')
  assert.equal(shown(false), 'workshop.workshopUnavailableDesc')

  const loadLocale = locale => {
    const { outputText: localeOutput } = ts.transpileModule(
      readFileSync(new URL(`../../src/locales/${locale}.ts`, import.meta.url), 'utf8'),
      { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } })
    const exports = {}
    runInNewContext(localeOutput, { exports })
    return exports.default.workshop
  }
  const zh = loadLocale('zh-CN')
  const en = loadLocale('en-US')
  assert.match(zh.workshopDepsOnlyDesc, /SteamCMD 已安装/)
  assert.match(zh.workshopDepsOnlyDesc, /32 位运行库/)
  assert.match(zh.workshopDepsOnlyDesc, /不会重新下载 SteamCMD/)
  assert.doesNotMatch(zh.workshopDepsOnlyDesc, /tModLoader/)
  assert.match(en.workshopDepsOnlyDesc, /SteamCMD is installed/)
  assert.match(en.workshopDepsOnlyDesc, /32-bit libraries/)
  assert.match(en.workshopDepsOnlyDesc, /not downloaded again/)
  assert.doesNotMatch(en.workshopDepsOnlyDesc, /tModLoader/)
})
