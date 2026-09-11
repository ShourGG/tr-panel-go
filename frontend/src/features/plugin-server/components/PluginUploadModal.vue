<template>
  <Dialog v-model="visible" :title="t('pluginServer.uploadGlobalPlugin')">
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
          type="file" 
          ref="fileInput" 
          class="hidden" 
          accept=".dll" 
          @change="handleFileChange"
        />
        
        <div class="flex flex-col items-center justify-center space-y-3">
          <div class="p-3 bg-muted rounded-full">
            <UploadCloud class="w-8 h-8 text-muted-foreground" :class="{'text-primary': isDragging}" />
          </div>
          
          <div v-if="uploadedFile" class="text-sm font-medium text-primary">
            {{ t('pluginServer.selectedFile', { name: uploadedFile.name, size: formatFileSize(uploadedFile.size) }) }}
            <p class="text-xs text-muted-foreground mt-1">{{ t('pluginServer.dragOrClickUpload') }}</p>
          </div>
          <div v-else>
            <p class="text-sm font-medium text-foreground">{{ t('pluginServer.dragOrClickUpload') }}</p>
            <p class="text-xs text-muted-foreground mt-1">
              {{ t('pluginServer.dllOnlyHint') }}
            </p>
          </div>
        </div>
      </div>
      
      <div v-if="uploading" class="mt-4">
        <div class="flex items-center justify-between text-xs text-muted-foreground mb-1">
          <span>{{ t('pluginServer.uploading') }}</span>
        </div>
        <div class="h-1.5 w-full bg-secondary rounded-full overflow-hidden">
          <div class="h-full bg-primary rounded-full animate-pulse w-full"></div>
        </div>
      </div>
    </div>
    
    <template #footer>
      <div class="flex justify-end gap-2 mt-4">
        <Button variant="outline" @click="handleCancel" :disabled="uploading">{{ t('pluginServer.cancel') }}</Button>
        <Button variant="default" @click="handleOk" :loading="uploading" :disabled="!uploadedFile">{{ t('pluginServer.confirmUpload') }}</Button>
      </div>
    </template>
  </Dialog>
</template>

<script setup lang="ts">
import { message } from '@/components/ui/toast'
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { UploadCloud } from 'lucide-vue-next'
import { uploadPlugin } from '@/api/pluginServer'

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
const uploadedFile = ref<File | null>(null)
const fileInput = ref<HTMLInputElement | null>(null)
const isDragging = ref(false)

watch(() => props.open, (newVal) => {
  visible.value = newVal
  if (!newVal) {
    uploadedFile.value = null
    isDragging.value = false
  }
})

watch(visible, (newVal) => {
  emit('update:open', newVal)
})

const validateFile = (file: File) => {
  const isDll = file.name.toLowerCase().endsWith('.dll')
  if (!isDll) {
    message.error(t('pluginServer.dllOnlyError'))
    return false
  }
  const isLt50M = file.size / 1024 / 1024 < 50
  if (!isLt50M) {
    message.error(t('pluginServer.fileTooLarge'))
    return false
  }
    return true
}

const formatFileSize = (bytes: number): string => {
  if (bytes === 0) return '0 B'
  const k = 1024
  const sizes = ['B', 'KB', 'MB', 'GB']
  const i = Math.floor(Math.log(bytes) / Math.log(k))
    return Math.round((bytes / Math.pow(k, i)) * 100) / 100 + ' ' + sizes[i]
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
      uploadedFile.value = file
    }
  }
  // Reset input value so same file can be selected again if needed
  if (fileInput.value) {
        fileInput.value.value = ''
  }
}

const handleDrop = (event: DragEvent) => {
  isDragging.value = false
  if (uploading.value) return
  
  if (event.dataTransfer?.files && event.dataTransfer.files.length > 0) {
    const file = event.dataTransfer.files[0]
    if (validateFile(file)) {
            uploadedFile.value = file
    }
  }
}

const handleOk = async () => {
  if (!uploadedFile.value) {
    message.warning(t('pluginServer.selectFileFirst'))
    return
  }
  try {
    uploading.value = true
    const res = await uploadPlugin(uploadedFile.value)
    if (res.success) {
      message.success(t('pluginServer.uploadSuccess'))
      visible.value = false
      emit('success')
    } else {
      message.error(res.error || t('pluginServer.uploadFailed'))
    }
  } catch (error: any) {
    message.error(error.message || t('pluginServer.uploadFailed'))
  } finally {
        uploading.value = false
  }
}

const handleCancel = () => {
    visible.value = false
}
</script>
