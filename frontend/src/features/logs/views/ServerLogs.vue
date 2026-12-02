<template>
  <div class="page-view logs-page">
    <PageHeader :title="t('logs.serverLogsTitle')" :description="t('logs.serverLogsDesc')">
      <template #actions>
        <Badge :variant="connectionStatus.color === 'success' ? 'success' : connectionStatus.color === 'processing' ? 'warning' : 'outline'">
          <span class="status-dot mr-1.5" :class="connectionStatus.dotClass" />
          {{ connectionStatus.text }}
        </Badge>
      </template>
    </PageHeader>

    <section class="log-toolbar">
      <div class="log-context">
        <Terminal class="h-4 w-4 text-purple-500" />
        <span>{{ t('logs.serverLogsTitle') }}</span>
        <span class="terminal-live">ALL SERVERS</span>
      </div>
      <div class="log-toolbar-content">
        <div class="log-search">
          <Search class="h-4 w-4 text-muted-foreground" />
          <input v-model="searchText" :placeholder="t('logs.filterPlaceholder')" :aria-label="t('logs.filterPlaceholder')" />
        </div>
        <div class="log-toolbar-actions">
          <button type="button" class="log-action-button" :class="{ 'is-active': autoScroll }" :aria-pressed="autoScroll" :title="t('logs.autoScroll')" @click="toggleAutoScroll">
            <ArrowDownToLine class="h-4 w-4" />
            <span>{{ autoScroll ? t('logs.autoScrollOn') : t('logs.autoScrollOff') }}</span>
          </button>
          <button type="button" class="log-icon-button" :title="t('logs.clearLogs')" :aria-label="t('logs.clearLogs')" @click="clearLogs"><Trash2 class="h-4 w-4" /></button>
          <button type="button" class="log-icon-button" :title="t('logs.downloadLogs')" :aria-label="t('logs.downloadLogs')" @click="downloadLogs"><Download class="h-4 w-4" /></button>
        </div>
      </div>
    </section>

    <section class="terminal-panel">
      <div class="terminal-toolbar">
        <div class="terminal-title"><Terminal class="h-4 w-4 text-purple-400" /><span>{{ t('logs.serverLogsTitle') }}</span><span class="terminal-live">LIVE</span></div>
        <span class="terminal-count">{{ t('logs.filtered') }}: {{ filteredLogs.length }}</span>
      </div>
      <div class="terminal-output" ref="logsContainer">
        <div v-if="filteredLogs.length === 0" class="terminal-empty"><Terminal class="h-12 w-12" /><p>{{ t('logs.awaitingLogs') }}</p></div>
        <div v-else class="space-y-0.5 select-text">
          <div v-for="(log, index) in filteredLogs" :key="index" class="terminal-line">
            <span class="terminal-time">{{ log.time }}</span>
            <span v-if="log.roomName" class="text-purple-400 shrink-0 text-xs mt-0.5 select-none">[{{ log.roomName }}]</span>
            <span class="break-all" :class="getLogColorClass(log.type)">{{ log.message }}</span>
          </div>
        </div>
      </div>
      <div class="terminal-footer">
        <div class="flex items-center gap-4"><span>{{ t('logs.total') }}: {{ logs.length }}</span><span>{{ t('logs.filtered') }}: {{ filteredLogs.length }}</span></div>
        <span>{{ t('logs.uptime') }}: {{ connectionDuration }}</span>
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted, nextTick, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Terminal, Search, ArrowDownToLine, Trash2, Download } from 'lucide-vue-next'
import Badge from '@/components/ui/badge/Badge.vue'
import PageHeader from '@/components/ui/page-header/PageHeader.vue'
import { buildAuthenticatedWebSocketUrl } from '@/shared/lib/websocket'

const { t } = useI18n()
let ws: WebSocket | null = null

const connectionStatus = ref({
  color: 'default',
  text: t('logs.disconnected'),
  dotClass: 'bg-zinc-500'
})
const connectionStartTime = ref<number>(0)
const connectionDuration = ref<string>('00:00:00')

interface LogEntry {
  type: 'log' | 'info' | 'error' | 'connected'
  message: string
  time: string
  roomName?: string
}

const logs = ref<LogEntry[]>([])
const searchText = ref<string>('')
const autoScroll = ref<boolean>(true)
const logsContainer = ref<HTMLElement | null>(null)

const filteredLogs = computed(() => {
  if (!searchText.value) {
    return logs.value
  }
  const search = searchText.value.toLowerCase()
  return logs.value.filter(log =>
    log.message.toLowerCase().includes(search) ||
    (log.roomName && log.roomName.toLowerCase().includes(search))
  )
})

const getLogColorClass = (type: string) => {
  switch (type) {
    case 'connected': return 'text-[#56d364] font-medium'
    case 'info': return 'text-[#58a6ff]'
    case 'error': return 'text-[#f85149]'
    default: return 'text-[#c9d1d9]'
  }
}

const toggleAutoScroll = () => {
  autoScroll.value = !autoScroll.value
  if (autoScroll.value) {
    scrollToBottom()
  }
}

const clearLogs = () => {
  logs.value = []
}

const downloadLogs = () => {
  const content = logs.value.map(log => `[${log.time}] ${log.roomName ? `[${log.roomName}] ` : ''}${log.message}`).join('\n')
  const blob = new Blob([content], { type: 'text/plain' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `server-logs-${new Date().getTime()}.txt`
  a.click()
  URL.revokeObjectURL(url)
}

const scrollToBottom = () => {
  nextTick(() => {
    if (logsContainer.value) {
      logsContainer.value.scrollTop = logsContainer.value.scrollHeight
    }
  })
}

const connectWebSocket = () => {
  const wsUrl = buildAuthenticatedWebSocketUrl('/api/ws/server/logs')
  connectionStatus.value = {
    color: 'processing',
    text: t('logs.connecting'),
    dotClass: 'bg-yellow-500'
  }
  ws = new WebSocket(wsUrl)

  ws.onopen = () => {
    connectionStatus.value = {
      color: 'success',
      text: t('logs.connected'),
      dotClass: 'bg-green-500'
    }
    connectionStartTime.value = Date.now()
  }

  ws.onmessage = (event) => {
    try {
      const data = JSON.parse(event.data)
      logs.value.push(data)
      if (logs.value.length > 5000) {
        logs.value.shift()
      }
      if (autoScroll.value) {
        scrollToBottom()
      }
    } catch (error) {
      console.error('WebSocket message parse error:', error)
    }
  }

  ws.onerror = (error) => {
    console.error('WebSocket error:', error)
  }

  ws.onclose = () => {
    connectionStatus.value = {
      color: 'default',
      text: t('logs.disconnected'),
      dotClass: 'bg-zinc-500'
    }
  }
}

const disconnectWebSocket = () => {
  if (ws) {
    ws.close()
    ws = null
  }
}

let durationInterval: number | null = null
const updateConnectionDuration = () => {
  if (connectionStartTime.value === 0) {
    connectionDuration.value = '00:00:00'
    return
  }
  const duration = Math.floor((Date.now() - connectionStartTime.value) / 1000)
  const hours = Math.floor(duration / 3600)
  const minutes = Math.floor((duration % 3600) / 60)
  const seconds = duration % 60
  connectionDuration.value = `${String(hours).padStart(2, '0')}:${String(minutes).padStart(2, '0')}:${String(seconds).padStart(2, '0')}`
}

onMounted(() => {
  connectWebSocket()
  durationInterval = window.setInterval(updateConnectionDuration, 1000)
})

onUnmounted(() => {
  disconnectWebSocket()
  if (durationInterval) {
    clearInterval(durationInterval)
  }
})

watch(autoScroll, (newValue) => {
  if (newValue) {
    scrollToBottom()
  }
})
</script>

<style scoped>
::-webkit-scrollbar {
  width: 10px;
  height: 10px;
}
::-webkit-scrollbar-track {
  background: #0d1117;
}
::-webkit-scrollbar-thumb {
  background: #30363d;
  border-radius: 5px;
  border: 2px solid #0d1117;
}
::-webkit-scrollbar-thumb:hover {
  background: #484f58;
}
</style>
