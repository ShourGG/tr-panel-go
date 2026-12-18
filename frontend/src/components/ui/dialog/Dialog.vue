<template>
  <Teleport to="body">
    <!-- Every dialog is teleported to body, and Vue places a Teleport's content where
         that Teleport was mounted. The app-level confirm dialog is mounted before any
         page, so with equal z-indexes a page dialog opened later would cover it. The
         confirm layer therefore sits above page dialogs; toasts (Toaster) stay above both. -->
    <div
      v-if="modelValue"
      class="fixed inset-0 flex items-center justify-center p-4 bg-background/80 backdrop-blur-sm"
      :class="layer === 'confirm' ? 'z-[10000]' : 'z-[9999]'"
    >
      <!-- Backdrop overlay -->
      <div class="absolute inset-0" @click="closeOnOutside && close()"></div>
      
      <!-- Modal panel -->
      <div 
        class="relative z-10 w-full max-w-lg overflow-hidden bg-card border border-border rounded-xl shadow-lg"
        :class="$attrs.class ?? ''"
      >
        <div class="px-6 py-4 border-b border-border flex justify-between items-center">
          <h3 class="text-lg font-semibold tracking-tight text-foreground">{{ title }}</h3>
          <button 
            @click="close" 
            class="text-muted-foreground hover:text-foreground hover:bg-secondary rounded-md p-1.5 transition-colors focus:outline-none focus:ring-2 focus:ring-ring"
          >
            <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><line x1="18" y1="6" x2="6" y2="18"></line><line x1="6" y1="6" x2="18" y2="18"></line></svg>
          </button>
        </div>
        
        <div class="px-6 py-5 max-h-[calc(100vh-16rem)] overflow-y-auto custom-scrollbar">
          <slot></slot>
        </div>
        
        <div v-if="$slots.footer" class="px-6 py-4 border-t border-border bg-muted/40 flex justify-end gap-3">
          <slot name="footer"></slot>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script lang="ts">
// Shared by every Dialog instance: the open dialogs, most recently opened last, and one
// window listener that closes only the top one on Escape. With nested dialogs (a
// confirm or the mod upload modal over the profile editor) a single key press must not
// close the outer dialog and discard its unsaved edits. A listener per dialog could not
// guarantee that: the browser runs microtasks between the listeners of one key press,
// so Vue had already removed the closed confirm from the stack when the next dialog's
// listener checked whether it was on top, and that dialog closed as well.
interface OpenDialog {
  id: symbol
  requestClose: () => void
}

const openDialogs: OpenDialog[] = []

const handleEscape = (event: KeyboardEvent) => {
  // An Escape something inside the dialog already handled (and marked with
  // preventDefault) is not a request to close the dialog.
  if (event.key !== 'Escape' || event.defaultPrevented) {
    return
  }
  const top = openDialogs[openDialogs.length - 1]
  if (!top) {
    return
  }
  event.preventDefault()
  top.requestClose()
}

const trackDialog = (dialog: OpenDialog, open: boolean) => {
  const index = openDialogs.findIndex(entry => entry.id === dialog.id)
  if (index !== -1) {
    openDialogs.splice(index, 1)
  }
  if (open) {
    openDialogs.push(dialog)
  }
  if (openDialogs.length > 0) {
    window.addEventListener('keydown', handleEscape)
  } else {
    window.removeEventListener('keydown', handleEscape)
  }
  // Keep the page behind locked while any dialog is still open.
  document.body.style.overflow = openDialogs.length > 0 ? 'hidden' : ''
}
</script>

<script setup lang="ts">
import { watch, onMounted, onUnmounted } from 'vue'

const props = withDefaults(defineProps<{
  modelValue: boolean
  title?: string
  closeOnOutside?: boolean
  // Runs before the X button, Escape or a backdrop click closes the dialog; returning
  // false keeps it open (e.g. to confirm cancelling a running upload first).
  beforeClose?: () => boolean
  // 'confirm' is only for the global ConfirmDialog: it must stay above any page dialog.
  layer?: 'dialog' | 'confirm'
}>(), {
  modelValue: false,
  title: '',
  closeOnOutside: true,
  layer: 'dialog'
})

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  'close': []
}>()

const close = () => {
  if (props.beforeClose && props.beforeClose() === false) {
    return
  }
  emit('update:modelValue', false)
  emit('close')
}

const dialog: OpenDialog = {
  id: Symbol('dialog'),
  requestClose: () => {
    if (props.modelValue) {
      close()
    }
  }
}

// Tracks the open state, which also locks body scroll while the dialog is open.
watch(() => props.modelValue, (val) => {
  trackDialog(dialog, val)
})

onMounted(() => {
  if (props.modelValue) {
    trackDialog(dialog, true)
  }
})

onUnmounted(() => {
  trackDialog(dialog, false)
})
</script>

<style scoped>
.custom-scrollbar::-webkit-scrollbar {
  width: 6px;
}
.custom-scrollbar::-webkit-scrollbar-track {
  background: transparent;
}
.custom-scrollbar::-webkit-scrollbar-thumb {
  @apply bg-border rounded-full;
}
</style>