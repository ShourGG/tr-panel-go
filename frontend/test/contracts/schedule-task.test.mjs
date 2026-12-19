import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { createContext, runInContext, runInNewContext } from 'node:vm'
import test from 'node:test'

const require = createRequire(import.meta.url)
const ts = require('typescript')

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

const scheduleTask = loadModule('features/system/utils/scheduleTask.ts')
const { ALL_ROOMS_ROOM_ID, buildScheduleTaskParams, scheduleTaskRequiresRoom, scheduleTaskRoomId } = scheduleTask

const TASK_TYPES = ['backup', 'restart', 'cleanup_backup', 'cleanup_log', 'broadcast', 'custom_command']
const ALL_ROOMS_TYPES = ['backup', 'cleanup_backup', 'cleanup_log']
const ROOM_TYPES = ['restart', 'broadcast', 'custom_command']

test('roomIds [0] is the "all rooms" sentinel shared with the scheduler', () => {
  // scheduler.AllRoomsRoomID in scheduler/executor.go
  assert.equal(ALL_ROOMS_ROOM_ID, 0)
  for (const type of TASK_TYPES) {
    assert.equal(scheduleTaskRequiresRoom(type), ROOM_TYPES.includes(type), type)
    const all = plain(buildScheduleTaskParams({ type, roomId: null, payload: ' say hi ', daysToKeep: 3 }))
    assert.deepEqual(all.roomIds, [0], type)
    assert.ok(!('roomId' in all), type)
    const one = plain(buildScheduleTaskParams({ type, roomId: 5, payload: ' say hi ', daysToKeep: 3 }))
    assert.deepEqual(one.roomIds, [5], type)
    assert.ok(!('roomId' in one), type)
  }
  assert.deepEqual(plain(buildScheduleTaskParams({ type: 'cleanup_log', roomId: null, payload: '', daysToKeep: 7 })), { roomIds: [0], daysToKeep: 7 })
  assert.deepEqual(plain(buildScheduleTaskParams({ type: 'backup', roomId: null, payload: '', daysToKeep: 7 })), { roomIds: [0], backupType: 'full' })
  assert.deepEqual(plain(buildScheduleTaskParams({ type: 'broadcast', roomId: 2, payload: ' hi ', daysToKeep: 7 })), { roomIds: [2], message: 'hi' })
  assert.deepEqual(plain(buildScheduleTaskParams({ type: 'custom_command', roomId: 2, payload: ' save ', daysToKeep: 7 })), { roomIds: [2], command: 'save' })

  // Stored tasks: roomIds wins over the legacy roomId like in the backend, and
  // 0 or no room at all is "all rooms".
  for (const [params, want] of [
    [{}, null],
    [{ daysToKeep: 7 }, null],
    [{ roomIds: [0] }, null],
    [{ roomId: 0 }, null],
    [{ roomIds: [4] }, 4],
    [{ roomId: 6 }, 6],
    [{ roomIds: [4], roomId: 6 }, 4],
    [{ roomIds: [0], roomId: 6 }, null],
    [{ roomIds: null, roomId: 6 }, 6],
    // The API also accepts a bare roomIds value as a one-element list.
    [{ roomIds: 5 }, 5],
    [{ roomIds: '5' }, 5],
    [{ roomIds: 0 }, null],
    [{ roomIds: ['7'] }, 7],
    [{ roomId: '6' }, 6],
  ]) {
    assert.equal(scheduleTaskRoomId(params), want, JSON.stringify(params))
  }
})

const scheduleSource = read('features/system/views/Schedule.vue')

function loadSchedulePage() {
  const created = []
  const updated = []
  const toasts = []
  const context = createContext({
    ref: value => ({ value }),
    t: key => key,
    message: { success() {}, error: text => { toasts.push(text) } },
    createTask: payload => { created.push(payload); return Promise.resolve({ success: true }) },
    updateTask: (id, payload) => { updated.push([id, payload]); return Promise.resolve({ success: true }) },
    getTasks: () => Promise.resolve({ success: true, data: [] }),
    getRooms: () => Promise.resolve({ success: true, data: [{ id: 5, name: 'five' }] }),
    schedules: { value: [] },
    rooms: { value: [] },
    loading: { value: false },
    modalVisible: { value: false },
    saving: { value: false },
    isEditMode: { value: false },
    console,
    ...scheduleTask,
  })
  const script = between(scheduleSource, 'const formData = ref<TaskForm>({', 'const handleDelete')
  runInContext(transpile(script, { target: ts.ScriptTarget.ES2022 }), context)
  const evaluate = expression => runInContext(expression, context)
  return { created, updated, toasts, evaluate, form: () => evaluate('formData').value }
}

async function createFromPage(page, fields) {
  page.evaluate('showCreateModal()')
  Object.assign(page.form(), { name: 'nightly', ...fields })
  await page.evaluate('handleSave()')
}

test('the schedule page sends "全部房间" as roomIds [0], so a log cleanup covers every room', async () => {
  const page = loadSchedulePage()
  await createFromPage(page, { type: 'cleanup_log', roomId: null })
  assert.deepEqual(plain(page.created.at(-1)), {
    name: 'nightly',
    type: 'cleanup_log',
    cronExpression: '0 0 0 * * *',
    params: { roomIds: [0], daysToKeep: 7 },
    enabled: true,
  })

  for (const type of ALL_ROOMS_TYPES) {
    await createFromPage(page, { type, roomId: null })
    assert.deepEqual(plain(page.created.at(-1).params).roomIds, [0], type)
  }
  for (const type of TASK_TYPES) {
    await createFromPage(page, { type, roomId: 5, payload: 'save' })
    const params = plain(page.created.at(-1).params)
    assert.deepEqual(params.roomIds, [5], type)
    assert.ok(!('roomId' in params), type)
  }
  assert.deepEqual(page.toasts, [])
})

test('restart, broadcast and custom command still ask for a room', async () => {
  const page = loadSchedulePage()
  for (const type of ROOM_TYPES) {
    await createFromPage(page, { type, roomId: null, payload: 'save' })
  }
  assert.equal(page.created.length, 0)
  assert.deepEqual(page.toasts, ROOM_TYPES.map(() => 'schedule.roomRequired'))
})

test('editing a stored task keeps its target and re-saves it with roomIds', async () => {
  const page = loadSchedulePage()
  const edit = async (params, type = 'cleanup_log') => {
    const task = { id: 9, name: 'stored', type, cronExpression: '0 0 4 * * *', enabled: true, params: JSON.stringify(params) }
    page.evaluate('showEditModal')(task)
    const shownRoom = page.form().roomId
    const listedRoom = page.evaluate('getTaskRoomId')(task)
    await page.evaluate('handleSave()')
    const [id, payload] = page.updated.at(-1)
    assert.equal(id, 9)
    return { shownRoom, listedRoom, params: plain(payload.params) }
  }

  // Saved by v1.5.5 for "全部房间": no room field. It now re-saves as [0].
  assert.deepEqual(await edit({ daysToKeep: 7 }), { shownRoom: null, listedRoom: null, params: { roomIds: [0], daysToKeep: 7 } })
  assert.deepEqual(await edit({ roomIds: [0], daysToKeep: 3 }), { shownRoom: null, listedRoom: null, params: { roomIds: [0], daysToKeep: 3 } })
  // Saved by v1.5.5 for one room: scalar roomId.
  assert.deepEqual(await edit({ roomId: 5, daysToKeep: 7 }), { shownRoom: 5, listedRoom: 5, params: { roomIds: [5], daysToKeep: 7 } })
  assert.deepEqual(await edit({ roomId: 5, command: 'save' }, 'custom_command'), { shownRoom: 5, listedRoom: 5, params: { roomIds: [5], command: 'save' } })
  assert.deepEqual(await edit({ backupType: 'full' }, 'backup'), { shownRoom: null, listedRoom: null, params: { roomIds: [0], backupType: 'full' } })
  // Created through the API with a bare roomIds, which runs on room 5 only:
  // re-saving it must not widen it to all rooms.
  assert.deepEqual(await edit({ roomIds: 5, backupType: 'full' }, 'backup'), { shownRoom: 5, listedRoom: 5, params: { roomIds: [5], backupType: 'full' } })
})

// Schedule.vue toasts the error of every task change itself. The API client
// toasted it as well, so a TASK_ROOM_NOT_FOUND 400 (a task whose room was
// deleted, saved again) showed the same red toast twice.
test('task changes leave the error toast to the schedule page', async () => {
  const requests = []
  const record = method => (url, ...rest) => {
    requests.push({ method, url, config: rest[rest.length - 1] })
    return Promise.resolve({ success: true })
  }
  const client = { get: record('get'), post: record('post'), put: record('put'), delete: record('delete') }
  const exports = {}
  runInNewContext(transpile(read('api/task.ts')), {
    exports,
    require: id => {
      assert.equal(id, './client')
      return { __esModule: true, default: client }
    },
  })
  await exports.createTask({ name: 'n', type: 'backup', cronExpression: '0 * * * *', params: {} })
  await exports.updateTask(3, { name: 'n' })
  await exports.deleteTask(3)
  await exports.toggleTask(3, true)
  await exports.executeTask(3)
  assert.deepEqual(requests.map(request => `${request.method} ${request.url}`),
    ['post /tasks', 'put /tasks/3', 'delete /tasks/3', 'post /tasks/3/toggle', 'post /tasks/3/execute'])
  for (const request of requests) {
    assert.equal(request.config?.suppressErrorToast, true, `${request.method} ${request.url}`)
  }

  const view = read('features/system/views/Schedule.vue')
  for (const handler of ['handleSave', 'handleDelete', 'handleToggleStatus', 'handleRunNow']) {
    const body = view.match(new RegExp(`const ${handler} = async[\\s\\S]*?\\r?\\n\\}\\r?\\n`))
    assert.ok(body, `${handler} not found`)
    assert.match(body[0], /catch \(error: any\) \{[\s\S]*message\.error\(error\.message \|\| t\('/, `${handler} shows the error itself`)
  }
})
