import assert from 'node:assert/strict'
import { readFileSync, readdirSync, statSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import test from 'node:test'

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
