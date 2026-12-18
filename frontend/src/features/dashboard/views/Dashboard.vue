<template>
  <div class="page-view">
    <PageHeader :title="t('dashboard.title')" :description="t('dashboard.subtitle')" />
    <!-- Top Stats - Bento Grid -->
    <div class="grid grid-cols-1 md:grid-cols-3 lg:grid-cols-4 gap-4 sm:gap-6">
      
      <!-- 1. Server Status & TPS -->
      <Card class="col-span-1 md:col-span-2 lg:col-span-2 relative overflow-hidden bg-card/40 backdrop-blur-md">
        <CardContent class="p-6 h-full flex flex-col justify-between relative z-10">
          <div class="flex justify-between items-start gap-4">
            <div class="min-w-0">
              <div class="flex items-center gap-2 mb-2">
                <div class="w-2 h-2 rounded-full" :class="globalServerStatusDotClass"></div>
                <span class="text-xs font-medium text-muted-foreground uppercase tracking-wider">
                  {{ globalServerStatusLabel }}
                </span>
              </div>
              <div class="flex items-baseline gap-2 mb-1">
                <span class="text-4xl font-bold tracking-tight">{{ activeRoomsCount }}</span>
                <span class="text-base font-medium text-muted-foreground">/ {{ rooms.length }} {{ t('dashboard.serverInstances') }}</span>
              </div>
              <div class="text-xs text-muted-foreground flex items-center gap-2">
                <span>{{ t('monitor.totalMemory') }}: {{ formatSize(stats.totalMemory) }}</span>
                <span v-if="stats.tps !== null">· TPS: {{ stats.tps }}</span>
              </div>
            </div>
            
            <div class="text-right">
               <div class="text-2xl font-bold">{{ formatUptime(systemInfo.serverUptimeSeconds) }}</div>
               <div class="text-sm font-medium text-muted-foreground">{{ t('dashboard.uptime') }}</div>
            </div>
          </div>
          
          <div class="mt-6 flex gap-3 relative z-10">
            <Button 
              variant="default"
              class="flex-1 font-bold bg-emerald-500 text-white transition-colors hover:bg-emerald-600"
              @click="handleGlobalAction('start')"
              :disabled="isServerRunning || actionLoading"
            >
              <Play class="w-4 h-4 mr-2" /> {{ t('dashboard.startServer') }}
            </Button>
            <Button 
              variant="default"
              class="flex-1 font-bold"
              @click="handleGlobalAction('restart')"
              :disabled="!isServerRunning || actionLoading"
            >
              <RefreshCw class="w-4 h-4 mr-2" /> {{ t('dashboard.restart') }}
            </Button>
            <Button 
              variant="destructive"
              class="font-bold"
              @click="handleGlobalAction('stop')"
              :disabled="!isServerRunning || actionLoading"
            >
              <Power class="w-4 h-4" />
            </Button>
          </div>
        </CardContent>
      </Card>

      <!-- 2. Players Online -->
      <Card class="col-span-1 bg-card/40 backdrop-blur-md">
        <CardContent class="p-6 h-full flex flex-col justify-between">
          <div class="flex justify-between items-start">
            <div class="text-sm font-medium text-muted-foreground">{{ t('dashboard.onlinePlayers') }}</div>
            <div class="p-2 rounded-md bg-primary/10 text-primary">
              <Users class="w-5 h-5" />
            </div>
          </div>
          <div class="mt-4">
            <div class="flex items-baseline gap-2">
               <span class="text-3xl font-bold">{{ stats.onlinePlayers }}</span>
               <span class="text-muted-foreground">/ {{ stats.maxPlayers }}</span>
            </div>
            <div class="flex -space-x-2 mt-3 overflow-hidden py-1 pl-1">
               <template v-if="onlinePlayerList.length > 0">
                  <div v-for="player in onlinePlayerList.slice(0, 5)" :key="player.name" 
                    class="w-8 h-8 rounded-full bg-secondary border-2 border-background flex items-center justify-center text-xs font-bold text-secondary-foreground"
                    :title="player.name"
                  >
                    {{ player.name.charAt(0).toUpperCase() }}
                  </div>
                  <div v-if="onlinePlayerList.length > 5" class="w-8 h-8 rounded-full bg-muted border-2 border-background flex items-center justify-center text-xs text-muted-foreground">
                    +{{ onlinePlayerList.length - 5 }}
                  </div>
               </template>
               <div v-else class="text-xs text-muted-foreground italic py-1.5">{{ t('dashboard.noRooms') }}</div>
            </div>
          </div>
        </CardContent>
      </Card>

      <!-- 3. Resource Usage -->
      <Card class="col-span-1 bg-card/40 backdrop-blur-md">
        <CardContent class="p-6 h-full flex flex-col justify-between">
          <div class="flex justify-between items-start mb-4">
            <div class="text-sm font-medium text-muted-foreground">{{ t('dashboard.resourceUsage') }}</div>
            <div class="p-2 rounded-md bg-secondary/10 text-secondary-foreground">
              <Cpu class="w-5 h-5" />
            </div>
          </div>
          <div class="space-y-4">
            <!-- CPU -->
            <div>
              <div class="flex justify-between text-xs mb-1.5">
                <span class="text-muted-foreground">{{ t('dashboard.cpuUsage') }}</span>
                <span class="font-mono font-bold">{{ formatPercent(stats.cpuUsage) }}</span>
              </div>
              <div class="h-2 bg-secondary rounded-full overflow-hidden">
                <div class="h-full bg-primary rounded-full transition-all duration-500" :style="{ width: `${displayPercent(stats.cpuUsage)}%` }"></div>
              </div>
            </div>
            <!-- RAM -->
            <div>
              <div class="flex justify-between text-xs mb-1.5">
                <span class="text-muted-foreground">{{ t('dashboard.memUsage') }}</span>
                <span class="font-mono font-bold">{{ formatPercent(stats.memoryUsage) }}</span>
              </div>
              <div class="h-2 bg-secondary rounded-full overflow-hidden">
                <div class="h-full bg-[#99CCCC] rounded-full transition-all duration-500" :style="{ width: `${displayPercent(stats.memoryUsage)}%` }"></div>
              </div>
            </div>
          </div>
        </CardContent>
      </Card>

    </div>

    <!-- Charts and Logs -->
    <div class="grid grid-cols-1 lg:grid-cols-3 gap-6">
      
      <!-- Left: Chart -->
      <Card class="lg:col-span-2 flex flex-col bg-card/40 backdrop-blur-md">
        <CardHeader class="pb-2">
          <div class="flex justify-between items-center">
            <CardTitle>{{ t('dashboard.resourceTrend') }}</CardTitle>
            <div class="flex gap-2">
              <span class="text-[10px] uppercase tracking-wider px-2 py-0.5 rounded-sm bg-primary/10 text-primary font-medium">CPU</span>
              <span class="text-[10px] uppercase tracking-wider px-2 py-0.5 rounded-sm bg-[#99CCCC]/15 text-[#6699AA] font-medium">RAM</span>
            </div>
          </div>
        </CardHeader>
        <CardContent class="flex-1 min-h-[250px] w-full p-6 pt-0">
          <div ref="chartRef" class="h-full min-h-[220px] w-full"></div>
        </CardContent>
      </Card>

      <!-- Right: Recent Activity -->
      <Card class="lg:col-span-1 flex flex-col bg-card/40 backdrop-blur-md">
        <CardHeader class="pb-2">
          <div class="flex justify-between items-center">
            <CardTitle>{{ t('dashboard.recentLogs') }}</CardTitle>
            <button @click="$router.push('/server-logs')" class="text-xs text-primary hover:underline font-medium">{{ t('common.actions') }}</button>
          </div>
        </CardHeader>
        <CardContent class="flex-1 overflow-y-auto custom-scrollbar space-y-4 max-h-[250px]">
          <div v-if="recentLogs.length === 0" class="text-center text-muted-foreground text-sm py-8">{{ t('dashboard.noLogs') }}</div>
          <div v-for="(log, index) in recentLogs" :key="index" class="flex gap-3 text-sm">
             <div class="min-w-[50px] text-[10px] text-muted-foreground font-mono mt-0.5">{{ log.time }}</div>
             <div class="flex-1 text-foreground break-all line-clamp-2 leading-snug">
               <span class="w-1.5 h-1.5 rounded-full inline-block mr-2" :class="getLogColor(log.type)"></span>
               {{ log.title }}
               <div v-if="log.description" class="text-xs text-muted-foreground mt-1 line-clamp-2">
                 {{ log.description }}
               </div>
             </div>
          </div>
        </CardContent>
      </Card>

    </div>

    <!-- Bottom: Server Instances -->
    <Card class="overflow-hidden bg-card/40 backdrop-blur-md">
      <div class="p-6 border-b border-border flex justify-between items-center">
        <CardTitle>{{ t('dashboard.serverInstances') }}</CardTitle>
        <Button variant="outline" size="sm" @click="$router.push('/rooms')">
          {{ t('rooms.title') }}
        </Button>
      </div>
      <div class="overflow-x-auto">
        <table class="w-full text-left text-sm whitespace-nowrap">
          <thead class="bg-secondary/50 text-muted-foreground font-medium text-xs uppercase tracking-wider">
            <tr>
              <th class="px-6 py-3">{{ t('common.name') }}</th>
              <th class="px-6 py-3">{{ t('common.status') }}</th>
              <th class="px-6 py-3">{{ t('common.port') }}</th>
              <th class="px-6 py-3">{{ t('dashboard.players') }}</th>
              <th class="px-6 py-3 text-right">{{ t('common.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border">
            <tr v-for="room in rooms" :key="room.id" class="hover:bg-muted/50 transition-colors">
              <td class="px-6 py-4">
                 <div class="font-bold text-foreground">{{ room.name }}</div>
                 <div class="text-xs text-muted-foreground mt-0.5">{{ getServerTypeText(room.serverType) }}</div>
              </td>
              <td class="px-6 py-4">
                <Badge :variant="getRoomStatusBadgeVariant(room.status)" class="gap-1.5 rounded-sm">
                  <span class="w-1.5 h-1.5 rounded-full" :class="getRoomStatusDotClass(room.status)"></span>
                  {{ getRoomStatusLabel(room.status) }}
                </Badge>
              </td>
              <td class="px-6 py-4 font-mono text-muted-foreground">{{ room.port }}</td>
              <td class="px-6 py-4 text-muted-foreground">
                {{ room.onlinePlayers || 0 }} <span class="opacity-50">/ {{ room.maxPlayers || 8 }}</span>
              </td>
              <td class="px-6 py-4 text-right">
                <div class="flex justify-end gap-2">
                  <Button variant="ghost" size="icon" :title="t('nav.console')" @click="$router.push({ path: `/rooms/${room.id}/logs`, query: { name: room.name } })">
                    <Terminal class="w-4 h-4" />
                  </Button>
                  <Button variant="ghost" size="icon" :title="t('common.edit')" @click="$router.push({ path: '/rooms', query: { editRoomId: room.id, name: room.name } })">
                    <Settings class="w-4 h-4 text-muted-foreground" />
                  </Button>
                </div>
              </td>
            </tr>
            <tr v-if="rooms.length === 0">
               <td colspan="5" class="px-6 py-8 text-center text-muted-foreground">{{ t('dashboard.noRooms') }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </Card>

    <!-- Custom Select Room Modal -->
    <div v-if="roomSelectVisible" class="fixed inset-0 z-50 flex items-center justify-center bg-background/80 backdrop-blur-sm">
      <Card class="w-full max-w-md mx-4 shadow-lg border-border">
        <CardHeader>
          <CardTitle>{{ roomSelectTitle }}</CardTitle>
          <CardDescription>{{ roomSelectDescription }}</CardDescription>
        </CardHeader>
        <CardContent class="space-y-4">
          <select 
            v-model="selectedRoomId"
            class="flex h-10 w-full items-center justify-between rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-ring focus:ring-offset-2 disabled:cursor-not-allowed disabled:opacity-50"
          >
            <option disabled value="">{{ t('dashboard.selectRoom') }}</option>
            <option v-for="room in selectableRooms" :key="room.id" :value="room.id">
              {{ room.name }} ({{ t('common.port') }}: {{ room.port }})
            </option>
          </select>
        </CardContent>
        <div class="flex items-center justify-end gap-3 p-6 pt-0">
          <Button variant="outline" @click="resetRoomSelection">{{ t('common.cancel') }}</Button>
          <Button @click="confirmRoomSelection" :disabled="actionLoading">{{ t('common.confirm') }}</Button>
        </div>
      </Card>
    </div>

  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, onUnmounted, reactive, nextTick, computed } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { echarts } from '@/shared/lib/echarts'
import { 
  Play,
  Users,
  Cpu,
  Power,
  RefreshCw,
  Terminal,
  Settings
} from 'lucide-vue-next'
import { getRooms, restartRoom, startRoom, stopRoom } from '@/api/room'
import { toastRoomActionError } from '@/features/rooms/utils/roomWorld'
import { getSystemInfo } from '@/api/system'
import { getRecentActivities } from '@/api/log'
import { getPlayers } from '@/api/player'
import { message } from '@/components/ui/toast'
import { confirmDialog } from '@/components/ui/confirm'

const formatSize = (bytes: number | null) => {
  if (bytes === null) return '—'
  const k = 1024
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.min(sizes.length - 1, Math.floor(Math.log(bytes) / Math.log(k)))
  return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i]
}

const formatPercent = (value: number | null) => {
  if (value === null) return '—'
  return `${value.toFixed(1)}%`
}

import Card from '@/components/ui/card/Card.vue'
import CardHeader from '@/components/ui/card/CardHeader.vue'
import CardTitle from '@/components/ui/card/CardTitle.vue'
import CardDescription from '@/components/ui/card/CardDescription.vue'
import CardContent from '@/components/ui/card/CardContent.vue'
import Button from '@/components/ui/button/Button.vue'
import Badge from '@/components/ui/badge/Badge.vue'
import PageHeader from '@/components/ui/page-header/PageHeader.vue'

interface ActivityItem {
  id: number
  type: string
  title: string
  description?: string
  color?: string
  createdAt: string
}

interface ActivityViewItem {
  id: number
  type: string
  title: string
  description: string
  time: string
}

interface PlayerViewItem {
  name: string
}

interface ChartPoint {
  time: string
  cpu: number | null
  memory: number | null
}

const router = useRouter()
const { t } = useI18n()

// --- State ---
const stats = reactive({
  tps: null as number | null,
  onlinePlayers: 0,
  maxPlayers: 0,
  totalMemory: null as number | null,
  cpuUsage: null as number | null,
  memoryUsage: null as number | null
})

const systemInfo = reactive({
  serverUptimeSeconds: 0
})

const isServerRunning = ref(false)
const actionLoading = ref(false)
const rooms = ref<RoomItem[]>([])
const onlinePlayerList = ref<PlayerViewItem[]>([])
const recentLogs = ref<ActivityViewItem[]>([])
const roomSelectVisible = ref(false)
const roomSelectAction = ref<RoomAction>('start')
const selectedRoomId = ref<number | ''>('')
const selectableRooms = ref<RoomItem[]>([])
const chartHistory = ref<ChartPoint[]>([])
let dashboardRefreshTimer: number | null = null
let dashboardRequestInFlight = false
let dashboardResourceRequestInFlight = false

// --- Chart ---
const chartRef = ref<HTMLElement | null>(null)
let chartInstance: echarts.ECharts | null = null

const initChart = () => {
  if (!chartRef.value) return
  chartInstance = echarts.init(chartRef.value)
  
  const option = {
    tooltip: { trigger: 'axis' },
    grid: { top: 10, right: 10, bottom: 20, left: 40, containLabel: true },
    xAxis: {
      type: 'category',
      data: [],
      axisLine: { show: false },
      axisTick: { show: false },
      axisLabel: { color: '#9ca3af', fontSize: 10 }
    },
    yAxis: {
      type: 'value',
      max: 100,
      splitLine: { lineStyle: { color: 'rgba(128, 128, 128, 0.1)', type: 'dashed' } },
      axisLabel: { color: '#9ca3af', fontSize: 10 }
    },
    series: [
      {
        name: 'CPU 使用率',
        type: 'line',
        smooth: true,
        showSymbol: false,
        data: [],
        lineStyle: { color: '#99CCFF', width: 2 },
        areaStyle: {
          color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
            { offset: 0, color: 'rgba(153, 204, 255, 0.25)' },
            { offset: 1, color: 'rgba(153, 204, 255, 0)' }
          ])
        }
      },
      {
        name: 'RAM 使用率',
        type: 'line',
        smooth: true,
        showSymbol: false,
        data: [],
        lineStyle: { color: '#99CCCC', width: 2 },
         areaStyle: {
          color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
            { offset: 0, color: 'rgba(153, 204, 204, 0.25)' },
            { offset: 1, color: 'rgba(153, 204, 204, 0)' }
          ])
        }
      }
    ]
  }
  chartInstance.setOption(option)
  updateChart()
}

const updateChart = () => {
  if (!chartInstance) return

  chartInstance.setOption({
    xAxis: {
      data: chartHistory.value.map((item) => item.time)
    },
    series: [
      {
        data: chartHistory.value.map((item) => item.cpu)
      },
      {
        data: chartHistory.value.map((item) => item.memory)
      }
    ]
  })
}

// --- Helpers ---
const getLogColor = (type: string) => {
  if (type === 'green' || type === 'room_start' || type === 'player_unban' || type === 'backup' || type === 'mod_install') {
    return 'bg-green-500'
  }

  if (type === 'orange' || type === 'warn' || type === 'room_stop' || type === 'player_kick') {
    return 'bg-orange-500'
  }

  if (type === 'red' || type === 'error' || type === 'player_ban' || type === 'mod_delete') {
    return 'bg-red-500'
  }

  if (type === 'gray' || type === 'player_leave') {
    return 'bg-zinc-500'
  }

  if (type === 'purple') {
    return 'bg-purple-500'
  }

  switch(type) {
    case 'error': return 'bg-red-500'
    case 'warn': return 'bg-orange-500'
    default: return 'bg-primary'
  }
}

const formatUptime = (seconds: number) => {
  if (!seconds) {
    return '0h 0m'
  }
  const h = Math.floor(seconds / 3600)
  const m = Math.floor((seconds % 3600) / 60)
  return `${h}h ${m}m`
}

const formatTps = (value: number | null) => {
  if (value === null) {
    return '--'
  }

  return value.toFixed(1)
}

const displayPercent = (value: number | null) => {
  if (value === null || value <= 0) {
    return 0
  }

  return Math.max(value, 1.5)
}

const getServerTypeText = (type: string) => {
  const map: Record<string, string> = {
    'vanilla': t('dashboard.vanilla'),
    'tmodloader': t('dashboard.tmodloader'),
    'tshock': t('dashboard.tshock')
  }
  return map[type] || type
}
const isRoomActive = (status: string) => status === 'running' || status === 'preparing'
const activeRoomsCount = computed(() => rooms.value.filter((room) => isRoomActive(room.status)).length)
const getRoomStatusLabel = (status: string) => {
  if (status === 'preparing') return t('dashboard.preparing')
  if (status === 'running') return t('dashboard.running')
  return t('dashboard.stopped')
}
const getRoomStatusBadgeVariant = (status: string) => {
  if (status === 'preparing') return 'warning'
  if (status === 'running') return 'success'
  return 'secondary'
}
const getRoomStatusDotClass = (status: string) => {
  if (status === 'preparing') return 'bg-yellow-500'
  if (status === 'running') return 'bg-green-500'
  return 'bg-muted-foreground'
}
const globalServerStatusLabel = computed(() => {
  if (rooms.value.some((room) => room.status === 'preparing')) {
    return t('dashboard.preparing')
  }
  return isServerRunning.value ? t('dashboard.running') : t('dashboard.stopped')
})
const globalServerStatusDotClass = computed(() => {
  if (rooms.value.some((room) => room.status === 'preparing')) {
    return 'bg-yellow-500 animate-pulse'
  }
  return isServerRunning.value ? 'bg-green-500 animate-pulse' : 'bg-red-500'
})

const actionTextMap = computed((): Record<RoomAction, string> => ({
  start: t('dashboard.startRoom'),
  stop: t('rooms.stop'),
  restart: t('dashboard.restart')
}))

const roomSelectTitle = computed(() => `${actionTextMap.value[roomSelectAction.value]}`)

const roomSelectDescription = computed(() => {
  if (roomSelectAction.value === 'start') {
    return t('dashboard.selectRoom')
  }
  return `${actionTextMap.value[roomSelectAction.value]}`
})

const getCandidateRooms = (action: RoomAction) => {
  if (action === 'start') {
    return rooms.value.filter((room) => !isRoomActive(room.status))
  }

  return rooms.value.filter((room) => isRoomActive(room.status))
}

const resetRoomSelection = () => {
  roomSelectVisible.value = false
  selectedRoomId.value = ''
  selectableRooms.value = []
}

const openRoomSelection = (action: RoomAction, candidates: RoomItem[]) => {
  roomSelectAction.value = action
  selectableRooms.value = candidates
  selectedRoomId.value = candidates[0]?.id || ''
  roomSelectVisible.value = true
}

const formatActivityTime = (createdAt: string) => {
  const date = new Date(createdAt)
  if (Number.isNaN(date.getTime())) {
    return '--:--'
  }

  return date.toLocaleTimeString('en-US', {
    hour: '2-digit',
    minute: '2-digit',
    hour12: false
  })
}

const getChartTimeLabel = () => {
  return new Date().toLocaleTimeString('en-US', {
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false
  })
}

const pushChartPoint = (cpu: number | null, memory: number | null) => {
  chartHistory.value.push({
    time: getChartTimeLabel(),
    cpu,
    memory
  })

  if (chartHistory.value.length > 24) {
    chartHistory.value.shift()
  }

  updateChart()
}

const loadRecentActivities = async () => {
  try {
    const res = await getRecentActivities()
    if (res.success && Array.isArray(res.data)) {
      recentLogs.value = res.data.map((item: ActivityItem) => ({
        id: item.id,
        type: item.color || item.type,
        title: item.title,
        description: item.description || '',
        time: formatActivityTime(item.createdAt)
      }))
    } else {
      recentLogs.value = []
    }
  } catch (error) {
    recentLogs.value = []
    console.error('Failed to load recent activities:', error)
  }
}

// The room requests skip the API client's toast and the catch below reports each
// error once, as RoomList does: a world error (for example WORLD_NOT_FOUND on start)
// is a long instruction and stays readable for ROOM_WORLD_ERROR_TOAST_MS.
const roomRequestOptions = { suppressErrorToast: true }

const executeRoomAction = async (action: RoomAction, room: RoomItem) => {
  actionLoading.value = true
  try {
    if (action === 'start') {
      const res = await startRoom(room.id, roomRequestOptions)
      if (!res.success) {
        throw new Error(res.message || t('common.error'))
      }
      message.success(res.message || `${room.name} ${t('dashboard.startServer')}`)
    } else if (action === 'stop') {
      const res = await stopRoom(room.id, roomRequestOptions)
      if (!res.success) {
        throw new Error(res.message || t('common.error'))
      }
      message.success(res.message || `${room.name} ${t('rooms.stop')}`)
    } else {
      const res = await restartRoom(room.id, roomRequestOptions)
      if (!res.success) {
        throw new Error(res.message || t('common.error'))
      }
      message.success(res.message || `${room.name} ${t('dashboard.restart')}`)
    }

    await loadData()
    window.setTimeout(() => {
      loadData()
    }, 2000)
  } catch (error: unknown) {
    toastRoomActionError(error, message.error, t)
  } finally {
    actionLoading.value = false
  }
}

const confirmRoomSelection = async () => {
  const room = selectableRooms.value.find((item) => item.id === selectedRoomId.value)
  if (!room) {
    message.warning(t('dashboard.selectRoom'))
    return
  }

  resetRoomSelection()
  await executeRoomAction(roomSelectAction.value, room)
}

// --- Actions ---
const handleGlobalAction = async (action: RoomAction) => {
  if (actionLoading.value) {
    return
  }

  if (action === 'start' && rooms.value.length === 0) {
    if (await confirmDialog({ title: t('rooms.createRoom'), description: t('dashboard.noRooms') })) {
      router.push('/rooms')
    }
    return
  }

  const candidates = getCandidateRooms(action)

  if (candidates.length === 0) {
    const emptyMessage = action === 'start'
      ? t('dashboard.noRoomsToStart')
      : t('dashboard.noRooms')
    message.warning(emptyMessage)
    return
  }

  if (candidates.length === 1) {
    await executeRoomAction(action, candidates[0])
    return
  }

  openRoomSelection(action, candidates)
}

// --- Data Loading ---
const readResourceNumber = (value: unknown): number | null => {
  if (typeof value !== 'number' && (typeof value !== 'string' || value.trim() === '')) return null
  const parsed = Number(value)
  return Number.isFinite(parsed) ? parsed : null
}

const readResourcePercent = (value: unknown): number | null => {
  const parsed = readResourceNumber(value)
  if (parsed === null || parsed < 0 || parsed > 100) return null
  return Number(parsed.toFixed(1))
}

const loadResources = async () => {
  if (dashboardResourceRequestInFlight) return
  dashboardResourceRequestInFlight = true

  try {
    const response = await getSystemInfo()
    const data = response.success ? response.data : undefined
    const totalMemory = readResourceNumber(data?.totalMemory)
    stats.totalMemory = totalMemory !== null && Number.isSafeInteger(totalMemory) && totalMemory > 0 ? totalMemory : null
    stats.cpuUsage = readResourcePercent(data?.cpu)
    stats.memoryUsage = stats.totalMemory === null ? null : readResourcePercent(data?.memory)
    if (data) systemInfo.serverUptimeSeconds = data.serverUptime || 0
  } catch {
    stats.totalMemory = null
    stats.cpuUsage = null
    stats.memoryUsage = null
  } finally {
    dashboardResourceRequestInFlight = false
    pushChartPoint(stats.cpuUsage, stats.memoryUsage)
  }
}

const loadData = async (options: { skipRecentActivities?: boolean } = {}) => {
  void loadResources()
  if (dashboardRequestInFlight) {
    return
  }

  const { skipRecentActivities = false } = options
  dashboardRequestInFlight = true

  try {
    const [roomsResult, playersResult] = await Promise.allSettled([
      getRooms(),
      getPlayers()
    ])

    if (roomsResult.status === 'fulfilled' && roomsResult.value.success && roomsResult.value.data) {
      rooms.value = roomsResult.value.data
      const activeRooms = roomsResult.value.data.filter((r: RoomItem) => isRoomActive(r.status))
      isServerRunning.value = activeRooms.length > 0
      stats.maxPlayers = activeRooms.reduce((sum: number, r: RoomItem) => sum + (r.maxPlayers || 16), 0)
    } else {
      rooms.value = []
      isServerRunning.value = false
      stats.maxPlayers = 0
    }

    if (playersResult.status === 'fulfilled' && playersResult.value.success && Array.isArray(playersResult.value.data)) {
      onlinePlayerList.value = playersResult.value.data.map((player: any) => ({
        name: player.name
      }))
      stats.onlinePlayers = onlinePlayerList.value.length
    } else {
      onlinePlayerList.value = []
      stats.onlinePlayers = 0
    }

    stats.tps = null

    if (!skipRecentActivities) {
      await loadRecentActivities()
    }
  } catch (e) {
    console.error(e)
  } finally {
    dashboardRequestInFlight = false
  }
}

const resizeHandler = () => chartInstance?.resize()

const startDashboardRefreshTimer = () => {
  if (dashboardRefreshTimer) {
    return
  }

  dashboardRefreshTimer = window.setInterval(() => {
    if (document.hidden) {
      return
    }

    void loadData({ skipRecentActivities: true })
  }, 5000)
}

const stopDashboardRefreshTimer = () => {
  if (dashboardRefreshTimer) {
    clearInterval(dashboardRefreshTimer)
    dashboardRefreshTimer = null
  }
}

onMounted(() => {
  void loadData()
  nextTick(() => {
    initChart()
    window.addEventListener('resize', resizeHandler)
  })
  startDashboardRefreshTimer()
})

onUnmounted(() => {
  stopDashboardRefreshTimer()
  window.removeEventListener('resize', resizeHandler)
  chartInstance?.dispose()
  chartInstance = null
})
</script>

<style scoped>
.custom-scrollbar::-webkit-scrollbar {
  width: 4px;
}
.custom-scrollbar::-webkit-scrollbar-track {
  background: transparent;
}
.custom-scrollbar::-webkit-scrollbar-thumb {
  @apply bg-border rounded-full;
}
.custom-scrollbar:hover::-webkit-scrollbar-thumb {
  @apply bg-muted-foreground/30;
}
</style>
