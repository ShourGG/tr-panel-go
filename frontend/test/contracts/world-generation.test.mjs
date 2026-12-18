import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { createContext, runInContext, runInNewContext } from 'node:vm'
import test from 'node:test'

const require = createRequire(import.meta.url)
const ts = require('typescript')
const vue = require('vue')
const { createI18n } = require('vue-i18n')

const read = path => readFileSync(new URL(`../../src/${path}`, import.meta.url), 'utf8')
const transpile = (source, compilerOptions = { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 }) =>
  ts.transpileModule(source, { compilerOptions }).outputText
const between = (source, start, end) => {
  const from = source.indexOf(start)
  const to = source.indexOf(end, from)
  assert.ok(from >= 0 && to > from, `cannot slice ${start} .. ${end}`)
  return source.slice(from, to)
}
// Values created inside a vm have foreign prototypes; compare their JSON shape.
const plain = value => JSON.parse(JSON.stringify(value))
const t = (key, named) => named ? `${key}|${JSON.stringify(named)}` : key

const POLL_MS = 2000
const task = (fields = {}) => ({
  id: 'wg-1', name: 'Shared', filename: 'shared.wld', serverType: 'vanilla', size: 2,
  status: 'generating', startedAt: '2026-12-18T00:00:00Z', ...fields,
})
const apiError = (message, status, code) => Object.assign(new Error(message), { status, code })

// Loads useSharedWorldGeneration with a scripted backend and manual timers.
function loadComposable(script) {
  const timers = new Map()
  const calls = { create: [], status: [] }
  const lifecycle = {}
  const exports = {}
  const backend = {
    async createWorld(request) {
      calls.create.push(request)
      const result = script.create(request)
      if (result instanceof Error) throw result
      return result
    },
    async getWorldGenerationTask(id) {
      calls.status.push(id)
      assert.ok(script.statuses.length > 0, 'unexpected status request')
      const result = script.statuses.shift()
      if (result instanceof Error) throw result
      return result
    },
  }
  runInNewContext(transpile(read('features/rooms/composables/useSharedWorldGeneration.ts')), {
    exports,
    require: id => {
      if (id === 'vue') return { ...vue, onUnmounted: callback => { lifecycle.unmount = callback } }
      if (id === '@/api/world') return backend
      throw new Error(`unexpected require ${id}`)
    },
    setTimeout(callback, delay) {
      const timer = Symbol('timer')
      timers.set(timer, { callback, delay })
      return timer
    },
    clearTimeout(timer) { timers.delete(timer) },
  })
  return {
    exports,
    calls,
    unmount: () => lifecycle.unmount(),
    delays: () => [...timers.values()].map(timer => timer.delay),
    async tick() {
      assert.equal(timers.size, 1, 'exactly one pending poll')
      const [timer, { callback }] = timers.entries().next().value
      timers.delete(timer)
      await callback()
    },
  }
}

function mountComposable(script) {
  const ready = []
  const failed = []
  const harness = loadComposable(script)
  const state = harness.exports.useSharedWorldGeneration(
    async finished => { ready.push(finished) },
    reason => { failed.push(reason) },
  )
  return { ...harness, state, ready, failed }
}

test('the world is handed to onReady only after the task reports ready', async () => {
  const flow = mountComposable({
    create: () => ({ success: true, data: task() }),
    statuses: [
      { success: true, data: task({ progress: '正在生成世界版图: 40%' }) },
      { success: true, data: task({ status: 'ready', progress: 'Server started', finishedAt: '2026-12-18T00:02:00Z' }) },
    ],
  })
  const started = await flow.state.startWorldGeneration({ name: 'Shared', filename: 'shared', size: 2, serverType: 'tshock' })
  assert.equal(started, true)
  assert.deepEqual(flow.calls.create, [{ name: 'Shared', filename: 'shared', size: 2, serverType: 'tshock' }])
  assert.equal(flow.state.worldGenerating.value, true)
  assert.equal(flow.state.worldGenerationTask.value.status, 'generating')
  assert.deepEqual(flow.ready, [])
  assert.deepEqual(flow.delays(), [POLL_MS])

  await flow.tick()
  assert.equal(flow.state.worldGenerating.value, true)
  assert.equal(flow.state.worldGenerationTask.value.progress, '正在生成世界版图: 40%')
  assert.deepEqual(flow.ready, [])

  await flow.tick()
  assert.equal(flow.ready.length, 1)
  assert.equal(flow.ready[0].filename, 'shared.wld')
  assert.equal(flow.state.worldGenerating.value, false)
  assert.equal(flow.state.worldGenerationError.value, '')
  assert.deepEqual(flow.failed, [])
  assert.deepEqual(flow.delays(), [], 'polling stops once the task is ready')
  assert.deepEqual(flow.calls.status, ['wg-1', 'wg-1'])
})

test('a failed task stops waiting, keeps the world unselectable and exposes the reason', async () => {
  const flow = mountComposable({
    create: () => ({ success: true, data: task() }),
    statuses: [{ success: true, data: task({ status: 'failed', error: '世界生成超时（超过 20 分钟仍未完成），已结束生成进程' }) }],
  })
  await flow.state.startWorldGeneration({ name: 'Shared', filename: 'shared', size: 2 })
  await flow.tick()
  assert.deepEqual(flow.ready, [])
  assert.equal(flow.state.worldGenerating.value, false)
  assert.equal(flow.state.worldGenerationTask.value.status, 'failed')
  assert.match(flow.state.worldGenerationError.value, /超时/)
  assert.deepEqual(flow.failed, ['世界生成超时（超过 20 分钟仍未完成），已结束生成进程'], 'the caller is told why')
  assert.deepEqual(flow.delays(), [])

  // A finished task can be cleared for the next attempt.
  flow.state.resetWorldGeneration()
  assert.equal(flow.state.worldGenerationTask.value, null)
  assert.equal(flow.state.worldGenerationError.value, '')
})

test('transient status failures are retried; a forgotten task (404) ends the wait', async () => {
  const flaky = mountComposable({
    create: () => ({ success: true, data: task() }),
    statuses: [apiError('Network Error', 0, 'ERR_NETWORK'), apiError('bad gateway', 502),
      { success: true, data: task({ status: 'ready' }) }],
  })
  await flaky.state.startWorldGeneration({ name: 'Shared', filename: 'shared', size: 2 })
  await flaky.tick()
  await flaky.tick()
  assert.equal(flaky.state.worldGenerating.value, true, 'still waiting after transient failures')
  assert.deepEqual(flaky.failed, [], 'a retried poll is not a failure')
  await flaky.tick()
  assert.equal(flaky.ready.length, 1)

  const exhausted = mountComposable({
    create: () => ({ success: true, data: task() }),
    statuses: Array.from({ length: 6 }, () => apiError('Network Error', 0, 'ERR_NETWORK')),
  })
  await exhausted.state.startWorldGeneration({ name: 'Shared', filename: 'shared', size: 2 })
  for (let attempt = 0; attempt < 6; attempt++) await exhausted.tick()
  assert.equal(exhausted.state.worldGenerating.value, false)
  assert.equal(exhausted.state.worldGenerationError.value, 'Network Error')
  assert.deepEqual(exhausted.failed, ['Network Error'])
  assert.deepEqual(exhausted.ready, [])
  assert.deepEqual(exhausted.delays(), [])

  const forgotten = mountComposable({
    create: () => ({ success: true, data: task() }),
    statuses: [apiError('世界生成任务不存在或已过期', 404, 'WORLD_GENERATION_TASK_NOT_FOUND')],
  })
  await forgotten.state.startWorldGeneration({ name: 'Shared', filename: 'shared', size: 2 })
  await forgotten.tick()
  assert.equal(forgotten.state.worldGenerating.value, false)
  assert.equal(forgotten.state.worldGenerationTask.value.status, 'failed')
  assert.match(forgotten.state.worldGenerationError.value, /不存在/)
  assert.deepEqual(forgotten.failed, ['世界生成任务不存在或已过期'])
  assert.deepEqual(forgotten.delays(), [])
})

test('a rejected start shows the backend reason and a running task blocks a second start', async () => {
  const rejected = mountComposable({
    create: () => apiError('世界 shared.wld 正在生成中，请等待生成完成', 409, 'WORLD_GENERATION_IN_PROGRESS'),
    statuses: [],
  })
  assert.equal(await rejected.state.startWorldGeneration({ name: 'Shared', filename: 'shared', size: 2 }), false)
  assert.equal(rejected.state.worldGenerating.value, false)
  assert.equal(rejected.state.worldGenerationTask.value, null)
  assert.match(rejected.state.worldGenerationError.value, /正在生成中/)
  assert.deepEqual(rejected.failed, ['世界 shared.wld 正在生成中，请等待生成完成'])

  const running = mountComposable({ create: () => ({ success: true, data: task() }), statuses: [] })
  await running.state.startWorldGeneration({ name: 'Shared', filename: 'shared', size: 2 })
  assert.equal(await running.state.startWorldGeneration({ name: 'Other', filename: 'other', size: 1 }), false)
  assert.equal(running.calls.create.length, 1)
  running.state.resetWorldGeneration()
  assert.equal(running.state.worldGenerationTask.value.status, 'generating', 'a running task is never cleared')

  // Leaving the page stops polling.
  running.unmount()
  assert.deepEqual(running.delays(), [])
})

test('world API calls use the task endpoints and report errors inline', async () => {
  const calls = []
  const exports = {}
  runInNewContext(transpile(read('api/world.ts')), {
    exports,
    require(id) {
      assert.equal(id, './client')
      const record = method => async (...args) => { calls.push([method, ...args]); return { success: true } }
      return { __esModule: true, default: { get: record('get'), post: record('post'), delete: record('delete') } }
    },
  })
  await exports.createWorld({ name: 'Shared', filename: 'shared', size: 2, serverType: 'tshock' })
  await exports.getWorldGenerationTask('wg-1/../x')
  assert.deepEqual(plain(calls), [
    ['post', '/worlds', { name: 'Shared', filename: 'shared', size: 2, serverType: 'tshock' }, { suppressErrorToast: true }],
    ['get', '/worlds/tasks/wg-1%2F..%2Fx', { suppressErrorToast: true }],
  ])
})

const roomList = read('features/rooms/views/RoomList.vue')

// Runs the shared-world handlers from RoomList.vue against the real composable
// and a backend that lists the world only once the task is ready.
function mountRoomListWorldGeneration({ editMode = false, create = () => ({ success: true, data: task({ serverType: 'tshock' }) }) } = {}) {
  const backend = { worlds: [], statuses: [] }
  const harness = loadComposable({ create, statuses: backend.statuses })
  const toasts = []
  const ref = value => vue.ref(value)
  const context = createContext({
    t,
    computed: vue.computed,
    message: {
      success: text => toasts.push(['success', text]),
      warning: text => toasts.push(['warning', text]),
      error: text => toasts.push(['error', text]),
    },
    useSharedWorldGeneration: harness.exports.useSharedWorldGeneration,
    createModalVisible: ref(true),
    isEditMode: ref(editMode),
    worldCreateModalVisible: ref(false),
    availableWorlds: ref([]),
    formData: ref({ serverType: 'tshock', worldMode: 'existing', worldFile: editMode ? 'room.wld' : '' }),
    worldCreateForm: ref({ name: '', filename: '', size: 2, seed: '' }),
  })
  runInContext('var loadAvailableWorlds = async () => { availableWorlds.value = worldList() }', context)
  context.worldList = () => backend.worlds.map(name => ({ name, source: '共享世界' }))
  const script = between(roomList, '// The generated world becomes selectable', 'const handleDelete')
  runInContext(transpile(script, { target: ts.ScriptTarget.ES2022 }), context)
  const evaluate = expression => runInContext(expression, context)
  return { harness, backend, toasts, evaluate }
}

test('RoomList selects a shared world only after its generation task is ready', async () => {
  const { harness, backend, toasts, evaluate } = mountRoomListWorldGeneration()
  evaluate('showWorldCreateModal()')
  evaluate("worldCreateForm.value = { name: ' Shared ', filename: ' shared ', size: 3, seed: ' 42 ' }")
  await evaluate('handleCreateSharedWorld()')
  assert.deepEqual(plain(harness.calls.create), [{ name: 'Shared', filename: 'shared', size: 3, seed: '42', serverType: 'tshock' }])

  // Waiting state: dialog open, nothing selected, a second submit is ignored.
  assert.equal(evaluate('worldGenerating.value'), true)
  assert.equal(evaluate('worldCreateModalVisible.value'), true)
  assert.equal(evaluate('formData.value.worldFile'), '')
  await evaluate('handleCreateSharedWorld()')
  assert.equal(harness.calls.create.length, 1)

  // Closing and reopening the dialog keeps showing the running task.
  evaluate('worldCreateModalVisible.value = false')
  evaluate('showWorldCreateModal()')
  assert.equal(evaluate('worldGenerationTask.value.status'), 'generating')
  assert.equal(evaluate('worldCreateForm.value.filename'), ' shared ')

  backend.statuses.push({ success: true, data: task({ progress: '正在生成洞穴: 70%' }) })
  await harness.tick()
  assert.equal(evaluate('formData.value.worldFile'), '')

  backend.worlds.push('shared.wld')
  backend.statuses.push({ success: true, data: task({ status: 'ready' }) })
  await harness.tick()
  assert.equal(evaluate('formData.value.worldFile'), 'shared.wld')
  assert.equal(evaluate('availableWorlds.value.length'), 1)
  assert.equal(evaluate('worldCreateModalVisible.value'), false)
  assert.equal(evaluate('worldGenerating.value'), false)
  assert.deepEqual(toasts, [['success', 'rooms.worldGenerationReady|{"name":"shared.wld"}']])
})

test('RoomList shows the failure inline and never selects the world', async () => {
  const { harness, backend, toasts, evaluate } = mountRoomListWorldGeneration()
  evaluate('showWorldCreateModal()')
  evaluate("worldCreateForm.value = { name: 'Shared', filename: 'shared', size: 2, seed: '' }")
  await evaluate('handleCreateSharedWorld()')
  backend.statuses.push({ success: true, data: task({ status: 'failed', error: '' }) })
  await harness.tick()
  assert.equal(evaluate('formData.value.worldFile'), '')
  assert.equal(evaluate('worldCreateModalVisible.value'), true)
  assert.equal(evaluate('worldGenerationErrorText.value'), 'rooms.worldGenerationFailed')
  assert.deepEqual(toasts, [], 'a failure seen inline is not toasted as well')

  // Reopening after a failure that was already shown starts from a clean form.
  evaluate('worldCreateModalVisible.value = false')
  evaluate('showWorldCreateModal()')
  assert.equal(evaluate('worldGenerationErrorText.value'), '')
  assert.equal(evaluate('worldCreateForm.value.name'), '')
})

test('RoomList reports a failure that arrives after the world dialog was closed', async () => {
  const { harness, backend, toasts, evaluate } = mountRoomListWorldGeneration()
  evaluate('showWorldCreateModal()')
  evaluate("worldCreateForm.value = { name: 'Shared', filename: 'shared', size: 3, seed: '42' }")
  await evaluate('handleCreateSharedWorld()')
  // The dialog says closing it does not stop the generation, so the user closes it.
  evaluate('worldCreateModalVisible.value = false')
  backend.statuses.push({ success: true, data: task({ progress: '正在生成洞穴: 70%' }) })
  await harness.tick()
  assert.deepEqual(toasts, [])

  const reason = '世界生成超时（超过 20 分钟仍未完成），已结束生成进程'
  backend.statuses.push({ success: true, data: task({ status: 'failed', error: reason }) })
  await harness.tick()
  assert.deepEqual(toasts, [['error', reason]], 'the failure is announced although the dialog is closed')
  assert.equal(evaluate('worldGenerating.value'), false)
  assert.equal(evaluate('formData.value.worldFile'), '')

  // Reopening shows the failed attempt and its reason instead of an empty form.
  evaluate('showWorldCreateModal()')
  assert.equal(evaluate('worldCreateModalVisible.value'), true)
  assert.equal(evaluate('worldGenerationTask.value.status'), 'failed')
  assert.equal(evaluate('worldGenerationErrorText.value'), reason)
  assert.deepEqual(plain(evaluate('worldCreateForm.value')), { name: 'Shared', filename: 'shared', size: 3, seed: '42' })

  // It is shown once; the next reopen starts from a clean form.
  evaluate('worldCreateModalVisible.value = false')
  evaluate('showWorldCreateModal()')
  assert.equal(evaluate('worldGenerationErrorText.value'), '')
  assert.equal(evaluate('worldGenerationTask.value'), null)
  assert.equal(evaluate('worldCreateForm.value.name'), '')
  assert.equal(toasts.length, 1)
})

test('RoomList toasts a generic reason when a closed-dialog failure has none', async () => {
  // The task fails without a reason.
  const silent = mountRoomListWorldGeneration()
  silent.evaluate("worldCreateForm.value = { name: 'Shared', filename: 'shared', size: 2, seed: '' }")
  await silent.evaluate('handleCreateSharedWorld()')
  silent.backend.statuses.push({ success: true, data: task({ status: 'failed' }) })
  await silent.harness.tick()
  assert.deepEqual(silent.toasts, [['error', 'rooms.worldGenerationFailed']])
  silent.evaluate('showWorldCreateModal()')
  assert.equal(silent.evaluate('worldGenerationErrorText.value'), 'rooms.worldGenerationFailed')

  // The panel restarted and forgot the task (404).
  const forgotten = mountRoomListWorldGeneration()
  forgotten.evaluate("worldCreateForm.value = { name: 'Shared', filename: 'shared', size: 2, seed: '' }")
  await forgotten.evaluate('handleCreateSharedWorld()')
  forgotten.backend.statuses.push(apiError('世界生成任务不存在或已过期', 404, 'WORLD_GENERATION_TASK_NOT_FOUND'))
  await forgotten.harness.tick()
  assert.deepEqual(forgotten.toasts, [['error', '世界生成任务不存在或已过期']])

  // The start itself is rejected after the dialog was closed mid-request.
  const rejected = mountRoomListWorldGeneration({
    create: () => apiError('世界 shared.wld 正在生成中，请等待生成完成', 409, 'WORLD_GENERATION_IN_PROGRESS'),
  })
  rejected.evaluate("worldCreateForm.value = { name: 'Shared', filename: 'shared', size: 2, seed: '' }")
  await rejected.evaluate('handleCreateSharedWorld()')
  assert.deepEqual(rejected.toasts, [['error', '世界 shared.wld 正在生成中，请等待生成完成']])
  rejected.evaluate('showWorldCreateModal()')
  assert.match(rejected.evaluate('worldGenerationErrorText.value'), /正在生成中/)
  assert.equal(rejected.evaluate('worldCreateForm.value.filename'), 'shared')
})

test('a world finishing while another room is edited does not change that room', async () => {
  const { harness, backend, evaluate } = mountRoomListWorldGeneration({ editMode: false })
  evaluate("worldCreateForm.value = { name: 'Shared', filename: 'shared', size: 2, seed: '' }")
  await evaluate('handleCreateSharedWorld()')
  // The user switches to editing an existing room before the task finishes.
  evaluate("isEditMode.value = true; formData.value = { serverType: 'tshock', worldMode: 'existing', worldFile: 'room.wld' }")
  backend.worlds.push('shared.wld')
  backend.statuses.push({ success: true, data: task({ status: 'ready' }) })
  await harness.tick()
  assert.equal(evaluate('formData.value.worldFile'), 'room.wld')
})

// Generation takes minutes and the create form stays usable meanwhile. A world
// or server type picked in that time is the user's choice and must survive
// the ready notification (the world cannot be changed once the room exists).
test('a world finishing after the user picked another world or server type does not replace the choice', async () => {
  const ready = async ({ harness, backend }) => {
    backend.worlds.push('old.wld', 'shared.wld')
    backend.statuses.push({ success: true, data: task({ status: 'ready' }) })
    await harness.tick()
  }

  const picked = mountRoomListWorldGeneration()
  picked.evaluate("worldCreateForm.value = { name: 'Shared', filename: 'shared', size: 2, seed: '' }")
  await picked.evaluate('handleCreateSharedWorld()')
  picked.evaluate("formData.value.worldFile = 'old.wld'")
  await ready(picked)
  assert.equal(picked.evaluate('formData.value.worldFile'), 'old.wld')
  assert.deepEqual(picked.toasts, [['success', 'rooms.worldGenerationReady|{"name":"shared.wld"}']], 'the ready world is still announced')
  assert.equal(picked.evaluate('worldCreateModalVisible.value'), false)

  // Started from a TShock form (the task was created with serverType tshock);
  // switching to vanilla clears the world, and the shared .wld is listed for
  // vanilla too, but it was generated by the TShock server.
  const switched = mountRoomListWorldGeneration()
  switched.evaluate("worldCreateForm.value = { name: 'Shared', filename: 'shared', size: 2, seed: '' }")
  await switched.evaluate('handleCreateSharedWorld()')
  assert.equal(switched.harness.calls.create[0].serverType, 'tshock')
  switched.evaluate("formData.value.serverType = 'vanilla'; formData.value.worldFile = ''")
  await ready(switched)
  assert.equal(switched.evaluate('formData.value.worldFile'), '')

  // The create dialog was closed and opened again: a different form.
  const reopened = mountRoomListWorldGeneration()
  reopened.evaluate("worldCreateForm.value = { name: 'Shared', filename: 'shared', size: 2, seed: '' }")
  await reopened.evaluate('handleCreateSharedWorld()')
  reopened.evaluate("formData.value = { serverType: 'tshock', worldMode: 'existing', worldFile: '' }")
  await ready(reopened)
  assert.equal(reopened.evaluate('formData.value.worldFile'), '')

  // A world that was already selected when the generation started and was
  // left alone is replaced by the world the user asked to generate.
  const kept = mountRoomListWorldGeneration()
  kept.evaluate("formData.value.worldFile = 'old.wld'")
  kept.evaluate("worldCreateForm.value = { name: 'Shared', filename: 'shared', size: 2, seed: '' }")
  await kept.evaluate('handleCreateSharedWorld()')
  await ready(kept)
  assert.equal(kept.evaluate('formData.value.worldFile'), 'shared.wld')
})

test('RoomList template gates the dialog and the world select on the task state', () => {
  const template = between(roomList, '<Dialog v-model="worldCreateModalVisible"', '</Dialog>')
  assert.match(template, /<div v-if="worldGenerating" role="status" aria-live="polite"/)
  assert.match(template, /role="alert"[\s\S]*?\{\{ worldGenerationErrorText \}\}/)
  assert.match(template, /:loading="worldGenerating"/)
  assert.equal((template.match(/:disabled="worldGenerating"/g) || []).length, 4, 'every input is locked while generating')
  // The old flow selected the file name right after the POST returned.
  assert.doesNotMatch(roomList, /worldCreateForm\.value\.filename\.endsWith\('\.wld'\)/)
  assert.doesNotMatch(roomList, /creatingWorld/)
  const assignments = [...roomList.matchAll(/formData\.value\.worldFile = ([^\r\n]+)/g)].map(match => match[1])
  assert.deepEqual(assignments.filter(value => !value.startsWith("''")), ['task.filename'])
  assert.match(roomList, /worldGeneratingHint', \{ name: worldGenerationTask\.filename \}/)
})

const loadLocale = name => {
  const exports = {}
  runInNewContext(transpile(read(`locales/${name}.ts`)), { exports })
  return exports.default
}

test('world generation strings exist in both locales and interpolate', () => {
  const zh = loadLocale('zh-CN')
  const en = loadLocale('en-US')
  assert.deepEqual(Object.keys(zh.rooms).sort(), Object.keys(en.rooms).sort())
  const used = [...new Set([...roomList.matchAll(/\bt\('rooms\.(worldGenera[A-Za-z]+|worldCreateStarted)'/g)].map(match => match[1]))]
  assert.deepEqual(used.sort(), ['worldCreateStarted', 'worldGenerating', 'worldGeneratingHint', 'worldGenerationFailed',
    'worldGenerationProgress', 'worldGenerationReady'])
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', missingWarn: false, fallbackWarn: false, messages: { 'zh-CN': zh, 'en-US': en } })
  for (const locale of ['zh-CN', 'en-US']) {
    i18n.global.locale.value = locale
    for (const key of used) {
      const text = i18n.global.t(`rooms.${key}`, { name: 'a{b}@|.wld', progress: '正在生成: 5% {x}' })
      assert.notEqual(text, `rooms.${key}`, `${locale} ${key} is missing`)
      assert.ok(!/\{(name|progress)\}/.test(text), `${locale} ${key} left a placeholder`)
    }
    assert.ok(i18n.global.t('rooms.worldGeneratingHint', { name: 'a{b}@|.wld' }).includes('a{b}@|.wld'))
    // handleWorldGenerationReady selects the world only while the create-room
    // form is still open in existing-world mode, so the text must name both
    // conditions instead of promising unconditional selection.
    const generatingText = i18n.global.t('rooms.worldGenerating', { name: 'x.wld' })
    const messages = locale === 'zh-CN' ? zh : en
    assert.match(generatingText, locale === 'zh-CN' ? /创建房间窗口仍打开/ : /room form is still open/)
    assert.ok(generatingText.includes(messages.rooms.useExistingWorld), `${locale} worldGenerating names the ${messages.rooms.useExistingWorld} mode`)
    assert.match(generatingText, locale === 'zh-CN' ? /只有当/ : /only if/)
    // ...and only while no other world or server type was picked meanwhile.
    assert.match(generatingText, locale === 'zh-CN' ? /没有改选其他世界或服务器类型/ : /no other world or server type has been picked/)
    assert.ok(i18n.global.t('rooms.worldGenerationProgress', { progress: '正在生成: 5% {x}' }).includes('正在生成: 5% {x}'))
  }
})
