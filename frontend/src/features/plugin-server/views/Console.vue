<template>
  <div class="page-view">
    <PageHeader :title="t('pluginServer.pluginTerminal')" :description="t('pluginServer.terminalDesc')">
      <template #actions>
        <Button variant="outline" @click="router.push('/plugin-server')">
          <ArrowLeft class="w-4 h-4 mr-2" />
          {{ t('pluginServer.backToControl') }}
        </Button>
        <Button variant="default" :loading="statusLoading" @click="refreshAll">
          <RefreshCw class="w-4 h-4 mr-2" :class="{ 'animate-spin': statusLoading }" />
          {{ t('pluginServer.refresh') }}
        </Button>
      </template>
    </PageHeader>

    <!-- Metrics -->
    <div class="grid grid-cols-1 md:grid-cols-3 gap-4">
      <Card class="bg-card/40 backdrop-blur-md">
        <CardContent class="p-5">
          <span class="text-xs font-medium text-muted-foreground uppercase tracking-wider">{{ t('pluginServer.serviceStatus') }}</span>
          <div class="mt-2 text-2xl font-bold text-foreground flex items-center gap-2">
            <span class="relative flex h-3 w-3">
              <span v-if="pluginServer?.status === 'running'" class="animate-ping absolute inline-flex h-full w-full rounded-full bg-emerald-400 opacity-75"></span>
              <span class="relative inline-flex rounded-full h-3 w-3" :class="pluginServer?.status === 'running' ? 'bg-emerald-500' : 'bg-zinc-500'"></span>
            </span>
            {{ pluginServer?.status === 'running' ? t('pluginServer.running') : t('pluginServer.stopped') }}
          </div>
          <div class="mt-1 text-xs text-muted-foreground font-mono">TShock {{ tshockVersion }}</div>
        </CardContent>
      </Card>
      
      <Card class="bg-card/40 backdrop-blur-md">
        <CardContent class="p-5">
          <span class="text-xs font-medium text-muted-foreground uppercase tracking-wider">{{ t('pluginServer.currentLog') }}</span>
          <div class="mt-2 text-2xl font-bold text-foreground truncate" :title="selectedLogFile || t('pluginServer.latestMainLog')">
            {{ selectedLogFile || t('pluginServer.latestMainLog') }}
          </div>
          <div class="mt-1 text-xs text-muted-foreground">
            <span :class="autoRefreshLogs ? 'text-emerald-500' : 'text-amber-500'">
              {{ autoRefreshLogs ? t('pluginServer.liveStreamOn') : t('pluginServer.liveStreamOff') }}
            </span>
          </div>
        </CardContent>
      </Card>
      
      <Card class="bg-card/40 backdrop-blur-md">
        <CardContent class="p-5">
          <span class="text-xs font-medium text-muted-foreground uppercase tracking-wider">{{ t('pluginServer.logVolume') }}</span>
          <div class="mt-2 text-2xl font-bold text-foreground font-mono">
            {{ logSize }}
          </div>
          <div class="mt-1 text-xs text-muted-foreground font-mono">
            {{ t('pluginServer.portColon') }} {{ pluginServer?.port || 7777 }}
          </div>
        </CardContent>
      </Card>
    </div>

    <!-- Terminal -->
    <div class="bg-[#0d1117] rounded-lg border border-border shadow-lg overflow-hidden flex flex-col">
      <!-- Terminal Header -->
      <div class="bg-[#010409] border-b border-white/10 px-4 py-3 flex flex-col sm:flex-row sm:items-center justify-between gap-4">
        <div class="flex items-center gap-2">
          <TerminalIcon class="w-5 h-5 text-emerald-500" />
          <h2 class="text-sm font-semibold text-[#c9d1d9]">LIVE OUTPUT</h2>
          <Badge v-if="autoRefreshLogs" variant="outline" class="ml-2 bg-emerald-500/10 text-emerald-500 border-emerald-500/20 text-[10px] h-5">
            {{ t('pluginServer.liveStreaming') }}
          </Badge>
          <Badge v-else variant="outline" class="ml-2 bg-zinc-500/10 text-zinc-400 border-zinc-500/20 text-[10px] h-5">
            {{ t('pluginServer.paused') }}
          </Badge>
        </div>
        
        <div class="flex flex-wrap items-center gap-2">
          <select
            v-if="logFiles.length > 0"
            v-model="selectedLogFile"
            @change="handleLogFileChange($event)"
            class="flex h-8 w-full sm:w-48 rounded-md border border-white/10 bg-white/5 px-3 py-1 text-xs text-[#c9d1d9] shadow-sm transition-colors focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-primary"
          >
            <option value="" class="bg-[#0d1117]">{{ t('pluginServer.latestLog') }}</option>
            <option v-for="file in logFiles" :key="file.name" :value="file.name" class="bg-[#0d1117]">
              {{ file.name }}
            </option>
          </select>
          
          <Button 
            variant="outline" 
            size="sm" 
            class="h-8 text-xs bg-white/5 border-white/10 text-[#c9d1d9] hover:bg-white/10 hover:text-white"
            @click="toggleAutoRefreshLogs"
          >
            {{ autoRefreshLogs ? t('pluginServer.pauseLive') : t('pluginServer.resumeLive') }}
          </Button>
          
          <Button 
            variant="outline" 
            size="icon" 
            class="h-8 w-8 bg-white/5 border-white/10 text-[#c9d1d9] hover:bg-white/10 hover:text-white"
            @click="refreshAll"
            :title="t('pluginServer.refresh')"
          >
            <RefreshCw class="w-4 h-4" />
          </Button>
          
          <Button 
            variant="outline" 
            size="icon" 
            class="h-8 w-8 bg-red-500/10 border-red-500/20 text-red-400 hover:bg-red-500/20 hover:text-red-300"
            @click="handleClearLogs"
            :title="t('pluginServer.clearPanel')"
          >
            <Trash2 class="w-4 h-4" />
          </Button>
        </div>
      </div>

      <!-- Terminal Window -->
      <div 
        ref="logContainer" 
        class="h-[500px] overflow-y-auto p-4 font-mono text-[13px] leading-relaxed text-[#c9d1d9]"
      >
        <div v-if="logs" v-html="coloredLogs" class="whitespace-pre-wrap break-words"></div>
        <div v-else class="h-full flex flex-col items-center justify-center text-muted-foreground opacity-50">
          <TerminalIcon class="w-12 h-12 mb-4" />
          {{ t('pluginServer.noLogOutput') }}
        </div>
      </div>

      <!-- Command Input -->
      <div class="bg-[#010409] border-t border-white/10 p-3 flex gap-3">
        <div class="relative flex-1">
          <ChevronRight class="absolute left-3 top-2.5 h-5 w-5 text-emerald-500" />
          <input
            v-model="commandInput"
            type="text"
            class="flex h-10 w-full rounded-md border border-white/10 bg-white/5 px-3 py-2 pl-10 text-sm text-[#c9d1d9] placeholder:text-zinc-500 focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-primary disabled:cursor-not-allowed disabled:opacity-50 font-mono"
            :placeholder="pluginServer?.status === 'running' ? t('pluginServer.inputCommandRunning') : t('pluginServer.inputCommandStopped')"
            :disabled="pluginServer?.status !== 'running' || sendingCommand"
            @keypress="handleCommandKeyPress"
          />
        </div>
        <Button
          variant="default"
          class="h-10 px-4 sm:px-6 shadow-sm shrink-0"
          :loading="sendingCommand"
          :disabled="pluginServer?.status !== 'running' || !commandInput.trim()"
          @click="handleSendCommand"
        >
          <Send class="w-4 h-4 sm:mr-2" />
          <span class="hidden sm:inline">{{ t('pluginServer.sendCommand') }}</span>
        </Button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { message } from '@/components/ui/toast'
import { computed, nextTick, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { onBeforeRouteLeave, useRouter } from 'vue-router'
import {
  ArrowLeft,
  Trash2,
  RefreshCw,
  Send,
  Terminal as TerminalIcon,
  ChevronRight
} from 'lucide-vue-next'
import {
  getPluginServer,
  getPluginServerLogFiles,
  getPluginServerLogs,
  sendPluginServerCommand,
  type PluginServer
} from '@/api/pluginServer'
import { buildAuthenticatedWebSocketUrl } from '@/shared/lib/websocket'
import { ansiToHtml } from '@/utils/ansiToHtml'

import Card from '@/components/ui/card/Card.vue'
import CardContent from '@/components/ui/card/CardContent.vue'
import Button from '@/components/ui/button/Button.vue'
import Badge from '@/components/ui/badge/Badge.vue'
import PageHeader from '@/components/ui/page-header/PageHeader.vue'

const router = useRouter()
const { t } = useI18n()
const pluginServer = ref<PluginServer | null>(null)
const statusLoading = ref(false)
const tshockVersion = ref('--')
const logSize = ref('--')
const logs = ref('')
const logFiles = ref<Array<{ name: string; size: number; modTime: number }>>([])
const selectedLogFile = ref<string>('')
const logContainer = ref<HTMLElement | null>(null)
const autoRefreshLogs = ref(true)
const commandInput = ref('')
const sendingCommand = ref(false)

let ws: WebSocket | null = null
let wsReconnectTimer: number | null = null
let pageDisposed = false

const coloredLogs = computed(() => logs.value ? ansiToHtml(logs.value) : '')

const loadPluginServerInfo = async (showLoading = true) => {
  try {
    if (showLoading) statusLoading.value = true
    const res = await getPluginServer()
    if (res.success && res.data) {
      pluginServer.value = res.data
      logSize.value = (res as any).logSize || '--'
      tshockVersion.value = (res as any).tshockVersion || '--'
    }
  } catch (error: any) {
    message.error(error.message || t('pluginServer.loadStatusFailed'))
  } finally {
    if (showLoading) statusLoading.value = false
  }
}

const loadLogFiles = async () => {
  try {
    const res = await getPluginServerLogFiles()
    if (res.success && res.data) {
      logFiles.value = (res.data.files || []).sort((a: any, b: any) => b.modTime - a.modTime)
    }
  } catch (error) {
    // Ignore
  }
}

const scrollLogsToBottom = async () => {
  await nextTick()
  if (logContainer.value) {
    logContainer.value.scrollTop = logContainer.value.scrollHeight
  }
}

const loadLogs = async () => {
  try {
    const res = await getPluginServerLogs(selectedLogFile.value || undefined)
    if (res.success && res.data) {
      logs.value = res.data.logs || ''
      await scrollLogsToBottom()
    }
  } catch (error) {
    // Ignore
  }
}

const refreshAll = async () => {
  await Promise.all([loadPluginServerInfo(), loadLogFiles()])
  await loadLogs()
}

const connectWebSocket = () => {
  if (pageDisposed || !autoRefreshLogs.value) return
  if (ws) ws.close()
  const wsUrl = buildAuthenticatedWebSocketUrl('/api/ws/logs/0')

  try {
    ws = new WebSocket(wsUrl)
    ws.onmessage = async (event) => {
      try {
        const data = JSON.parse(event.data)
        if (data.type === 'log') {
          const isAtBottom = logContainer.value
            ? (logContainer.value.scrollHeight - logContainer.value.scrollTop - logContainer.value.clientHeight) < 12
            : true
          logs.value += data.message
          if (isAtBottom) await scrollLogsToBottom()
        }
      } catch {
        // Ignore
      }
    }
    ws.onclose = () => {
      ws = null
      if (!pageDisposed && autoRefreshLogs.value) {
        wsReconnectTimer = window.setTimeout(connectWebSocket, 3000)
      }
    }
  } catch {
    // Ignore
  }
}

const disconnectWebSocket = () => {
  if (ws) {
    ws.close()
    ws = null
  }
  if (wsReconnectTimer) {
    clearTimeout(wsReconnectTimer)
    wsReconnectTimer = null
  }
}

const toggleAutoRefreshLogs = async () => {
  autoRefreshLogs.value = !autoRefreshLogs.value
  if (autoRefreshLogs.value) {
    connectWebSocket()
    await loadLogs()
  } else {
    disconnectWebSocket()
  }
}

const handleLogFileChange = async (event: Event) => {
  const target = event.target as HTMLSelectElement
  selectedLogFile.value = target.value
  await loadLogs()
}

const handleClearLogs = () => {
  logs.value = ''
}

const handleSendCommand = async () => {
  if (!commandInput.value.trim()) {
    message.warning(t('pluginServer.enterCommand'))
    return
  }
  if (pluginServer.value?.status !== 'running') {
    message.error(t('pluginServer.serverNotRunning'))
    return
  }
  sendingCommand.value = true
  try {
    const res = await sendPluginServerCommand(commandInput.value.trim())
    if (res.success) {
      commandInput.value = ''
      await loadLogs()
    } else {
      message.error(res.message || t('pluginServer.commandFailed'))
    }
  } catch (error: any) {
    message.error(error.message || t('pluginServer.commandFailed'))
  } finally {
    sendingCommand.value = false
  }
}

const handleCommandKeyPress = (event: KeyboardEvent) => {
  if (event.key === 'Enter' && !event.shiftKey) {
    event.preventDefault()
    handleSendCommand()
  }
}

const cleanupResources = () => {
  pageDisposed = true
  disconnectWebSocket()
}

onMounted(async () => {
  pageDisposed = false
  await Promise.all([loadPluginServerInfo(), loadLogFiles()])
  await loadLogs()
  if (autoRefreshLogs.value) {
    connectWebSocket()
  }
})

onBeforeRouteLeave(() => {
  cleanupResources()
})

onUnmounted(() => {
  cleanupResources()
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
