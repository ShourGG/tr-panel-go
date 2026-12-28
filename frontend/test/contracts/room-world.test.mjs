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
// Values created inside a vm have foreign prototypes; compare their JSON shape.
const plain = value => JSON.parse(JSON.stringify(value))

const roomWorld = loadModule('features/rooms/utils/roomWorld.ts')
const { DEFAULT_ROOM_EVIL_TYPE, ROOM_EVIL_TYPES, canChooseRoomEvilType, roomEvilTypeForServer } = roomWorld

test('only TShock can choose the world evil and random is the default', () => {
  assert.equal(DEFAULT_ROOM_EVIL_TYPE, 'random')
  assert.deepEqual(plain(ROOM_EVIL_TYPES), ['random', 'corruption', 'crimson'])
  assert.equal(canChooseRoomEvilType('tshock'), true)
  for (const serverType of ['vanilla', 'tmodloader', '', 'tshock6']) {
    assert.equal(canChooseRoomEvilType(serverType), false, serverType)
  }
  for (const evilType of ['random', 'corruption', 'crimson']) {
    assert.equal(roomEvilTypeForServer('tshock', evilType), evilType)
    // Vanilla and tModLoader always generate a random evil, whatever was stored.
    assert.equal(roomEvilTypeForServer('vanilla', evilType), 'random')
    assert.equal(roomEvilTypeForServer('tmodloader', evilType), 'random')
  }
  for (const stored of [undefined, null, '', 'hallow', '3']) {
    assert.equal(roomEvilTypeForServer('tshock', stored), 'random', String(stored))
  }
  // Stored values are read like the backend's roomEvilValue reads them, so the
  // edit dialog shows the evil TShock will really get.
  for (const [stored, want] of [['corrupt', 'corruption'], ['1', 'corruption'], [' Corruption ', 'corruption'], ['2', 'crimson'], ['Crimson', 'crimson']]) {
    assert.equal(roomEvilTypeForServer('tshock', stored), want, stored)
    assert.equal(roomEvilTypeForServer('vanilla', stored), 'random', stored)
  }
})

const roomListSource = read('features/rooms/views/RoomList.vue')

// RoomList's setup also wires the shared-world generation composable (see
// world-generation.test.mjs); the room form tests only need an idle one.
const idleSharedWorldGeneration = () => ({
  worldGenerationTask: { value: null },
  worldGenerating: { value: false },
  worldGenerationError: { value: '' },
  startWorldGeneration: () => Promise.resolve(false),
  resetWorldGeneration() {},
})

function loadRoomForm({
  useSharedWorldGeneration = idleSharedWorldGeneration,
  worlds = () => [],
  createRoom = () => Promise.resolve({ success: true }),
  updateRoom = () => Promise.resolve({ success: true }),
  startRoom = () => Promise.resolve({ success: true }),
  restartRoom = () => Promise.resolve({ success: true }),
  toasts = [],
} = {}) {
  const created = []
  const updated = []
  // Request options per API call, to check which requests skip the client toast.
  const requestOptions = []
  const toastDurations = []
  // The form refs here are plain objects, so watch() sources are re-read on demand.
  const watchers = []
  const context = createContext({
    ref: value => ({ value }),
    computed: getter => ({ get value() { return getter() } }),
    watch: (source, callback) => { watchers.push({ source, callback, last: JSON.stringify(source()) }) },
    t: key => key,
    message: { success() {}, warning() {}, error: (text, duration) => { toasts.push(text); toastDurations.push(duration) } },
    router: { push() {} },
    createRoom: (payload, options) => { created.push(payload); requestOptions.push(['create', options]); return createRoom(payload, options) },
    startRoom: (id, options) => { requestOptions.push(['start', options]); return startRoom(id, options) },
    restartRoom: (id, options) => { requestOptions.push(['restart', options]); return restartRoom(id, options) },
    updateRoom: (id, payload, options) => { updated.push([id, payload]); requestOptions.push(['update', options]); return updateRoom(id, payload, options) },
    getRooms: () => Promise.resolve({ success: true, data: [] }),
    getAvailableWorlds: () => Promise.resolve({ success: true, data: worlds() }),
    getModProfiles: () => Promise.resolve({ success: true, data: [] }),
    checkGameInstalled: () => Promise.resolve({ success: true, data: { vanilla: true, tmodloader: true, tshock: true, installedVersions: {} } }),
    useSharedWorldGeneration,
    isEditMode: { value: false },
    savingRoom: { value: false },
    createModalVisible: { value: false },
    worldCreateModalVisible: { value: false },
    installedServers: { value: { vanilla: true, tmodloader: true, tshock: true } },
    serverStatusLoading: { value: false },
    serverStatusError: { value: false },
    serverStatusRequest: 0,
    roomListRequestInFlight: false,
    loading: { value: false },
    rooms: { value: [] },
    availableWorlds: { value: [] },
    modProfiles: { value: [] },
    roomServerTypes: ['vanilla', 'tmodloader', 'tshock'],
    actionLoadingId: { value: null },
    ...roomWorld,
  })
  const script = between(roomListSource, 'const formData = ref({', 'const handleDelete') +
    between(roomListSource, 'const handleStart = async', 'const handleStop') +
    between(roomListSource, 'const handleRestart = async', 'const showImportModal')
  runInContext(transpile(script, { target: ts.ScriptTarget.ES2022 }), context)
  const evaluate = expression => runInContext(expression, context)
  const flushWatchers = () => {
    for (const watcher of watchers) {
      const next = JSON.stringify(watcher.source())
      if (next !== watcher.last) {
        watcher.last = next
        watcher.callback()
      }
    }
  }
  // Opens the create dialog and waits for the installed-server check it starts.
  const openCreate = async () => {
    evaluate('showCreateModal()')
    await new Promise(resolve => setImmediate(resolve))
    flushWatchers()
    assert.equal(evaluate('canCreateRoom').value, true)
  }
  return {
    created, updated, requestOptions, toastDurations, evaluate, openCreate, flushWatchers,
    form: () => evaluate('formData').value
  }
}

test('new rooms default to a random evil and only TShock rooms keep a chosen evil', async () => {
  const room = loadRoomForm()
  await room.openCreate()
  assert.equal(room.form().evilType, 'random')

  room.evaluate("selectCreateServerType('tshock')")
  Object.assign(room.form(), { name: 'TShock', worldName: 'Alpha', evilType: 'crimson' })
  await room.evaluate('handleSave()')
  assert.equal(room.created.at(-1).evilType, 'crimson')

  // Switching to a server without evil selection resets the shown value.
  room.evaluate("selectCreateServerType('vanilla')")
  assert.equal(room.form().evilType, 'random')
  // Even a stale value is never sent for vanilla or tModLoader.
  for (const serverType of ['vanilla', 'tmodloader']) {
    room.evaluate(`selectCreateServerType('${serverType}')`)
    Object.assign(room.form(), { name: serverType, worldName: 'Beta', evilType: 'corruption' })
    await room.evaluate('handleSave()')
    assert.equal(room.created.at(-1).evilType, 'random', serverType)
  }
})

test('room creation sends the world source so a new world never reuses another world', async () => {
  const room = loadRoomForm()
  await room.openCreate()
  assert.equal(room.form().serverType, 'vanilla')
  Object.assign(room.form(), { name: 'Fresh', worldMode: 'new', worldName: 'Gamma' })
  await room.evaluate('handleSave()')
  assert.equal(room.created.at(-1).worldSource, 'new')
  assert.equal(room.created.at(-1).worldFile, 'Gamma')

  Object.assign(room.form(), { name: 'Copy', worldMode: 'existing', worldFile: 'Shared.wld' })
  await room.evaluate('handleSave()')
  assert.equal(room.created.at(-1).worldSource, 'existing')
  assert.equal(room.created.at(-1).worldFile, 'Shared.wld')
})

test('editing shows the effective evil type and never changes the evil or the world source', async () => {
  const room = loadRoomForm()
  const base = { id: 7, name: 'Old', port: 7777, maxPlayers: 8, worldFile: 'Old.wld', worldSize: 'large', difficulty: 'expert', seed: '' }
  room.evaluate('showEditModal')({ ...base, serverType: 'vanilla', evilType: 'corruption' })
  room.evaluate('isEditMode').value = true
  assert.equal(room.form().evilType, 'random')
  await room.evaluate('handleSave()')
  const [id, payload] = room.updated.at(-1)
  assert.equal(id, 7)
  // The evil select is disabled while editing: omitting evilType makes the
  // backend keep the stored value.
  assert.ok(!('evilType' in payload))
  assert.ok(!('worldSource' in payload))

  room.evaluate('showEditModal')({ ...base, serverType: 'tshock', evilType: 'crimson' })
  assert.equal(room.form().evilType, 'crimson')

  // A legacy alias the backend still honours ('corrupt' -> -worldevil corrupt)
  // is shown as what it means and is not rewritten to random on save.
  for (const [stored, shown] of [['corrupt', 'corruption'], ['1', 'corruption'], ['2', 'crimson'], ['crimson', 'crimson']]) {
    room.evaluate('showEditModal')({ ...base, serverType: 'tshock', evilType: stored })
    assert.equal(room.form().evilType, shown, stored)
    await room.evaluate('handleSave()')
    const [, tshockPayload] = room.updated.at(-1)
    assert.ok(!('evilType' in tshockPayload), `edit save must keep the stored ${stored}`)
  }
})

// Loads the real api/client.ts with its response interceptor, the single
// place that toasts HTTP error responses.
function loadApiClient() {
  const toasts = []
  let onRejected
  const instance = {
    interceptors: {
      request: { use() {} },
      response: { use(_onFulfilled, rejected) { onRejected = rejected } },
    },
  }
  const exports = {}
  runInNewContext(transpile(read('api/client.ts').replace('import.meta.env.VITE_API_BASE_URL', 'undefined')), {
    exports,
    require(id) {
      if (id === 'axios') return { __esModule: true, default: { create: () => instance } }
      if (id === '@/components/ui/toast') return { message: { error: text => toasts.push(text) } }
      throw new Error(`unexpected require ${id}`)
    },
    localStorage: { getItem: () => null, removeItem() {} },
  })
  assert.equal(typeof onRejected, 'function')
  return { toasts, reject: error => onRejected(error) }
}

// An axios error as the real client receives it; config carries the options
// the room API function was called with.
const conflictResponse = (code, message, config = {}) => ({
  code: 'ERR_BAD_REQUEST',
  message: 'Request failed with status code 409',
  config,
  request: {},
  response: { status: 409, data: { success: false, code, message } },
})

test('a WORLD_NAME_CONFLICT on create is shown once, inline, until the world name changes', async () => {
  const nameConflict = '已存在同名世界「Gamma」（共享世界）。新建的世界不能与已有世界重名，请换一个世界名称；如需使用该世界，请选择「使用已有世界文件」'
  const client = loadApiClient()
  const handlerToasts = []
  const room = loadRoomForm({
    toasts: handlerToasts,
    createRoom: (_payload, options) => client.reject(conflictResponse('WORLD_NAME_CONFLICT', nameConflict, options)),
  })
  await room.openCreate()
  Object.assign(room.form(), { name: 'Fresh', worldMode: 'new', worldName: 'Gamma' })
  room.flushWatchers()
  await room.evaluate('handleSave()')
  // The client's 3-second toast is skipped; the dialog keeps the explanation.
  assert.deepEqual(client.toasts, [])
  assert.deepEqual(handlerToasts, [])
  assert.equal(room.evaluate('roomFormError').value, nameConflict)
  assert.equal(room.evaluate('createModalVisible').value, true, 'the form stays open to pick another name')
  assert.deepEqual(plain(room.requestOptions), [['create', { suppressErrorToast: true }]])

  // Editing the world name clears the stale explanation; so does reopening.
  room.form().worldName = 'Gamma 2'
  room.flushWatchers()
  assert.equal(room.evaluate('roomFormError').value, '')
  await room.evaluate('handleSave()')
  assert.equal(room.evaluate('roomFormError').value, nameConflict)
  await room.openCreate()
  assert.equal(room.evaluate('roomFormError').value, '')

  const template = between(roomListSource, '<div v-else class="space-y-2">', '<div class="grid grid-cols-2 gap-4">')
  assert.match(template, /<p v-if="roomFormError" role="alert"[^>]*>\s*\{\{ roomFormError \}\}\s*<\/p>/)
})

test('a world error on start or restart is toasted once and stays readable', async () => {
  const messages = {
    WORLD_VERSION_TOO_NEW: '世界「Old.wld」由更新版本的 Terraria 保存，当前服务端无法加载',
    WORLD_NOT_FOUND: '找不到房间「A」选择的已有世界「Gone」',
    WORLD_GENERATION_IN_PROGRESS: '房间「A」使用的世界「Pending」仍在生成中，请等待生成完成后再启动房间',
  }
  for (const [code, text] of Object.entries(messages)) {
    for (const action of ['handleStart', 'handleRestart']) {
      const client = loadApiClient()
      const handlerToasts = []
      const fail = (_id, options) => client.reject(conflictResponse(code, text, options))
      const room = loadRoomForm({ toasts: handlerToasts, startRoom: fail, restartRoom: fail })
      await room.evaluate(action)({ id: 3 })
      assert.deepEqual(client.toasts, [], `${code} ${action}: the client toast is skipped`)
      assert.deepEqual(handlerToasts, [text], `${code} ${action}`)
      assert.deepEqual(room.toastDurations, [roomWorld.ROOM_WORLD_ERROR_TOAST_MS], `${code} ${action}: shown longer than the default`)
      assert.equal(room.evaluate('actionLoadingId').value, null)
    }
  }
  assert.ok(roomWorld.ROOM_WORLD_ERROR_TOAST_MS >= 15000)
})

test('other room request errors are toasted once by RoomList', async () => {
  // The client skips its own toast for these requests, so RoomList must show
  // every error, including one without a response.
  const client = loadApiClient()
  const toasts = []
  const notInstalled = (_id, options) => client.reject({
    code: 'ERR_BAD_REQUEST', message: 'Request failed with status code 409', config: options, request: {},
    response: { status: 409, data: { success: false, code: 'SERVER_NOT_INSTALLED', message: 'TShock 服务端未安装' } },
  })
  const offline = (_payload, options) => client.reject({ code: 'ERR_NETWORK', message: 'Network Error', config: options, request: {} })
  const room = loadRoomForm({ toasts, startRoom: notInstalled, createRoom: offline })
  await room.evaluate('handleStart')({ id: 5 })
  await room.openCreate()
  Object.assign(room.form(), { name: 'Fresh', worldMode: 'new', worldName: 'Epsilon' })
  await room.evaluate('handleSave()')
  assert.deepEqual(client.toasts, [])
  assert.deepEqual(toasts, ['TShock 服务端未安装', 'rooms.requestNetworkError'])
  assert.deepEqual(room.toastDurations, [undefined, undefined], 'ordinary errors keep the default duration')
  assert.equal(room.evaluate('roomFormError').value, '')

  // Editing goes through the same single report.
  room.evaluate('showEditModal')({ id: 7, name: 'Old', port: 7777, maxPlayers: 8, serverType: 'vanilla', worldFile: 'Old.wld' })
  room.evaluate('isEditMode').value = true
  await room.evaluate('handleSave()')
  assert.deepEqual(plain(room.requestOptions.map(([kind, options]) => [kind, options])), [
    ['start', { suppressErrorToast: true }],
    ['create', { suppressErrorToast: true }],
    ['update', { suppressErrorToast: true }],
  ])
})

test('room action errors the client does not toast are still shown once', async () => {
  const toasts = []
  // A success:false body at HTTP 200 is rejected without a client toast.
  const notToasted = Object.assign(new Error('创建失败: disk full'), { status: 200 })
  const room = loadRoomForm({ toasts, createRoom: () => Promise.reject(notToasted), startRoom: () => Promise.reject(notToasted) })
  await room.openCreate()
  Object.assign(room.form(), { name: 'Fresh', worldMode: 'new', worldName: 'Delta' })
  await room.evaluate('handleSave()')
  await room.evaluate('handleStart')({ id: 4 })
  assert.deepEqual(toasts, ['创建失败: disk full', '创建失败: disk full'])
  // Same codes without the 409 status are not the backend conflict replies.
  assert.deepEqual(plain(roomWorld.ROOM_WORLD_CONFLICT_CODES),
    ['WORLD_NAME_CONFLICT', 'WORLD_VERSION_TOO_NEW', 'WORLD_NOT_FOUND', 'WORLD_GENERATION_IN_PROGRESS'])
  for (const code of roomWorld.ROOM_WORLD_CONFLICT_CODES) {
    assert.equal(roomWorld.isRoomWorldConflictError({ code, status: 409 }), true, code)
    assert.equal(roomWorld.isRoomWorldConflictError({ code, status: 500 }), false, code)
  }
  assert.equal(roomWorld.isRoomWorldConflictError({ code: 'SERVER_NOT_INSTALLED', status: 409 }), false)
  assert.equal(roomWorld.isRoomWorldConflictError(undefined), false)
})

const notInstalledResponse = config => ({
  code: 'ERR_BAD_REQUEST', message: 'Request failed with status code 409', config, request: {},
  response: { status: 409, data: { success: false, code: 'SERVER_NOT_INSTALLED', message: 'TShock 服务端未安装' } },
})
const offlineResponse = config => ({ code: 'ERR_NETWORK', message: 'Network Error', config, request: {} })

const dashboardSource = read('features/dashboard/views/Dashboard.vue')

// Runs the Dashboard's real executeRoomAction against the given room API.
function loadDashboardRoomActions(roomApi) {
  const toasts = []
  const requestOptions = []
  const call = kind => (id, options) => { requestOptions.push([kind, options]); return roomApi[kind](id, options) }
  const context = createContext({
    t: key => key,
    message: { success() {}, error: (text, duration) => { toasts.push([text, duration]) } },
    startRoom: call('start'),
    stopRoom: call('stop'),
    restartRoom: call('restart'),
    loadData: async () => {},
    window: { setTimeout() {} },
    actionLoading: { value: false },
    toastRoomActionError: roomWorld.toastRoomActionError,
  })
  const script = between(dashboardSource, 'const roomRequestOptions = {', 'const confirmRoomSelection')
  runInContext(transpile(script, { target: ts.ScriptTarget.ES2022 }), context)
  return { executeRoomAction: runInContext('executeRoomAction', context), toasts, requestOptions, actionLoading: context.actionLoading }
}

test('the Dashboard reports a room start or restart error once and keeps world errors readable', async () => {
  assert.match(dashboardSource, /import \{ toastRoomActionError \} from '@\/features\/rooms\/utils\/roomWorld'/)
  const messages = {
    WORLD_NOT_FOUND: '找不到房间「A」选择的已有世界「Gone」',
    WORLD_GENERATION_IN_PROGRESS: '房间「A」使用的世界「Pending」仍在生成中，请等待生成完成后再启动房间',
    WORLD_VERSION_TOO_NEW: '世界「Old.wld」由更新版本的 Terraria 保存，当前服务端无法加载',
  }
  for (const [code, text] of Object.entries(messages)) {
    for (const action of ['start', 'restart']) {
      const client = loadApiClient()
      const fail = (_id, options) => client.reject(conflictResponse(code, text, options))
      const dashboard = loadDashboardRoomActions({ start: fail, restart: fail, stop: fail })
      await dashboard.executeRoomAction(action, { id: 3, name: 'A' })
      assert.deepEqual(client.toasts, [], `${code} ${action}: the client toast is skipped`)
      assert.deepEqual(dashboard.toasts, [[text, roomWorld.ROOM_WORLD_ERROR_TOAST_MS]], `${code} ${action}`)
      assert.deepEqual(plain(dashboard.requestOptions), [[action, { suppressErrorToast: true }]])
      assert.equal(dashboard.actionLoading.value, false)
    }
  }

  // Other errors keep the default duration; a request without a response says so.
  const client = loadApiClient()
  const dashboard = loadDashboardRoomActions({
    start: (_id, options) => client.reject(notInstalledResponse(options)),
    stop: (_id, options) => client.reject(offlineResponse(options)),
    restart: () => Promise.reject(Object.assign(new Error('重启失败'), { status: 200 })),
  })
  for (const action of ['start', 'stop', 'restart']) {
    await dashboard.executeRoomAction(action, { id: 5, name: 'B' })
  }
  assert.deepEqual(client.toasts, [])
  assert.deepEqual(dashboard.toasts, [['TShock 服务端未安装', undefined], ['rooms.requestNetworkError', undefined], ['重启失败', undefined]])
  assert.deepEqual(plain(dashboard.requestOptions.map(([kind, options]) => [kind, options])), [
    ['start', { suppressErrorToast: true }],
    ['stop', { suppressErrorToast: true }],
    ['restart', { suppressErrorToast: true }],
  ])
})

test('RoomList reports a stop or delete error once', async () => {
  const client = loadApiClient()
  const toasts = []
  const requestOptions = []
  const context = createContext({
    t: key => key,
    message: { success() {}, error: (text, duration) => { toasts.push([text, duration]) } },
    confirmDialog: async () => true,
    deleteRoom: (_id, options) => { requestOptions.push(['delete', options]); return client.reject(notInstalledResponse(options)) },
    stopRoom: (_id, options) => { requestOptions.push(['stop', options]); return client.reject(offlineResponse(options)) },
    loadData() {},
    actionLoadingId: { value: null },
    toastRoomActionError: roomWorld.toastRoomActionError,
  })
  const script = [
    between(roomListSource, 'const roomRequestOptions = {', '\n'),
    between(roomListSource, 'const reportRoomActionError =', '\n'),
    between(roomListSource, 'const handleDelete = async', 'const handleStart'),
    between(roomListSource, 'const handleStop = async', 'const handleRestart'),
  ].join('\n')
  runInContext(transpile(script, { target: ts.ScriptTarget.ES2022 }), context)
  await runInContext('handleDelete', context)({ id: 6 })
  await runInContext('handleStop', context)({ id: 6 })
  assert.deepEqual(client.toasts, [])
  assert.deepEqual(toasts, [['TShock 服务端未安装', undefined], ['rooms.requestNetworkError', undefined]])
  assert.deepEqual(plain(requestOptions), [['delete', { suppressErrorToast: true }], ['stop', { suppressErrorToast: true }]])
})

// Loads the real useSharedWorldGeneration with a scripted backend and manual
// timers (the full lifecycle is covered by world-generation.test.mjs).
function loadSharedWorldGeneration(backend) {
  const timers = []
  const exports = {}
  runInNewContext(transpile(read('features/rooms/composables/useSharedWorldGeneration.ts')), {
    exports,
    require: id => {
      if (id === 'vue') return { ...vue, onUnmounted() {} }
      if (id === '@/api/world') return backend
      throw new Error(`unexpected require ${id}`)
    },
    setTimeout: callback => { timers.push(callback); return timers.length },
    clearTimeout() {},
  })
  return { useSharedWorldGeneration: exports.useSharedWorldGeneration, poll: () => timers.shift()() }
}

test('a generated shared world is saved as an existing world, never as a new one', async () => {
  const sharedWorlds = []
  const task = status => ({ id: 'wg-1', name: 'Shared', filename: 'shared.wld', serverType: 'tshock', size: 2, status, startedAt: '' })
  const generation = loadSharedWorldGeneration({
    createWorld: async request => { generation.requests.push(request); return { success: true, data: task('generating') } },
    getWorldGenerationTask: async () => {
      sharedWorlds.push({ name: 'shared.wld', source: '共享世界' })
      return { success: true, data: task('ready') }
    },
  })
  generation.requests = []
  const room = loadRoomForm({ useSharedWorldGeneration: generation.useSharedWorldGeneration, worlds: () => sharedWorlds })
  await room.openCreate()
  room.evaluate("selectCreateServerType('tshock')")
  // The create-shared-world button lives in the existing-world mode.
  Object.assign(room.form(), { name: 'Shared room', worldMode: 'existing', evilType: 'crimson' })
  room.evaluate('showWorldCreateModal()')
  room.evaluate("worldCreateForm.value = { name: 'Shared', filename: 'shared', size: 2, seed: '' }")
  await room.evaluate('handleCreateSharedWorld()')
  assert.equal(generation.requests.at(-1).serverType, 'tshock')
  assert.equal(room.form().worldFile, '', 'not selectable while generating')

  await generation.poll()
  assert.equal(room.form().worldFile, 'shared.wld')
  await room.evaluate('handleSave()')
  // "existing" lets StartRoom copy the shared world; "new" would refuse the
  // name (WORLD_NAME_CONFLICT) or ignore the generated world.
  assert.equal(room.created.at(-1).worldSource, 'existing')
  assert.equal(room.created.at(-1).worldFile, 'shared.wld')
  assert.equal(room.created.at(-1).evilType, 'crimson')
})

test('the evil select offers random and is disabled with a hint outside TShock', () => {
  const template = between(roomListSource, "{{ t('rooms.evilType') }}", "{{ t('rooms.seed') }}")
  assert.match(template, /v-model="formData\.evilType"/)
  // It is also disabled for an existing world (see the existing-world test);
  // the existing-world hint then replaces the random-evil one.
  assert.match(template, /:disabled="isEditMode \|\| usesExistingWorldSettings \|\| !canChooseRoomEvilType\(formData\.serverType\)"/)
  assert.match(template, /<option value="random">\{\{ t\('rooms\.evilRandom'\) \}\}<\/option>/)
  assert.match(template, /<p v-if="formData\.serverType && !usesExistingWorldSettings && !canChooseRoomEvilType\(formData\.serverType\)"[^>]*>\s*\{\{ t\('rooms\.evilTypeRandomHint'\) \}\}/)
  assert.doesNotMatch(roomListSource, /evilType: 'corruption'|\|\| 'corruption'/)
})

test('choosing an existing world disables the new-world settings with a hint', async () => {
  // Size, difficulty, evil and seed only shape a world the server creates.
  const worldSettings = between(roomListSource, '<p v-if="roomFormError"', "<div v-if=\"formData.serverType === 'tmodloader'\"")
  for (const field of ['worldSize', 'difficulty', 'seed']) {
    assert.match(worldSettings,
      new RegExp(`v-model="formData\\.${field}"\\s*(?:type="text"\\s*)?:disabled="isEditMode \\|\\| usesExistingWorldSettings"`), field)
  }
  assert.match(worldSettings, /v-model="formData\.evilType"\s*:disabled="isEditMode \|\| usesExistingWorldSettings \|\|/)
  assert.match(worldSettings, /<p v-if="usesExistingWorldSettings"[^>]*>\s*\{\{ t\('rooms\.existingWorldSettingsHint'\) \}\}\s*<\/p>/)
  assert.ok(worldSettings.indexOf('existingWorldSettingsHint') < worldSettings.indexOf('v-model="formData.worldSize"'),
    'the hint is shown above the settings it explains')

  const room = loadRoomForm()
  await room.openCreate()
  assert.equal(room.form().worldMode, 'new')
  assert.equal(room.evaluate('usesExistingWorldSettings').value, false, 'a new world takes the settings')
  room.form().worldMode = 'existing'
  assert.equal(room.evaluate('usesExistingWorldSettings').value, true)
  room.form().worldMode = 'new'
  assert.equal(room.evaluate('usesExistingWorldSettings').value, false)

  // Editing keeps its own rule (every world setting is fixed) without the hint.
  room.evaluate('showEditModal')({ id: 7, name: 'Old', port: 7777, maxPlayers: 8, serverType: 'vanilla', worldFile: 'Old.wld' })
  assert.equal(room.form().worldMode, 'existing')
  assert.equal(room.evaluate('isEditMode').value, true)
  assert.equal(room.evaluate('usesExistingWorldSettings').value, false)
})

// A seed typed for a new world stayed in the form after switching to an
// existing world and was still sent; when the backend refused it the message
// named an input the user could not edit any more.
test('a room on an existing world is created without the disabled seed', async () => {
  const room = loadRoomForm()
  await room.openCreate()
  Object.assign(room.form(), { name: 'Seeded', worldMode: 'new', worldName: 'Theta', seed: 'a\tb' })
  room.form().worldMode = 'existing'
  room.form().worldFile = 'Shared.wld'
  await room.evaluate('handleSave()')
  assert.equal(room.created.at(-1).worldSource, 'existing')
  assert.equal(room.created.at(-1).seed, '')

  Object.assign(room.form(), { name: 'Fresh seed', worldMode: 'new', worldName: 'Iota', seed: 'not the bees' })
  await room.evaluate('handleSave()')
  assert.equal(room.created.at(-1).worldSource, 'new')
  assert.equal(room.created.at(-1).seed, 'not the bees')
})

const invalidParameterResponse = (field, message, config) => ({
  code: 'ERR_BAD_REQUEST', message: 'Request failed with status code 400', config, request: {},
  response: { status: 400, data: { success: false, code: 'INVALID_ROOM_PARAMETER', field, message } },
})

test('a field the backend rejects is shown once, inline, until the form changes', async () => {
  const seedMessage = '世界种子不能包含换行符或其他控制字符'
  const portMessage = '端口必须是 1024–65535 之间的整数'
  const client = loadApiClient()
  const handlerToasts = []
  const room = loadRoomForm({
    toasts: handlerToasts,
    createRoom: (_payload, options) => client.reject(invalidParameterResponse('seed', seedMessage, options)),
    updateRoom: (_id, _payload, options) => client.reject(invalidParameterResponse('port', portMessage, options)),
  })
  await room.openCreate()
  Object.assign(room.form(), { name: 'Bad seed', worldMode: 'new', worldName: 'Zeta', seed: 'a\tb' })
  room.flushWatchers()
  await room.evaluate('handleSave()')
  assert.deepEqual(client.toasts, [], 'the client toast is skipped')
  assert.deepEqual(handlerToasts, [], 'the message is not toasted as well')
  assert.equal(room.evaluate('roomFormError').value, seedMessage)
  assert.equal(room.evaluate('createModalVisible').value, true, 'the form stays open to fix the field')

  // Changing any field, not only the world, clears the stale explanation.
  room.form().seed = 'ab'
  room.flushWatchers()
  assert.equal(room.evaluate('roomFormError').value, '')

  room.evaluate('showEditModal')({ id: 7, name: 'Old', port: 80, maxPlayers: 8, serverType: 'vanilla', worldFile: 'Old.wld' })
  room.flushWatchers()
  room.form().port = 70000
  room.flushWatchers()
  await room.evaluate('handleSave()')
  assert.deepEqual(client.toasts, [])
  assert.deepEqual(handlerToasts, [])
  assert.equal(room.evaluate('roomFormError').value, portMessage)
  room.form().port = 7777
  room.flushWatchers()
  assert.equal(room.evaluate('roomFormError').value, '')
  assert.deepEqual(plain(room.requestOptions), [['create', { suppressErrorToast: true }], ['update', { suppressErrorToast: true }]])

  // Only the backend's 400 INVALID_ROOM_PARAMETER reply is a field error.
  assert.equal(roomWorld.ROOM_INVALID_PARAMETER_CODE, 'INVALID_ROOM_PARAMETER')
  assert.equal(roomWorld.isRoomParameterError({ code: 'INVALID_ROOM_PARAMETER', status: 400 }), true)
  assert.equal(roomWorld.isRoomParameterError({ code: 'INVALID_ROOM_PARAMETER', status: 409 }), false)
  assert.equal(roomWorld.isRoomParameterError({ code: 'ERR_BAD_REQUEST', status: 400 }), false)
  assert.equal(roomWorld.isRoomParameterError(undefined), false)

  // Any other refusal of the form is still toasted once.
  const other = loadRoomForm({ toasts: handlerToasts, createRoom: () => Promise.reject(Object.assign(new Error('参数错误'), { status: 400, code: 'ERR_BAD_REQUEST' })) })
  await other.openCreate()
  Object.assign(other.form(), { name: 'Other', worldMode: 'new', worldName: 'Eta' })
  await other.evaluate('handleSave()')
  assert.deepEqual(handlerToasts, ['参数错误'])
  assert.equal(other.evaluate('roomFormError').value, '')
})

test('the difficulty select explains world and character modes', () => {
  const template = between(roomListSource, "{{ t('rooms.difficulty') }}", "{{ t('rooms.evilType') }}")
  assert.match(template, /<p class="text-xs text-muted-foreground">\{\{ t\('rooms\.difficultyHint'\) \}\}<\/p>/)
})

const loadLocale = name => loadModule(`locales/${name}.ts`).default
const zh = loadLocale('zh-CN')
const en = loadLocale('en-US')

test('room world locale strings are in parity and explain the random evil', () => {
  assert.deepEqual(Object.keys(zh.rooms).sort(), Object.keys(en.rooms).sort())
  assert.equal(zh.rooms.evilRandom, '随机')
  assert.equal(en.rooms.evilRandom, 'Random')
  for (const word of ['原版', 'tModLoader', '随机', 'TShock']) {
    assert.ok(zh.rooms.evilTypeRandomHint.includes(word), `zh hint mentions ${word}`)
  }
  for (const word of ['Vanilla', 'tModLoader', 'random', 'TShock']) {
    assert.ok(en.rooms.evilTypeRandomHint.includes(word), `en hint mentions ${word}`)
  }
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', missingWarn: false, fallbackWarn: false, messages: { 'zh-CN': zh, 'en-US': en } })
  for (const locale of ['zh-CN', 'en-US']) {
    i18n.global.locale.value = locale
    const messages = locale === 'zh-CN' ? zh : en
    for (const key of ['evilRandom', 'evilTypeRandomHint']) {
      assert.equal(i18n.global.t(`rooms.${key}`), messages.rooms[key], `${locale} ${key}`)
    }
  }
})

test('the room form hints for existing worlds and character modes exist in both locales', () => {
  for (const word of ['已有世界', '世界大小', '难度', '邪恶类型', '种子', '不会生效']) {
    assert.ok(zh.rooms.existingWorldSettingsHint.includes(word), `zh existing-world hint mentions ${word}`)
  }
  for (const word of ['existing world', 'size', 'difficulty', 'evil', 'seed', 'do not apply']) {
    assert.ok(en.rooms.existingWorldSettingsHint.includes(word), `en existing-world hint mentions ${word}`)
  }
  // World difficulty and character difficulty are different things: a
  // Journey world admits only Journey characters, and softcore, mediumcore
  // or hardcore is chosen in the game client, not by the server.
  for (const word of ['旅程', '软核', '中核', '硬核', '客户端', '服务器无法指定']) {
    assert.ok(zh.rooms.difficultyHint.includes(word), `zh difficulty hint mentions ${word}`)
  }
  for (const word of ['Journey', 'softcore', 'mediumcore', 'hardcore', 'game client', 'cannot be set by the server']) {
    assert.ok(en.rooms.difficultyHint.includes(word), `en difficulty hint mentions ${word}`)
  }
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', missingWarn: false, fallbackWarn: false, messages: { 'zh-CN': zh, 'en-US': en } })
  for (const locale of ['zh-CN', 'en-US']) {
    i18n.global.locale.value = locale
    const messages = locale === 'zh-CN' ? zh : en
    for (const key of ['existingWorldSettingsHint', 'difficultyHint']) {
      assert.equal(i18n.global.t(`rooms.${key}`), messages.rooms[key], `${locale} ${key} renders verbatim`)
    }
  }
})

// GET /api/game/check reports a TShock whose .NET runtime check timed out in
// checkErrors (its flag is false). It may well be installed, so the form says
// the check timed out and offers a new check instead of "not installed". The
// reason text is Chinese only: for the code checkErrorCodes gives it, the form
// explains the timeout in the UI language instead.
test('a server whose install check timed out is not shown as not installed', () => {
  const room = loadRoomForm()
  const message = '检测到 TShock 6（版本 6.2.1），但 .NET 9.0 Runtime 检查超时：dotnet --list-runtimes 没有及时返回'
  room.evaluate('installedServers').value = { vanilla: true, tmodloader: false, tshock: false, checkErrors: { tshock: message }, checkErrorCodes: { tshock: 'runtime-check-timeout' } }
  assert.deepEqual(plain(room.evaluate('serverCheckErrors').value), ['rooms.serverCheckTimedOutHint'])
  // An unknown code, or none, shows the backend's reason as it is.
  room.evaluate('installedServers').value = { vanilla: true, tmodloader: false, tshock: false, checkErrors: { tshock: message }, checkErrorCodes: { tshock: 'something-new' } }
  assert.deepEqual(plain(room.evaluate('serverCheckErrors').value), [message])
  room.evaluate('installedServers').value = { vanilla: true, tmodloader: false, tshock: false, checkErrors: { tshock: message } }
  assert.deepEqual(plain(room.evaluate('serverCheckErrors').value), [message])
  room.evaluate('installedServers').value = { vanilla: true, tmodloader: false, tshock: false, checkErrors: {} }
  assert.deepEqual(plain(room.evaluate('serverCheckErrors').value), [])
  room.evaluate('installedServers').value = { vanilla: true, tmodloader: false, tshock: false }
  assert.deepEqual(plain(room.evaluate('serverCheckErrors').value), [], 'an older backend without checkErrors')

  const typeButton = between(roomListSource, 'v-for="type in roomServerTypes"', '</button>')
  assert.match(typeButton, /installedServers\.checkErrors\?\.\[type\] \? t\('rooms\.serverCheckTimedOut'\) : t\('rooms\.serverNotInstalled'\)/)
  const status = between(roomListSource, 'v-else-if="serverStatusError"', "t('rooms.noInstalledServers')")
  assert.match(status, /<div v-else-if="serverCheckErrors\.length"[^>]*>\s*<p v-for="text in serverCheckErrors"[^>]*>\{\{ text \}\}<\/p>\s*<Button[^>]*@click="loadInstalledServers"/)
  assert.equal(zh.rooms.serverCheckTimedOut, '检测超时')
  assert.equal(en.rooms.serverCheckTimedOut, 'Check timed out')
  // The explanation exists in both locales and says the runtime may be fine.
  assert.match(zh.rooms.serverCheckTimedOutHint, /dotnet --list-runtimes/)
  assert.match(zh.rooms.serverCheckTimedOutHint, /不表示缺少运行时/)
  assert.match(en.rooms.serverCheckTimedOutHint, /dotnet --list-runtimes/)
  assert.match(en.rooms.serverCheckTimedOutHint, /does not mean it is missing/)
  assert.doesNotMatch(en.rooms.serverCheckTimedOutHint, /[\u4e00-\u9fff]/)
})
