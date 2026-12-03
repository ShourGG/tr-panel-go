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
