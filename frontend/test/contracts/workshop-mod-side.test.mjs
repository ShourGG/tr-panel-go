import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { createContext, runInContext, runInNewContext } from 'node:vm'
import { resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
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

// One mod per side the backend reports (api/mod.go classifyWorkshopModSide).
const PAGE = ['server', 'both', 'client', 'nosync', 'unknown'].map((modType, index) => ({
  publishedfileid: String(1000000 + index),
  mod_type: modType,
}))
const ids = mods => plain(mods).map(mod => mod.mod_type)

test('the "all" type filter really shows every mod', () => {
  assert.deepEqual(ids(helpers.filterWorkshopModsByType(PAGE, 'all')), ['server', 'both', 'client', 'nosync', 'unknown'])
  assert.deepEqual(ids(helpers.filterWorkshopModsByType(PAGE, 'server')), ['server'])
  assert.deepEqual(ids(helpers.filterWorkshopModsByType(PAGE, 'both')), ['both'])
  // A stale or unexpected filter value never hides results.
  assert.deepEqual(ids(helpers.filterWorkshopModsByType(PAGE, 'server_and_both')), ids(PAGE))
  assert.deepEqual(ids(helpers.filterWorkshopModsByType(PAGE, '')), ids(PAGE))
})

test('pagination stays available while the search has results', () => {
  assert.equal(helpers.showWorkshopPagination(false, 37), true)
  assert.equal(helpers.showWorkshopPagination(true, 37), false)
  assert.equal(helpers.showWorkshopPagination(false, 0), false)
})

const ref = value => ({ value })

function viewBlock(start, end) {
  const from = workshopView.indexOf(start)
  const to = workshopView.indexOf(end, from)
  assert.ok(from >= 0 && to > from, `Workshop.vue block ${start} not found`)
  return transpile(workshopView.slice(from, to), ts.ModuleKind.None)
}

function mountLoadMods(selectedType, response) {
  const context = createContext({
    workshopBlocked: ref(false), loading: ref(false), mods: ref([]), totalMods: ref(0),
    currentPage: ref(2), pageSize: ref(10), searchKeyword: ref(''), sortBy: ref('trend_days'),
    selectedType: ref(selectedType), modTypeFilter: ref('all'), apiKeyNotice: ref(null), staleResult: ref(null),
    searchRequests: helpers.createLatestRequestTracker(),
    queryMods: async () => response,
    classifyWorkshopSearchError: helpers.classifyWorkshopSearchError,
    filterWorkshopModsByType: helpers.filterWorkshopModsByType,
    workshopStaleResult: helpers.workshopStaleResult,
    message: { error() {} },
    t: key => key,
  })
  runInContext(viewBlock('const loadMods = async', 'const loadInstalledMods'), context)
  return { loadMods: runInContext('loadMods', context), state: context }
}

test('a page emptied by the type filter keeps the total so pagination stays visible', async () => {
  const clientOnlyPage = { data: { total: 37, items: PAGE.filter(mod => mod.mod_type === 'client') } }
  const page = mountLoadMods('server', clientOnlyPage)
  await page.loadMods()
  assert.equal(page.state.mods.value.length, 0)
  assert.equal(page.state.totalMods.value, 37)
  assert.equal(helpers.showWorkshopPagination(page.state.loading.value, page.state.totalMods.value), true)

  const all = mountLoadMods('all', { data: { total: 37, items: PAGE } })
  await all.loadMods()
  assert.deepEqual(ids(all.state.mods.value), ids(PAGE))
  assert.equal(all.state.modTypeFilter.value, 'all')
})

test('Workshop template keys pagination on the total, not on the filtered page', () => {
  const at = workshopTemplate.indexOf('<!-- 分页 -->')
  assert.ok(at >= 0, 'pagination block not found')
  const paginationOpen = workshopTemplate.slice(at, workshopTemplate.indexOf('>', workshopTemplate.indexOf('<div', at)) + 1)
  assert.match(paginationOpen, /<div v-if="paginationVisible"/)
  assert.doesNotMatch(paginationOpen, /mods\.length/)
  assert.match(workshopScript, /const paginationVisible = computed\(\(\) => showWorkshopPagination\(loading\.value, totalMods\.value\)\)/)

  // An emptied page explains itself instead of offering a pointless retry.
  const emptyState = workshopTemplate.slice(workshopTemplate.indexOf('v-else-if="mods.length === 0"'), at)
  assert.match(emptyState, /paginationVisible \? t\('workshop\.noModsOnPage'\) : t\('workshop\.noModData'\)/)
  assert.match(emptyState, /<Button v-if="!paginationVisible" @click="handleSearch">/)
})

test('Workshop filter defaults to "all" and shows a badge for every side', () => {
  assert.match(workshopTemplate, /<option value="all">\{\{ t\('workshop\.filterAll'\) \}\}<\/option>/)
  assert.doesNotMatch(workshopView, /server_and_both/)
  assert.match(workshopScript, /const selectedType = ref\('all'\)/)
  assert.match(workshopScript, /const modTypeFilter = ref\('all'\)/)
  assert.match(workshopTemplate, /v-if="modTypeFilter !== 'all' && showFilterInfo"/)
  assert.match(workshopTemplate, /v-else-if="mod\.mod_type === 'nosync'"[^>]*>\{\{ t\('workshop\.noSync'\) \}\}<\/Badge>/)
})

// The default "all" filter lists client-only mods too, so phones (the md:hidden
// card list) need the same side badges as the desktop grid.
test('mobile Workshop cards show the mod-side badge', () => {
  const mobile = workshopTemplate.slice(workshopTemplate.indexOf('<div class="md:hidden space-y-4">'))
  assert.ok(mobile.length < workshopTemplate.length, 'mobile card list not found')
  const end = "{{ t('workshop.unknown') }}</Badge>"
  assert.ok(mobile.includes(end), 'mobile side badges not found')
  const badges = mobile.slice(0, mobile.indexOf(end) + end.length)
  for (const [side, label] of [['server', 'serverOnly'], ['both', 'bothSides'], ['client', 'clientOnly'], ['nosync', 'noSync']]) {
    assert.match(badges, new RegExp(`v-(?:else-)?if="mod\\.mod_type === '${side}'"[^>]*>\\{\\{ t\\('workshop\\.${label}'\\) \\}\\}</Badge>`), side)
  }
  assert.match(badges, /<Badge v-else[^>]*>\{\{ t\('workshop\.unknown'\) \}\}<\/Badge>/)
})

function mountDownloadConfirm(answer) {
  const prompts = []
  const downloads = []
  const context = createContext({
    workshopBlocked: ref(false), workshopRequirementMessage: ref(''),
    installedMods: ref(new Set()), downloadingMods: ref(new Set()),
    message: { warning() {}, info() {} },
    confirmDialog: async ({ description }) => { prompts.push(description); return answer },
    performDownload: async (_mod, modId) => { downloads.push(modId) },
    t: (key, named) => named ? `${key}|${JSON.stringify(named)}` : key,
  })
  runInContext(viewBlock('const handleDownloadMod = async', 'const performDownload'), context)
  return { handleDownloadMod: runInContext('handleDownloadMod', context), prompts, downloads }
}

test('downloading a client-only mod warns that a dedicated server does not load it', async () => {
  const confirmed = mountDownloadConfirm(true)
  for (const mod of PAGE) {
    await confirmed.handleDownloadMod({ ...mod, title: `mod-${mod.mod_type}` })
  }
  assert.deepEqual(confirmed.prompts, [
    'workshop.confirmDownload|{"title":"mod-server"}',
    'workshop.confirmDownload|{"title":"mod-both"}',
    'workshop.confirmClientOnlyMod|{"title":"mod-client"}',
    'workshop.confirmDownload|{"title":"mod-nosync"}',
    'workshop.confirmUnknownMod|{"title":"mod-unknown"}',
  ])
  assert.deepEqual(confirmed.downloads, PAGE.map(mod => mod.publishedfileid))

  const declined = mountDownloadConfirm(false)
  await declined.handleDownloadMod({ ...PAGE[2], title: 'mod-client' })
  assert.deepEqual(declined.downloads, [])

  for (const locale of [zhCN, enUS]) {
    assert.match(locale.workshop.confirmClientOnlyMod, /\{title\}/)
  }
  assert.match(zhCN.workshop.confirmClientOnlyMod, /专用服务器不会加载/)
  assert.match(enUS.workshop.confirmClientOnlyMod, /dedicated server does not load/)
})

// api/mod.go sets mod_side_guessed when no tag declares the side and it was
// inferred from topic tags such as "UI" or "Cosmetic". Such a guess can be
// wrong, so the confirm presents it as a possibility, not as the mod's side.
test('a guessed client-only side is confirmed as a possibility', async () => {
  const confirmed = mountDownloadConfirm(true)
  const client = PAGE.find(mod => mod.mod_type === 'client')
  await confirmed.handleDownloadMod({ ...client, title: 'declared', mod_side_guessed: false })
  await confirmed.handleDownloadMod({ ...client, title: 'guessed', mod_side_guessed: true })
  // Results cached before the field existed have no flag; they keep the declared wording.
  await confirmed.handleDownloadMod({ ...client, title: 'legacy' })
  // A guessed "both" side needs no warning.
  await confirmed.handleDownloadMod({ ...PAGE.find(mod => mod.mod_type === 'both'), title: 'guessed-both', mod_side_guessed: true })
  assert.deepEqual(confirmed.prompts, [
    'workshop.confirmClientOnlyMod|{"title":"declared"}',
    'workshop.confirmGuessedClientOnlyMod|{"title":"guessed"}',
    'workshop.confirmClientOnlyMod|{"title":"legacy"}',
    'workshop.confirmDownload|{"title":"guessed-both"}',
  ])
  assert.equal(confirmed.downloads.length, 4)

  for (const locale of [zhCN, enUS]) {
    assert.match(locale.workshop.confirmGuessedClientOnlyMod, /\{title\}/)
  }
  assert.match(zhCN.workshop.confirmGuessedClientOnlyMod, /推测/)
  assert.doesNotMatch(zhCN.workshop.confirmGuessedClientOnlyMod, /标记为仅客户端/)
  assert.match(enUS.workshop.confirmGuessedClientOnlyMod, /may be client-only/)
  assert.doesNotMatch(enUS.workshop.confirmGuessedClientOnlyMod, /is client-only/)
})

// v1.5.6 QA: the cards showed empty outlined badges for mod.tmodloader_version
// (and, on phones, mod.version), which the search API never sent. Every field
// a card reads must come from api/mod.go workshopSearchItem, unless it is only
// the fallback of such a field ("mod.votes_up || mod.votesUp").
test('Workshop cards only read fields the search API sends', () => {
  const backendRoot = process.env.TR_PANEL_BACKEND_ROOT
    ? pathToFileURL(`${resolve(process.env.TR_PANEL_BACKEND_ROOT)}/`)
    : new URL('../../../', import.meta.url)
  const modGo = readFileSync(new URL('api/mod.go', backendRoot), 'utf8')
  const start = modGo.indexOf('func workshopSearchItem(')
  assert.ok(start >= 0, 'api/mod.go has no workshopSearchItem')
  const body = modGo.slice(start, modGo.indexOf('\n}', start))
  const sent = new Set([...body.matchAll(/(?:^\s*|item\[)"(\w+)"(?:\]|:)/gm)].map(match => match[1]))
  for (const field of ['publishedfileid', 'title', 'preview_url', 'views', 'mod_type', 'mod_side_guessed', 'votes_up', 'score']) {
    assert.ok(sent.has(field), `workshopSearchItem field ${field} not found (parsed ${[...sent]})`)
  }

  const cardFields = [...workshopTemplate.matchAll(/\bmod\.(\w+)/g)]
  assert.ok(cardFields.length > 20, 'no card fields found in the Workshop template')
  const unsent = cardFields.filter(match => {
    if (sent.has(match[1])) return false
    const fallbackOf = workshopTemplate.slice(Math.max(0, match.index - 60), match.index).match(/\bmod\.(\w+) (?:\|\| |&& !)$/)
    return !(fallbackOf && sent.has(fallbackOf[1]))
  }).map(match => match[0])
  assert.deepEqual(unsent, [])
})

test('new Workshop strings exist in both locales', () => {
  for (const key of ['noSync', 'noModsOnPage']) {
    assert.equal(typeof zhCN.workshop[key], 'string', `zh-CN workshop.${key}`)
    assert.equal(typeof enUS.workshop[key], 'string', `en-US workshop.${key}`)
  }
  assert.match(zhCN.workshop.noModsOnPage, /翻页/)
  assert.match(enUS.workshop.noModsOnPage, /another page/)
})
