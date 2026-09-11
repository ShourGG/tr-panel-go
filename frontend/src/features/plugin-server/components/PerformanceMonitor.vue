<template>
  <div class="space-y-3">
    <!-- Header -->
    <div class="flex items-center justify-between">
      <h3 class="text-sm font-semibold flex items-center gap-2">
        <Activity class="w-4 h-4 text-emerald-500" />
        {{ t('pluginServer.perfMonitor') }}
      </h3>
      <div class="flex items-center text-xs text-muted-foreground">
        <RefreshCw class="w-3 h-3 mr-1.5" :class="{ 'animate-spin': loading }" />
        <span class="hidden sm:inline">{{ loading ? t('pluginServer.updating') : t('pluginServer.autoUpdateInterval') }}</span>
        <span class="sm:hidden">{{ loading ? '...' : '5s' }}</span>
      </div>
    </div>

    <!-- Metrics Grid -->
    <div class="grid grid-cols-1 sm:grid-cols-3 gap-3">
      <!-- CPU Usage -->
      <div class="bg-card rounded-lg p-4 border border-border shadow-sm">
        <div class="flex items-center gap-2 mb-3 text-muted-foreground text-sm font-medium">
          <Cpu class="w-4 h-4" />
          <span>{{ t('pluginServer.cpuUsage') }}</span>
        </div>
        <div class="text-2xl font-bold font-mono mb-3" :class="cpuValueColor">
          {{ cpuValue }}
        </div>
        <div class="h-1.5 w-full bg-secondary rounded-full overflow-hidden">
          <div 
            class="h-full rounded-full transition-all duration-500 ease-out"
            :class="cpuProgressBgClass"
            :style="{ width: `${cpuPercent}%` }"
          ></div>
        </div>
      </div>

      <!-- Memory Usage -->
      <div class="bg-card rounded-lg p-4 border border-border shadow-sm">
        <div class="flex items-center justify-between mb-3">
          <div class="flex items-center gap-2 text-muted-foreground text-sm font-medium">
            <MemoryStick class="w-4 h-4" />
            <span>{{ t('pluginServer.memUsage') }}</span>
          </div>
          <div class="text-xs text-muted-foreground font-mono">
            {{ memoryTotal }}
          </div>
        </div>
        <div class="text-2xl font-bold font-mono mb-3" :class="memoryValueColor">
          {{ memoryValue }}
        </div>
        <div class="h-1.5 w-full bg-secondary rounded-full overflow-hidden">
          <div 
            class="h-full rounded-full transition-all duration-500 ease-out"
            :class="memoryProgressBgClass"
            :style="{ width: `${memoryPercent}%` }"
          ></div>
        </div>
      </div>

      <!-- Plugins -->
      <div class="bg-card rounded-lg p-4 border border-border shadow-sm flex flex-col justify-between">
        <div class="flex items-center gap-2 mb-3 text-muted-foreground text-sm font-medium">
          <Blocks class="w-4 h-4" />
          <span>{{ t('pluginServer.pluginStatus') }}</span>
        </div>
        <div class="flex items-baseline gap-2 mb-1">
          <span class="text-2xl font-bold font-mono text-primary dark:text-primary">
            {{ pluginCount }}
          </span>
          <span class="text-xs text-muted-foreground">{{ t('pluginServer.total') }}</span>
        </div>
        <div class="text-xs text-muted-foreground mt-auto">
          {{ t('pluginServer.enabled') }}: <span class="font-mono text-foreground">{{ enabledPlugins }}</span>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Activity, RefreshCw, Cpu, MemoryStick, Blocks } from 'lucide-vue-next'

const { t } = useI18n()

const props = defineProps<{
  loading: boolean
  isRunning: boolean
  cpuUsage: number
  memoryUsed: number
  memoryTotalBytes: number
  pluginTotal: number
  pluginEnabled: number
}>()

const cpuPercent = computed(() => Math.min(100, Math.max(0, props.cpuUsage)))
const cpuValue = computed(() => {
  if (!props.isRunning) return '--'
  return `${cpuPercent.value.toFixed(1)}%`
})

const cpuProgressBgClass = computed(() => {
  if (cpuPercent.value > 80) return 'bg-red-500'
  if (cpuPercent.value > 60) return 'bg-amber-500'
  return 'bg-emerald-500'
})

const cpuValueColor = computed(() => {
  if (!props.isRunning) return 'text-muted-foreground opacity-50'
  if (cpuPercent.value > 80) return 'text-red-500'
  if (cpuPercent.value > 60) return 'text-amber-500'
  return 'text-emerald-500'
})

const memoryPercent = computed(() => {
  if (props.memoryTotalBytes === 0) return 0
  return Math.min(100, Math.max(0, (props.memoryUsed / props.memoryTotalBytes) * 100))
})

const memoryValue = computed(() => {
  if (!props.isRunning) return '--'
  return `${(props.memoryUsed / 1024 / 1024).toFixed(0)} MB`
})

const memoryTotal = computed(() => {
  if (!props.isRunning) return '--'
  return `${(props.memoryTotalBytes / 1024 / 1024).toFixed(0)} MB`
})

const memoryProgressBgClass = computed(() => {
  if (memoryPercent.value > 80) return 'bg-red-500'
  if (memoryPercent.value > 60) return 'bg-amber-500'
  return 'bg-emerald-500'
})

const memoryValueColor = computed(() => {
  if (!props.isRunning) return 'text-muted-foreground opacity-50'
  if (memoryPercent.value > 80) return 'text-red-500'
  if (memoryPercent.value > 60) return 'text-amber-500'
  return 'text-emerald-500'
})

const pluginCount = computed(() => {
  if (!props.isRunning) return '--'
  return props.pluginTotal
})

const enabledPlugins = computed(() => {
  if (!props.isRunning) return '--'
  return props.pluginEnabled
})
</script>