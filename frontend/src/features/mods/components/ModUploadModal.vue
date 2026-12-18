<template>
  <Dialog v-model="visible" :title="t('mods.uploadMod')" :close-on-outside="!uploading" :before-close="allowClose">
    <div class="py-4">
      <div
        class="border-2 border-dashed rounded-xl p-8 text-center transition-colors cursor-pointer"
        :class="isDragging ? 'border-primary bg-primary/5' : 'border-border hover:border-primary/50 hover:bg-muted/30'"
        @dragover.prevent="isDragging = true"
        @dragleave.prevent="isDragging = false"
        @drop.prevent="handleDrop"
        @click="triggerFileInput"
      >
        <input
          ref="fileInput"
          type="file"
          class="hidden"
          accept=".tmod"
          @change="handleFileChange"
        />

        <div class="flex flex-col items-center justify-center space-y-3">
          <div class="p-3 bg-muted rounded-full">
            <UploadCloud class="w-8 h-8 text-muted-foreground" :class="{ 'text-primary': isDragging }" />
          </div>

          <div v-if="selectedFile" class="text-sm font-medium text-primary">
            {{ t('mods.selectedFile', { name: selectedFile.name, size: formatFileSize(selectedFile.size) }) }}
            <p class="text-xs text-muted-foreground mt-1">{{ t('mods.uploadLibraryHint') }}</p>
          </div>
          <div v-else>
            <p class="text-sm font-medium text-foreground">{{ t('mods.dragOrClickUpload') }}</p>
            <p class="text-xs text-muted-foreground mt-1">
              {{ t('mods.tmodOnlyHint') }}
            </p>
          </div>
        </div>
      </div>

      <div v-if="uploading" class="mt-4">
        <div class="flex items-center justify-between text-xs text-muted-foreground mb-1">
          <span role="status">{{ uploadSent ? t('mods.processingUpload') : t('mods.uploading') }}</span>
          <span v-if="!uploadSent && uploadPercent !== undefined">{{ uploadPercent }}%</span>
        </div>
        <progress
          v-if="!uploadSent"
          class="block h-2 w-full accent-primary"
          :aria-label="t('mods.uploading')"
          :value="uploadPercent"
          :max="100"
        ></progress>
      </div>

      <!-- X / Esc / Cancel while uploading: closing aborts the upload, so ask here first. -->
      <div
        v-if="confirmingClose"
        role="alert"
        aria-live="assertive"
        class="mt-4 rounded-lg border border-amber-500/30 bg-amber-500/10 p-3 text-sm text-foreground"
      >
        <p>{{ t('mods.uploadCancelConfirm') }}</p>
        <div class="mt-3 flex justify-end gap-2">
          <Button size="sm" variant="outline" @click="keepUploading">{{ t('mods.uploadKeepGoing') }}</Button>
          <Button size="sm" variant="destructive" @click="cancelUpload">{{ t('mods.uploadCancelAndClose') }}</Button>
        </div>
      </div>

      <!-- Inline error: stays next to the upload until the next attempt instead of in an auto-dismissed toast. -->
      <p
        v-if="uploadError"
        role="alert"
        aria-live="assertive"
        class="mt-4 whitespace-pre-wrap break-words rounded-lg border border-destructive/30 bg-destructive/10 p-3 text-sm text-destructive"
      >{{ uploadError }}</p>
    </div>

    <template #footer>
      <div class="flex justify-end gap-2 mt-4">
        <Button variant="outline" @click="handleCancel">{{ t('common.cancel') }}</Button>
        <Button :loading="uploading" :disabled="!selectedFile" @click="handleOk">{{ t('common.upload') }}</Button>
      </div>
    </template>
  </Dialog>
</template>

<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { UploadCloud } from 'lucide-vue-next'

import { uploadMod } from '@/api/modConfig'
import { message } from '@/components/ui/toast'
import { modUploadErrorMessage, modUploadSuccessMessage, uploadedModName } from '@/features/mods/utils/modUpload'

import Dialog from '@/components/ui/dialog/Dialog.vue'
import Button from '@/components/ui/button/Button.vue'

interface Props {
  open: boolean
}

const props = defineProps<Props>()

const emit = defineEmits<{
  'update:open': [value: boolean]
  success: [payload: { name: string }]
  // A failure that arrives while the page is mounted but the modal is closed. The user
  // cannot get there: X, Escape, the backdrop and the footer button all ask first
  // (allowClose), and a confirmed close aborts the upload, which then ends silently.
  // Only a parent that sets `open` to false mid-upload would reach it (none does);
  // the parent then picks the error surface, since it knows whether another dialog
  // still covers the page.
  error: [payload: { fileName: string; message: string }]
}>()

const { t } = useI18n()

const visible = ref(props.open)
const uploading = ref(false)
const uploadPercent = ref<number>()
const uploadSent = ref(false)
const selectedFile = ref<File | null>(null)
const fileInput = ref<HTMLInputElement | null>(null)
const isDragging = ref(false)
const uploadError = ref('')
// Shown when a close is requested while the upload runs (see allowClose).
const confirmingClose = ref(false)
// Aborts the running upload once the user confirms closing the modal.
let uploadAbort: AbortController | null = null

watch(() => props.open, (newVal) => {
  visible.value = newVal
  uploadError.value = ''
  confirmingClose.value = false
  if (!newVal) {
    selectedFile.value = null
    isDragging.value = false
  }
})

watch(visible, (newVal) => {
  emit('update:open', newVal)
})

// The request outlives the Mods page (no KeepAlive; only a confirmed close aborts it).
// Vue drops emits from unmounted components, so after navigation the result must be
// toasted here.
let unmounted = false
onUnmounted(() => {
  unmounted = true
})

const formatFileSize = (bytes: number): string => {
  if (bytes === 0) {
    return '0 B'
  }
  const unit = 1024
  const sizes = ['B', 'KB', 'MB', 'GB']
  const index = Math.floor(Math.log(bytes) / Math.log(unit))
  return `${Math.round((bytes / Math.pow(unit, index)) * 100) / 100} ${sizes[index]}`
}

const validateFile = (file: File) => {
  if (!file.name.toLowerCase().endsWith('.tmod')) {
    uploadError.value = t('mods.tmodOnlyError')
    return false
  }
  return true
}

const triggerFileInput = () => {
  if (!uploading.value) {
    fileInput.value?.click()
  }
}

const handleFileChange = (event: Event) => {
  const target = event.target as HTMLInputElement
  if (target.files && target.files.length > 0) {
    const file = target.files[0]
    if (validateFile(file)) {
      selectedFile.value = file
      uploadError.value = ''
    }
  }
  if (fileInput.value) {
    fileInput.value.value = ''
  }
}

const handleDrop = (event: DragEvent) => {
  isDragging.value = false
  if (uploading.value) {
    return
  }

  if (event.dataTransfer?.files && event.dataTransfer.files.length > 0) {
    const file = event.dataTransfer.files[0]
    if (validateFile(file)) {
      selectedFile.value = file
      uploadError.value = ''
    }
  }
}

const handleOk = async () => {
  if (uploading.value) return
  // Capture the file: closing the modal mid-upload resets selectedFile.
  const file = selectedFile.value
  if (!file) {
    uploadError.value = t('mods.selectFileFirst')
    return
  }
  uploadError.value = ''
  const abort = new AbortController()
  uploadAbort = abort

  try {
    uploading.value = true
    uploadPercent.value = undefined
    uploadSent.value = false
    const res = await uploadMod(file, ({ loaded, total }) => {
      if (!total) return
      uploadPercent.value = Math.min(100, Math.floor((loaded / total) * 100))
      uploadSent.value = loaded >= total
    }, abort.signal)
    if (!res?.success) {
      throw new Error(res?.error || '')
    }
    const name = uploadedModName(res, file.name)
    if (unmounted) {
      // The page and its profile editor are gone, so a global toast is the only surface left.
      message.success(modUploadSuccessMessage('library', name, t), 6000)
      return
    }
    visible.value = false
    // The parent knows which context opened the modal and reports success there.
    emit('success', { name })
  } catch (error) {
    // Cancelled from the close confirmation: the user dropped this upload on purpose,
    // so there is no failure to report anywhere.
    if (abort.signal.aborted) {
      return
    }
    const text = modUploadErrorMessage(error, t)
    if (unmounted) {
      // Checked first: after a back navigation `visible` can still be true, but the
      // inline alert is gone and an emit would be dropped.
      message.error(t('mods.uploadFailedNamed', { name: file.name, reason: text }))
    } else if (visible.value) {
      // The inline alert is the single error surface while the modal is open. After a
      // close and reopen mid-upload no file is selected, so name the file that failed.
      uploadError.value = selectedFile.value === file ? text : t('mods.uploadFailedNamed', { name: file.name, reason: text })
    } else {
      // The modal was closed through `open` without the close confirmation (see the
      // 'error' emit): the inline alert is gone. The parent knows whether the profile
      // editor is still open and keeps the failure next to it, so let it decide.
      emit('error', { fileName: file.name, message: text })
    }
  } finally {
    uploading.value = false
    confirmingClose.value = false
    if (uploadAbort === abort) {
      uploadAbort = null
    }
  }
}

// Every close path (Dialog X / Escape / backdrop and the footer button) asks here.
// Closing aborts a running upload, so ask first. The question is shown inside the
// modal, next to the progress it is about, and keeps the modal's own keyboard and
// backdrop handling. (The global confirm dialog would also be visible here: it uses
// Dialog's 'confirm' layer above page dialogs.)
const allowClose = () => {
  if (!uploading.value) {
    return true
  }
  confirmingClose.value = true
  return false
}

const keepUploading = () => {
  confirmingClose.value = false
}

// Confirmed: stop sending the file (the server discards an incomplete upload),
// then close. The aborted request settles silently in handleOk.
const cancelUpload = () => {
  confirmingClose.value = false
  uploadAbort?.abort()
  visible.value = false
}

const handleCancel = () => {
  if (allowClose()) {
    visible.value = false
  }
}
</script>
