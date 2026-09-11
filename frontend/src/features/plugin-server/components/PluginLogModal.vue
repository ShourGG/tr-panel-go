<template>
  <Dialog v-model="visible" :title="t('pluginServer.pluginLog')" class="max-w-4xl">
    <div class="space-y-4 py-2">
      <!-- Toolbar -->
      <div class="flex flex-col sm:flex-row items-center justify-between gap-3 bg-muted/20 p-2 rounded-lg border border-border">
        <div class="flex items-center gap-3">
          <Button variant="outline" size="sm" @click="loadLogs" :loading="loading">
            <RefreshCw class="w-4 h-4 mr-2" :class="{'animate-spin': loading}" />
            {{ t('pluginServer.refresh') }}
          </Button>
          
          <label class="flex items-center gap-2 text-sm text-foreground cursor-pointer">
            <input 
              type="checkbox" 
              v-model="autoRefresh" 
              class="h-4 w-4 rounded border-border text-primary focus:ring-primary"
            />
            {{ t('pluginServer.autoRefreshLabel') }}
          </label>
        </div>
        
        <div class="flex items-center gap-2">
          <Badge v-if="autoRefresh" variant="outline" class="bg-emerald-500/10 text-emerald-500 border-emerald-500/20">
            <Activity class="w-3 h-3 mr-1" />
            {{ t('pluginServer.monitoring') }}?          </Badge>
          <Button variant="outline" size="sm" @click="clearLogs" class="text-red-500 hover:text-red-600 hover:bg-red-500/10 border-red-500/20">
            <Trash2 class="w-4 h-4 mr-2" />
            {{ t('pluginServer.clearDisplay') }}
          </Button>
        </div>
      </div>
      
      <!-- Log Content -->
      <div
        ref="logContainer"
        class="bg-[#0d1117] text-[#c9d1d9] p-4 rounded-xl border border-border font-mono text-[13px] overflow-auto h-[500px] max-h-[70vh] shadow-inner"
      >
        <div v-if="loading && !logs" class="flex flex-col items-center justify-center h-full text-muted-foreground opacity-50">
          <Loader2 class="w-8 h-8 animate-spin mb-4" />
          {{ t('pluginServer.loadingLogs') }}
        </div>
        <div v-else-if="logs" v-html="coloredLogs" class="whitespace-pre-wrap break-all"></div>
        <div v-else class="flex flex-col items-center justify-center h-full text-muted-foreground opacity-50">
          <FileText class="w-12 h-12 mb-4" />
          {{ t('pluginServer.noLogContent') }}
        </div>
      </div>
    </div>
    
    <template #footer>
      <div class="flex justify-end gap-2 mt-4">
        <Button variant="default" @click="handleCancel">{{ t('pluginServer.close') }}</Button>
      </div>
    </template>
  </Dialog>
</template>

<script setup lang="ts">
import { message } from '@/components/ui/toast'
import { ref, watch, onUnmounted, nextTick, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { RefreshCw, Trash2, Loader2, FileText, Activity } from 'lucide-vue-next'
import { getPluginServerLogs, type PluginServer } from '@/api/pluginServer'
import { ansiToHtml } from '@/utils/ansiToHtml'

import Dialog from '@/components/ui/dialog/Dialog.vue'
import Button from '@/components/ui/button/Button.vue'
import Badge from '@/components/ui/badge/Badge.vue'


interface Props {
  open: boolean
  pluginServer: PluginServer | null
}
const props = defineProps<Props>()

const emit = defineEmits<{
  'update:open': [value: boolean]
}>()

const { t } = useI18n()

const visible = ref(props.open)
const loading = ref(false)
const logs = ref('')
const autoRefresh = ref(false)
const logContainer = ref<HTMLElement>()

let refreshTimer: number | null = null

const coloredLogs = computed(() => {
  return logs.value ? ansiToHtml(logs.value) : ''
})

watch(() => props.open, (newVal) => {
  visible.value = newVal
  if (newVal) {
    loadLogs()
    if (autoRefresh.value) {
      startAutoRefresh()
    }
  } else {
    stopAutoRefresh()
  }
})

watch(visible, (newVal) => {
  emit('update:open', newVal)
})

watch(autoRefresh, (newVal) => {
  if (newVal && visible.value) {
    startAutoRefresh()
  } else {
    stopAutoRefresh()
  }
})

const loadLogs = async () => {
  try {
    loading.value = true
    const res = await getPluginServerLogs()
    if (res.success && res.data) {
      logs.value = res.data.logs || ''
      await nextTick()
      if (logContainer.value) {
        logContainer.value.scrollTop = logContainer.value.scrollHeight
      }
    } else {
      logs.value = t('pluginServer.loadLogFailed') + (res.error || t('pluginServer.unknownError'))
    }
  } catch (error: any) {
    message.error(error.message || t('pluginServer.loadLogFailed'))
    logs.value = t('pluginServer.loadLogFailed') + (error.message || t('pluginServer.unknownError'))
  } finally {
    loading.value = false
  }
}

const clearLogs = () => {
  logs.value = ''
}

const startAutoRefresh = () => {
  if (refreshTimer) {
    window.clearInterval(refreshTimer)
  }
  refreshTimer = window.setInterval(() => {
    loadLogs()
  }, 3000)
}

const stopAutoRefresh = () => {
  if (refreshTimer) {
    window.clearInterval(refreshTimer)
    refreshTimer = null
  }
}

const handleCancel = () => {
  visible.value = false
}

onUnmounted(() => {
  stopAutoRefresh()
})
</script>
