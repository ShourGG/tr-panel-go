import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { createContext, runInContext, runInNewContext } from 'node:vm'
import test from 'node:test'

const require = createRequire(import.meta.url)
const ts = require('typescript')

const read = path => readFileSync(new URL(path, import.meta.url), 'utf8')
const transpile = (source, module = ts.ModuleKind.CommonJS) => ts.transpileModule(source, {
  compilerOptions: { module, target: ts.ScriptTarget.ES2022 },
}).outputText
// Values created inside a vm context have foreign prototypes; compare plain copies.
const plain = value => JSON.parse(JSON.stringify(value))

function loadModule(path, context = {}) {
  const exports = {}
  runInNewContext(transpile(read(path)), { exports, ...context })
  return exports
}

const helpers = loadModule('../../src/features/mods/workshopSearch.ts', { URL, AbortController })
const zhCN = loadModule('../../src/locales/zh-CN.ts').default
const enUS = loadModule('../../src/locales/en-US.ts').default
const workshopView = read('../../src/features/mods/views/Workshop.vue')
const workshopTemplate = workshopView.slice(0, workshopView.indexOf('<script'))
const workshopScript = workshopView.slice(workshopView.indexOf('<script'))

function viewBlock(start, end) {
  const from = workshopView.indexOf(start)
  const to = workshopView.indexOf(end, from)
  assert.ok(from >= 0 && to > from, `Workshop.vue block ${start} not found`)
  return transpile(workshopView.slice(from, to), ts.ModuleKind.None)
}

const ref = value => ({ value })

function deferred() {
  let resolve
  let reject
  const promise = new Promise((onResolve, onReject) => { resolve = onResolve; reject = onReject })
  return { promise, resolve, reject }
}

// Mounts loadMods with a queryMods whose responses the test settles by hand.
function mountLoadMods() {
  const calls = []
  const toasts = []
  const context = createContext({
    workshopBlocked: ref(false), loading: ref(false), mods: ref([]), totalMods: ref(0),
    currentPage: ref(1), pageSize: ref(10), searchKeyword: ref(''), sortBy: ref('trend_days'),
    selectedType: ref('all'), modTypeFilter: ref('all'), apiKeyNotice: ref(null), staleResult: ref(null),
    searchRequests: helpers.createLatestRequestTracker(),
    queryMods: params => {
      const call = deferred()
      calls.push({ params, ...call })
      return call.promise
    },
    classifyWorkshopSearchError: helpers.classifyWorkshopSearchError,
    filterWorkshopModsByType: helpers.filterWorkshopModsByType,
    workshopStaleResult: helpers.workshopStaleResult,
    message: { error: text => toasts.push(text) },
    t: key => key,
  })
  runInContext(viewBlock('const loadMods = async', 'const loadInstalledMods'), context)
  return { loadMods: runInContext('loadMods', context), state: context, calls, toasts }
}

const page = (...ids) => ({ data: { total: 40, items: ids.map(id => ({ publishedfileid: id, mod_type: 'server' })) } })
const shownIds = state => plain(state.mods.value).map(mod => mod.publishedfileid)

test('a slower older search never replaces the newest results', async () => {
  const view = mountLoadMods()
  view.state.searchKeyword.value = 'cal'
  const older = view.loadMods()
  view.state.searchKeyword.value = 'calamity'
  const newer = view.loadMods()

  assert.equal(view.calls.length, 2)
  assert.equal(view.calls[0].params.searchText, 'cal')
  assert.equal(view.calls[1].params.searchText, 'calamity')
  // Starting a search aborts the one it replaces.
  assert.equal(view.calls[0].params.signal.aborted, true)
  assert.equal(view.calls[1].params.signal.aborted, false)

  // The older response arrives first: it is dropped and the newer search keeps loading.
  view.calls[0].resolve(page('old-1', 'old-2'))
  await older
  assert.deepEqual(shownIds(view.state), [])
  assert.equal(view.state.loading.value, true)

  view.calls[1].resolve(page('new-1'))
  await newer
  assert.deepEqual(shownIds(view.state), ['new-1'])
  assert.equal(view.state.loading.value, false)
})

test('an older search that finishes last does not overwrite the page', async () => {
  const view = mountLoadMods()
  view.state.currentPage.value = 1
  const older = view.loadMods()
  view.state.currentPage.value = 2
  const newer = view.loadMods()

  view.calls[1].resolve(page('page-2'))
  await newer
  assert.deepEqual(shownIds(view.state), ['page-2'])
  assert.equal(view.state.loading.value, false)

  view.calls[0].resolve({ data: { total: 99, items: [{ publishedfileid: 'page-1', mod_type: 'server' }], stale: true, cachedAt: '2026-12-18T10:00:00Z' } })
  await older
  assert.deepEqual(shownIds(view.state), ['page-2'])
  assert.equal(view.state.totalMods.value, 40)
  assert.equal(view.state.staleResult.value, null)
  assert.equal(view.state.loading.value, false)
})

test('errors of a replaced search are ignored', async () => {
  const view = mountLoadMods()
  const older = view.loadMods()
  const newer = view.loadMods()

  view.calls[1].resolve(page('kept'))
  await newer
  // The aborted request rejects (axios ERR_CANCELED) after the newer one finished.
  view.calls[0].reject(Object.assign(new Error('canceled'), { code: 'ERR_CANCELED', status: 0 }))
  await older
  assert.deepEqual(view.toasts, [])
  assert.deepEqual(shownIds(view.state), ['kept'])
  assert.equal(view.state.apiKeyNotice.value, null)

  // A key error of a replaced search does not raise the notice either.
  const keyView = mountLoadMods()
  const stale = keyView.loadMods()
  const current = keyView.loadMods()
  keyView.calls[0].reject(Object.assign(new Error('rejected'), { code: 'STEAM_API_KEY_INVALID', status: 503 }))
  await stale
  assert.equal(keyView.state.apiKeyNotice.value, null)
  assert.equal(keyView.state.loading.value, true)
  keyView.calls[1].reject(Object.assign(new Error('Steam Workshop 查询失败'), { status: 503 }))
  await current
  assert.deepEqual(keyView.toasts, ['Steam Workshop 查询失败'])
  assert.equal(keyView.state.loading.value, false)
})

test('the latest request tracker aborts and outdates earlier requests', () => {
  const tracker = helpers.createLatestRequestTracker()
  const first = tracker.begin()
  assert.equal(first.isLatest(), true)
  const second = tracker.begin()
  assert.equal(first.isLatest(), false)
  assert.equal(first.signal.aborted, true)
  assert.equal(second.isLatest(), true)
  tracker.cancel()
  assert.equal(second.isLatest(), false)
  assert.equal(second.signal.aborted, true)
})

test('Workshop page aborts its search when it is closed', () => {
  assert.match(workshopScript, /const searchRequests = createLatestRequestTracker\(\)/)
  const unmount = workshopScript.slice(workshopScript.indexOf('onUnmounted('))
  assert.match(unmount.slice(0, unmount.indexOf('})')), /searchRequests\.cancel\(\)/)
})

test('stale results are recognised with their cache time', () => {
  const stale = helpers.workshopStaleResult({ stale: true, cachedAt: '2026-12-18T10:00:00+08:00' })
  assert.equal(stale.cachedAt.getTime(), Date.parse('2026-12-18T10:00:00+08:00'))
  assert.deepEqual(plain(helpers.workshopStaleResult({ stale: true })), { cachedAt: null })
  assert.deepEqual(plain(helpers.workshopStaleResult({ stale: true, cachedAt: 'not a date' })), { cachedAt: null })
  for (const live of [{ total: 1, items: [] }, { stale: false, cachedAt: '2026-12-18T10:00:00Z' }, { stale: 'true' }, null, undefined, []]) {
    assert.equal(helpers.workshopStaleResult(live), null, JSON.stringify(live))
  }
})

test('stale results show a marker until live results or an error replace them', async () => {
  const view = mountLoadMods()
  const first = view.loadMods()
  view.calls[0].resolve({ data: { total: 1, items: [{ publishedfileid: 'cached', mod_type: 'server' }], stale: true, cachedAt: '2026-12-18T02:00:00Z' } })
  await first
  assert.equal(view.state.staleResult.value.cachedAt.getTime(), Date.parse('2026-12-18T02:00:00Z'))
  assert.deepEqual(shownIds(view.state), ['cached'])

  const second = view.loadMods()
  view.calls[1].resolve(page('live'))
  await second
  assert.equal(view.state.staleResult.value, null)

  const third = view.loadMods()
  view.calls[2].resolve({ data: { total: 1, items: [], stale: true, cachedAt: '2026-12-18T02:00:00Z' } })
  await third
  const fourth = view.loadMods()
  view.calls[3].reject(Object.assign(new Error('Steam Workshop 查询失败'), { status: 503 }))
  await fourth
  assert.equal(view.state.staleResult.value, null)
})

test('Workshop template shows the stale marker with the cache time', () => {
  // Hidden while a new search loads: the results it describes are not shown then.
  const at = workshopTemplate.indexOf('v-if="!workshopBlocked && !loading && staleResult"')
  assert.ok(at >= 0, 'stale marker not found')
  const marker = workshopTemplate.slice(workshopTemplate.lastIndexOf('<div', at), workshopTemplate.indexOf('</div>', at))
  assert.match(marker, /role="status"/)
  assert.match(marker, /t\('workshop\.staleResults', \{ time: formatCachedAt\(staleResult\.cachedAt\) \}\)/)
  assert.match(marker, /t\('workshop\.staleResultsUnknownTime'\)/)
  assert.match(workshopScript, /staleResult\.value = workshopStaleResult\(res\.data\)/)

  for (const locale of [zhCN, enUS]) {
    assert.match(locale.workshop.staleResults, /\{time\}/)
    assert.equal(typeof locale.workshop.staleResultsUnknownTime, 'string')
  }
  assert.match(zhCN.workshop.staleResults, /可能不是最新（缓存于 \{time\}）/)
  assert.match(zhCN.workshop.staleResultsUnknownTime, /可能不是最新/)
  assert.match(enUS.workshop.staleResults, /may be out of date/)
})

// The side badge chain of one card list, evaluated like Vue would.
function sideBadge(listStart, mod) {
  const from = workshopTemplate.indexOf(listStart)
  assert.ok(from >= 0, `${listStart} not found`)
  const end = "{{ t('workshop.unknown') }}</Badge>"
  assert.ok(workshopTemplate.indexOf(end, from) > from, `side badges of ${listStart} not found`)
  const block = workshopTemplate.slice(from, workshopTemplate.indexOf(end, from) + end.length)
  const badges = [...block.matchAll(/<Badge\s+(v-if|v-else-if|v-else)(?:="([^"]*)")?([^>]*)>\{\{ t\('workshop\.(\w+)'\) \}\}<\/Badge>/g)]
  assert.ok(badges.length >= 5, `side badges of ${listStart} not found`)
  for (const [, directive, condition, attributes, label] of badges) {
    if (directive === 'v-else' || runInNewContext(condition, { mod })) {
      return { label, attributes }
    }
  }
  return null
}

const CARD_LISTS = ['<!-- 模组类型标签 -->', '<div class="md:hidden space-y-4">']

test('a guessed client-only side looks different from a declared one', () => {
  for (const list of CARD_LISTS) {
    const guessed = sideBadge(list, { mod_type: 'client', mod_side_guessed: true })
    assert.equal(guessed.label, 'clientOnlyGuessed', list)
    assert.match(guessed.attributes, /:title="t\('workshop\.clientOnlyGuessedHint'\)"/, list)
    assert.match(guessed.attributes, /border-dashed/, list)

    for (const declared of [{ mod_type: 'client', mod_side_guessed: false }, { mod_type: 'client' }]) {
      const badge = sideBadge(list, declared)
      assert.equal(badge.label, 'clientOnly', `${list} ${JSON.stringify(declared)}`)
      assert.doesNotMatch(badge.attributes, /border-dashed/)
    }
    // Other sides keep their badges; a guessed "both" needs no warning.
    assert.equal(sideBadge(list, { mod_type: 'both', mod_side_guessed: true }).label, 'bothSides')
    assert.equal(sideBadge(list, { mod_type: 'server' }).label, 'serverOnly')
    assert.equal(sideBadge(list, { mod_type: 'nosync' }).label, 'noSync')
    assert.equal(sideBadge(list, { mod_type: 'unknown' }).label, 'unknown')
  }

  assert.equal(zhCN.workshop.clientOnlyGuessed, '可能仅客户端')
  assert.match(zhCN.workshop.clientOnlyGuessedHint, /根据标签推测/)
  assert.match(enUS.workshop.clientOnlyGuessed, /^Possibly /)
  assert.match(enUS.workshop.clientOnlyGuessedHint, /guessed from its tags/)
  // The confirm before downloading already distinguishes the two (workshop-mod-side.test.mjs).
  assert.match(workshopScript, /mod\.mod_side_guessed === true \? 'workshop\.confirmGuessedClientOnlyMod' : 'workshop\.confirmClientOnlyMod'/)
})

test('workshop locales keep exactly the same keys', () => {
  assert.deepEqual(Object.keys(zhCN.workshop).sort(), Object.keys(enUS.workshop).sort())
})
