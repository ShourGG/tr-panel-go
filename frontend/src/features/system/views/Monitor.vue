<template>
  <div class="page-view">
    <!-- Header -->
    <div class="page-header">
      <div>
        <h1 class="page-header__title">{{ t('monitor.title') }}</h1>
        <p class="page-header__description">{{ t('monitor.subtitle') }}</p>
      </div>
      <div class="page-header__actions">
        <Button variant="outline" @click="handleRefresh" :loading="refreshing">
          <RefreshCw class="w-4 h-4 mr-2" /> {{ t('common.refresh') }}
        </Button>
      </div>
    </div>

    <div v-if="pageLoading" class="flex flex-col items-center justify-center py-32 text-muted-foreground">
       <Loader2 class="w-6 h-6 animate-spin text-primary mb-2" />
       <p class="text-sm font-medium">{{ t('monitor.loading') }}</p>
    </div>

    <template v-else>
      <div class="grid grid-cols-1 lg:grid-cols-2 gap-6 mb-6">
        
        <!-- Hardware Info -->
        <Card class="bg-card/40 backdrop-blur-md overflow-hidden">
          <CardHeader class="border-b border-border bg-muted/20">
             <div class="flex items-center gap-2">
               <Server class="w-5 h-5 text-primary" />
               <CardTitle>{{ t('monitor.hardwareInfo') }}</CardTitle>
             </div>
          </CardHeader>
          <CardContent class="p-0">
             <table class="w-full text-sm text-left">
               <tbody class="divide-y divide-border">
                 <tr class="hover:bg-muted/30">
                   <th class="px-6 py-3 font-medium text-muted-foreground w-1/3">{{ t('monitor.osArch') }}</th>
                   <td class="px-6 py-3">{{ systemInfo.os }} <span class="text-muted-foreground ml-2">({{ systemInfo.arch }})</span></td>
                 </tr>
                 <tr class="hover:bg-muted/30">
                   <th class="px-6 py-3 font-medium text-muted-foreground">{{ t('monitor.hostname') }}</th>
                   <td class="px-6 py-3 font-mono text-xs">{{ systemInfo.hostname }}</td>
                 </tr>
                 <tr class="hover:bg-muted/30">
                   <th class="px-6 py-3 font-medium text-muted-foreground">{{ t('monitor.cpuCores') }}</th>
                   <td class="px-6 py-3">{{ systemInfo.cpuCores }} {{ t('monitor.cores') }}</td>
                 </tr>
                 <tr class="hover:bg-muted/30">
                   <th class="px-6 py-3 font-medium text-muted-foreground">{{ t('monitor.totalMemory') }}</th>
                   <td class="px-6 py-3">{{ formatBytes(systemInfo.totalMemory) }}</td>
                 </tr>
                 <tr class="hover:bg-muted/30">
                   <th class="px-6 py-3 font-medium text-muted-foreground w-1/3">{{ t('monitor.freeMemory') }}</th>
                   <td class="px-6 py-3">{{ formatBytes(systemInfo.freeMemory) }}</td>
                 </tr>
                 <tr class="hover:bg-muted/30">
                   <th class="px-6 py-3 font-medium text-muted-foreground w-1/3">{{ t('monitor.hostUptime') }}</th>
                   <td class="px-6 py-3">{{ formatUptime(systemInfo.uptime) }}</td>
                 </tr>
               </tbody>
             </table>
          </CardContent>
        </Card>

        <!-- Panel Info -->
        <Card class="bg-card/40 backdrop-blur-md overflow-hidden">
          <CardHeader class="border-b border-border bg-muted/20">
             <div class="flex items-center gap-2">
               <Cpu class="w-5 h-5 text-secondary" />
               <CardTitle>{{ t('monitor.panelProcess') }}</CardTitle>
             </div>
          </CardHeader>
          <CardContent class="p-0">
             <table class="w-full text-sm text-left">
               <tbody class="divide-y divide-border">
                 <tr class="hover:bg-muted/30">
                   <th class="px-6 py-3 font-medium text-muted-foreground w-1/3">{{ t('monitor.panelVersion') }}</th>
                   <td class="px-6 py-3 font-mono text-xs">{{ serverInfo.panelVersion }}</td>
                 </tr>
                 <tr class="hover:bg-muted/30">
                   <th class="px-6 py-3 font-medium text-muted-foreground w-1/3">{{ t('nav.rooms') }}</th>
                   <td class="px-6 py-3">{{ serverInfo.runningRoomCount }}</td>
                 </tr>
                 <tr v-if="hasRunningServer" class="hover:bg-muted/30">
                   <th class="px-6 py-3 font-medium text-muted-foreground w-1/3">{{ t('dashboard.serverInstances') }}</th>
                   <td class="px-6 py-3">{{ serverInfo.roomName }}</td>
                 </tr>
                 <tr v-if="hasRunningServer" class="hover:bg-muted/30">
                   <th class="px-6 py-3 font-medium text-muted-foreground w-1/3">{{ t('backup.engine') }}</th>
                   <td class="px-6 py-3">
                      <Badge variant="outline" class="font-mono text-[10px]">{{ serverInfo.serverVersion }}</Badge>
                   </td>
                 </tr>
                 <tr v-if="hasRunningServer" class="hover:bg-muted/30">
                   <th class="px-6 py-3 font-medium text-muted-foreground w-1/3">{{ t('backup.serverType') }}</th>
                   <td class="px-6 py-3">
                     <Badge variant="default">{{ serverInfo.serverTypeText }}</Badge>
                   </td>
                 </tr>
                 <tr class="hover:bg-muted/30">
                   <th class="px-6 py-3 font-medium text-muted-foreground w-1/3">{{ t('common.port') }}</th>
                   <td class="px-6 py-3 font-mono text-xs">{{ serverInfo.panelPort }}</td>
                 </tr>
               </tbody>
             </table>
          </CardContent>
        </Card>

      </div>

      <!-- Resource Progress Bars -->
      <div class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-4 gap-6 mb-6">
        
        <Card class="bg-card/40 backdrop-blur-md p-6">
          <div class="flex justify-between items-center mb-4">
             <span class="text-sm font-medium text-muted-foreground">{{ t('monitor.cpuUsage') }}</span>
             <span class="text-xl font-bold font-mono">{{ formatUsage(systemInfo.cpuUsage) }}</span>
          </div>
          <div class="h-3 w-full bg-secondary rounded-full overflow-hidden">
             <div class="h-full transition-all duration-500 rounded-full" 
               :class="getUsageColor(systemInfo.cpuUsage)"
               :style="{ width: `${displayUsage(systemInfo.cpuUsage)}%` }"
             ></div>
          </div>
        </Card>

        <Card class="bg-card/40 backdrop-blur-md p-6">
          <div class="flex justify-between items-center mb-4">
             <span class="text-sm font-medium text-muted-foreground">{{ t('monitor.memUsage') }}</span>
             <span class="text-xl font-bold font-mono">{{ formatUsage(systemInfo.memoryUsage) }}</span>
          </div>
          <div class="h-3 w-full bg-secondary rounded-full overflow-hidden">
             <div class="h-full transition-all duration-500 rounded-full" 
               :class="getUsageColor(systemInfo.memoryUsage)"
               :style="{ width: `${displayUsage(systemInfo.memoryUsage)}%` }"
             ></div>
          </div>
        </Card>

        <Card class="bg-card/40 backdrop-blur-md p-6">
          <div class="flex justify-between items-center mb-4">
             <span class="text-sm font-medium text-muted-foreground">Go {{ t('monitor.totalMemory') }}</span>
             <span class="text-xl font-bold font-mono">{{ formatGoMemory(systemInfo.processMemory?.sys) }}</span>
          </div>
          <div class="flex flex-col gap-1 text-xs text-muted-foreground mt-3">
             <div class="flex justify-between"><span>Alloc:</span> <span class="font-mono">{{ formatGoMemory(systemInfo.processMemory?.alloc) }}</span></div>
             <div class="flex justify-between"><span>Heap:</span> <span class="font-mono">{{ formatGoMemory(systemInfo.processMemory?.heapAlloc) }}</span></div>
          </div>
        </Card>

        <Card class="bg-card/40 backdrop-blur-md p-6">
          <div class="flex justify-between items-center mb-4">
             <span class="text-sm font-medium text-muted-foreground">Go Routines</span>
             <span class="text-xl font-bold font-mono">{{ systemInfo.processMemory?.numGoroutine || 0 }}</span>
          </div>
          <div class="flex flex-col gap-1 text-xs text-muted-foreground mt-3">
             <div class="flex justify-between"><span>GC:</span> <span class="font-mono">{{ systemInfo.processMemory?.numGC || 0 }}</span></div>
             <div class="flex justify-between"><span>{{ t('monitor.goVersion') }}:</span> <span class="font-mono">{{ systemInfo.goVersion || '-' }}</span></div>
          </div>
        </Card>

      </div>

      <!-- Disk Usage -->
      <Card class="bg-card/40 backdrop-blur-md mb-6">
         <CardHeader>
           <CardTitle>{{ t('files.serverRoot') }}</CardTitle>
         </CardHeader>
         <CardContent>
            <div v-if="systemInfo.diskPartitions?.length" class="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-6">
              <div v-for="(disk, idx) in systemInfo.diskPartitions" :key="idx" class="p-4 rounded-xl border border-border bg-card/50">
                 <div class="flex justify-between items-center mb-2">
                   <div class="flex items-center gap-2">
                     <HardDrive class="w-4 h-4 text-muted-foreground" />
                     <span class="font-semibold text-sm">{{ disk.device }}</span>
                   </div>
                   <span class="text-xs text-muted-foreground">{{ disk.fstype }}</span>
                 </div>
                 <div class="text-xs text-muted-foreground mb-4 truncate" :title="disk.mountpoint">
                   {{ disk.mountpoint }}
                 </div>
                 
                 <div class="flex justify-between items-end mb-1.5">
                   <span class="text-sm font-bold">{{ formatUsage(disk.usagePercent) }}</span>
                   <span class="text-xs text-muted-foreground font-mono">{{ formatBytes(disk.used) }} / {{ formatBytes(disk.total) }}</span>
                 </div>
                 <div class="h-2 w-full bg-secondary rounded-full overflow-hidden">
                   <div class="h-full transition-all duration-500 rounded-full" 
                     :class="getUsageColor(disk.usagePercent)"
                     :style="{ width: `${displayUsage(disk.usagePercent)}%` }"
                   ></div>
                 </div>
              </div>
            </div>
            <div v-else class="text-center py-8 text-muted-foreground">
               {{ t('common.no_data') }}
            </div>
         </CardContent>
      </Card>
      
    </template>
  </div>
</template>

<script setup lang="ts">
import { message } from '@/components/ui/toast'
import { ref, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { RefreshCw, Server, Cpu, HardDrive, Loader2 } from 'lucide-vue-next'
import { getSystemInfo } from '@/api/system'

import Card from '@/components/ui/card/Card.vue'
import CardHeader from '@/components/ui/card/CardHeader.vue'
import CardTitle from '@/components/ui/card/CardTitle.vue'
import CardContent from '@/components/ui/card/CardContent.vue'
import Button from '@/components/ui/button/Button.vue'
import Badge from '@/components/ui/badge/Badge.vue'

const { t } = useI18n()

const pageLoading = ref(true)
const refreshing = ref(false)
const hasRunningServer = ref(false)

const systemInfo = ref<any>({})
const serverInfo = ref<any>({
  panelVersion: '-',
  runningRoomCount: 0,
  roomName: '-',
  serverVersion: '-',
  terrariaVersion: '-',
  serverType: '-',
  serverTypeText: '-',
  uptime: '-',
  gamePort: '-',
  panelPort: '-',
  runningRooms: []
})

let requestInFlight = false

const loadSystemInfo = async (options: { silent?: boolean } = {}) => {
  const silent = options.silent || false
  if (!silent) {
    if (!systemInfo.value.os) {
      pageLoading.value = true
    }
    refreshing.value = true
  }
  
  if (requestInFlight && silent) return
  requestInFlight = true
  
  try {
    const res = await getSystemInfo()
    if (res.success && res.data) {
      const data = res.data
      
      systemInfo.value = {
        os: data.os || '-',
        arch: data.arch || '-',
        hostname: data.hostname || '-',
        cpuModel: data.cpuModel || '-',
        cpuCores: data.cpuCores || 0,
        cpuUsage: Number(data.cpu) || 0,
        memoryUsage: Number(data.memory) || 0,
        totalMemory: data.totalMemory || 0,
        freeMemory: data.freeMemory || 0,
        uptime: data.uptime || 0,
        processMemory: data.goMemory || {},
        goVersion: data.goVersion || '-',
        diskPartitions: data.disks || []
      }
      
      hasRunningServer.value = data.hasRunningServer || false
      
      if (data.hasRunningServer) {
        serverInfo.value = {
          panelVersion: data.panelVersion || '-',
          runningRoomCount: data.runningRoomCount || 0,
          roomName: data.roomName || '-',
          serverVersion: data.serverVersion || '-',
          terrariaVersion: data.terrariaVersion || '-',
          serverType: data.serverType || '-',
          serverTypeText: data.serverTypeText || getServerTypeName(data.serverType),
          uptime: formatUptime(data.serverUptime) || '-',
          gamePort: data.gamePort || '-',
          panelPort: data.panelPort || '-'
        }
      } else {
        serverInfo.value = {
          panelVersion: data.panelVersion || '-',
          runningRoomCount: 0,
          panelPort: data.panelPort || '-'
        }
      }
    }
  } catch (error: any) {
    if (!silent) {
      message.error(error.message || 'Failed to load system info')
    }
  } finally {
    requestInFlight = false
    pageLoading.value = false
    refreshing.value = false
  }
}

const handleRefresh = () => {
  loadSystemInfo()
}

const formatBytes = (bytes: number) => {
  if (bytes === null || bytes === undefined || Number.isNaN(bytes)) return '-'
  if (!bytes || bytes === 0) return '0 B'
  const k = 1024
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.floor(Math.log(bytes) / Math.log(k))
  return Math.round(bytes / Math.pow(k, i) * 100) / 100 + ' ' + sizes[i]
}

const formatGoMemory = (value?: number) => {
  if (value === null || value === undefined || Number.isNaN(value)) return '-'
  return `${Math.round(value * 100) / 100} MB`
}

const displayUsage = (value: number) => Math.max(Number((value || 0).toFixed(1)), 2)
const formatUsage = (percent?: number) => `${(percent || 0).toFixed(1)}%`

const getUsageColor = (percent: number) => {
  if (percent >= 90) return 'bg-red-500'
  if (percent >= 70) return 'bg-yellow-500'
  return 'bg-green-500'
}

const getServerTypeName = (type?: string) => {
  const map: Record<string, string> = {
    vanilla: 'Vanilla',
    tmodloader: 'tModLoader',
    tshock: 'TShock'
  }
  return type ? (map[type] || type) : '-'
}

const formatUptime = (seconds: number) => {
  if (!seconds) return '0s'
  const days = Math.floor(seconds / 86400)
  const hours = Math.floor((seconds % 86400) / 3600)
  const minutes = Math.floor((seconds % 3600) / 60)
  const parts = []
  if (days > 0) parts.push(`${days}d`)
  if (hours > 0) parts.push(`${hours}h`)
  if (minutes > 0) parts.push(`${minutes}m`)
  return parts.join(' ') || '0m'
}

let refreshTimer: any = null
const startRefreshTimer = () => {
  refreshTimer = setInterval(() => {
    loadSystemInfo({ silent: true })
  }, 10000) 
}

const stopRefreshTimer = () => {
  if (refreshTimer) {
    clearInterval(refreshTimer)
    refreshTimer = null
  }
}

onMounted(() => {
  loadSystemInfo()
  startRefreshTimer()
})

onUnmounted(() => {
  stopRefreshTimer()
})
</script>
