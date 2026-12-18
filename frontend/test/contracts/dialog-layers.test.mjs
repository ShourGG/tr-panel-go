import assert from 'node:assert/strict'
import { readFileSync, readdirSync, statSync } from 'node:fs'
import { createRequire } from 'node:module'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import test from 'node:test'

const require = createRequire(import.meta.url)
const ts = require('typescript')
const vue = require('vue')
const { parse: parseSfc, compileScript } = require('vue/compiler-sfc')

const srcRoot = new URL('../../src/', import.meta.url)
const read = path => readFileSync(new URL(path, srcRoot), 'utf8')

const dialogSource = read('components/ui/dialog/Dialog.vue')
const confirmSource = read('components/ui/confirm/ConfirmDialog.vue')
const toasterSource = read('components/ui/toast/Toaster.vue')
const appSource = read('App.vue')

const zIndexes = source => [...source.matchAll(/\bz-\[(\d+)\]/g)].map(match => Number(match[1]))

// The z-index class the Dialog overlay gets for a given layer prop, taken from
// the overlay's own :class binding.
function overlayZIndex(layer) {
  const overlay = dialogSource.match(/<Teleport to="body">[\s\S]*?<div\s+([^>]*v-if="modelValue"[^>]*)>/)
  assert.ok(overlay, 'Dialog overlay not found')
  const binding = overlay[1].match(/:class="([^"]+)"/)
  assert.ok(binding, 'the Dialog overlay must pick its z-index from the layer prop')
  assert.doesNotMatch(overlay[1].match(/\bclass="([^"]*)"/)?.[1] ?? '', /\bz-\[/, 'no fixed z-index besides the layer binding')
  const classes = new Function('layer', `return (${binding[1]})`)(layer)
  const [z] = zIndexes(String(classes))
  assert.ok(Number.isFinite(z), `no z-index for layer ${layer}`)
  return z
}

// Vue mounts a Teleport's content at the place in <body> where that Teleport
// was mounted. App.vue mounts ConfirmDialog once, before any page navigated to
// later, so every page Dialog comes after it in the DOM and would cover it at
// an equal z-index: e.g. deleting a mod inside the mod-profile editor put the
// confirm behind the editor's backdrop, and clicking that backdrop closed the
// editor with its unsaved edits.
test('the global confirm renders above page dialogs and below toasts', () => {
  assert.match(dialogSource, /<Teleport to="body">/)
  assert.match(appSource, /<router-view \/>[\s\S]*<ConfirmDialog \/>/)

  const pageDialog = overlayZIndex('dialog')
  const confirm = overlayZIndex('confirm')
  assert.equal(overlayZIndex(undefined), pageDialog, 'dialogs default to the page layer')
  assert.match(dialogSource, /layer: 'dialog'/, 'the page layer is the default')
  assert.ok(confirm > pageDialog, `confirm z=${confirm} must be above page dialogs z=${pageDialog}`)

  assert.match(confirmSource, /<Dialog\b[^>]*\blayer="confirm"/, 'ConfirmDialog must use the confirm layer')

  // Toaster is not teleported; its fixed z-index must beat every dialog layer.
  const [toaster] = zIndexes(toasterSource)
  for (const z of zIndexes(dialogSource)) {
    assert.ok(toaster > z, `toasts z=${toaster} must stay above dialog z=${z}`)
  }
})

test('only the global confirm uses the confirm layer', () => {
  const walk = dir => readdirSync(dir).flatMap(name => {
    const path = join(dir, name)
    return statSync(path).isDirectory() ? walk(path) : [path]
  })
  const root = fileURLToPath(srcRoot)
  const users = walk(root)
    .filter(path => path.endsWith('.vue'))
    .map(path => path.slice(root.length).replace(/\\/g, '/').replace(/^\//, ''))
    .filter(path => path !== 'components/ui/dialog/Dialog.vue')
    .filter(path => /\blayer="confirm"/.test(read(path)))
  assert.deepEqual(users, ['components/ui/confirm/ConfirmDialog.vue'])
})

// --- Escape handling, run on the real Dialog.vue and ConfirmDialog.vue ---

// Compiles a single-file component and evaluates it with the given imports
// and browser globals.
function loadComponent(path, imports, globals) {
  const { descriptor, errors } = parseSfc(read(path), { filename: path })
  assert.deepEqual(errors, [], `${path} does not parse`)
  const script = compileScript(descriptor, { id: path, inlineTemplate: true })
  const js = ts.transpileModule(script.content, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  }).outputText
  const module = { exports: {} }
  const load = id => {
    if (id === 'vue') return vue
    if (id in imports) return imports[id]
    throw new Error(`${path}: unexpected import ${id}`)
  }
  new Function('require', 'exports', 'module', 'window', 'document', js)(load, module.exports, module, globals.window, globals.document)
  return module.exports.default
}

function loadConfirmModule() {
  const module = { exports: {} }
  const js = ts.transpileModule(read('components/ui/confirm/index.ts'), {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  }).outputText
  new Function('require', 'exports', 'module', js)(id => {
    assert.equal(id, 'vue')
    return vue
  }, module.exports, module)
  return module.exports
}

// Lets every pending microtask run, including Vue's scheduler flush.
const settle = () => new Promise(resolve => setImmediate(resolve))

// A window whose keydown dispatch behaves like a browser dispatching a real key
// press: listeners run in registration order, one removed during the dispatch
// is skipped, and microtasks (so Vue's flush) run after each listener.
function createFakeWindow() {
  const listeners = []
  return {
    listeners,
    addEventListener(type, listener) {
      if (type === 'keydown' && !listeners.includes(listener)) listeners.push(listener)
    },
    removeEventListener(type, listener) {
      const index = listeners.indexOf(listener)
      if (type === 'keydown' && index !== -1) listeners.splice(index, 1)
    },
    async pressEscape({ alreadyHandled = false } = {}) {
      const event = {
        key: 'Escape',
        defaultPrevented: alreadyHandled,
        preventDefault() { this.defaultPrevented = true },
      }
      for (const listener of [...listeners]) {
        if (!listeners.includes(listener)) continue
        listener(event)
        await settle()
      }
      await settle()
      return event
    },
  }
}

// A tiny renderer: enough for Dialog's Teleport to body and its markup.
function createTestRenderer() {
  const body = { tag: 'body', children: [], parent: null, props: {} }
  const node = fields => ({ children: [], parent: null, props: {}, ...fields })
  const remove = child => {
    if (!child.parent) return
    child.parent.children.splice(child.parent.children.indexOf(child), 1)
    child.parent = null
  }
  const renderer = vue.createRenderer({
    createElement: tag => node({ tag }),
    createText: text => node({ text }),
    createComment: text => node({ comment: text }),
    setText: (target, text) => { target.text = text },
    setElementText: (element, text) => { element.children = [node({ text, parent: element })] },
    insert: (child, parent, anchor) => {
      remove(child)
      const index = anchor ? parent.children.indexOf(anchor) : -1
      if (index === -1) parent.children.push(child)
      else parent.children.splice(index, 0, child)
      child.parent = parent
    },
    remove,
    parentNode: target => target.parent,
    nextSibling: target => target.parent?.children[target.parent.children.indexOf(target) + 1] ?? null,
    querySelector: selector => (selector === 'body' ? body : null),
    patchProp: (element, key, _previous, next) => { element.props[key] = next },
  })
  return { renderer, body }
}

// The app as App.vue builds it: ConfirmDialog is mounted at startup and a page
// with its own dialogs is mounted later, as lazily loaded routes are.
function mountDialogApp({ pageDialogs = ['editor'], beforeClose = {} } = {}) {
  const window = createFakeWindow()
  const document = { body: { style: { overflow: '' } } }
  const Dialog = loadComponent('components/ui/dialog/Dialog.vue', {}, { window, document })
  const confirm = loadConfirmModule()
  const stub = tag => vue.defineComponent((_props, { slots }) => () => vue.h(tag, null, slots.default?.()))
  const ConfirmDialog = loadComponent('components/ui/confirm/ConfirmDialog.vue', {
    'vue-i18n': { useI18n: () => ({ t: key => key }) },
    'lucide-vue-next': { AlertTriangle: stub('svg'), HelpCircle: stub('svg') },
    '@/components/ui/dialog/Dialog.vue': { __esModule: true, default: Dialog },
    '@/components/ui/button/Button.vue': { __esModule: true, default: stub('button') },
    './index': confirm,
  }, { window, document })

  const open = Object.fromEntries(pageDialogs.map(name => [name, vue.ref(false)]))
  const pageMounted = vue.ref(false)
  const Page = vue.defineComponent(() => () => pageDialogs.map(name => vue.h(Dialog, {
    modelValue: open[name].value,
    'onUpdate:modelValue': value => { open[name].value = value },
    title: name,
    beforeClose: beforeClose[name],
  }, { default: () => name })))
  const App = vue.defineComponent(() => () => [vue.h(ConfirmDialog), pageMounted.value ? vue.h(Page) : null])

  const { renderer } = createTestRenderer()
  const app = renderer.createApp(App)
  app.config.warnHandler = () => {}
  app.mount({ tag: 'root', children: [], parent: null, props: {} })
  return {
    window,
    document,
    confirm,
    open,
    async showPage() {
      pageMounted.value = true
      await settle()
    },
    async openDialog(name) {
      open[name].value = true
      await settle()
    },
    state: () => ({
      ...Object.fromEntries(pageDialogs.map(name => [name, open[name].value])),
      confirm: confirm.confirmState.open,
    }),
    unmount: () => app.unmount(),
  }
}

// Deleting a mod inside the open mod-profile editor (Config.vue) asks for a
// confirmation. Escape must cancel only that confirmation: one key press used
// to close the editor too, and reopening it discarded the unsaved edits.
test('Escape on a confirm over a page dialog closes only the confirm', async () => {
  const app = mountDialogApp()
  await app.showPage()
  await app.openDialog('editor')
  const answer = app.confirm.confirmDialog({ description: 'delete?' })
  await settle()
  assert.deepEqual(app.state(), { editor: true, confirm: true })

  const event = await app.window.pressEscape()
  assert.equal(event.defaultPrevented, true)
  assert.deepEqual(app.state(), { editor: true, confirm: false })
  assert.equal(await answer, false, 'Escape cancels the confirmation')
  assert.equal(app.document.body.style.overflow, 'hidden', 'the page behind the editor stays locked')

  await app.window.pressEscape()
  assert.deepEqual(app.state(), { editor: false, confirm: false })
  assert.equal(app.document.body.style.overflow, '')
  app.unmount()
})

test('Escape on nested page dialogs closes the most recently opened one', async () => {
  const app = mountDialogApp({ pageDialogs: ['editor', 'upload'] })
  await app.showPage()
  await app.openDialog('editor')
  await app.openDialog('upload')

  await app.window.pressEscape()
  assert.deepEqual(app.state(), { editor: true, upload: false, confirm: false })
  await app.window.pressEscape()
  assert.deepEqual(app.state(), { editor: false, upload: false, confirm: false })

  // The order of opening counts, not the order of mounting.
  await app.openDialog('upload')
  await app.openDialog('editor')
  await app.window.pressEscape()
  assert.deepEqual(app.state(), { editor: false, upload: true, confirm: false })
  app.unmount()
  assert.deepEqual(app.window.listeners, [], 'no Escape listener is left behind')
})

test('Escape that is already handled or refused by the top dialog closes nothing below it', async () => {
  let allowUploadClose = false
  const app = mountDialogApp({ pageDialogs: ['editor', 'upload'], beforeClose: { upload: () => allowUploadClose } })
  await app.showPage()
  await app.openDialog('editor')
  await app.openDialog('upload')

  // For example a dropdown inside the dialog that closed itself on Escape.
  allowUploadClose = true
  await app.window.pressEscape({ alreadyHandled: true })
  assert.deepEqual(app.state(), { editor: true, upload: true, confirm: false })

  // A running upload keeps its dialog open; the editor below must stay too.
  allowUploadClose = false
  await app.window.pressEscape()
  assert.deepEqual(app.state(), { editor: true, upload: true, confirm: false })

  allowUploadClose = true
  await app.window.pressEscape()
  assert.deepEqual(app.state(), { editor: true, upload: false, confirm: false })
  app.unmount()
})
