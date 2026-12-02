<template>
  <div class="page-view logs-page">
    <PageHeader :title="t('logs.panelLogsTitle')" :description="t('logs.panelLogsDesc')">
      <template #actions>
        <Badge :variant="connectionStatus.color === 'success' ? 'success' : connectionStatus.color === 'processing' ? 'warning' : 'outline'">
          <span class="status-dot mr-1.5" :class="connectionStatus.dotClass" />
          {{ connectionStatus.text }}
        </Badge>
      </template>
    </PageHeader>

    <section class="log-toolbar">
      <div class="log-search">
        <Search class="h-4 w-4 text-muted-foreground" />
        <input v-model="searchText" :placeholder="t('logs.filterPlaceholder')" :aria-label="t('logs.filterPlaceholder')" />
      </div>
      <div class="log-toolbar-actions">
        <button
          type="button"
          class="log-action-button"
          :class="{ 'is-active': autoScroll }"
          :aria-pressed="autoScroll"
          :title="t('logs.autoScroll')"
          @click="toggleAutoScroll"
        >
          <ArrowDownToLine class="h-4 w-4" />
          <span>{{ autoScroll ? t('logs.autoScrollOn') : t('logs.autoScrollOff') }}</span>
        </button>
        <button type="button" class="log-icon-button" :title="t('logs.clearLogs')" :aria-label="t('logs.clearLogs')" @click="clearLogs">
          <Trash2 class="h-4 w-4" />
        </button>
        <button type="button" class="log-icon-button" :title="t('logs.downloadLogs')" :aria-label="t('logs.downloadLogs')" @click="downloadLogs">
          <Download class="h-4 w-4" />
        </button>
      </div>
    </section>

    <section class="terminal-panel">
      <div class="terminal-toolbar">
        <div class="terminal-title">
          <Terminal class="h-4 w-4 text-emerald-400" />
          <span>{{ t('logs.panelLogsTitle') }}</span>
          <span class="terminal-live">LIVE</span>
        </div>
        <span class="terminal-count">{{ t('logs.filtered') }}: {{ filteredLogs.length }}</span>
      </div>
      <div class="terminal-output" ref="logsContainer">
        <div v-if="filteredLogs.length === 0" class="terminal-empty">
          <Terminal class="h-12 w-12" />
          <p>{{ t('logs.awaitingLogs') }}</p>
        </div>
        <div v-else class="space-y-0.5 select-text">
          <div v-for="(log, index) in filteredLogs" :key="index" class="terminal-line">
            <span class="terminal-time">{{ log.time }}</span>
            <span v-if="log.level" class="terminal-level" :class="getLevelColorClass(log.level)">[{{ log.level }}]</span>
            <span class="break-all" :class="getLogColorClass(log.type)">{{ log.message }}</span>
          </div>
        </div>
      </div>
      <div class="terminal-footer">
        <div class="flex items-center gap-4">
          <span>{{ t('logs.total') }}: {{ logs.length }}</span>
          <span>{{ t('logs.filtered') }}: {{ filteredLogs.length }}</span>
        </div>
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
  level?: 'info' | 'warn' | 'error' | 'debug' | 'fatal'
  message: string
  time: string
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
    (log.level && log.level.toLowerCase().includes(search))
  )
})

const getLevelColorClass = (level: string) => {
  const l = level.toLowerCase()
  if (l === 'error' || l === 'fatal') return 'text-[#f85149]'
  if (l === 'warn') return 'text-[#d29922]'
  if (l === 'debug') return 'text-[#8b949e]'
  return 'text-[#58a6ff]'
}

const getLogColorClass = (type: string) => {
  switch (type) {
    case 'connected': return 'text-[#56d364] font-medium'
    case 'info': return 'text-[#c9d1d9]'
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
  const content = logs.value.map(log => `[${log.time}] ${log.level ? `[${log.level.toUpperCase()}] ` : ''}${log.message}`).join('\n')
  const blob = new Blob([content], { type: 'text/plain' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `panel-logs-${new Date().getTime()}.txt`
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
  const wsUrl = buildAuthenticatedWebSocketUrl('/api/ws/panel/logs')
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
.logs-page {
  min-height: calc(100vh - 8rem);
  padding-bottom: 2rem;
}

.log-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 12px;
  border: 1px solid hsl(var(--border));
  border-radius: var(--radius);
  background: hsl(var(--card));
  box-shadow: 0 1px 2px hsl(var(--foreground) / 0.04);
}

.log-search {
  display: flex;
  min-width: min(100%, 280px);
  flex: 1;
  align-items: center;
  gap: 8px;
  min-height: 40px;
  border: 1px solid hsl(var(--input));
  border-radius: 0.5rem;
  background: hsl(var(--background));
  padding: 0 12px;
}

.log-search input {
  min-width: 0;
  width: 100%;
  border: 0;
  outline: 0;
  background: transparent;
  color: hsl(var(--foreground));
  font-size: 0.875rem;
}

.log-search input::placeholder {
  color: hsl(var(--muted-foreground));
}

.log-search:focus-within {
  border-color: hsl(var(--primary));
  box-shadow: 0 0 0 3px hsl(var(--ring) / 0.3);
}

.log-toolbar-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}

.log-action-button,
.log-icon-button {
  display: inline-flex;
  min-height: 40px;
  align-items: center;
  justify-content: center;
  gap: 8px;
  border: 1px solid hsl(var(--border));
  border-radius: 0.5rem;
  background: hsl(var(--background));
  color: hsl(var(--muted-foreground));
  padding: 0 12px;
  font-size: 0.8125rem;
  font-weight: 600;
  transition: background 150ms ease, border-color 150ms ease, color 150ms ease;
}

.log-icon-button {
  width: 40px;
  padding: 0;
}

.log-action-button:hover,
.log-icon-button:hover {
  border-color: hsl(var(--primary) / 0.5);
  background: hsl(var(--accent));
  color: hsl(var(--foreground));
}

.log-action-button.is-active {
  border-color: hsl(160 84% 39% / 0.25);
  background: hsl(160 84% 39% / 0.1);
  color: hsl(160 84% 32%);
}

.terminal-panel {
  display: flex;
  min-height: 460px;
  flex: 1;
  flex-direction: column;
  overflow: hidden;
  border: 1px solid hsl(222 21% 12%);
  border-radius: var(--radius);
  background: #0d1117;
  box-shadow: 0 8px 24px hsl(222 47% 11% / 0.14);
}

.terminal-toolbar,
.terminal-footer {
  display: flex;
  min-height: 44px;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  background: #010409;
  color: #8b949e;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.6875rem;
}

.terminal-toolbar {
  border-bottom: 1px solid rgb(255 255 255 / 0.08);
  padding: 0 14px;
}

.terminal-title {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  color: #c9d1d9;
  font-family: Inter, 'Segoe UI', 'PingFang SC', sans-serif;
  font-size: 0.8125rem;
  font-weight: 700;
}

.terminal-live {
  border: 1px solid rgb(16 185 129 / 0.25);
  border-radius: 999px;
  background: rgb(16 185 129 / 0.1);
  color: #56d364;
  padding: 2px 7px;
  font-size: 0.625rem;
}

.terminal-count {
  white-space: nowrap;
}

.terminal-output {
  min-height: 0;
  flex: 1;
  overflow-y: auto;
  padding: 16px;
  color: #c9d1d9;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.875rem;
  line-height: 1.6;
}

.terminal-line {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  border-radius: 0.25rem;
  padding: 2px 8px;
  transition: background 150ms ease;
}

.terminal-line:hover {
  background: rgb(255 255 255 / 0.05);
}

.terminal-time,
.terminal-level {
  flex-shrink: 0;
  color: #8b949e;
  font-size: 0.75rem;
  user-select: none;
}

.terminal-level {
  width: 3.75rem;
  font-weight: 700;
  text-transform: uppercase;
}

.terminal-empty {
  display: flex;
  height: 100%;
  min-height: 300px;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 12px;
  color: #8b949e;
  opacity: 0.6;
}

.terminal-footer {
  min-height: 32px;
  border-top: 1px solid rgb(255 255 255 / 0.08);
  padding: 0 14px;
  user-select: none;
}

.status-dot {
  display: inline-block;
  width: 7px;
  height: 7px;
  border-radius: 999px;
}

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
