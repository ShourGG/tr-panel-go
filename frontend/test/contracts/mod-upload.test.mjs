import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { createContext, runInContext, runInNewContext } from 'node:vm'
import test from 'node:test'

const require = createRequire(import.meta.url)
const ts = require('typescript')
const { createI18n } = require('vue-i18n')

const read = path => readFileSync(new URL(`../../src/${path}`, import.meta.url), 'utf8')
const transpile = (source, compilerOptions = { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 }) =>
  ts.transpileModule(source, { compilerOptions }).outputText
const loadModule = (path, sandbox = {}, transform = source => source) => {
  const exports = {}
  runInNewContext(transpile(transform(read(path))), { exports, ...sandbox })
  return exports
}
// Values created inside a vm have foreign prototypes; compare their JSON shape.
const plain = value => JSON.parse(JSON.stringify(value))
const between = (source, start, end) => {
  const from = source.indexOf(start)
  const to = source.indexOf(end, from)
  assert.ok(from >= 0 && to > from, `cannot slice ${start} .. ${end}`)
  return source.slice(from, to)
}

const t = (key, named) => named ? `${key}|${JSON.stringify(named)}` : key
const { modUploadErrorMessage, modUploadSuccessMessage, uploadedModName } = loadModule('features/mods/utils/modUpload.ts')

test('axios timeouts map to the timeout message', () => {
  assert.equal(modUploadErrorMessage({ code: 'ECONNABORTED', message: 'timeout of 300000ms exceeded' }, t), 'mods.uploadErrorTimeout')
  assert.equal(modUploadErrorMessage({ code: 'ETIMEDOUT', message: 'timeout of 300000ms exceeded' }, t), 'mods.uploadErrorTimeout')
})

test('dropped connections map to the network message', () => {
  assert.equal(modUploadErrorMessage({ code: 'ERR_NETWORK', message: 'Network Error' }, t), 'mods.uploadErrorNetwork')
  // A browser abort is also ECONNABORTED but is not a timeout.
  assert.equal(modUploadErrorMessage({ code: 'ECONNABORTED', message: 'Request aborted' }, t), 'mods.uploadErrorNetwork')
})

test('HTTP 413 maps to the too-large message', () => {
  assert.equal(modUploadErrorMessage({ code: 'ERR_BAD_REQUEST', status: 413, message: 'Request failed with status code 413' }, t), 'mods.uploadErrorTooLarge')
  assert.equal(modUploadErrorMessage({ code: 'ERR_BAD_REQUEST', status: 413, message: '' }, t), 'mods.uploadErrorTooLarge')
  // A JSON 413 from the panel itself names its own limit; do not blame a reverse proxy.
  assert.equal(modUploadErrorMessage({ code: 'ERR_BAD_REQUEST', status: 413, message: '文件过大' }, t), '文件过大')
})

test('server error text is passed through', () => {
  assert.equal(modUploadErrorMessage({ code: 'ERR_BAD_REQUEST', status: 400, message: '只能上传 .tmod 文件' }, t), '只能上传 .tmod 文件')
  assert.equal(modUploadErrorMessage({ code: 'ERR_BAD_RESPONSE', status: 500, message: '保存文件失败' }, t), '保存文件失败')
  assert.equal(modUploadErrorMessage(new Error('API 返回了 HTML 页面，请检查后端路由配置'), t), 'API 返回了 HTML 页面，请检查后端路由配置')
})

test('generic or empty errors fall back to localized text', () => {
  assert.equal(modUploadErrorMessage({ code: 'ERR_BAD_RESPONSE', status: 502, message: 'Request failed with status code 502' }, t), 'mods.uploadFailedWithStatus|{"status":502}')
  for (const error of [null, undefined, {}, new Error(''), { message: '   ' }]) {
    assert.equal(modUploadErrorMessage(error, t), 'mods.uploadFailed')
  }
})

// The upload has no client timeout any more, so "no response" is the usual failure on a slow uplink.
test('a request that got no response maps to the network message whatever its code', () => {
  // status 0 = sent but unanswered (toApiError), e.g. a socket reset with an unusual axios code.
  assert.equal(modUploadErrorMessage({ status: 0, message: 'socket hang up' }, t), 'mods.uploadErrorNetwork')
  assert.equal(modUploadErrorMessage({ code: 'ERR_BAD_RESPONSE', status: 0, message: 'xhr failed' }, t), 'mods.uploadErrorNetwork')
  assert.equal(modUploadErrorMessage({ code: 'ETIMEDOUT', status: 0, message: 'connect ETIMEDOUT' }, t), 'mods.uploadErrorTimeout')
  // Never sent: there is no connection to blame, keep the local text.
  assert.equal(modUploadErrorMessage({ code: 'ERR_BAD_OPTION_VALUE', message: 'bad option' }, t), 'bad option')
})

test('reverse proxy timeouts map to the timeout message', () => {
  assert.equal(modUploadErrorMessage({ code: 'ERR_BAD_RESPONSE', status: 504, message: 'Request failed with status code 504' }, t), 'mods.uploadErrorTimeout')
  assert.equal(modUploadErrorMessage({ code: 'ERR_BAD_REQUEST', status: 408, message: '' }, t), 'mods.uploadErrorTimeout')
  // A JSON 504 with its own text keeps it.
  assert.equal(modUploadErrorMessage({ code: 'ERR_BAD_RESPONSE', status: 504, message: '上游超时' }, t), '上游超时')
})

test('panel upload error codes map to clear messages', () => {
  // A renamed HTML page or archive: explain what a .tmod file is in the UI language.
  assert.equal(modUploadErrorMessage({ code: 'MOD_UPLOAD_INVALID_FORMAT', status: 400, message: '文件不是有效的 tModLoader 模组' }, t), 'mods.uploadErrorInvalidFormat')
  // The panel's own 413 names its configured limit and MOD_UPLOAD_MAX_MB; never blame a proxy for it.
  const panelLimit = '文件过大：模组文件不能超过 1024 MiB。如需上传更大的模组，请在面板的 .env 中调大 MOD_UPLOAD_MAX_MB 后重启面板'
  assert.equal(modUploadErrorMessage({ code: 'MOD_UPLOAD_TOO_LARGE', status: 413, message: panelLimit }, t), panelLimit)
  // Other panel codes carry their Chinese text through.
  for (const [code, status, text] of [
    ['MOD_UPLOAD_NO_FILE', 400, '未找到上传的文件，请选择 .tmod 文件后重试'],
    ['MOD_UPLOAD_BAD_FILENAME', 400, '只能上传 .tmod 文件'],
    ['MOD_UPLOAD_INCOMPLETE', 400, '上传未完成：连接中断或上传的数据不完整，文件未保存，请重试'],
    ['MOD_UPLOAD_SAVE_FAILED', 500, '保存模组文件失败，原有的同名模组未受影响。请检查面板数据目录的磁盘空间和权限后重试'],
  ]) {
    assert.equal(modUploadErrorMessage({ code, status, message: text }, t), text, code)
  }
})

test('success text depends on the context and on whether the profile already ticks the mod', () => {
  assert.equal(modUploadSuccessMessage('library', 'CalamityMod', t), 'mods.uploadSuccessLibrary|{"name":"CalamityMod"}')
  assert.equal(modUploadSuccessMessage('profileEditor', 'CalamityMod', t), 'mods.uploadSuccessProfileEditor|{"name":"CalamityMod"}')
  assert.equal(modUploadSuccessMessage('profileEditor', 'CalamityMod', t, { alreadySelected: false }), 'mods.uploadSuccessProfileEditor|{"name":"CalamityMod"}')
  assert.equal(modUploadSuccessMessage('profileEditor', 'CalamityMod', t, { alreadySelected: true }), 'mods.uploadSuccessProfileEditorSelected|{"name":"CalamityMod"}')
  assert.equal(uploadedModName({ success: true, data: { name: 'CalamityMod' } }, 'x.tmod'), 'CalamityMod')
  assert.equal(uploadedModName({}, 'Foo.TMOD'), 'Foo')
  assert.equal(uploadedModName(null, 'Bar.tmod'), 'Bar')
})

function loadClient() {
  const toasts = []
  const removed = []
  let onRejected
  const instance = {
    interceptors: {
      request: { use() {} },
      response: { use(_onFulfilled, rejected) { onRejected = rejected } },
    },
  }
  loadModule('api/client.ts', {
    require(id) {
      if (id === 'axios') return { __esModule: true, default: { create: () => instance } }
      if (id === '@/components/ui/toast') return { message: { error: text => toasts.push(text) } }
      throw new Error(`unexpected require ${id}`)
    },
    localStorage: { getItem: () => null, removeItem: key => removed.push(key) },
  }, source => source.replace('import.meta.env.VITE_API_BASE_URL', 'undefined'))
  assert.equal(typeof onRejected, 'function')
  return { toasts, removed, reject: error => onRejected(error) }
}

const rejection = async promise => {
  try {
    await promise
  } catch (error) {
    return error
  }
  assert.fail('expected the request to be rejected')
}

// Unified ApiError contract (toApiError in api/client.ts): message is unchanged,
// code is the body's string code or else axios' code, status is the HTTP status,
// 0 without a response, undefined when the request was never sent.
test('API client rejects upload failures with the unified ApiError code and status', async () => {
  const client = loadClient()
  // Sent but unanswered: status 0 and axios' own code.
  const timeout = await rejection(client.reject({
    code: 'ECONNABORTED', message: 'timeout of 300000ms exceeded', config: { suppressErrorToast: true }, request: {},
  }))
  // The vm sandbox has its own Error realm, so instanceof cannot be used here.
  assert.equal(Object.prototype.toString.call(timeout), '[object Error]')
  assert.equal(timeout.code, 'ECONNABORTED')
  assert.equal(timeout.message, 'timeout of 300000ms exceeded')
  assert.equal(timeout.status, 0)
  assert.equal(modUploadErrorMessage(timeout, t), 'mods.uploadErrorTimeout')

  const network = await rejection(client.reject({ code: 'ERR_NETWORK', message: 'Network Error', config: { suppressErrorToast: true }, request: {} }))
  assert.equal(network.code, 'ERR_NETWORK')
  assert.equal(network.status, 0)
  assert.equal(network.message, 'Network Error')
  assert.equal(modUploadErrorMessage(network, t), 'mods.uploadErrorNetwork')

  const aborted = await rejection(client.reject({ code: 'ECONNABORTED', message: 'Request aborted', config: { suppressErrorToast: true }, request: {} }))
  assert.equal(aborted.status, 0)
  assert.equal(modUploadErrorMessage(aborted, t), 'mods.uploadErrorNetwork')

  // Never sent (no request, no response): status stays undefined.
  const unsent = await rejection(client.reject({ code: 'ERR_BAD_OPTION_VALUE', message: 'bad option', config: { suppressErrorToast: true } }))
  assert.equal(unsent.code, 'ERR_BAD_OPTION_VALUE')
  assert.equal(unsent.status, undefined)
  assert.equal(unsent.message, 'bad option')

  // A proxy's HTML 413 has no body code: axios' code and the HTTP status.
  const tooLarge = await rejection(client.reject({
    code: 'ERR_BAD_REQUEST', message: 'Request failed with status code 413', config: { suppressErrorToast: true },
    response: { status: 413, data: '<html><body>413 Request Entity Too Large</body></html>' }, request: {},
  }))
  assert.equal(tooLarge.code, 'ERR_BAD_REQUEST')
  assert.equal(tooLarge.status, 413)
  assert.equal(tooLarge.message, 'Request failed with status code 413')
  assert.equal(modUploadErrorMessage(tooLarge, t), 'mods.uploadErrorTooLarge')

  const panelTooLarge = await rejection(client.reject({
    code: 'ERR_BAD_REQUEST', message: 'Request failed with status code 413', config: { suppressErrorToast: true },
    response: { status: 413, data: { success: false, error: '文件过大' } }, request: {},
  }))
  assert.equal(panelTooLarge.code, 'ERR_BAD_REQUEST')
  assert.equal(panelTooLarge.status, 413)
  assert.equal(modUploadErrorMessage(panelTooLarge, t), '文件过大')

  // A backend string code wins over axios' code; the panel text is still shown.
  const coded = await rejection(client.reject({
    code: 'ERR_BAD_REQUEST', message: 'Request failed with status code 413', config: { suppressErrorToast: true },
    response: { status: 413, data: { success: false, code: 'MOD_TOO_LARGE', error: '文件过大' } }, request: {},
  }))
  assert.equal(coded.code, 'MOD_TOO_LARGE')
  assert.equal(coded.status, 413)
  assert.equal(modUploadErrorMessage(coded, t), '文件过大')

  // Numeric envelope codes are never exposed: axios' code is kept instead.
  const numeric = await rejection(client.reject({
    code: 'ERR_BAD_REQUEST', message: 'Request failed with status code 400', config: { suppressErrorToast: true },
    response: { status: 400, data: { code: 400, message: '只能上传 .tmod 文件' } }, request: {},
  }))
  assert.equal(numeric.code, 'ERR_BAD_REQUEST')
  assert.equal(numeric.status, 400)
  assert.equal(modUploadErrorMessage(numeric, t), '只能上传 .tmod 文件')
  assert.deepEqual(client.toasts, [])

  // Without the opt-out the interceptor still toasts exactly once.
  const serverError = await rejection(client.reject({
    code: 'ERR_BAD_RESPONSE', message: 'Request failed with status code 500', config: {},
    response: { status: 500, data: { success: false, error: '保存文件失败' } }, request: {},
  }))
  assert.equal(serverError.code, 'ERR_BAD_RESPONSE')
  assert.equal(serverError.status, 500)
  assert.equal(serverError.message, '保存文件失败')
  assert.deepEqual(client.toasts, ['保存文件失败'])
  assert.equal(modUploadErrorMessage(serverError, t), '保存文件失败')

  // Expired logins are still handled before the opt-out.
  const unauthorized = await rejection(client.reject({
    code: 'ERR_BAD_REQUEST', config: { suppressErrorToast: true }, response: { status: 401, data: { error: 'unauthorized' } }, request: {},
  }))
  assert.equal(unauthorized.code, 'ERR_BAD_REQUEST')
  assert.equal(unauthorized.status, 401)
  assert.equal(unauthorized.message, 'unauthorized')
  assert.deepEqual(client.removed, ['token', 'userInfo'])
})

test('a request the caller aborted is never toasted as a network failure', async () => {
  const client = loadClient()
  // axios' CanceledError after AbortController.abort(), without the upload's opt-out.
  const canceled = await rejection(client.reject({ code: 'ERR_CANCELED', message: 'canceled', config: {}, request: {} }))
  assert.equal(canceled.code, 'ERR_CANCELED')
  assert.equal(canceled.status, 0)
  assert.deepEqual(client.toasts, [])

  // A real dropped connection still toasts once.
  await rejection(client.reject({ code: 'ERR_NETWORK', message: 'Network Error', config: {}, request: {} }))
  assert.deepEqual(client.toasts, ['网络错误，请检查网络连接'])
})

test('uploadMod opts out of the global error toast', async () => {
  const calls = []
  class FormDataStub {
    constructor() { this.entries = [] }
    append(key, value) { this.entries.push([key, value]) }
  }
  const { uploadMod } = loadModule('api/modConfig.ts', {
    FormData: FormDataStub,
    require(id) {
      assert.equal(id, './client')
      return { __esModule: true, default: { post: async (...args) => { calls.push(args); return { success: true } } } }
    },
  })
  const file = { name: 'CalamityMod.tmod' }
  const onProgress = () => {}
  const abort = new AbortController()
  await uploadMod(file, onProgress, abort.signal)
  assert.equal(calls.length, 1)
  const [url, data, config] = calls[0]
  assert.equal(url, '/mods/upload')
  assert.deepEqual(data.entries, [['file', file]])
  assert.equal(config.suppressErrorToast, true)
  assert.equal(config.onUploadProgress, onProgress)
  // Report M4: the shared 5-minute client timeout cut off big mods on slow uplinks.
  // 0 disables axios' timeout for this request only.
  assert.equal(config.timeout, 0)
  assert.equal(config.signal, abort.signal, 'the modal must be able to abort the upload')
  assert.match(read('api/client.ts'), /timeout: 300000/, 'other requests keep the shared timeout')

  const client = read('api/client.ts')
  assert.match(client, /type RequestConfig<D = any> = AxiosRequestConfig<D> & \{ suppressErrorToast\?: boolean \}/)
  assert.match(client, /if \(error\.config\?\.suppressErrorToast \|\| error\.code === 'ERR_CANCELED'\) \{\r?\n\s+return Promise\.reject\(toApiError\(getErrorMessage\(error\), error\.response, error\)\)/)
  // Every reject path goes through the one helper; no bare Error is rejected.
  assert.doesNotMatch(client, /Promise\.reject\(new Error\(/)
})

const modalSource = read('features/mods/components/ModUploadModal.vue')

function loadModal() {
  const toasts = []
  const emitted = []
  // Like Vue 3.5 (`if (instance.isUnmounted) return`), emits after unmount never reach the parent.
  const droppedEmits = []
  const watchers = []
  const unmountHooks = []
  const uploads = []
  const signals = []
  const props = { open: true }
  const state = { unmounted: false }
  const context = createContext({
    props,
    emit: (...args) => (state.unmounted ? droppedEmits : emitted).push(args),
    t,
    ref: value => ({ value }),
    watch: (source, callback) => watchers.push({ source, callback }),
    onUnmounted: hook => unmountHooks.push(hook),
    message: {
      error: (text, duration) => toasts.push(duration === undefined ? ['error', text] : ['error', text, duration]),
      warning: text => toasts.push(['warning', text]),
      success: (text, duration) => toasts.push(['success', text, duration]),
    },
    // vm contexts only have JS built-ins; the browser provides AbortController.
    AbortController,
    uploadMod: (file, onProgress, signal) => {
      assert.equal(typeof onProgress, 'function')
      assert.ok(signal instanceof AbortSignal, 'every upload must be abortable')
      signals.push(signal)
      const next = uploads.shift()
      assert.ok(next, 'unexpected upload request')
      return next(file, signal)
    },
    modUploadErrorMessage,
    modUploadSuccessMessage,
    uploadedModName,
  })
  const script = between(modalSource, 'const visible = ref(props.open)', '</script>')
  runInContext(transpile(script, { target: ts.ScriptTarget.ES2022 }), context)
  const evaluate = expression => runInContext(expression, context)
  const [openWatcher, visibleWatcher] = watchers
  assert.equal(openWatcher.source(), true, 'first watcher should follow props.open')
  assert.equal(unmountHooks.length, 1, 'the modal must track its own unmount')

  return {
    toasts, emitted, droppedEmits, uploads, signals,
    uploadError: evaluate('uploadError'),
    selectedFile: evaluate('selectedFile'),
    visible: evaluate('visible'),
    uploading: evaluate('uploading'),
    confirmingClose: evaluate('confirmingClose'),
    handleOk: () => evaluate('handleOk()'),
    pick: (...files) => evaluate('handleFileChange')({ target: { files } }),
    drop: (...files) => evaluate('handleDrop')({ dataTransfer: { files } }),
    // Dialog's beforeClose guard (X / Esc / backdrop) and the modal's own buttons.
    allowClose: () => evaluate('allowClose()'),
    keepUploading: () => evaluate('keepUploading()'),
    cancelUpload: () => evaluate('cancelUpload()'),
    handleCancel: () => evaluate('handleCancel()'),
    // After the modal set visible itself: Vue runs the watcher and the parent mirrors v-model into props.open.
    syncVisible() {
      visibleWatcher.callback(this.visible.value)
      props.open = this.visible.value
      openWatcher.callback(this.visible.value)
    },
    // A close that bypasses Dialog's beforeClose guard (X / Esc go through allowClose):
    // visible turns false, the parent mirrors it into props.open.
    close() {
      this.visible.value = false
      visibleWatcher.callback(false)
      props.open = false
      openWatcher.callback(false)
    },
    reopen() {
      props.open = true
      openWatcher.callback(true)
    },
    // Leaving the Mods page: no KeepAlive, so Config.vue and the modal unmount and their watchers stop.
    unmount() {
      state.unmounted = true
      for (const hook of unmountHooks) hook()
    },
  }
}

const calamity = { name: 'CalamityMod.tmod', size: 2048 }

test('upload failures render inline, clear on retry and success emits the mod name without toasts', async () => {
  const modal = loadModal()
  modal.pick(calamity)
  modal.uploads.push(() => Promise.reject({ code: 'ECONNABORTED', message: 'timeout of 300000ms exceeded' }))
  await modal.handleOk()
  assert.equal(modal.uploadError.value, 'mods.uploadErrorTimeout')
  assert.equal(modal.uploading.value, false)
  assert.equal(modal.visible.value, true)

  let errorDuringRetry
  modal.uploads.push(file => {
    errorDuringRetry = modal.uploadError.value
    assert.equal(file, calamity)
    return Promise.resolve({ success: true, data: { name: 'CalamityMod', size: 2048 } })
  })
  await modal.handleOk()
  assert.equal(errorDuringRetry, '')
  assert.equal(modal.uploadError.value, '')
  assert.equal(modal.visible.value, false)
  assert.deepEqual(plain(modal.emitted), [['success', { name: 'CalamityMod' }]])
  assert.deepEqual(modal.toasts, [])
})

test('validation errors stay inline and a new valid file clears them', () => {
  const modal = loadModal()
  modal.pick(calamity)
  modal.pick({ name: 'readme.txt', size: 1 })
  assert.equal(modal.uploadError.value, 'mods.tmodOnlyError')
  assert.equal(modal.selectedFile.value, calamity, 'a rejected file keeps the previous valid selection')

  const other = { name: 'Fargowiltas.TMOD', size: 4096 }
  modal.drop(other)
  assert.equal(modal.uploadError.value, '')
  assert.equal(modal.selectedFile.value, other)

  modal.drop({ name: 'archive.zip', size: 1 })
  assert.equal(modal.uploadError.value, 'mods.tmodOnlyError')
  modal.pick(calamity)
  assert.equal(modal.uploadError.value, '')
  assert.deepEqual(modal.toasts, [])
})

test('closing the modal mid-upload hands the failure to the parent once and reopening starts clean', async () => {
  const modal = loadModal()
  modal.pick(calamity)
  let failUpload
  modal.uploads.push(() => new Promise((_resolve, reject) => { failUpload = reject }))
  const pending = modal.handleOk()
  modal.close()
  assert.equal(modal.selectedFile.value, null)
  failUpload({ code: 'ERR_NETWORK', message: 'Network Error' })
  await pending
  // While the page is mounted the modal never toasts: the parent keeps the failure inline in the profile editor if it is still open.
  assert.deepEqual(modal.toasts, [])
  assert.deepEqual(plain(modal.emitted.filter(([event]) => event === 'error')),
    [['error', { fileName: 'CalamityMod.tmod', message: 'mods.uploadErrorNetwork' }]])
  assert.equal(modal.uploadError.value, '')

  modal.uploadError.value = 'stale'
  modal.reopen()
  assert.equal(modal.uploadError.value, '')
  modal.uploadError.value = 'stale'
  modal.close()
  assert.equal(modal.uploadError.value, '')

  // A success after closing still reports the captured file's name.
  modal.reopen()
  modal.pick(calamity)
  let finishUpload
  modal.uploads.push(() => new Promise(resolve => { finishUpload = resolve }))
  const finishing = modal.handleOk()
  modal.close()
  finishUpload({ success: true })
  await finishing
  assert.deepEqual(plain(modal.emitted.filter(([event]) => event === 'success')), [['success', { name: 'CalamityMod' }]])
  assert.equal(modal.emitted.filter(([event]) => event === 'error').length, 1)
  assert.deepEqual(modal.toasts, [])
})

test('a failure after closing and reopening the modal mid-upload names the file inline', async () => {
  const modal = loadModal()
  modal.pick(calamity)
  let failUpload
  modal.uploads.push(() => new Promise((_resolve, reject) => { failUpload = reject }))
  const pending = modal.handleOk()
  modal.close()
  modal.reopen()
  // Closing reset the selection, so the reopened modal has no file to point at.
  assert.equal(modal.selectedFile.value, null)
  assert.equal(modal.uploading.value, true)
  failUpload({ code: 'ERR_NETWORK', message: 'Network Error' })
  await pending
  assert.equal(modal.uploadError.value, 'mods.uploadFailedNamed|{"name":"CalamityMod.tmod","reason":"mods.uploadErrorNetwork"}')
  assert.deepEqual(modal.emitted.filter(([event]) => event === 'error'), [])
  assert.deepEqual(modal.toasts, [])
})

test('a failure while the modal is open stays inline and is not emitted', async () => {
  const modal = loadModal()
  modal.pick(calamity)
  modal.uploads.push(() => Promise.reject({ code: 'ERR_BAD_REQUEST', status: 413, message: 'Request failed with status code 413' }))
  await modal.handleOk()
  assert.equal(modal.uploadError.value, 'mods.uploadErrorTooLarge')
  assert.deepEqual(modal.emitted.filter(([event]) => event === 'error'), [])
  assert.deepEqual(modal.toasts, [])
})

// Queues an upload that settles when the test says so, or rejects like axios when its signal aborts.
function pendingUpload(modal) {
  const control = {}
  modal.uploads.push((_file, signal) => new Promise((resolve, reject) => {
    control.resolve = resolve
    control.reject = reject
    signal.addEventListener('abort', () => reject({ code: 'ERR_CANCELED', message: 'canceled', status: 0 }))
  }))
  return control
}

// Report M5: closing the modal did not cancel the upload.
test('X / Escape / Cancel while uploading ask first instead of closing, and keep uploading continues', async () => {
  const modal = loadModal()
  // Without a running upload every close path closes right away.
  assert.equal(modal.allowClose(), true)
  modal.handleCancel()
  assert.equal(modal.visible.value, false)
  assert.equal(modal.confirmingClose.value, false)
  modal.syncVisible()
  modal.reopen()

  modal.pick(calamity)
  const upload = pendingUpload(modal)
  const pending = modal.handleOk()
  assert.equal(modal.uploading.value, true)
  assert.equal(modal.allowClose(), false, 'the Dialog must not close mid-upload')
  assert.equal(modal.confirmingClose.value, true)
  modal.keepUploading()
  modal.handleCancel()
  assert.equal(modal.confirmingClose.value, true, 'the footer Cancel asks too')
  assert.equal(modal.visible.value, true)

  modal.keepUploading()
  assert.equal(modal.confirmingClose.value, false)
  assert.equal(modal.signals[0].aborted, false, 'keep uploading must not abort')
  upload.resolve({ success: true, data: { name: 'CalamityMod' } })
  await pending
  assert.equal(modal.visible.value, false)
  assert.deepEqual(plain(modal.emitted.filter(([event]) => event === 'success')), [['success', { name: 'CalamityMod' }]])
  assert.deepEqual(modal.toasts, [])
})

test('confirming the cancel aborts the request, closes only the modal and reports nothing', async () => {
  const modal = loadModal()
  modal.pick(calamity)
  pendingUpload(modal)
  const pending = modal.handleOk()
  assert.equal(modal.allowClose(), false)
  modal.cancelUpload()
  assert.equal(modal.signals[0].aborted, true, 'the request is aborted so the server stops receiving it')
  assert.equal(modal.visible.value, false)
  assert.equal(modal.confirmingClose.value, false)
  modal.syncVisible()
  await pending
  assert.equal(modal.uploading.value, false)
  // An abort the user asked for is not a failure: no toast, no inline alert, nothing handed to the parent.
  assert.deepEqual(modal.toasts, [])
  assert.equal(modal.uploadError.value, '')
  assert.deepEqual(modal.emitted.filter(([event]) => event === 'error' || event === 'success'), [])
  assert.deepEqual(plain(modal.emitted), [['update:open', false]])

  // The next upload gets a fresh signal.
  modal.reopen()
  assert.equal(modal.confirmingClose.value, false)
  modal.pick(calamity)
  modal.uploads.push(() => Promise.resolve({ success: true, data: { name: 'CalamityMod' } }))
  await modal.handleOk()
  assert.equal(modal.signals.length, 2)
  assert.equal(modal.signals[1].aborted, false)
  assert.deepEqual(plain(modal.emitted.filter(([event]) => event === 'success')), [['success', { name: 'CalamityMod' }]])
})

test('a cancelled upload stays silent even if the page is left before it settles', async () => {
  const modal = loadModal()
  modal.pick(calamity)
  pendingUpload(modal)
  const pending = modal.handleOk()
  modal.allowClose()
  modal.cancelUpload()
  modal.unmount()
  await pending
  assert.deepEqual(modal.toasts, [])
  assert.deepEqual(modal.droppedEmits, [])
})

test('the close confirmation disappears when the upload settles on its own', async () => {
  const modal = loadModal()
  modal.pick(calamity)
  const upload = pendingUpload(modal)
  const pending = modal.handleOk()
  modal.allowClose()
  upload.reject({ code: 'MOD_UPLOAD_INVALID_FORMAT', status: 400, message: '文件不是有效的 tModLoader 模组' })
  await pending
  assert.equal(modal.confirmingClose.value, false)
  assert.equal(modal.visible.value, true)
  assert.equal(modal.uploadError.value, 'mods.uploadErrorInvalidFormat')
  assert.equal(modal.signals[0].aborted, false)
  // Nothing runs any more, so closing needs no confirmation.
  assert.equal(modal.allowClose(), true)
  assert.deepEqual(modal.toasts, [])
})

test('upload modal markup routes every close path through the guard and asks inline', () => {
  assert.match(modalSource, /<Dialog v-model="visible"[^>]*:before-close="allowClose"/)
  const confirm = modalSource.match(/<div\b[^>]*v-if="confirmingClose"[^>]*>[\s\S]*?<\/div>\s*<\/div>/)
  assert.ok(confirm, 'missing inline close confirmation')
  assert.match(confirm[0].match(/^<div\b[^>]*>/)[0], /role="alert"/)
  assert.ok(confirm[0].includes("{{ t('mods.uploadCancelConfirm') }}"))
  assert.match(confirm[0], /@click="keepUploading"[^>]*>\{\{ t\('mods\.uploadKeepGoing'\) \}\}/)
  assert.match(confirm[0], /@click="cancelUpload"[^>]*>\{\{ t\('mods\.uploadCancelAndClose'\) \}\}/)
  // The footer Cancel stays usable while uploading and asks through the same guard.
  const footerCancel = modalSource.match(/<Button\b[^>]*@click="handleCancel"[^>]*>/)
  assert.ok(footerCancel && !footerCancel[0].includes(':disabled'), 'footer Cancel must not be disabled mid-upload')
  assert.match(between(modalSource, 'const handleCancel', '</script>'), /if \(allowClose\(\)\) \{/)
  // A user abort is recognised before any failure text is built.
  const handleOk = between(modalSource, 'const handleOk', 'const allowClose')
  assert.match(handleOk, /await uploadMod\(file, [\s\S]*?, abort\.signal\)/)
  assert.ok(handleOk.indexOf('if (abort.signal.aborted) {') >= 0)
  assert.ok(handleOk.indexOf('if (abort.signal.aborted) {') < handleOk.indexOf('modUploadErrorMessage(error, t)'))
})

// Starts an upload, closes the modal without the guard (see close()) unless `closeFirst` is false, then leaves the page.
async function uploadThenLeavePage(settle, { closeFirst = true } = {}) {
  const modal = loadModal()
  modal.pick(calamity)
  let resolveUpload
  let rejectUpload
  modal.uploads.push(() => new Promise((resolve, reject) => { resolveUpload = resolve; rejectUpload = reject }))
  const pending = modal.handleOk()
  if (closeFirst) modal.close()
  const emittedBeforeUnmount = modal.emitted.length
  modal.unmount()
  settle({ resolve: resolveUpload, reject: rejectUpload })
  await pending
  assert.equal(modal.uploading.value, false)
  // Nothing new reaches the parent and nothing relies on an emit Vue would drop.
  assert.equal(modal.emitted.length, emittedBeforeUnmount)
  assert.deepEqual(modal.droppedEmits, [])
  return modal
}

test('a failure after leaving the Mods page mid-upload is toasted once by the modal', async () => {
  const modal = await uploadThenLeavePage(({ reject }) => reject({ code: 'ERR_NETWORK', message: 'Network Error' }))
  assert.deepEqual(modal.toasts, [['error', 'mods.uploadFailedNamed|{"name":"CalamityMod.tmod","reason":"mods.uploadErrorNetwork"}']])
  assert.equal(modal.uploadError.value, '')

  const tooLarge = await uploadThenLeavePage(({ reject }) =>
    reject({ code: 'ERR_BAD_REQUEST', status: 413, message: 'Request failed with status code 413' }))
  assert.deepEqual(tooLarge.toasts, [['error', 'mods.uploadFailedNamed|{"name":"CalamityMod.tmod","reason":"mods.uploadErrorTooLarge"}']])
})

test('a success after leaving the Mods page mid-upload toasts the library text once', async () => {
  const modal = await uploadThenLeavePage(({ resolve }) => resolve({ success: true, data: { name: 'CalamityMod', size: 2048 } }))
  assert.deepEqual(modal.toasts, [['success', 'mods.uploadSuccessLibrary|{"name":"CalamityMod"}', 6000]])

  // A server-side { success: false } after navigation is a failure toast, not a success.
  const rejected = await uploadThenLeavePage(({ resolve }) => resolve({ success: false, error: '保存文件失败' }))
  assert.deepEqual(rejected.toasts, [['error', 'mods.uploadFailedNamed|{"name":"CalamityMod.tmod","reason":"保存文件失败"}']])
})

test('a back navigation with the modal still open toasts instead of using the unmounted inline alert', async () => {
  const failed = await uploadThenLeavePage(({ reject }) => reject({ code: 'ECONNABORTED', message: 'timeout of 300000ms exceeded' }), { closeFirst: false })
  assert.equal(failed.visible.value, true, 'the modal was never closed')
  assert.deepEqual(failed.toasts, [['error', 'mods.uploadFailedNamed|{"name":"CalamityMod.tmod","reason":"mods.uploadErrorTimeout"}']])
  assert.equal(failed.uploadError.value, '')

  const succeeded = await uploadThenLeavePage(({ resolve }) => resolve({ success: true }), { closeFirst: false })
  assert.deepEqual(succeeded.toasts, [['success', 'mods.uploadSuccessLibrary|{"name":"CalamityMod"}', 6000]])
})

test('Vue drops emits from unmounted components, which is why the modal toasts after navigation', () => {
  const { createRenderer, defineComponent, h } = require('vue')
  const node = () => ({ children: [], parent: null })
  const { createApp } = createRenderer({
    insert: (child, parent) => { child.parent = parent; parent.children.push(child) },
    remove: child => { child.parent?.children.splice(child.parent.children.indexOf(child), 1) },
    createElement: node, createText: node, createComment: node,
    setText() {}, setElementText() {}, patchProp() {},
    parentNode: child => child.parent, nextSibling: () => null,
  })
  let childEmit
  const received = []
  const Child = defineComponent({ emits: ['error'], setup(_props, { emit }) { childEmit = emit; return () => null } })
  const app = createApp({ render: () => h(Child, { onError: payload => received.push(payload) }) })
  app.mount(node())
  childEmit('error', 'mounted')
  app.unmount()
  childEmit('error', 'unmounted')
  assert.deepEqual(received, ['mounted'])
})

test('upload modal markup has an inline alert and no stale auto-enable text or toasts', () => {
  const alert = modalSource.match(/<p\b[^>]*v-if="uploadError"[^>]*>/)
  assert.ok(alert, 'missing inline error region')
  assert.match(alert[0], /role="alert"/)
  assert.match(alert[0], /aria-live="assertive"/)
  assert.ok(modalSource.includes('{{ uploadError }}'))
  assert.ok(modalSource.includes("t('mods.uploadLibraryHint')"))

  const handleOk = between(modalSource, 'const handleOk', 'const handleCancel')
  assert.ok(handleOk.indexOf("uploadError.value = ''") < handleOk.indexOf('await uploadMod('))
  assert.match(handleOk, /modUploadErrorMessage\(error, t\)/)
  assert.match(handleOk, /if \(unmounted\) \{[^}]*message\.error\([^\n]*\r?\n\s*\} else if \(visible\.value\) \{[\s\S]*uploadError\.value = selectedFile\.value === file \? text : t\('mods\.uploadFailedNamed', \{ name: file\.name, reason: text \}\)\r?\n\s*\} else \{[\s\S]*emit\('error', \{ fileName: file\.name, message: text \}\)/)
  assert.match(modalSource, /let unmounted = false\r?\nonUnmounted\(\(\) => \{\r?\n\s+unmounted = true\r?\n\}\)/)
  // Toasts are only a fallback once the page is gone; while mounted the inline alert or the parent reports results.
  const toastCalls = [...modalSource.matchAll(/\bmessage\.(error|success|warning|info)\(/g)]
  assert.deepEqual(toastCalls.map(match => match[1]), ['success', 'error'])
  for (const call of toastCalls) {
    const guard = modalSource.lastIndexOf('if (unmounted) {', call.index)
    assert.ok(guard >= 0 && !modalSource.slice(guard, call.index).includes('}'), `${call[0]} must be inside an if (unmounted) block`)
  }
  assert.match(modalSource, /error: \[payload: \{ fileName: string; message: string \}\]/)
  // An accidental backdrop click cannot close the modal while the upload runs.
  assert.match(modalSource, /<Dialog v-model="visible"[^>]*:close-on-outside="!uploading"/)
  for (const stale of ['message.error(error.message', 'mods.uploadAutoEnableHint', "'mods.uploadSuccess'", "message.error(t('mods.tmodOnlyError'))"]) {
    assert.ok(!modalSource.includes(stale), `stale code: ${stale}`)
  }
})

const configSource = read('features/mods/views/Config.vue')

function loadUploadSuccessHandler({ editorOpen, selected = [] }) {
  const toasts = []
  const loads = { count: 0 }
  const formData = { name: '', description: '', mods: selected.map(name => ({ name, fileName: '', enabled: true, workshopId: '' })) }
  const context = createContext({
    formData,
    showCreateDialog: { value: editorOpen },
    uploadNoticeMod: { value: '' },
    uploadErrorNotice: { value: '' },
    computed: getter => ({ get value() { return getter() } }),
    message: { success: (text, duration) => toasts.push(['success', text, duration]), error: text => toasts.push(['error', text]) },
    loadModsLibrary: async () => { loads.count++ },
    modUploadSuccessMessage,
    t,
  })
  const script = between(configSource, 'const uploadNotice = computed', 'const handleEdit')
    + between(configSource, 'const toggleMod', 'const removeMod')
  runInContext(transpile(script, { target: ts.ScriptTarget.ES2022 }), context)
  const evaluate = expression => runInContext(expression, context)
  return {
    toasts, loads, formData,
    notice: evaluate('uploadNotice'),
    errorNotice: evaluate('uploadErrorNotice'),
    handleUploadSuccess: payload => evaluate('handleUploadSuccess')(payload),
    handleUploadError: payload => evaluate('handleUploadError')(payload),
    toggleMod: mod => evaluate('toggleMod')(mod),
  }
}

const networkFailure = { fileName: 'CalamityMod.tmod', message: '网络连接中断' }
const networkFailureText = 'mods.uploadFailedNamed|{"name":"CalamityMod.tmod","reason":"网络连接中断"}'

test('a failure after the upload modal closed shows inline in the open profile editor', async () => {
  const view = loadUploadSuccessHandler({ editorOpen: true })
  await view.handleUploadSuccess({ name: 'Fargowiltas' })
  assert.ok(view.notice.value)

  // The latest result replaces the previous success notice; no toast hides under the editor.
  view.handleUploadError(networkFailure)
  assert.equal(view.errorNotice.value, networkFailureText)
  assert.equal(view.notice.value, '')
  assert.deepEqual(view.toasts, [])

  // A later successful upload clears the stale failure.
  await view.handleUploadSuccess({ name: 'CalamityMod' })
  assert.equal(view.errorNotice.value, '')
  assert.equal(view.notice.value, 'mods.uploadSuccessProfileEditor|{"name":"CalamityMod"}')
  assert.deepEqual(view.toasts, [])
})

test('a failure after the upload modal closed toasts once when no editor is open', () => {
  const view = loadUploadSuccessHandler({ editorOpen: false })
  view.handleUploadError(networkFailure)
  assert.deepEqual(view.toasts, [['error', networkFailureText]])
  assert.equal(view.errorNotice.value, '')
})

test('profile-editor uploads report success inline and track the profile selection', async () => {
  const view = loadUploadSuccessHandler({ editorOpen: true })
  await view.handleUploadSuccess({ name: 'CalamityMod' })
  assert.equal(view.notice.value, 'mods.uploadSuccessProfileEditor|{"name":"CalamityMod"}')
  assert.deepEqual(view.toasts, [])
  assert.equal(view.loads.count, 1)

  // Following the instruction updates the notice instead of leaving it stale.
  view.toggleMod({ name: 'CalamityMod' })
  assert.equal(view.notice.value, 'mods.uploadSuccessProfileEditorSelected|{"name":"CalamityMod"}')
  view.toggleMod({ name: 'CalamityMod' })
  assert.equal(view.notice.value, 'mods.uploadSuccessProfileEditor|{"name":"CalamityMod"}')
})

test('re-uploading a mod the edited profile already ticks does not ask to tick it again', async () => {
  const view = loadUploadSuccessHandler({ editorOpen: true, selected: ['CalamityMod'] })
  await view.handleUploadSuccess({ name: 'CalamityMod' })
  assert.equal(view.notice.value, 'mods.uploadSuccessProfileEditorSelected|{"name":"CalamityMod"}')
  assert.deepEqual(view.formData.mods.map(mod => mod.name), ['CalamityMod'])
  assert.deepEqual(view.toasts, [])
})

test('page-header uploads toast the library text once', async () => {
  const view = loadUploadSuccessHandler({ editorOpen: false })
  await view.handleUploadSuccess({ name: 'CalamityMod' })
  assert.deepEqual(view.toasts, [['success', 'mods.uploadSuccessLibrary|{"name":"CalamityMod"}', 6000]])
  assert.equal(view.notice.value, '')
  assert.equal(view.loads.count, 1)
  assert.deepEqual(view.formData.mods, [], 'uploads never tick the mod automatically')
})

test('the editor notice is a persistent polite live region and resets when the editor opens', () => {
  const region = configSource.match(/<div\b[^>]*role="status"[^>]*>\s*<p v-if="uploadNotice"[^>]*>\{\{ uploadNotice \}\}<\/p>\s*<\/div>/)
  assert.ok(region, 'missing upload notice live region')
  const opening = region[0].match(/^<div\b[^>]*>/)[0]
  assert.match(opening, /aria-live="polite"/)
  assert.doesNotMatch(opening, /v-(if|show)=/, 'the live region itself must stay mounted')
  assert.match(configSource, /<ModUploadModal v-model:open="showUploadDialog" @success="handleUploadSuccess" @error="handleUploadError" \/>/)
  for (const [start, end] of [['const handleCreateNew', 'const uploadNotice'], ['const handleEdit', 'const handleClone'], ['const handleClone', 'const handleDelete']]) {
    const opener = between(configSource, start, end)
    assert.ok(opener.includes("uploadNoticeMod.value = ''"), `${start} must reset the upload notice`)
    assert.ok(opener.includes("uploadErrorNotice.value = ''"), `${start} must reset the upload error`)
  }

  // The post-close failure gets its own alert inside the editor dialog.
  const alert = configSource.match(/<p\b[^>]*v-if="uploadErrorNotice"[^>]*>\{\{ uploadErrorNotice \}\}<\/p>/)
  assert.ok(alert, 'missing editor upload error region')
  assert.match(alert[0], /role="alert"/)
  const editor = between(configSource, '<Dialog', '</Dialog>')
  assert.ok(editor.includes(alert[0]), 'the upload error region must live inside the profile editor dialog')
})

const dialogSource = read('components/ui/dialog/Dialog.vue')

// Instantiates Dialog.vue's setup like Vue does: every instance shares the module scope
// (the plain <script> block) and registers its own Escape listener on window.
function loadDialogs() {
  const listeners = new Set()
  const context = createContext({
    window: {
      addEventListener: (type, handler) => type === 'keydown' && listeners.add(handler),
      removeEventListener: (_type, handler) => listeners.delete(handler),
    },
    document: { body: { style: { overflow: '' } } },
  })
  runInContext(transpile(between(dialogSource, 'const openDialogs', '</script>'), { target: ts.ScriptTarget.ES2022 }), context)
  const setup = transpile(between(dialogSource, 'const props = withDefaults(', '</script>'), { target: ts.ScriptTarget.ES2022 })
  const instantiate = runInContext(`(function (initialProps, emitted) {
    const watchers = []
    const mountedHooks = []
    const unmountedHooks = []
    const withDefaults = () => initialProps
    const defineProps = () => initialProps
    const defineEmits = () => (...args) => emitted.push(args)
    const watch = (source, callback) => watchers.push({ source, callback })
    const onMounted = hook => mountedHooks.push(hook)
    const onUnmounted = hook => unmountedHooks.push(hook)
    ${setup}
    return { watchers, mountedHooks, unmountedHooks, close }
  })`, context)
  const mount = (open = false, extraProps = {}) => {
    const props = { modelValue: open, title: '', closeOnOutside: true, ...extraProps }
    const emitted = []
    const hooks = instantiate(props, emitted)
    for (const hook of hooks.mountedHooks) hook()
    return {
      emitted,
      // The X button and an allowed backdrop click both call close().
      clickClose: () => hooks.close(),
      // v-model: the parent mirrors the new value into the prop and Vue runs the watcher.
      setOpen(value) {
        props.modelValue = value
        hooks.watchers[0].callback(value)
      },
      unmount() {
        for (const hook of hooks.unmountedHooks) hook()
      },
      // Applies the emitted update:modelValue after the key event, as Vue's re-render would.
      applyEmits() {
        for (const [event, value] of emitted.splice(0)) {
          if (event === 'update:modelValue') this.setOpen(value)
        }
      },
    }
  }
  const press = key => {
    for (const handler of [...listeners]) handler({ key, preventDefault() {} })
  }
  const closed = dialog => dialog.emitted.some(([event, value]) => event === 'update:modelValue' && value === false)
  return { mount, press, closed, listeners }
}

test('Escape closes only the topmost dialog so the profile editor keeps its unsaved edits', () => {
  const { mount, press, closed } = loadDialogs()
  const editor = mount()
  const upload = mount()
  editor.setOpen(true)
  upload.setOpen(true)

  press('Enter')
  assert.ok(!closed(editor) && !closed(upload), 'other keys close nothing')
  press('Escape')
  assert.ok(closed(upload), 'the upload modal on top closes')
  assert.ok(!closed(editor), 'the profile editor underneath stays open')
  upload.applyEmits()
  press('Escape')
  assert.ok(closed(editor), 'the next Escape closes the editor')

  // The most recently opened dialog is on top, even when its listener was registered first
  // (the global confirm dialog is mounted with the app, long before any page dialog).
  const later = loadDialogs()
  const confirm = later.mount()
  const profileEditor = later.mount(true)
  confirm.setOpen(true)
  later.press('Escape')
  assert.ok(later.closed(confirm) && !later.closed(profileEditor))
})

test('an unmounted or closed dialog hands Escape back to the dialog below it', () => {
  const { mount, press, closed, listeners } = loadDialogs()
  const editor = mount(true)
  const upload = mount(true)
  upload.unmount()
  assert.equal(listeners.size, 1, 'the unmounted dialog removed its listener')
  press('Escape')
  assert.ok(closed(editor), 'the editor is the topmost open dialog again')

  const { mount: mountOther, press: pressOther, closed: closedOther } = loadDialogs()
  const first = mountOther(true)
  const second = mountOther(true)
  second.setOpen(false)
  pressOther('Escape')
  assert.ok(closedOther(first) && !closedOther(second))
})

test('a beforeClose guard keeps a dialog open on X, backdrop and Escape', () => {
  const { mount, press, closed } = loadDialogs()
  let allow = false
  let asked = 0
  const dialog = mount(true, { beforeClose: () => { asked++; return allow } })
  dialog.clickClose()
  press('Escape')
  assert.equal(asked, 2)
  assert.ok(!closed(dialog))
  allow = true
  press('Escape')
  assert.ok(closed(dialog))
  assert.ok(dialog.emitted.some(([event]) => event === 'close'))

  // Dialogs without the guard close as before.
  const other = loadDialogs()
  const unguarded = other.mount(true)
  unguarded.clickClose()
  assert.ok(other.closed(unguarded))
})

test('Escape mid-upload over the profile editor closes neither dialog; a confirmed cancel closes only the upload modal', async () => {
  const { mount, press, closed } = loadDialogs()
  const modal = loadModal()
  const editor = mount(true)
  const uploadDialog = mount(true, { beforeClose: () => modal.allowClose() })
  modal.pick(calamity)
  pendingUpload(modal)
  const pending = modal.handleOk()

  press('Escape')
  uploadDialog.clickClose()
  assert.ok(!closed(uploadDialog) && !closed(editor), 'nothing closes while the upload runs')
  assert.equal(modal.confirmingClose.value, true)
  assert.equal(modal.signals[0].aborted, false)

  modal.cancelUpload()
  modal.syncVisible()
  uploadDialog.setOpen(false) // v-model hands the closed state back to the Dialog
  await pending
  assert.equal(modal.signals[0].aborted, true)
  assert.ok(!closed(editor), 'the profile editor and its unsaved edits stay open')
  assert.deepEqual(modal.toasts, [])
  // Only now is the editor the topmost dialog again.
  press('Escape')
  assert.ok(closed(editor))
})

test('toasts stack above dialogs so messages raised under an open dialog stay readable', () => {
  const zIndex = source => Number(source.match(/\bz-\[(\d+)\]/)[1])
  assert.ok(zIndex(read('components/ui/toast/Toaster.vue')) > zIndex(dialogSource))
})

const loadLocale = name => loadModule(`locales/${name}.ts`).default
const zh = loadLocale('zh-CN')
const en = loadLocale('en-US')
const NEW_KEYS = [
  'uploadLibraryHint', 'uploadSuccessLibrary', 'uploadSuccessProfileEditor', 'uploadSuccessProfileEditorSelected',
  'uploadFailedWithStatus', 'uploadFailedNamed', 'uploadErrorTimeout', 'uploadErrorNetwork', 'uploadErrorTooLarge',
  'uploadErrorInvalidFormat', 'uploadCancelConfirm', 'uploadKeepGoing', 'uploadCancelAndClose',
]
const ENABLE_GUIDANCE = ['uploadLibraryHint', 'uploadSuccessLibrary', 'uploadSuccessProfileEditor', 'uploadSuccessProfileEditorSelected']

test('upload locale strings are in parity and never claim the mod is enabled', () => {
  assert.deepEqual(Object.keys(zh.mods).sort(), Object.keys(en.mods).sort())
  assert.deepEqual(Object.keys(zh.rooms).sort(), Object.keys(en.rooms).sort())
  for (const locale of [zh, en]) {
    assert.equal(locale.mods.uploadAutoEnableHint, undefined)
    assert.equal(locale.mods.uploadSuccess, undefined)
    for (const key of NEW_KEYS) {
      assert.equal(typeof locale.mods[key], 'string', key)
      assert.ok(locale.mods[key].trim(), key)
    }
    for (const key of ENABLE_GUIDANCE.slice(1)) {
      assert.ok(locale.mods[key].includes('{name}'), key)
    }
    assert.ok(locale.mods.uploadFailedWithStatus.includes('{status}'))
    assert.ok(locale.mods.uploadFailedNamed.includes('{name}') && locale.mods.uploadFailedNamed.includes('{reason}'))
  }
  for (const key of ENABLE_GUIDANCE) {
    assert.ok(zh.mods[key].includes('模组库') && zh.mods[key].includes('启动'), `zh ${key}`)
    assert.ok(en.mods[key].includes('mod library') && en.mods[key].includes('restart'), `en ${key}`)
    // Only the explicit negation may mention enabling; any other claim is a regression.
    assert.doesNotMatch(zh.mods[key].replaceAll('不会自动启用', ''), /启用|自动加入|enabled\.json/, `zh ${key}`)
    assert.doesNotMatch(en.mods[key].replaceAll('not enabled automatically', ''), /enabl|auto-?enable|enabled\.json/i, `en ${key}`)
    // The room edit dialog cannot change a room's mod profile, so never send users to the room settings.
    assert.doesNotMatch(zh.mods[key], /房间设置|编辑房间/, `zh ${key}`)
    assert.doesNotMatch(en.mods[key], /room settings|edit(?:ing)? the room/i, `en ${key}`)
  }
  for (const key of ['uploadLibraryHint', 'uploadSuccessLibrary']) {
    assert.ok(zh.mods[key].includes('不会自动启用'), `zh ${key}`)
    assert.ok(en.mods[key].includes('not enabled automatically'), `en ${key}`)
    // Profiles can only be picked when a room is created; vanilla rooms always get an empty enabled.json.
    assert.ok(zh.mods[key].includes('新建房间时选择') && zh.mods[key].includes('纯净版房间不会加载任何模组'), `zh ${key}`)
    assert.ok(en.mods[key].includes('only be chosen when the room is created') && en.mods[key].includes('vanilla rooms load no mods'), `en ${key}`)
  }
  // The first hint in the modal uses the same "mod library" term, not the ambiguous Mods directory.
  assert.ok(zh.mods.tmodOnlyHint.includes('模组库') && !zh.mods.tmodOnlyHint.includes('Mods 目录'))
  assert.ok(en.mods.tmodOnlyHint.includes('mod library') && !/stored in Mods/.test(en.mods.tmodOnlyHint))
  assert.ok(zh.mods.uploadSuccessProfileEditor.includes('尚未加入当前配置'))
  assert.ok(zh.mods.uploadSuccessProfileEditorSelected.includes('已勾选') && !zh.mods.uploadSuccessProfileEditorSelected.includes('尚未'))
  assert.ok(en.mods.uploadSuccessProfileEditorSelected.includes('already ticked'))

  // Rooms regenerate their Mods folder from the profile on every start/restart.
  assert.ok(!zh.rooms.modProfileHint.includes('首次') && zh.rooms.modProfileHint.includes('重启'))
  assert.ok(!/first start/i.test(en.rooms.modProfileHint) && en.rooms.modProfileHint.includes('restart'))
})

test('timeout, network, format and cancel texts tell the user what happened and what to do', () => {
  // Report M4: no raw English axios error, and a clear "retry".
  for (const key of ['uploadErrorTimeout', 'uploadErrorNetwork']) {
    assert.ok(zh.mods[key].includes('重试'), `zh ${key}`)
    assert.ok(/try again/i.test(en.mods[key]), `en ${key}`)
  }
  assert.ok(zh.mods.uploadErrorTimeout.startsWith('上传超时') && zh.mods.uploadErrorNetwork.includes('连接中断'))
  // The panel may reject an oversized upload before the browser finishes sending it,
  // which some browsers only report as a dropped connection.
  assert.ok(zh.mods.uploadErrorNetwork.includes('MOD_UPLOAD_MAX_MB') && en.mods.uploadErrorNetwork.includes('MOD_UPLOAD_MAX_MB'))
  assert.ok(zh.mods.uploadErrorInvalidFormat.includes('tModLoader') && zh.mods.uploadErrorInvalidFormat.includes('TMOD'))
  assert.ok(en.mods.uploadErrorInvalidFormat.includes('tModLoader') && en.mods.uploadErrorInvalidFormat.includes('TMOD'))
  assert.ok(zh.mods.uploadCancelConfirm.includes('中止') && zh.mods.uploadCancelConfirm.includes('重新上传'))
  assert.ok(/cancels/.test(en.mods.uploadCancelConfirm) && /upload the file again/.test(en.mods.uploadCancelConfirm))
})

test('upload locale strings compile and interpolate in vue-i18n', () => {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', missingWarn: false, fallbackWarn: false, messages: { 'zh-CN': zh, 'en-US': en } })
  const name = 'Calamity{Mod}@|'
  for (const locale of ['zh-CN', 'en-US']) {
    i18n.global.locale.value = locale
    for (const key of NEW_KEYS) {
      const text = i18n.global.t(`mods.${key}`, { name, status: 502, reason: 'Network {Error}' })
      assert.notEqual(text, `mods.${key}`, `${locale} ${key} is missing`)
      assert.ok(!/\{(name|status|reason)\}/.test(text), `${locale} ${key} left a placeholder`)
      if (key.startsWith('uploadSuccess') || key === 'uploadFailedNamed') assert.ok(text.includes(name), `${locale} ${key} must name the mod`)
    }
    assert.ok(i18n.global.t('mods.uploadFailedNamed', { name, reason: 'Network {Error}' }).includes('Network {Error}'))
    // The hints are rendered with t() too, so they must compile.
    for (const key of ['tmodOnlyHint', 'uploadLibraryHint']) {
      assert.equal(i18n.global.t(`mods.${key}`), locale === 'zh-CN' ? zh.mods[key] : en.mods[key])
    }
    assert.ok(i18n.global.t('mods.uploadFailedWithStatus', { status: 502 }).includes('502'))
  }
})
