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
