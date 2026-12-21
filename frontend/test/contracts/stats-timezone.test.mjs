import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { runInNewContext } from 'node:vm'
import test from 'node:test'

const require = createRequire(import.meta.url)
const ts = require('typescript')

const read = path => readFileSync(new URL(`../../${path}`, import.meta.url), 'utf8')

// Loads src/api/stats.ts with a client that records each request config.
// globals replaces Intl for the module when given.
const loadStatsApi = (globals = {}) => {
  const requests = []
  const api = config => {
    requests.push(config)
    return Promise.resolve({ success: true })
  }
  const { outputText } = ts.transpileModule(read('src/api/stats.ts'), {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  })
  const exports = {}
  const requireClient = id => {
    assert.equal(id, './client')
    return { __esModule: true, default: api }
  }
  runInNewContext(outputText, { exports, require: requireClient, ...globals })
  return { stats: exports, requests }
}

const fakeIntl = timeZone => ({
  DateTimeFormat: () => ({ resolvedOptions: () => ({ timeZone }) }),
})

test('trend and overview requests carry the browser time zone', async () => {
  const { stats, requests } = loadStatsApi()
  await stats.getTrends({ range: '7d', granularity: 'day' })
  await stats.getStatsOverview()

  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone
  // `0 - x` rather than `-x`: on a UTC machine `-0` would not strictly equal the 0 sent.
  const offset = 0 - new Date().getTimezoneOffset()
  const [trends, overview] = requests
  assert.equal(trends.url, '/stats/trends')
  assert.equal(trends.params.range, '7d')
  assert.equal(trends.params.granularity, 'day')
  assert.equal(trends.params.tz, zone)
  assert.equal(trends.params.tzOffset, offset)
  assert.equal(overview.url, '/stats/overview')
  assert.equal(overview.params.tz, zone)
  assert.equal(overview.params.tzOffset, offset)
})

test('the zone is the IANA name plus the offset in minutes east of UTC', () => {
  const { stats } = loadStatsApi({ Intl: fakeIntl('Asia/Shanghai') })
  // Date.getTimezoneOffset() is UTC minus local time: -480 in UTC+08:00.
  const params = stats.statsTimeZoneParams({ getTimezoneOffset: () => -480 })
  assert.equal(params.tz, 'Asia/Shanghai')
  assert.equal(params.tzOffset, 480)
  assert.equal(stats.statsTimeZoneParams({ getTimezoneOffset: () => 300 }).tzOffset, -300)
})

test('without a usable IANA name only the offset is sent', () => {
  for (const intl of [
    fakeIntl(undefined),
    fakeIntl(''),
    { DateTimeFormat: () => { throw new Error('no Intl time zone support') } },
  ]) {
    const { stats } = loadStatsApi({ Intl: intl })
    const params = stats.statsTimeZoneParams({ getTimezoneOffset: () => 0 })
    assert.equal('tz' in params, false)
    assert.equal(params.tzOffset, 0)
  }
})

test('the stats page loads its trend and overview through these calls', () => {
  const view = read('src/features/system/views/Stats.vue')
  assert.match(view, /getStatsOverview,[\s\S]*getTrends,[\s\S]*from '@\/api\/stats'/)
  assert.match(view, /await getTrends\(\{ range, granularity \}\)/)
  assert.match(view, /await getStatsOverview\(\)/)
})

// The note under the activity chart said the server's time zone, the
// opposite of what the chart does since the trend is built in the browser's
// zone (an admin with a UTC VPS read Shanghai buckets as UTC).
test('the activity chart note names the browser time zone', () => {
  const loadLocale = path => {
    const exports = {}
    const { outputText } = ts.transpileModule(read(path), {
      compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
    })
    runInNewContext(outputText, { exports })
    return exports.default
  }
  const zh = loadLocale('src/locales/zh-CN.ts').stats.activityChartHint
  const en = loadLocale('src/locales/en-US.ts').stats.activityChartHint
  assert.doesNotMatch(zh, /服务器/)
  assert.match(zh, /浏览器/)
  assert.doesNotMatch(en, /server/i)
  assert.match(en, /browser/i)
  assert.match(read('src/features/system/views/Stats.vue'), /t\('stats\.activityChartHint'\)/)
})
