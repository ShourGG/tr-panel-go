import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { runInNewContext } from 'node:vm'
import test from 'node:test'

const require = createRequire(import.meta.url)
const ts = require('typescript')
const { createI18n } = require('vue-i18n')

const read = path => readFileSync(new URL(`../../${path}`, import.meta.url), 'utf8')
const loadModule = path => {
  const exports = {}
  const { outputText } = ts.transpileModule(read(path), {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  })
  runInNewContext(outputText, { exports })
  return exports
}
const between = (source, start, end) => {
  const from = source.indexOf(start)
  const to = source.indexOf(end, from)
  assert.ok(from >= 0 && to > from, `cannot slice ${start} .. ${end}`)
  return source.slice(from, to)
}

const { formatDuration } = loadModule('src/utils/duration.ts')
const t = (key, named) => (named ? `${key}|${JSON.stringify(named)}` : key)

test('play time keeps seconds and never rounds a partial minute up', () => {
  assert.equal(formatDuration(0, t), 'stats.durationSeconds|{"seconds":0}')
  assert.equal(formatDuration(59.9, t), 'stats.durationSeconds|{"seconds":59}')
  assert.equal(formatDuration(60, t), 'stats.durationMinutes|{"minutes":1}')
  // The player list used Math.round(playTime / 60): 90 s showed as 2 minutes.
  assert.equal(formatDuration(90, t), 'stats.durationMinutes|{"minutes":1}')
  assert.equal(formatDuration(3599, t), 'stats.durationMinutes|{"minutes":59}')
  assert.equal(formatDuration(3600, t), 'stats.durationHoursOnly|{"hours":1}')
  assert.equal(formatDuration(3660, t), 'stats.durationHours|{"hours":1,"minutes":1}')
  assert.equal(formatDuration(86400, t), 'stats.durationDaysOnly|{"days":1}')
  assert.equal(formatDuration(90061, t), 'stats.durationDays|{"days":1,"hours":1}')
})

test('missing or invalid play time is shown as zero seconds', () => {
  for (const value of [undefined, null, Number.NaN, -5, Number.POSITIVE_INFINITY]) {
    assert.equal(formatDuration(value, t), 'stats.durationSeconds|{"seconds":0}', String(value))
  }
})

test('duration messages render in both locales', () => {
  const zh = loadModule('src/locales/zh-CN.ts').default
  const en = loadModule('src/locales/en-US.ts').default
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', missingWarn: false, fallbackWarn: false, messages: { 'zh-CN': zh, 'en-US': en } })
  const translate = (key, named) => i18n.global.t(key, named)
  assert.equal(formatDuration(45, translate), '45 秒')
  assert.equal(formatDuration(3660, translate), '1 小时 1 分钟')
  assert.equal(formatDuration(90061, translate), '1 天 1 小时')
  i18n.global.locale.value = 'en-US'
  assert.equal(formatDuration(45, translate), '45 sec')
  assert.equal(formatDuration(3660, translate), '1 hr 1 min')
})

// Field names of GET /players rows, from the Go struct's json tags. An
// omitempty field may be absent, so the TypeScript property is optional.
const goPlayerListFields = () => {
  const struct = between(read('../api/player.go'), 'type PlayerListItem struct {', '\n}')
  const fields = new Map()
  for (const match of struct.matchAll(/json:"([^",]+)(,omitempty)?"/g)) {
    fields.set(match[1], Boolean(match[2]))
  }
  assert.ok(fields.size > 0, 'no json tags found in PlayerListItem')
  return fields
}

const tsPlayerListFields = () => {
  const block = between(read('src/api/player.ts'), 'export interface PlayerListItem {', '\n}')
  const fields = new Map()
  for (const match of block.matchAll(/^\s+(\w+)(\?)?:/gm)) {
    fields.set(match[1], Boolean(match[2]))
  }
  return fields
}

test('the frontend player list type matches the backend json fields', () => {
  const goFields = goPlayerListFields()
  const tsFields = tsPlayerListFields()
  assert.deepEqual([...tsFields.keys()].sort(), [...goFields.keys()].sort())
  for (const [name, omitEmpty] of goFields) {
    assert.equal(tsFields.get(name), omitEmpty, `${name}: optional in TypeScript iff omitempty in Go`)
  }
  assert.equal(goFields.get('playTime'), false, 'playTime is always present')
})

test('the player list reads only backend fields and shows play time with the shared formatter', () => {
  const view = read('src/features/players/views/PlayerList.vue')
  const goFields = goPlayerListFields()
  const used = new Set([...view.matchAll(/\b(?:player|p)\.(\w+)/g)].map(match => match[1]))
  for (const name of used) {
    assert.ok(goFields.has(name), `PlayerList.vue reads player.${name}, which GET /players does not return`)
  }
  assert.ok(used.has('playTime'))
  assert.match(view, /import \{ formatDuration \} from '@\/utils\/duration'/)
  assert.match(view, /formatDuration\(player\.playTime, t\)/)
  assert.doesNotMatch(view, /Math\.round\([^)]*playTime/)
  assert.match(view, /ref<PlayerListItem\[\]>/)

  const stats = read('src/features/system/views/Stats.vue')
  assert.match(stats, /from '@\/utils\/duration'/)
  assert.doesNotMatch(stats, /t\('stats\.durationMinutes'/, 'Stats.vue must not keep its own copy of the formatter')
})

// Every column of the three player tables reads the field its header names.
// The "最后所在房间" (players.lastRoom) column used to show
// formatTime(player.lastSeen), a time, instead of the room.
const tableColumns = (view, startMarker, endMarker) => {
  const table = between(view, startMarker, endMarker)
  const headers = [...between(table, '<thead', '</thead>').matchAll(/<th\b[^>]*>([\s\S]*?)<\/th>/g)]
    .map(match => (match[1].match(/t\('([^']+)'\)/) || [])[1])
  const row = between(table, '<tr v-for=', '</tr>')
  const cells = [...row.matchAll(/<td\b[^>]*>([\s\S]*?)<\/td>/g)].map(match => match[1])
  assert.equal(cells.length, headers.length, `${startMarker}: ${headers.length} headers, ${cells.length} cells`)
  return headers.map((header, index) => ({ header, cell: cells[index] }))
}

const columnField = {
  'players.playerName': /player\.name\b/,
  'players.room': /player\.roomName\b/,
  'players.lastRoom': /player\.roomName\b/,
  'players.joinTime': /player\.joinTime\b/,
  'players.playtime': /player\.playTime\b/,
  'players.banReason': /player\.banReason\b/,
  'players.banTime': /player\.banTime\b/,
}

test('each player table column reads the field its header names', () => {
  const view = read('src/features/players/views/PlayerList.vue')
  const tables = {
    online: tableColumns(view, '<!-- Online Players -->', '<!-- All Players -->'),
    all: tableColumns(view, '<!-- All Players -->', '<!-- Banned Players -->'),
    banned: tableColumns(view, '<!-- Banned Players -->', '</Card>'),
  }
  for (const [name, columns] of Object.entries(tables)) {
    for (const { header, cell } of columns) {
      if (columnField[header]) assert.match(cell, columnField[header], `${name} table, column ${header}`)
    }
  }

  const lastRoom = tables.all.find(column => column.header === 'players.lastRoom')
  assert.ok(lastRoom, 'the all-players table has a last room column')
  assert.match(lastRoom.cell, /player\.roomId\b/)
  assert.doesNotMatch(lastRoom.cell, /lastSeen|joinTime|formatTime/, 'the last room column must not show a time')

  const zh = loadModule('src/locales/zh-CN.ts').default
  const en = loadModule('src/locales/en-US.ts').default
  assert.equal(zh.players.lastRoom, '最后所在房间')
  assert.equal(en.players.lastRoom, 'Last Room')
  // GET /players returns the room the row was last in (see
  // TestGetPlayersReturnsLastRoomAfterLeaving in api/).
  const goFields = goPlayerListFields()
  assert.equal(goFields.get('roomId'), false, 'roomId is always present')
  assert.equal(goFields.get('roomName'), false, 'roomName is always present')
})

test('a banned player who is still online can be unbanned from the online table', () => {
  const view = read('src/features/players/views/PlayerList.vue')
  const actions = tableColumns(view, '<!-- Online Players -->', '<!-- All Players -->')
    .find(column => column.header === 'common.actions').cell
  assert.match(actions, /v-if="player\.banned"[^>]*@click="handleUnban\(player\)"/)
  assert.match(actions, /v-else[^>]*@click="handleToggleBan\(player\)"/)
  assert.match(actions, /handleKick\(player\)/)
})

// The badge next to "Online" is a status, so it reads "Banned" / "已封禁",
// not the ban action's verb, which looked like a button.
test('a banned player is marked with a status word, not the ban action label', () => {
  const view = read('src/features/players/views/PlayerList.vue')
  const statusCells = [
    tableColumns(view, '<!-- Online Players -->', '<!-- All Players -->'),
    tableColumns(view, '<!-- All Players -->', '<!-- Banned Players -->'),
  ].map(columns => columns.find(column => column.header === 'common.status').cell)
  for (const cell of statusCells) {
    assert.match(cell, /<Badge v-if="player\.banned"[^>]*>\{\{ t\('players\.bannedStatus'\) \}\}<\/Badge>/)
    assert.doesNotMatch(cell, /t\('common\.ban'\)/)
  }
  const zh = loadModule('src/locales/zh-CN.ts').default
  const en = loadModule('src/locales/en-US.ts').default
  assert.equal(zh.players.bannedStatus, '已封禁')
  assert.equal(en.players.bannedStatus, 'Banned')
})

// Loads src/api/player.ts with a client that records each POST.
const loadPlayerApi = () => {
  const requests = []
  const client = {
    post: (url, data, config) => {
      requests.push({ url, data, config })
      return Promise.resolve({ success: true })
    },
  }
  const { outputText } = ts.transpileModule(read('src/api/player.ts'), {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  })
  const exports = {}
  const requireClient = id => {
    assert.equal(id, './client')
    return { __esModule: true, default: client }
  }
  runInNewContext(outputText, { exports, require: requireClient })
  return { playerApi: exports, requests }
}

// The online list of one room shows a player in that room even when a
// same-named player joined another room later. Kick, ban and unban sent only
// the player id and went to that other room's server.
test('kick, ban and unban name the room of the row they are clicked in', async () => {
  const { playerApi, requests } = loadPlayerApi()
  await playerApi.kickPlayer(7, 2)
  await playerApi.banPlayer(7, 'griefing', 2)
  await playerApi.unbanPlayer(7, 2)
  await playerApi.kickPlayer(8)
  await playerApi.kickPlayer(9, 0)
  assert.deepEqual(requests.map(request => request.url),
    ['/players/7/kick', '/players/7/ban', '/players/7/unban', '/players/8/kick', '/players/9/kick'])
  for (const request of requests.slice(0, 3)) {
    assert.deepEqual({ ...request.config.params }, { roomId: 2 }, request.url)
  }
  assert.deepEqual({ ...requests[1].data }, { reason: 'griefing' })
  assert.equal(requests[3].config.params, undefined, 'no room: the backend picks the room')
  assert.equal(requests[4].config.params, undefined, 'room 0 is no room')
  for (const request of requests) {
    // PlayerList toasts the error itself.
    assert.equal(request.config.suppressErrorToast, true, request.url)
  }

  const view = read('src/features/players/views/PlayerList.vue')
  assert.match(view, /kickPlayer\(player\.id, player\.roomId\)/)
  assert.match(view, /banPlayer\(currentPlayer\.value\.id, banReason\.value, currentPlayer\.value\.roomId\)/)
  assert.match(view, /unbanPlayer\(player\.id, player\.roomId\)/)
  assert.match(view, /failed: text => message\.error\(text \|\| t\('common\.error'\)\)/)
})

// Runs runPlayerAction from src/features/players/utils/playerAction.ts with
// handlers that record what the view would do.
const runAction = async request => {
  const { runPlayerAction } = loadModule('src/features/players/utils/playerAction.ts')
  const calls = []
  const outcome = await runPlayerAction(request, {
    succeeded: () => calls.push('succeeded'),
    failed: text => calls.push(`failed:${text}`),
    reload: () => calls.push('reload'),
  })
  return { outcome, calls }
}

// The backend refuses an action with 409 "玩家所在房间已变化，请重试" when
// the player left the row's room. The list only toasted it: the row and the
// open ban dialog kept the old room, so every retry got the same 409 until
// the next background refresh, and the ban dialog never recovered.
test('a refused player action reloads the list and reports a stale row', async () => {
  const apiError = (text, status) => Object.assign(new Error(text), { status })

  let result = await runAction(() => Promise.reject(apiError('玩家所在房间已变化，请重试', 409)))
  assert.equal(result.outcome, 'stale')
  assert.deepEqual(result.calls, ['failed:玩家所在房间已变化，请重试', 'reload'])

  result = await runAction(() => Promise.reject(apiError('目标房间当前未运行', 400)))
  assert.equal(result.outcome, 'failed')
  assert.deepEqual(result.calls, ['failed:目标房间当前未运行', 'reload'])

  // A request that got no response (status 0) is not a stale row.
  result = await runAction(() => Promise.reject(apiError('', 0)))
  assert.equal(result.outcome, 'failed')
  assert.deepEqual(result.calls, ['failed:', 'reload'])

  result = await runAction(() => Promise.reject(undefined))
  assert.equal(result.outcome, 'failed')
  assert.deepEqual(result.calls, ['failed:', 'reload'])

  result = await runAction(() => Promise.resolve({ success: false, message: 'no' }))
  assert.equal(result.outcome, 'failed')
  assert.deepEqual(result.calls, ['failed:no', 'reload'])

  result = await runAction(() => Promise.resolve({ success: true }))
  assert.equal(result.outcome, 'done')
  assert.deepEqual(result.calls, ['succeeded', 'reload'])
})

test('kick, ban and unban go through runPlayerAction and the ban dialog closes on a stale row', () => {
  const view = read('src/features/players/views/PlayerList.vue')
  assert.match(view, /import \{ runPlayerAction, type PlayerActionHandlers \} from '@\/features\/players\/utils\/playerAction'/)
  assert.match(view, /reload: \(\) => loadPlayers\(\)/)

  const handler = name => between(view, `const ${name} = async`, '\n}')
  for (const [name, call] of [
    ['handleKick', 'kickPlayer('],
    ['handleBanSubmit', 'banPlayer('],
    ['handleUnban', 'unbanPlayer('],
  ]) {
    const body = handler(name)
    assert.match(body, /runPlayerAction\(/, name)
    assert.ok(body.includes(call), `${name} calls ${call}`)
    assert.match(body, /,\s*playerActionHandlers\s*\)/, name)
    assert.doesNotMatch(body, /message\.(error|success)\(/, `${name} leaves the toasts to playerActionHandlers`)
  }
  // Only an ordinary failure keeps the dialog open for a retry; a stale row
  // must be acted on again from the reloaded list.
  assert.match(handler('handleBanSubmit'), /if \(outcome !== 'failed'\) banModalVisible\.value = false/)
})
