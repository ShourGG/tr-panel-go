import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { createContext, runInContext, runInNewContext } from 'node:vm'
import test from 'node:test'

const require = createRequire(import.meta.url)
const ts = require('typescript')
const { createI18n } = require('vue-i18n')

const read = path => readFileSync(new URL(path, import.meta.url), 'utf8')
const transpile = (source, module = ts.ModuleKind.CommonJS) => ts.transpileModule(source, {
  compilerOptions: { module, target: ts.ScriptTarget.ES2022 },
}).outputText
// Values created inside a vm context have foreign prototypes; compare plain copies.
const plain = value => JSON.parse(JSON.stringify(value))

function loadModule(path, context = {}, transform = source => source) {
  const exports = {}
  runInNewContext(transpile(transform(read(path))), { exports, ...context })
  return exports
}

const helpers = loadModule('../../src/features/mods/workshopSearch.ts', { URL, AbortController })
const zhCN = loadModule('../../src/locales/zh-CN.ts').default
const enUS = loadModule('../../src/locales/en-US.ts').default
const workshopView = read('../../src/features/mods/views/Workshop.vue')

const WORKSHOP_ID = '2824688072'
const MESSAGES = { fallback: 'fallback text', network: 'network text' }

test('parseWorkshopIdInput accepts Workshop IDs and steamcommunity links', () => {
  for (const input of [
    WORKSHOP_ID,
    ` ${WORKSHOP_ID} `,
    '123456',
    '12345678901234567890',
    `https://steamcommunity.com/sharedfiles/filedetails/?id=${WORKSHOP_ID}`,
    `https://steamcommunity.com/sharedfiles/filedetails/?id=${WORKSHOP_ID}&searchtext=x`,
    `https://steamcommunity.com/sharedfiles/filedetails/?searchtext=x&id=${WORKSHOP_ID}#comments`,
    `http://www.steamcommunity.com/workshop/filedetails/?id=${WORKSHOP_ID}`,
    `steamcommunity.com/sharedfiles/filedetails/?id=${WORKSHOP_ID}`,
    `HTTPS://STEAMCOMMUNITY.COM/sharedfiles/filedetails/?id=${WORKSHOP_ID}`,
  ]) {
    const expected = /^\s*\d+\s*$/.test(input) ? input.trim() : WORKSHOP_ID
    assert.equal(helpers.parseWorkshopIdInput(input), expected, input)
  }
})

test('parseWorkshopIdInput rejects non-Steam or malformed input', () => {
  for (const input of [
    '',
    '   ',
    'abc',
    '12345',
    '123456789012345678901',
    `${WORKSHOP_ID} extra`,
    `?id=${WORKSHOP_ID}abc`,
    `https://example.com/?id=${WORKSHOP_ID}`,
    `https://steamcommunity.com.evil.example/?id=${WORKSHOP_ID}`,
    `https://steamcommunity.com@evil.example/?id=${WORKSHOP_ID}`,
    `https://evilsteamcommunity.com/?id=${WORKSHOP_ID}`,
    'https://steamcommunity.com/sharedfiles/filedetails/?id=abc',
    'https://steamcommunity.com/sharedfiles/filedetails/?id=12345',
    'https://steamcommunity.com/sharedfiles/filedetails/',
    `ftp://steamcommunity.com/?id=${WORKSHOP_ID}`,
    'javascript:alert(1)',
  ]) {
    assert.equal(helpers.parseWorkshopIdInput(input), null, input)
  }
})

test('missing or invalid key yields a persistent notice and no toast', () => {
  const classify = error => plain(helpers.classifyWorkshopSearchError(error, MESSAGES))
  assert.deepEqual(classify(Object.assign(new Error('x'), { code: 'STEAM_API_KEY_MISSING', status: 503 })),
    { keyNotice: 'missing', toastMessage: null })
  assert.deepEqual(classify(Object.assign(new Error('x'), { code: 'STEAM_API_KEY_INVALID', status: 503 })),
    { keyNotice: 'invalid', toastMessage: null })
  assert.deepEqual(classify(Object.assign(new Error('boom'), { status: 503 })), { keyNotice: null, toastMessage: 'boom' })
  assert.deepEqual(classify(new Error('')), { keyNotice: null, toastMessage: 'fallback text' })
  assert.deepEqual(classify(undefined), { keyNotice: null, toastMessage: 'fallback text' })
  // No HTTP response (network failure or timeout): localized text instead of axios's English message.
  assert.deepEqual(classify(Object.assign(new Error('timeout of 30000ms exceeded'), { status: 0 })),
    { keyNotice: null, toastMessage: 'network text' })
  // An expired session is announced by the API client itself before it redirects to the login page.
  assert.deepEqual(classify(Object.assign(new Error('未授权'), { status: 401 })), { keyNotice: null, toastMessage: null })
})

test('direct install status tolerates a download state that disappeared between polls', () => {
  const installed = new Set(['111111'])
  const state = { status: 'downloading', message: 'working', progress: 40 }
  const resolve = (id, states) => plain(helpers.resolveDirectInstallStatus(id, installed, states))
  assert.deepEqual(resolve('', { [WORKSHOP_ID]: state }), { kind: 'idle' })
  assert.deepEqual(resolve(WORKSHOP_ID, {}), { kind: 'idle' })
  assert.deepEqual(resolve('111111', {}), { kind: 'installed', id: '111111' })
  assert.deepEqual(resolve(WORKSHOP_ID, { [WORKSHOP_ID]: state }), { kind: 'progress', id: WORKSHOP_ID, state })
})

function loadClient() {
  const handlers = {}
  const toasts = []
  const instance = {
    interceptors: {
      request: { use() {} },
      response: { use(onSuccess, onFailure) { Object.assign(handlers, { onSuccess, onFailure }) } },
    },
    request() {}, get() {}, delete() {}, post() {}, put() {}, patch() {},
  }
  loadModule('../../src/api/client.ts', {
    Error, Promise, Blob,
    localStorage: { getItem: () => null, removeItem() {} },
    require(id) {
      if (id === 'axios') return { __esModule: true, default: { create: () => instance } }
      if (id === '@/components/ui/toast') return { message: { error: text => toasts.push(text) } }
      throw new Error(`unexpected import ${id}`)
    },
  }, source => source.replace('import.meta.env.VITE_API_BASE_URL', 'undefined'))
  return { ...handlers, toasts }
}

const keyMissingResponse = { status: 503, data: { success: false, code: 'STEAM_API_KEY_MISSING', error: '未配置 Steam Web API Key' } }

// Unified ApiError contract (toApiError in api/client.ts): message is unchanged,
// code is the body's non-empty string code or else axios' code (never a numeric
// envelope code), status is the HTTP status, 0 when the request got no response.
test('client keeps the backend error code and honours suppressErrorToast', async () => {
  const client = loadClient()
  // The backend's string code wins over axios' ERR_BAD_RESPONSE.
  const suppressed = await client.onFailure({
    config: { suppressErrorToast: true }, response: keyMissingResponse, request: {},
    code: 'ERR_BAD_RESPONSE', message: 'Request failed with status code 503',
  }).catch(error => error)
  assert.ok(suppressed instanceof Error)
  assert.equal(suppressed.code, 'STEAM_API_KEY_MISSING')
  assert.equal(suppressed.status, 503)
  assert.equal(suppressed.message, '未配置 Steam Web API Key')
  assert.equal(client.toasts.length, 0)
  assert.deepEqual(plain(helpers.classifyWorkshopSearchError(suppressed, MESSAGES)), { keyNotice: 'missing', toastMessage: null })

  // Other pages keep their single interceptor toast, now with the code attached.
  const toasted = await client.onFailure({
    config: {}, response: keyMissingResponse, request: {}, code: 'ERR_BAD_RESPONSE', message: 'x',
  }).catch(error => error)
  assert.equal(toasted.code, 'STEAM_API_KEY_MISSING')
  assert.equal(toasted.status, 503)
  assert.deepEqual(client.toasts, ['未配置 Steam Web API Key'])

  // success=false on a 2xx response: body code and the HTTP status.
  const envelope = await client.onSuccess({ status: 200, data: { success: false, code: 'SOME_CODE', error: 'bad' } })
    .catch(error => error)
  assert.ok(envelope instanceof Error)
  assert.equal(envelope.code, 'SOME_CODE')
  assert.equal(envelope.status, 200)
  assert.equal(envelope.message, 'bad')

  const uncoded = await client.onSuccess({ status: 200, data: { success: false, code: '', message: 'nope' } })
    .catch(error => error)
  assert.equal(uncoded.code, undefined)
  assert.equal(uncoded.status, 200)
  assert.equal(uncoded.message, 'nope')

  // Legacy numeric envelope codes never become the error code.
  const legacy = await client.onSuccess({ status: 200, data: { code: 500, message: 'legacy failure' } })
    .catch(error => error)
  assert.equal(legacy.code, undefined)
  assert.equal(legacy.status, 200)
  assert.equal(legacy.message, 'legacy failure')

  const numericBody = await client.onFailure({
    config: { suppressErrorToast: true }, response: { status: 503, data: { code: 503, error: 'Steam 不可用' } }, request: {},
    code: 'ERR_BAD_RESPONSE', message: 'Request failed with status code 503',
  }).catch(error => error)
  assert.equal(numericBody.code, 'ERR_BAD_RESPONSE')
  assert.equal(numericBody.status, 503)
  assert.equal(numericBody.message, 'Steam 不可用')
  assert.deepEqual(plain(helpers.classifyWorkshopSearchError(numericBody, MESSAGES)), { keyNotice: null, toastMessage: 'Steam 不可用' })

  // Transport failures report status 0 and keep axios' code; they are not key problems.
  const network = await client.onFailure({
    config: { suppressErrorToast: true }, request: {}, code: 'ECONNABORTED', message: 'timeout of 30000ms exceeded',
  }).catch(error => error)
  assert.equal(network.status, 0)
  assert.equal(network.code, 'ECONNABORTED')
  assert.equal(network.message, 'timeout of 30000ms exceeded')
  assert.deepEqual(plain(helpers.classifyWorkshopSearchError(network, MESSAGES)), { keyNotice: null, toastMessage: 'network text' })
  assert.equal(client.toasts.length, 1)

  // Expired sessions: HTTP status 401 and no second toast from the page.
  const unauthorized = await client.onFailure({
    config: { suppressErrorToast: true }, response: { status: 401, data: { error: '未授权' } }, request: {},
    code: 'ERR_BAD_REQUEST', message: 'Request failed with status code 401',
  }).catch(error => error)
  assert.equal(unauthorized.code, 'ERR_BAD_REQUEST')
  assert.equal(unauthorized.status, 401)
  assert.equal(unauthorized.message, '未授权')
  assert.deepEqual(plain(helpers.classifyWorkshopSearchError(unauthorized, MESSAGES)), { keyNotice: null, toastMessage: null })
})

// v1.5.6 QA: an /api path without a Gin route (a mistyped endpoint, an old
// bundle calling a removed one) was answered 200 with index.html. The backend
// now answers the JSON 404 below (api/router.go respondAPINotFound, checked in
// router-contract.test.mjs), which the client reports like any other API
// error, with the code for callers.
test('an unknown API path reaches the caller as API_NOT_FOUND', async () => {
  const notFound = { status: 404, data: { success: false, code: 'API_NOT_FOUND', message: '接口不存在' } }
  const client = loadClient()
  const toasted = await client.onFailure({
    config: {}, response: notFound, request: {}, code: 'ERR_BAD_REQUEST', message: 'Request failed with status code 404',
  }).catch(error => error)
  assert.ok(toasted instanceof Error)
  assert.equal(toasted.code, 'API_NOT_FOUND')
  assert.equal(toasted.status, 404)
  assert.equal(toasted.message, '接口不存在')
  assert.deepEqual(client.toasts, ['接口不存在'])

  const quiet = await client.onFailure({
    config: { suppressErrorToast: true }, response: notFound, request: {}, code: 'ERR_BAD_REQUEST', message: 'x',
  }).catch(error => error)
  assert.equal(quiet.code, 'API_NOT_FOUND')
  assert.equal(quiet.status, 404)
  assert.deepEqual(client.toasts, ['接口不存在'])
})

test('client rejects through one ApiError helper on every path', () => {
  const client = read('../../src/api/client.ts')
  assert.match(client, /const toApiError = \(messageText: string, response\?: AxiosResponse, axiosError\?: any\): ApiError =>/)
  // Body string code first, then axios' code; status 0 only when a request was sent.
  assert.match(client, /if \(typeof bodyCode === 'string' && bodyCode\) \{\r?\n\s+apiError\.code = bodyCode\r?\n\s+\} else if \(typeof axiosError\?\.code === 'string' && axiosError\.code\) \{/)
  assert.match(client, /\} else if \(axiosError\?\.request\) \{\r?\n\s+apiError\.status = 0/)
  assert.match(client, /return Promise\.reject\(toApiError\(responseData\.error \|\| responseData\.message \|\| '请求失败', response\)\)/)
  assert.equal(client.match(/return Promise\.reject\(toApiError\(getErrorMessage\(error\), error\.response, error\)\)/g)?.length, 3)
  assert.doesNotMatch(client, /Promise\.reject\(new Error\(/)
})

test('queryMods lets the Workshop page own error UI', async () => {
  const calls = []
  const workshopApi = loadModule('../../src/api/workshop.ts', {
    Promise,
    require(id) {
      assert.equal(id, './client')
      return { __esModule: true, default: config => (calls.push(config), Promise.resolve({})) }
    },
  })
  await workshopApi.queryMods({ searchText: 'a', page: 1, pageSize: 10 })
  assert.equal(calls.length, 1)
  assert.equal(calls[0].url, '/mods/search')
  assert.equal(calls[0].suppressErrorToast, true)
})

test('downloadMod lets the Workshop page own error UI', async () => {
  const calls = []
  const modConfigApi = loadModule('../../src/api/modConfig.ts', {
    Promise,
    require(id) {
      assert.equal(id, './client')
      return { __esModule: true, default: config => (calls.push(config), Promise.resolve({})) }
    },
  })
  await modConfigApi.downloadMod({ workshopId: WORKSHOP_ID, title: WORKSHOP_ID })
  assert.equal(calls.length, 1)
  assert.equal(calls[0].url, '/mods')
  assert.equal(calls[0].method, 'post')
  assert.equal(calls[0].suppressErrorToast, true)
})

function viewBlock(start, end) {
  const from = workshopView.indexOf(start)
  const to = workshopView.indexOf(end, from)
  assert.ok(from >= 0 && to > from, `Workshop.vue block ${start} not found`)
  return transpile(workshopView.slice(from, to), ts.ModuleKind.None)
}

const ref = value => ({ value })

function mountLoadMods(queryMods) {
  const toasts = []
  const context = createContext({
    workshopBlocked: ref(false), loading: ref(false), mods: ref([{ title: 'old' }]), totalMods: ref(7),
    currentPage: ref(1), pageSize: ref(10), searchKeyword: ref(''), sortBy: ref('trend_days'),
    selectedType: ref('all'), modTypeFilter: ref('all'), apiKeyNotice: ref(null), staleResult: ref(null),
    searchRequests: helpers.createLatestRequestTracker(),
    queryMods, classifyWorkshopSearchError: helpers.classifyWorkshopSearchError,
    filterWorkshopModsByType: helpers.filterWorkshopModsByType,
    workshopStaleResult: helpers.workshopStaleResult,
    message: { error: text => toasts.push(text) },
    t: key => key,
  })
  runInContext(viewBlock('const loadMods = async', 'const loadInstalledMods'), context)
  return { loadMods: runInContext('loadMods', context), state: context, toasts }
}

test('Workshop page shows the key notice instead of a toast and clears it after a successful search', async () => {
  const outcomes = [
    Object.assign(new Error('未配置'), { code: 'STEAM_API_KEY_MISSING', status: 503 }),
    Object.assign(new Error('rejected'), { code: 'STEAM_API_KEY_INVALID', status: 503 }),
    { data: { total: 1, items: [{ publishedfileid: WORKSHOP_ID, mod_type: 'server' }] } },
    Object.assign(new Error('Steam Workshop 查询失败'), { status: 503 }),
  ]
  const page = mountLoadMods(async () => {
    const outcome = outcomes.shift()
    if (outcome instanceof Error) throw outcome
    return outcome
  })

  await page.loadMods()
  assert.equal(page.state.apiKeyNotice.value, 'missing')
  assert.deepEqual(page.toasts, [])
  assert.equal(page.state.mods.value.length, 0)
  assert.equal(page.state.totalMods.value, 0)
  assert.equal(page.state.loading.value, false)

  await page.loadMods()
  assert.equal(page.state.apiKeyNotice.value, 'invalid')
  assert.deepEqual(page.toasts, [])

  await page.loadMods()
  assert.equal(page.state.apiKeyNotice.value, null)
  assert.equal(page.state.mods.value.length, 1)

  await page.loadMods()
  assert.equal(page.state.apiKeyNotice.value, null)
  assert.deepEqual(page.toasts, ['Steam Workshop 查询失败'])
})

function mountInstallById({ installed = [], downloading = [], blocked = false, confirm = true, started = true, onDownload } = {}) {
  const downloads = []
  const notices = []
  const context = createContext({
    workshopIdInput: ref(''), workshopIdError: ref(''), directInstallId: ref(''),
    workshopBlocked: ref(blocked), workshopRequirementMessage: ref(''),
    installedMods: ref(new Set(installed)), downloadingMods: ref(new Set(downloading)),
    parseWorkshopIdInput: helpers.parseWorkshopIdInput,
    confirmDialog: async () => confirm,
    performDownload: async (mod, id) => {
      downloads.push({ mod: plain(mod), id })
      onDownload?.(context)
      return started
    },
    message: { warning: text => notices.push(text), info: text => notices.push(text) },
    t: key => key,
  })
  runInContext(viewBlock('const handleInstallByWorkshopId = async', 'const handleOpenInSteam'), context)
  return { install: runInContext('handleInstallByWorkshopId', context), state: context, downloads, notices }
}

test('install by Workshop ID reuses the existing download flow', async () => {
  const page = mountInstallById()
  page.state.workshopIdInput.value = 'https://example.com/?id=2824688072'
  await page.install()
  assert.equal(page.state.workshopIdError.value, 'workshop.installByIdInvalid')
  assert.equal(page.downloads.length, 0)

  page.state.workshopIdInput.value = `https://steamcommunity.com/sharedfiles/filedetails/?id=${WORKSHOP_ID}`
  await page.install()
  assert.equal(page.state.workshopIdError.value, '')
  assert.deepEqual(page.downloads, [{ mod: { publishedfileid: WORKSHOP_ID, title: WORKSHOP_ID }, id: WORKSHOP_ID }])
  assert.equal(page.state.directInstallId.value, WORKSHOP_ID)
  assert.equal(page.state.workshopIdInput.value, '', 'a started download clears the input')

  // A rejected request keeps the input so the user can retry without retyping it.
  const failed = mountInstallById({ started: false })
  failed.state.workshopIdInput.value = ` ${WORKSHOP_ID} `
  await failed.install()
  assert.equal(failed.downloads.length, 1)
  assert.equal(failed.state.workshopIdInput.value, ` ${WORKSHOP_ID} `)

  // Text typed while the request was in flight is not discarded.
  const retyped = mountInstallById({ onDownload: context => { context.workshopIdInput.value = '123456' } })
  retyped.state.workshopIdInput.value = WORKSHOP_ID
  await retyped.install()
  assert.equal(retyped.state.workshopIdInput.value, '123456')

  for (const [options, notice] of [
    [{ installed: [WORKSHOP_ID] }, 'workshop.modAlreadyInstalled'],
    [{ downloading: [WORKSHOP_ID] }, 'workshop.modDownloading'],
    [{ blocked: true }, 'workshop.installComponents'],
  ]) {
    const guarded = mountInstallById(options)
    guarded.state.workshopIdInput.value = WORKSHOP_ID
    await guarded.install()
    assert.deepEqual(guarded.downloads, [])
    assert.deepEqual(guarded.notices, [notice])
  }

  const declined = mountInstallById({ confirm: false })
  declined.state.workshopIdInput.value = WORKSHOP_ID
  await declined.install()
  assert.deepEqual(declined.downloads, [])
})

function mountPerformDownload(downloadMod) {
  const toasts = { success: [], error: [] }
  const context = createContext({
    downloadingMods: ref(new Set()), downloadStates: ref({}),
    ensureRefreshTimer() {}, loadDownloadingMods: async () => {}, loadInstalledMods: async () => {},
    downloadMod, workshopFailureToast: helpers.workshopFailureToast,
    message: { success: text => toasts.success.push(text), error: text => toasts.error.push(text) },
    t: key => key,
  })
  runInContext(viewBlock('const performDownload = async', 'const handleInstallByWorkshopId'), context)
  return { performDownload: runInContext('performDownload', context), state: context, toasts }
}

test('a failed download shows exactly one toast and reports the outcome', async () => {
  const outcomes = [
    Object.assign(new Error('该 MOD 正在下载中，请勿重复提交'), { status: 409 }),
    Object.assign(new Error('timeout of 300000ms exceeded'), { status: 0 }),
    new Error(''),
    Object.assign(new Error('未授权'), { status: 401 }),
    {},
  ]
  const page = mountPerformDownload(async () => {
    const outcome = outcomes.shift()
    if (outcome instanceof Error) throw outcome
    return outcome
  })
  const mod = { publishedfileid: WORKSHOP_ID, title: WORKSHOP_ID }

  assert.equal(await page.performDownload(mod, WORKSHOP_ID), false)
  assert.deepEqual(page.toasts.error, ['该 MOD 正在下载中，请勿重复提交'])
  assert.equal(page.state.downloadingMods.value.has(WORKSHOP_ID), false)

  assert.equal(await page.performDownload(mod, WORKSHOP_ID), false)
  assert.equal(page.toasts.error.at(-1), 'workshop.networkError')

  assert.equal(await page.performDownload(mod, WORKSHOP_ID), false)
  assert.equal(page.toasts.error.at(-1), 'workshop.downloadFailed')
  assert.equal(page.toasts.error.length, 3)

  // The API client already toasts an expired session; the page adds nothing.
  assert.equal(await page.performDownload(mod, WORKSHOP_ID), false)
  assert.equal(page.toasts.error.length, 3)
  assert.equal(page.state.downloadingMods.value.has(WORKSHOP_ID), false)

  assert.equal(await page.performDownload(mod, WORKSHOP_ID), true)
  assert.deepEqual(page.toasts.success, ['workshop.downloadStarted'])
  assert.equal(page.toasts.error.length, 3)
})

const workshopTemplate = workshopView.slice(0, workshopView.indexOf('<script'))
// The page's existing neutral info boxes (filter tip, loading notice) use this palette.
const INFO_BOX_PALETTE = 'bg-primary/10 text-primary-foreground border-primary/20 dark:bg-primary/10 dark:text-primary dark:border-primary/20'

// Returns the whole <div> element of one key notice; the notices are siblings,
// so the element ends at the first closing tag with the same indentation.
function keyNoticeBlock(notice) {
  const at = workshopTemplate.indexOf(`v-if="!workshopBlocked && apiKeyNotice === '${notice}'"`)
  assert.ok(at >= 0, `key notice for ${notice} not found`)
  const from = workshopTemplate.lastIndexOf('<div', at)
  const indent = workshopTemplate.slice(workshopTemplate.lastIndexOf('\n', from) + 1, from)
  const close = `\n${indent}</div>`
  const to = workshopTemplate.indexOf(close, at)
  assert.ok(to > at, `end of the ${notice} key notice not found`)
  return workshopTemplate.slice(from, to + close.length)
}

test('a missing key shows an informational notice for the optional search feature', () => {
  assert.doesNotMatch(workshopTemplate, /apiKeyNotice"/, 'each key state renders its own notice')
  const notice = keyNoticeBlock('missing')
  assert.match(notice, /^<div\s+v-if="[^"]+"\s+role="status"\s/)
  assert.doesNotMatch(notice, /role="alert"|amber|AlertTriangle|destructive/)
  assert.ok(notice.includes(INFO_BOX_PALETTE), 'styled like the page\'s other info boxes')
  assert.ok(workshopTemplate.split(INFO_BOX_PALETTE).length - 1 >= 3, 'filter tip and loading notice keep the shared palette')
  assert.match(notice, /<Info class="h-4 w-4" \/>/)
  assert.match(notice, /:href="STEAM_API_KEY_DOC_URL"[^>]*rel="noopener noreferrer"/)
  // Title, requirements, the setup steps in order, then the no-key alternative.
  const order = ['apiKeyMissingTitle', 'apiKeyMissingAbout', 'apiKeyStepGet', 'apiKeyStepSet', 'apiKeyStepRestart', 'apiKeyMissingInstallById']
    .map(key => notice.indexOf(`t('workshop.${key}')`))
  assert.ok(order.every(index => index >= 0), 'missing-key notice text')
  assert.deepEqual(order, [...order].sort((a, b) => a - b))
  assert.doesNotMatch(notice, /apiKeyInvalid|apiKeyInstallByIdHint/)
})

test('a rejected key keeps the amber warning', () => {
  const notice = keyNoticeBlock('invalid')
  assert.match(notice, /^<div\s+v-if="[^"]+"\s+role="alert"\s/)
  assert.match(notice, /bg-amber-50\/50 text-amber-800 border-amber-200/)
  assert.match(notice, /<AlertTriangle class="h-4 w-4 text-amber-500" \/>/)
  assert.ok(!notice.includes(INFO_BOX_PALETTE))
  assert.match(notice, /:href="STEAM_API_KEY_DOC_URL"[^>]*rel="noopener noreferrer"/)
  for (const key of ['apiKeyInvalidTitle', 'apiKeyStepGet', 'apiKeyStepSet', 'apiKeyStepRestart', 'apiKeyInstallByIdHint']) {
    assert.ok(notice.includes(`t('workshop.${key}')`), key)
  }
  assert.doesNotMatch(notice, /apiKeyMissing/)
})

test('Workshop template renders the install-by-ID entry and the Steam key link', () => {
  assert.match(workshopTemplate, /@click="handleInstallByWorkshopId"/)
  assert.match(workshopTemplate, /v-model="workshopIdInput"/)
  assert.match(workshopView, /import \{[^}]*STEAM_API_KEY_DOC_URL[^}]*\} from '@\/features\/mods\/workshopSearch'/)
  assert.equal(helpers.STEAM_API_KEY_DOC_URL, 'https://steamcommunity.com/dev/apikey')
})

test('missing-key texts present the key as optional in both locales', () => {
  const zh = zhCN.workshop
  const en = enUS.workshop
  assert.match(zh.apiKeyMissingTitle, /你自己的 Steam Web API Key（可选）/)
  assert.match(en.apiKeyMissingTitle, /your own Steam Web API key \(optional\)/)
  for (const title of [zh.apiKeyMissingTitle, en.apiKeyMissingTitle]) {
    assert.doesNotMatch(title, /未配置|不可用|not configured|unavailable/i)
  }
  // Free, not for limited accounts (US$5 spent), and why a secondary account is safer.
  for (const pattern of [/免费/, /受限账号/, /5 美元/, /小号/, /交易报价/, /诈骗/]) {
    assert.match(zh.apiKeyMissingAbout, pattern)
  }
  for (const pattern of [/free/, /limited account/, /US\$5/, /secondary account/, /trade offers/, /scams/]) {
    assert.match(en.apiKeyMissingAbout, pattern)
  }
  // The no-key path names the real install-by-ID control and the anonymous SteamCMD download.
  assert.ok(zh.apiKeyMissingInstallById.includes(`「${zh.installByIdLabel}」`))
  assert.ok(en.apiKeyMissingInstallById.includes(`"${en.installByIdLabel}"`))
  assert.match(zh.apiKeyMissingInstallById, /SteamCMD 匿名下载/)
  assert.match(en.apiKeyMissingInstallById, /anonymously through SteamCMD/)
  // tr.sh [14] asks before a restart that would stop running rooms.
  assert.match(zh.apiKeyStepRestart, /\[14\].*房间/)
  assert.match(en.apiKeyStepRestart, /\[14\].*rooms/)
  // Any panel restart, including one after a manual .env edit, stops every running room.
  assert.match(zh.apiKeyStepRestart, /停止所有运行中的游戏房间/)
  assert.match(en.apiKeyStepRestart, /stops every running game room/)
  // The running panel re-reads .env on every search but only adds variables it does not
  // have yet: a first key works on retry, replacing a key in use needs a restart. The
  // restart is therefore conditional, not the first step.
  assert.match(zh.apiKeyStepRestart, /^点击「重试搜索」/)
  assert.match(zh.apiKeyStepRestart, /首次设置的密钥一般无需重启即可生效/)
  assert.match(zh.apiKeyStepRestart, /仍提示未配置.*更换的是已在使用的密钥.*需要重启面板/)
  assert.match(en.apiKeyStepRestart, /^Click "Retry Search"/)
  assert.match(en.apiKeyStepRestart, /a first key usually works without a restart/)
  assert.match(en.apiKeyStepRestart, /If the notice remains, or you replaced a key that was already in use, the panel has to be restarted/)
  for (const text of [zh.apiKeyStepRestart, en.apiKeyStepRestart]) {
    assert.doesNotMatch(text, /^(重启面板|Restart the panel)/, 'a restart is not required for a first key')
  }
})

test('install-by-ID completion says the mod only reached the mod library', () => {
  const zh = zhCN.workshop.installByIdDone
  const en = enUS.workshop.installByIdDone
  // Like the upload texts: the download only fills the global mod library, and rooms
  // rebuild their Mods folder from their own profile, so never claim it is installed or enabled.
  assert.ok(zh.includes('模组库') && zh.includes('不会自动启用') && zh.includes('启动'), zh)
  assert.ok(en.includes('mod library') && en.includes('not enabled automatically') && en.includes('restart'), en)
  assert.doesNotMatch(zh.replaceAll('不会自动启用', ''), /启用|已安装|enabled\.json/)
  assert.doesNotMatch(en.replaceAll('not enabled automatically', ''), /enabl|is installed|enabled\.json/i)
  assert.ok(zh.includes('新建房间时选择') && zh.includes('纯净版房间不会加载任何模组'), zh)
  assert.ok(en.includes('only be chosen when the room is created') && en.includes('vanilla rooms load no mods'), en)

  const i18n = createI18n({ legacy: false, locale: 'zh-CN', missingWarn: false, fallbackWarn: false, messages: { 'zh-CN': zhCN, 'en-US': enUS } })
  for (const locale of ['zh-CN', 'en-US']) {
    i18n.global.locale.value = locale
    const text = i18n.global.t('workshop.installByIdDone', { id: WORKSHOP_ID })
    assert.ok(text.includes(WORKSHOP_ID) && !text.includes('{id}'), `${locale}: ${text}`)
    const messages = locale === 'zh-CN' ? zhCN : enUS
    assert.equal(i18n.global.t('workshop.apiKeyStepRestart'), messages.workshop.apiKeyStepRestart)
  }
})

test('every workshop string used by the page exists in both locales', () => {
  const keys = [...new Set([...workshopView.matchAll(/\bt\('workshop\.([A-Za-z]+)'/g)].map(match => match[1]))]
  assert.ok(keys.includes('apiKeyMissingTitle') && keys.includes('installByIdLabel'))
  for (const key of keys) {
    assert.equal(typeof zhCN.workshop[key], 'string', `zh-CN workshop.${key}`)
    assert.equal(typeof enUS.workshop[key], 'string', `en-US workshop.${key}`)
  }
  assert.deepEqual(Object.keys(zhCN.workshop).sort(), Object.keys(enUS.workshop).sort())
  for (const locale of [zhCN, enUS]) {
    assert.match(locale.workshop.apiKeyStepSet, /\[14\]/)
    assert.match(locale.workshop.apiKeyStepSet, /\[6\]/)
    assert.match(locale.workshop.apiKeyStepSet, /STEAM_API_KEY=/)
  }
  // The rejected-key notice has its own install-by-ID hint; it must not claim the key is missing.
  assert.doesNotMatch(zhCN.workshop.apiKeyInstallByIdHint, /未配置/)
  assert.doesNotMatch(enUS.workshop.apiKeyInstallByIdHint, /without a key|not configured/i)
})
