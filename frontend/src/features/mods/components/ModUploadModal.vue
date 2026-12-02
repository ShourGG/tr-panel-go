<template>
  <Dialog v-model="visible" :title="t('mods.uploadMod')">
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
            <p class="text-xs text-muted-foreground mt-1">{{ t('mods.uploadAutoEnableHint') }}</p>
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
    </div>

    <template #footer>
      <div class="flex justify-end gap-2 mt-4">
        <Button variant="outline" :disabled="uploading" @click="handleCancel">{{ t('common.cancel') }}</Button>
        <Button :loading="uploading" :disabled="!selectedFile" @click="handleOk">{{ t('common.upload') }}</Button>
      </div>
    </template>
  </Dialog>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { UploadCloud } from 'lucide-vue-next'

import { message } from '@/components/ui/toast'
import { uploadMod } from '@/api/modConfig'

import Dialog from '@/components/ui/dialog/Dialog.vue'
import Button from '@/components/ui/button/Button.vue'

interface Props {
  open: boolean
}

const props = defineProps<Props>()

const emit = defineEmits<{
  'update:open': [value: boolean]
  success: []
}>()

const { t } = useI18n()

const visible = ref(props.open)
const uploading = ref(false)
const uploadPercent = ref<number>()
const uploadSent = ref(false)
const selectedFile = ref<File | null>(null)
const fileInput = ref<HTMLInputElement | null>(null)
const isDragging = ref(false)

watch(() => props.open, (newVal) => {
  visible.value = newVal
  if (!newVal) {
    selectedFile.value = null
    isDragging.value = false
  }
})

watch(visible, (newVal) => {
  emit('update:open', newVal)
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
    message.error(t('mods.tmodOnlyError'))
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
    }
  }
}

const handleOk = async () => {
  if (uploading.value) return
  if (!selectedFile.value) {
    message.warning(t('mods.selectFileFirst'))
    return
  }

  try {
    uploading.value = true
    uploadPercent.value = undefined
    uploadSent.value = false
    const res = await uploadMod(selectedFile.value, ({ loaded, total }) => {
      if (!total) return
      uploadPercent.value = Math.min(100, Math.floor((loaded / total) * 100))
      uploadSent.value = loaded >= total
    })
    if (res.success) {
      message.success(t('mods.uploadSuccess'))
      visible.value = false
      emit('success')
      return
    }
    message.error(res.error || t('mods.uploadFailed'))
  } catch (error: any) {
    message.error(error.message || t('mods.uploadFailed'))
  } finally {
    uploading.value = false
  }
}

const handleCancel = () => {
  visible.value = false
}
</script>
