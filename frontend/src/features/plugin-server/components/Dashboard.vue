<template>
  <Card class="bg-card/40 backdrop-blur-md">
    <CardHeader class="flex flex-row items-center justify-between pb-4">
      <CardTitle class="text-base sm:text-lg font-semibold">{{ t('pluginServer.dashboardTitle') }}</CardTitle>
      <Button variant="outline" size="sm" @click="$emit('refresh')" :disabled="loading">
        <RefreshCw class="w-4 h-4 mr-2" :class="{ 'animate-spin': loading }" />
        <span class="hidden sm:inline">{{ t('pluginServer.refresh') }}</span>
      </Button>
    </CardHeader>
    <CardContent>
      <div class="grid grid-cols-1 lg:grid-cols-10 gap-6">
        <!-- Left Section: Status and Information (70%) -->
        <div class="lg:col-span-7 space-y-6">
          <!-- Core Status -->
          <CoreStatus
            :status-text="statusText"
            :status-color="statusColor"
            :player-count="playerCount"
            :uptime="uptime"
            :port="pluginServer?.port || 7777"
          />
          
          <div class="h-px bg-border my-2"></div>
          
          <!-- Performance Monitoring -->
          <PerformanceMonitor
            :loading="isLoadingPerformance"
            :is-running="pluginServer?.status === 'running'"
            :cpu-usage="cpuUsage"
            :memory-used="memoryUsed"
            :memory-total-bytes="memoryTotalBytes"
            :plugin-total="pluginTotal"
            :plugin-enabled="pluginEnabled"
          />
          
          <div class="h-px bg-border my-2"></div>
          
          <!-- Server Details -->
          <ServerInfo
            :server-name="pluginServer?.serverName || t('pluginServer.notSet')"
            :world-file="pluginServer?.worldFile || 'plugin-test.wld'"
            :tshock-version="tshockVersion"
            :server-ip="serverIp"
            :last-start-time="lastStartTime"
            :log-size="logSize"
          />
        </div>
        
        <!-- Right Section: Control Panel (30%) -->
        <div class="lg:col-span-3">
          <ControlPanel
            :status="pluginServer?.status || 'stopped'"
            :loading="controlLoading"
            :is-mobile-view="isMobileView"
            :pid="pluginServer?.pid || '--'"
            :max-players="pluginServer?.maxPlayers || 8"
            :auto-refresh="autoRefresh"
            @start="$emit('start')"
            @stop="$emit('stop')"
            @restart="$emit('restart')"
            @view-logs="$emit('view-logs')"
            @config="$emit('config')"
          />
        </div>
      </div>
    </CardContent>
  </Card>
</template>

<script setup lang="ts">
import { computed, ref, onMounted, onUnmounted, watch } from 'vue'
import { RefreshCw } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import type { PluginServer } from '@/api/pluginServer'
import { getCpuUsage, getMemoryUsage } from '@/api/system'
import { getGlobalPlugins } from '@/api/pluginServer'

import Card from '@/components/ui/card/Card.vue'
import CardHeader from '@/components/ui/card/CardHeader.vue'
import CardTitle from '@/components/ui/card/CardTitle.vue'
import CardContent from '@/components/ui/card/CardContent.vue'
import Button from '@/components/ui/button/Button.vue'

import CoreStatus from './CoreStatus.vue'
import PerformanceMonitor from './PerformanceMonitor.vue'
import ServerInfo from './ServerInfo.vue'
import ControlPanel from './ControlPanel.vue'

interface Props {
  pluginServer: PluginServer | null
  loading?: boolean
  controlLoading?: boolean
  autoRefresh?: boolean
  serverIp?: string
  logSize?: string
  tshockVersion?: string
}

const props = withDefaults(defineProps<Props>(), {
  serverIp: '--',
  logSize: '--',
  tshockVersion: '--'
})

const { t } = useI18n()

const emit = defineEmits<{
  refresh: []
  start: []
  stop: []
  restart: []
  'view-logs': []
  config: []
}>()

const currentTime = ref(Date.now())
const isLoadingPerformance = ref(false)
const isMobileView = computed(() => {
  if (typeof window === 'undefined') return false
  return window.innerWidth < 640
})

const cpuUsage = ref(0)
const memoryUsed = ref(0)
const memoryTotalBytes = ref(0)
const pluginTotal = ref(0)
const pluginEnabled = ref(0)

let uptimeTimer: number | null = null
let performanceTimer: number | null = null
let performanceRequestInFlight = false

const loadPerformanceMetrics = async (options: { silent?: boolean } = {}) => {
  if (props.pluginServer?.status !== 'running' || performanceRequestInFlight) {
    return
  }

  const { silent = false } = options
  performanceRequestInFlight = true

  try {
    if (!silent) {
      isLoadingPerformance.value = true
    }

    const [cpuRes, memRes, pluginsRes] = await Promise.all([
      getCpuUsage().catch(() => ({ data: { usage: 0 } })),
      getMemoryUsage().catch(() => ({ data: { used: 0, total: 0 } })),
      getGlobalPlugins().catch(() => ({ data: [] }))
    ])
    if (cpuRes.data) {
      cpuUsage.value = cpuRes.data.usage || 0
    }
    if (memRes.data) {
      memoryUsed.value = memRes.data.used || 0
      memoryTotalBytes.value = memRes.data.total || 0
    }
    if (pluginsRes.data && Array.isArray(pluginsRes.data)) {
      pluginTotal.value = pluginsRes.data.length
      pluginEnabled.value = pluginsRes.data.filter((p: any) => p.enabled).length
    }
  } catch (error) {
    console.error(t('pluginServer.loadPerfFailed'), error)
  } finally {
    performanceRequestInFlight = false
    if (!silent) {
      isLoadingPerformance.value = false
    }
  }
}

const startUptimeTimer = () => {
  if (uptimeTimer) {
    return
  }

  uptimeTimer = window.setInterval(() => {
    currentTime.value = Date.now()
  }, 1000)
}

const stopUptimeTimer = () => {
  if (uptimeTimer) {
    clearInterval(uptimeTimer)
    uptimeTimer = null
  }
}

const startPerformancePolling = () => {
  if (performanceTimer) {
    return
  }

  performanceTimer = window.setInterval(() => {
    if (document.hidden) {
      return
    }

    void loadPerformanceMetrics({ silent: true })
  }, 5000)
}

const stopPerformancePolling = () => {
  if (performanceTimer) {
    clearInterval(performanceTimer)
    performanceTimer = null
  }
}

onMounted(() => {
  if (props.pluginServer?.status === 'running') {
    currentTime.value = Date.now()
    startUptimeTimer()
    startPerformancePolling()
    void loadPerformanceMetrics()
  }
})

onUnmounted(() => {
  stopUptimeTimer()
  stopPerformancePolling()
})

watch(() => props.pluginServer?.status, (newStatus) => {
  if (newStatus === 'running') {
    currentTime.value = Date.now()
    startUptimeTimer()
    startPerformancePolling()
    void loadPerformanceMetrics()
    return
  }

  stopUptimeTimer()
  stopPerformancePolling()
  isLoadingPerformance.value = false
})

const statusText = computed(() => {
  return props.pluginServer?.status === 'running' ? t('pluginServer.running') : t('pluginServer.stopped')
})

const statusColor = computed(() => {
  return props.pluginServer?.status === 'running'
    ? 'bg-emerald-500'
    : 'bg-zinc-500'
})

const uptime = computed(() => {
  if (!props.pluginServer?.startTime || props.pluginServer.status !== 'running') {
    return '--'
  }
  const start = new Date(props.pluginServer.startTime).getTime()
  const diff = currentTime.value - start
  const hours = Math.floor(diff / (1000 * 60 * 60))
  const minutes = Math.floor((diff % (1000 * 60 * 60)) / (1000 * 60))
  if (hours > 0) {
    return `${hours}h ${minutes}m`
  } else {
    return `${minutes}m`
  }
})

const playerCount = computed(() => {
  const max = props.pluginServer?.maxPlayers || 8
  return `0/${max}`
})

const lastStartTime = computed(() => {
  if (!props.pluginServer?.startTime) {
    return '--'
  }
  const date = new Date(props.pluginServer.startTime)
  return date.toLocaleString('zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit'
  })
})

const tshockVersion = computed(() => props.tshockVersion || '--')
const serverIp = computed(() => props.serverIp || '--')
const logSize = computed(() => props.logSize || '--')
</script>
