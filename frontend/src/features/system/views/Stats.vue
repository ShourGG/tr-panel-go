<template>
  <div class="page-view">
    <div class="page-header">
      <div>
        <h1 class="page-header__title">{{ t('stats.title') }}</h1>
        <p class="page-header__description">{{ t('stats.subtitle') }}</p>
      </div>
      <div class="page-header__actions">
        <select
          v-model="timeRange"
          class="h-10 min-w-36 rounded-md border border-input bg-background px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-ring"
          :aria-label="t('stats.trendRange')"
          @change="loadTrend"
        >
          <option v-for="range in trendRanges" :key="range.range" :value="range">
            {{ t(range.label) }} · {{ t(`stats.trendGranularity.${range.granularity}`) }}
          </option>
        </select>
        <Button variant="outline" :loading="loading" @click="loadData">
          <RefreshCw class="w-4 h-4 mr-2" />
          {{ t('common.refresh') }}
        </Button>
      </div>
    </div>

    <div class="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-6 gap-4">
      <Card class="bg-card/40 backdrop-blur-md">
        <CardContent class="p-5">
          <div class="flex items-center justify-between">
            <span class="text-sm font-medium text-muted-foreground">{{ t('stats.totalPlayers') }}</span>
            <Users class="w-5 h-5 text-primary" />
          </div>
          <div class="mt-3 text-3xl font-bold">{{ overview.totalPlayers }}</div>
        </CardContent>
      </Card>
      <Card class="bg-card/40 backdrop-blur-md">
        <CardContent class="p-5">
          <div class="flex items-center justify-between">
            <span class="text-sm font-medium text-muted-foreground">{{ t('stats.onlineNow') }}</span>
            <Activity class="w-5 h-5 text-green-500" />
          </div>
          <div class="mt-3 text-3xl font-bold">{{ overview.onlinePlayers }}</div>
        </CardContent>
      </Card>
      <Card class="bg-card/40 backdrop-blur-md">
        <CardContent class="p-5">
          <div class="flex items-center justify-between">
            <span class="text-sm font-medium text-muted-foreground">{{ t('stats.todayActive') }}</span>
            <UserRound class="w-5 h-5 text-sky-500" />
          </div>
          <div class="mt-3 text-3xl font-bold">{{ overview.todayActive }}</div>
        </CardContent>
      </Card>
      <Card class="bg-card/40 backdrop-blur-md">
        <CardContent class="p-5">
          <div class="flex items-center justify-between">
            <span class="text-sm font-medium text-muted-foreground">{{ t('stats.weekActive') }}</span>
            <CalendarDays class="w-5 h-5 text-violet-500" />
          </div>
          <div class="mt-3 text-3xl font-bold">{{ overview.weekActive }}</div>
        </CardContent>
      </Card>
      <Card class="bg-card/40 backdrop-blur-md">
        <CardContent class="p-5">
          <div class="flex items-center justify-between">
            <span class="text-sm font-medium text-muted-foreground">{{ t('stats.monthActive') }}</span>
            <BarChart3 class="w-5 h-5 text-amber-500" />
          </div>
          <div class="mt-3 text-3xl font-bold">{{ overview.monthActive }}</div>
        </CardContent>
      </Card>
      <Card class="bg-card/40 backdrop-blur-md">
        <CardContent class="p-5">
          <div class="flex items-center justify-between">
            <span class="text-sm font-medium text-muted-foreground">{{ t('stats.bannedPlayers') }}</span>
            <ShieldBan class="w-5 h-5 text-destructive" />
          </div>
          <div class="mt-3 text-3xl font-bold">{{ overview.bannedPlayers }}</div>
        </CardContent>
      </Card>
    </div>

    <Card class="bg-card/40 backdrop-blur-md">
      <CardHeader>
        <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-2">
          <div>
            <CardTitle>{{ t('stats.activityChart') }}</CardTitle>
            <p class="text-xs text-muted-foreground mt-1">{{ t('stats.activityChartHint') }}</p>
          </div>
          <div class="text-sm text-muted-foreground">
            {{ t('stats.periodPlaytime') }}:
            <span class="font-semibold text-foreground">{{ trendLoading || !trendData.length ? '—' : formatDuration(trendTotalPlaytime) }}</span>
          </div>
        </div>
      </CardHeader>
      <CardContent>
        <div class="relative h-[360px]">
          <div
            ref="trendChartRef"
            class="h-full w-full"
            :class="{ invisible: trendLoading || trendData.length === 0 }"
          ></div>
          <div v-if="trendLoading" class="absolute inset-0 flex items-center justify-center text-muted-foreground">
            <Loader2 class="w-8 h-8 animate-spin text-primary" />
          </div>
          <div v-else-if="trendData.length === 0" class="absolute inset-0 flex items-center justify-center text-muted-foreground">
            {{ t(trendError ? 'stats.trendLoadFailed' : 'stats.noTrendData') }}
          </div>
        </div>
      </CardContent>
    </Card>

    <div class="grid grid-cols-1 xl:grid-cols-2 gap-6">
      <Card class="bg-card/40 backdrop-blur-md">
        <CardHeader>
          <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
            <CardTitle>{{ t('stats.rankingTitle') }}</CardTitle>
            <select
              v-model="rankingType"
              class="h-9 rounded-md border border-input bg-background px-2.5 text-sm focus:outline-none focus:ring-2 focus:ring-ring"
              @change="handleRankingChange"
            >
              <option value="playtime">{{ t('stats.rankingPlaytime') }}</option>
              <option value="logincount">{{ t('stats.rankingLoginCount') }}</option>
              <option value="recent">{{ t('stats.rankingRecent') }}</option>
            </select>
          </div>
        </CardHeader>
        <CardContent class="pt-0">
          <div v-if="rankingLoading" class="h-64 flex items-center justify-center text-muted-foreground">
            <Loader2 class="w-7 h-7 animate-spin text-primary" />
          </div>
          <div v-else-if="rankings.length === 0" class="h-64 flex items-center justify-center text-muted-foreground">
            {{ t('stats.noRankings') }}
          </div>
          <div v-else class="divide-y divide-border">
            <div v-for="item in rankings" :key="`${item.playerId}-${item.rank}`" class="flex items-center gap-3 py-3">
              <span
                class="w-8 h-8 shrink-0 rounded-full flex items-center justify-center text-sm font-semibold"
                :class="rankingClass(item.rank)"
              >
                {{ item.rank }}
              </span>
              <div class="min-w-0 flex-1">
                <div class="font-medium truncate">{{ item.playerName || '-' }}</div>
                <div class="text-xs text-muted-foreground">#{{ item.playerId }}</div>
              </div>
              <span class="text-sm text-muted-foreground text-right">{{ formatRankingValue(item) }}</span>
            </div>
          </div>
        </CardContent>
      </Card>

      <Card class="bg-card/40 backdrop-blur-md">
        <CardHeader>
          <CardTitle>{{ t('stats.distributionTitle') }}</CardTitle>
        </CardHeader>
        <CardContent class="pt-0">
          <div class="relative h-64">
            <div
              ref="distributionChartRef"
              class="h-full w-full"
              :class="{ invisible: distributionLoading || distribution.length === 0 }"
            ></div>
            <div v-if="distributionLoading" class="absolute inset-0 flex items-center justify-center text-muted-foreground">
              <Loader2 class="w-7 h-7 animate-spin text-primary" />
            </div>
            <div v-else-if="distribution.length === 0" class="absolute inset-0 flex items-center justify-center text-muted-foreground">
              {{ t('stats.noDistribution') }}
            </div>
          </div>
        </CardContent>
      </Card>
    </div>

    <Card class="bg-card/40 backdrop-blur-md">
      <CardHeader>
        <div class="flex flex-col xl:flex-row xl:items-center justify-between gap-3">
          <CardTitle>{{ t('stats.playerListTitle') }}</CardTitle>
          <div class="flex flex-col sm:flex-row gap-2">
            <div class="relative flex-1 min-w-0 sm:min-w-56">
              <Search class="absolute left-3 top-1/2 -translate-y-1/2 w-4 h-4 text-muted-foreground" />
              <input
                v-model="playerSearch"
                type="search"
                :placeholder="t('stats.searchPlayerPlaceholder')"
                class="w-full h-9 rounded-md border border-input bg-background pl-9 pr-3 text-sm focus:outline-none focus:ring-2 focus:ring-ring"
                @keydown.enter="handlePlayerSearch"
              />
            </div>
            <select
              v-model="playerSortBy"
              class="h-9 rounded-md border border-input bg-background px-2.5 text-sm focus:outline-none focus:ring-2 focus:ring-ring"
              @change="handlePlayerSortChange"
            >
              <option value="totalPlayTime">{{ t('stats.sortPlaytime') }}</option>
              <option value="loginCount">{{ t('stats.sortLoginCount') }}</option>
              <option value="lastLogin">{{ t('stats.sortLastLogin') }}</option>
              <option value="name">{{ t('stats.sortName') }}</option>
            </select>
            <select
              v-model="playerOrder"
              class="h-9 rounded-md border border-input bg-background px-2.5 text-sm focus:outline-none focus:ring-2 focus:ring-ring"
              @change="handlePlayerSortChange"
            >
              <option value="desc">{{ t('stats.descending') }}</option>
              <option value="asc">{{ t('stats.ascending') }}</option>
            </select>
            <Button variant="outline" size="sm" :loading="playerLoading" @click="handlePlayerSearch">
              <Search class="w-4 h-4 mr-2" />
              {{ t('common.search') }}
            </Button>
          </div>
        </div>
      </CardHeader>
      <CardContent class="pt-0">
        <div class="overflow-x-auto">
          <table class="w-full text-left text-sm whitespace-nowrap">
            <thead class="text-xs text-muted-foreground uppercase bg-muted/50 border-b border-border">
              <tr>
                <th class="px-4 py-3 font-medium">{{ t('stats.playerName') }}</th>
                <th class="px-4 py-3 font-medium">{{ t('stats.room') }}</th>
                <th class="px-4 py-3 font-medium">{{ t('stats.status') }}</th>
                <th class="px-4 py-3 font-medium">{{ t('stats.playtime') }}</th>
                <th class="px-4 py-3 font-medium">{{ t('stats.loginCount') }}</th>
                <th class="px-4 py-3 font-medium">{{ t('stats.lastLogin') }}</th>
                <th class="px-4 py-3 font-medium">{{ t('stats.accountStatus') }}</th>
                <th class="px-4 py-3 font-medium text-right">{{ t('common.actions') }}</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-border">
              <tr v-if="playerLoading && players.length === 0">
                <td colspan="8" class="px-4 py-12 text-center text-muted-foreground">
                  <Loader2 class="w-7 h-7 animate-spin mx-auto" />
                </td>
              </tr>
              <tr v-else-if="players.length === 0">
                <td colspan="8" class="px-4 py-12 text-center text-muted-foreground">
                  <SearchX class="w-7 h-7 mx-auto mb-2 opacity-60" />
                  {{ t('stats.noPlayers') }}
                </td>
              </tr>
              <template v-else>
                <tr v-for="player in players" :key="player.id" class="hover:bg-muted/30 transition-colors">
                  <td class="px-4 py-3">
                    <div class="font-medium">{{ player.name }}</div>
                    <div class="text-xs text-muted-foreground">#{{ player.id }}</div>
                  </td>
                  <td class="px-4 py-3 text-muted-foreground">{{ player.roomName || '-' }}</td>
                  <td class="px-4 py-3">
                    <Badge :variant="player.status === 'online' ? 'success' : 'secondary'">
                      {{ player.status === 'online' ? t('stats.online') : t('stats.offline') }}
                    </Badge>
                  </td>
                  <td class="px-4 py-3 text-muted-foreground">{{ formatDuration(player.totalPlayTime) }}</td>
                  <td class="px-4 py-3 text-muted-foreground">{{ player.loginCount }}</td>
                  <td class="px-4 py-3 text-muted-foreground">{{ formatDate(player.lastLoginTime) }}</td>
                  <td class="px-4 py-3">
                    <Badge :variant="player.isBanned ? 'destructive' : 'success'">
                      {{ player.isBanned ? t('stats.banned') : t('stats.normal') }}
                    </Badge>
                  </td>
                  <td class="px-4 py-3 text-right">
                    <Button variant="outline" size="sm" @click="showSessionHistory(player)">
                      <History class="w-4 h-4 mr-2" />
                      {{ t('stats.viewSessions') }}
                    </Button>
                  </td>
                </tr>
              </template>
            </tbody>
          </table>
        </div>

        <div v-if="playerPagination.total > 0" class="flex flex-col sm:flex-row items-center justify-between gap-3 pt-4 mt-4 border-t border-border">
          <span class="text-sm text-muted-foreground">{{ t('stats.totalItems', { n: playerPagination.total }) }}</span>
          <div class="flex items-center gap-2">
            <Button
              variant="outline"
              size="icon"
              class="h-9 w-9"
              :title="t('stats.previousPage')"
              :aria-label="t('stats.previousPage')"
              :disabled="playerPagination.current <= 1 || playerLoading"
              @click="changePlayerPage(playerPagination.current - 1)"
            >
              <ChevronLeft class="w-4 h-4" />
            </Button>
            <span class="text-sm text-muted-foreground min-w-24 text-center">
              {{ t('stats.pageInfo', { current: playerPagination.current, total: playerTotalPages }) }}
            </span>
            <Button
              variant="outline"
              size="icon"
              class="h-9 w-9"
              :title="t('stats.nextPage')"
              :aria-label="t('stats.nextPage')"
              :disabled="playerPagination.current >= playerTotalPages || playerLoading"
              @click="changePlayerPage(playerPagination.current + 1)"
            >
              <ChevronRight class="w-4 h-4" />
            </Button>
          </div>
        </div>
      </CardContent>
    </Card>

    <Dialog v-model="sessionVisible" :title="selectedPlayer ? `${selectedPlayer.name} · ${t('stats.sessionHistory')}` : t('stats.sessionHistory')" class="max-w-5xl">
      <div v-if="sessionLoading" class="h-52 flex items-center justify-center text-muted-foreground">
        <Loader2 class="w-7 h-7 animate-spin text-primary" />
      </div>
      <div v-else-if="sessions.length === 0" class="h-52 flex items-center justify-center text-muted-foreground">
        {{ t('stats.noSessions') }}
      </div>
      <div v-else class="overflow-x-auto">
        <table class="w-full text-left text-sm whitespace-nowrap">
          <thead class="text-xs text-muted-foreground uppercase bg-muted/50 border-b border-border">
            <tr>
              <th class="px-3 py-3 font-medium">{{ t('stats.room') }}</th>
              <th class="px-3 py-3 font-medium">{{ t('stats.joinTime') }}</th>
              <th class="px-3 py-3 font-medium">{{ t('stats.leaveTime') }}</th>
              <th class="px-3 py-3 font-medium">{{ t('stats.duration') }}</th>
              <th class="px-3 py-3 font-medium">{{ t('stats.ipAddress') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border">
            <tr v-for="session in sessions" :key="session.id">
              <td class="px-3 py-3">{{ session.roomName || '-' }}</td>
              <td class="px-3 py-3 text-muted-foreground">{{ formatDate(session.joinTime) }}</td>
              <td class="px-3 py-3 text-muted-foreground">
                <Badge v-if="!session.leaveTime" variant="success">{{ t('stats.currentSession') }}</Badge>
                <span v-else>{{ formatDate(session.leaveTime) }}</span>
              </td>
              <td class="px-3 py-3 text-muted-foreground">{{ formatSessionDuration(session) }}</td>
              <td class="px-3 py-3 text-muted-foreground font-mono">{{ session.ipAddress || '-' }}</td>
            </tr>
          </tbody>
        </table>
      </div>

      <div v-if="sessionPagination.total > 0" class="flex items-center justify-between gap-3 pt-4 mt-4 border-t border-border">
        <span class="text-sm text-muted-foreground">{{ t('stats.totalItems', { n: sessionPagination.total }) }}</span>
        <div class="flex items-center gap-2">
          <Button
            variant="outline"
            size="icon"
            class="h-9 w-9"
            :title="t('stats.previousPage')"
            :aria-label="t('stats.previousPage')"
            :disabled="sessionPagination.current <= 1 || sessionLoading"
            @click="changeSessionPage(sessionPagination.current - 1)"
          >
            <ChevronLeft class="w-4 h-4" />
          </Button>
          <span class="text-sm text-muted-foreground min-w-24 text-center">
            {{ t('stats.pageInfo', { current: sessionPagination.current, total: sessionTotalPages }) }}
          </span>
          <Button
            variant="outline"
            size="icon"
            class="h-9 w-9"
            :title="t('stats.nextPage')"
            :aria-label="t('stats.nextPage')"
            :disabled="sessionPagination.current >= sessionTotalPages || sessionLoading"
            @click="changeSessionPage(sessionPagination.current + 1)"
          >
            <ChevronRight class="w-4 h-4" />
          </Button>
        </div>
      </div>
    </Dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  Activity,
  BarChart3,
  CalendarDays,
  ChevronLeft,
  ChevronRight,
  History,
  Loader2,
  RefreshCw,
  Search,
  SearchX,
  ShieldBan,
  UserRound,
  Users
} from 'lucide-vue-next'

import { message } from '@/components/ui/toast'
import Badge from '@/components/ui/badge/Badge.vue'
import Button from '@/components/ui/button/Button.vue'
import Card from '@/components/ui/card/Card.vue'
import CardContent from '@/components/ui/card/CardContent.vue'
import CardHeader from '@/components/ui/card/CardHeader.vue'
import CardTitle from '@/components/ui/card/CardTitle.vue'
import Dialog from '@/components/ui/dialog/Dialog.vue'
import { echarts, type ECharts } from '@/shared/lib/echarts'
import {
  getDistribution,
  getPlayerList,
  getPlayerSessions,
  getRankings,
  getStatsOverview,
  getTrends,
  type PlayerDetail,
  type PlayerRanking,
  type PlayerSession,
  type RoomDistribution,
  type StatsOverview,
  type TrendQuery
} from '@/api/stats'

const { t, locale } = useI18n()

const loading = ref(false)
const trendLoading = ref(false)
const trendError = ref(false)
const rankingLoading = ref(false)
const distributionLoading = ref(false)
const playerLoading = ref(false)
const sessionLoading = ref(false)
const trendRanges: Array<TrendQuery & { label: string }> = [
  { range: '1d', granularity: 'day', label: 'stats.today' },
  { range: '24h', granularity: 'hour', label: 'stats.last24h' },
  { range: '7d', granularity: 'day', label: 'stats.last7d' },
  { range: '30d', granularity: 'day', label: 'stats.last30d' },
  { range: '8w', granularity: 'week', label: 'stats.last8w' },
  { range: '12m', granularity: 'month', label: 'stats.last12m' }
]
const timeRange = ref(trendRanges[0])
let trendRequestId = 0
const rankingType = ref('playtime')

const overview = reactive<StatsOverview>({
  totalPlayers: 0,
  onlinePlayers: 0,
  todayActive: 0,
  weekActive: 0,
  monthActive: 0,
  bannedPlayers: 0
})
const trendData = ref<Array<{ date: string; activePlayers: number; totalPlayTime: number }>>([])
const rankings = ref<PlayerRanking[]>([])
const distribution = ref<RoomDistribution[]>([])
const players = ref<PlayerDetail[]>([])
const playerSearch = ref('')
const playerSortBy = ref('totalPlayTime')
const playerOrder = ref('desc')
const playerPagination = reactive({ current: 1, pageSize: 20, total: 0 })
const sessions = ref<PlayerSession[]>([])
const selectedPlayer = ref<PlayerDetail | null>(null)
const sessionVisible = ref(false)
const sessionPagination = reactive({ current: 1, pageSize: 20, total: 0 })

const trendChartRef = ref<HTMLElement | null>(null)
const distributionChartRef = ref<HTMLElement | null>(null)
let trendChart: ECharts | null = null
let distributionChart: ECharts | null = null

const playerTotalPages = computed(() => Math.max(1, Math.ceil(playerPagination.total / playerPagination.pageSize)))
const sessionTotalPages = computed(() => Math.max(1, Math.ceil(sessionPagination.total / sessionPagination.pageSize)))
const trendTotalPlaytime = computed(() => trendData.value.reduce((sum, item) => sum + item.totalPlayTime, 0))

const formatDate = (value?: string) => {
  if (!value) return '-'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString(locale.value === 'zh-CN' ? 'zh-CN' : 'en-US')
}

const formatDuration = (seconds: number) => {
  if (seconds < 60) return t('stats.durationSeconds', { seconds: Math.max(0, Math.floor(seconds)) })
  const minutes = Math.floor(seconds / 60)
  const hours = Math.floor(minutes / 60)
  const days = Math.floor(hours / 24)
  if (days > 0) {
    const remainingHours = hours % 24
    return remainingHours > 0
      ? t('stats.durationDays', { days, hours: remainingHours })
      : t('stats.durationDaysOnly', { days })
  }
  if (hours > 0) {
    const remainingMinutes = minutes % 60
    return remainingMinutes > 0
      ? t('stats.durationHours', { hours, minutes: remainingMinutes })
      : t('stats.durationHoursOnly', { hours })
  }
  return t('stats.durationMinutes', { minutes })
}

const formatSessionDuration = (session: PlayerSession) => {
  if (session.leaveTime || session.duration > 0) return formatDuration(session.duration)
  const start = new Date(session.joinTime).getTime()
  if (Number.isNaN(start)) return formatDuration(0)
  return formatDuration(Math.max(0, Math.floor((Date.now() - start) / 1000)))
}

const rankingClass = (rank: number) => {
  if (rank === 1) return 'bg-amber-500/15 text-amber-600 dark:text-amber-400'
  if (rank === 2) return 'bg-slate-400/20 text-slate-600 dark:text-slate-300'
  if (rank === 3) return 'bg-orange-500/15 text-orange-600 dark:text-orange-400'
  return 'bg-primary/10 text-primary'
}

const formatRankingValue = (item: PlayerRanking) => {
  if (rankingType.value === 'playtime') return formatDuration(item.value)
  if (rankingType.value === 'logincount') return `${item.value} ${t('stats.times')}`
  return item.valueStr ? formatDate(item.valueStr) : '-'
}

const loadOverview = async () => {
  const response = await getStatsOverview()
  if (response.success && response.data) Object.assign(overview, response.data)
}

const loadTrend = async () => {
  const requestId = ++trendRequestId
  trendLoading.value = true
  trendError.value = false
  trendData.value = []
  try {
    const { range, granularity } = timeRange.value
    const response = await getTrends({ range, granularity })
    if (requestId !== trendRequestId) return
    const data = response.success ? response.data : undefined
    trendData.value = (data?.dates || []).map((date, index) => ({
      date,
      activePlayers: data?.activePlayers[index] ?? 0,
      totalPlayTime: data?.totalPlayTime[index] ?? 0
    }))
  } catch {
    if (requestId === trendRequestId) trendError.value = true
  } finally {
    if (requestId === trendRequestId) trendLoading.value = false
  }
  await nextTick()
  if (requestId === trendRequestId) updateTrendChart()
}

const loadRankings = async () => {
  rankingLoading.value = true
  try {
    const response = await getRankings(rankingType.value, 10)
    rankings.value = response.success ? response.data?.rankings || [] : []
  } finally {
    rankingLoading.value = false
  }
}

const handleRankingChange = () => {
  loadRankings().catch((error: any) => message.error(error?.message || t('stats.loadFailed')))
}

const loadDistribution = async () => {
  distributionLoading.value = true
  try {
    const response = await getDistribution()
    distribution.value = response.success ? response.data || [] : []
  } finally {
    distributionLoading.value = false
  }
}

const loadPlayers = async () => {
  playerLoading.value = true
  try {
    const response = await getPlayerList(
      playerPagination.current,
      playerPagination.pageSize,
      playerSortBy.value,
      playerOrder.value,
      playerSearch.value.trim()
    )
    if (response.success && response.data) {
      players.value = response.data.players || []
      playerPagination.total = response.data.total || 0
    } else {
      players.value = []
      playerPagination.total = 0
    }
  } finally {
    playerLoading.value = false
  }
}

const loadData = async () => {
  loading.value = true
  try {
    await Promise.all([loadOverview(), loadTrend(), loadRankings(), loadDistribution(), loadPlayers()])
    await nextTick()
    updateDistributionChart()
  } catch (error: any) {
    message.error(error?.message || t('stats.loadFailed'))
  } finally {
    loading.value = false
  }
}

const handlePlayerSearch = () => {
  playerPagination.current = 1
  loadPlayers().catch((error: any) => message.error(error?.message || t('stats.loadFailed')))
}

const handlePlayerSortChange = () => {
  playerPagination.current = 1
  loadPlayers().catch((error: any) => message.error(error?.message || t('stats.loadFailed')))
}

const changePlayerPage = (page: number) => {
  if (page < 1 || page > playerTotalPages.value) return
  playerPagination.current = page
  loadPlayers().catch((error: any) => message.error(error?.message || t('stats.loadFailed')))
}

const showSessionHistory = async (player: PlayerDetail) => {
  selectedPlayer.value = player
  sessionPagination.current = 1
  sessionVisible.value = true
  try {
    await loadSessions()
  } catch (error: any) {
    message.error(error?.message || t('stats.loadFailed'))
  }
}

const loadSessions = async () => {
  if (!selectedPlayer.value) return
  sessionLoading.value = true
  sessions.value = []
  sessionPagination.total = 0
  try {
    const response = await getPlayerSessions(
      selectedPlayer.value.id,
      sessionPagination.current,
      sessionPagination.pageSize
    )
    if (response.success && response.data) {
      sessions.value = response.data.sessions || []
      sessionPagination.total = response.data.total || 0
    } else {
      sessions.value = []
      sessionPagination.total = 0
    }
  } finally {
    sessionLoading.value = false
  }
}

const changeSessionPage = (page: number) => {
  if (page < 1 || page > sessionTotalPages.value) return
  sessionPagination.current = page
  loadSessions().catch((error: any) => message.error(error?.message || t('stats.loadFailed')))
}

const updateTrendChart = () => {
  if (!trendChartRef.value || trendData.value.length === 0) return
  trendChart = trendChart || echarts.init(trendChartRef.value)
  const isDark = document.documentElement.classList.contains('dark') || document.body.classList.contains('dark')
  const textColor = isDark ? '#9ca3af' : '#6b7280'
  const splitLineColor = isDark ? 'rgba(255,255,255,0.08)' : 'rgba(0,0,0,0.06)'
  trendChart.setOption({
    backgroundColor: 'transparent',
    color: ['#3b82f6', '#22c55e'],
    tooltip: {
      trigger: 'axis',
      backgroundColor: isDark ? '#1f2937' : '#ffffff',
      borderColor: isDark ? '#374151' : '#e5e7eb',
      textStyle: { color: isDark ? '#f3f4f6' : '#111827' }
    },
    legend: {
      top: 0,
      textStyle: { color: textColor }
    },
    grid: { top: 38, right: 52, bottom: 24, left: 44, containLabel: true },
    xAxis: {
      type: 'category',
      data: trendData.value.map(item => item.date),
      axisLine: { show: false },
      axisTick: { show: false },
      axisLabel: { color: textColor, fontSize: 11, hideOverlap: true }
    },
    yAxis: [
      {
        type: 'value',
        minInterval: 1,
        axisLabel: { color: textColor, fontSize: 11 },
        splitLine: { lineStyle: { color: splitLineColor, type: 'dashed' } }
      },
      {
        type: 'value',
        minInterval: 1,
        axisLabel: { color: textColor, fontSize: 11, formatter: formatDuration },
        splitLine: { show: false }
      }
    ],
    series: [
      {
        name: t('stats.activePlayers'),
        type: 'line',
        smooth: true,
        showSymbol: trendData.value.length === 1,
        data: trendData.value.map(item => item.activePlayers),
        lineStyle: { width: 3 },
        areaStyle: { opacity: 0.12 }
      },
      {
        name: t('stats.playtime'),
        type: 'line',
        yAxisIndex: 1,
        smooth: true,
        showSymbol: trendData.value.length === 1,
        data: trendData.value.map(item => item.totalPlayTime),
        tooltip: { valueFormatter: (value: unknown) => formatDuration(Number(value)) },
        lineStyle: { width: 2, type: 'dashed' }
      }
    ]
  })
}

const updateDistributionChart = () => {
  if (!distributionChartRef.value || distribution.value.length === 0) return
  distributionChart = distributionChart || echarts.init(distributionChartRef.value)
  const isDark = document.documentElement.classList.contains('dark') || document.body.classList.contains('dark')
  distributionChart.setOption({
    backgroundColor: 'transparent',
    color: ['#3b82f6', '#22c55e', '#f59e0b', '#ef4444', '#8b5cf6', '#14b8a6'],
    tooltip: {
      trigger: 'item',
      backgroundColor: isDark ? '#1f2937' : '#ffffff',
      borderColor: isDark ? '#374151' : '#e5e7eb',
      textStyle: { color: isDark ? '#f3f4f6' : '#111827' },
      formatter: '{b}: {c} ({d}%)'
    },
    legend: {
      type: 'scroll',
      orient: 'vertical',
      right: 0,
      top: 'middle',
      textStyle: { color: isDark ? '#d1d5db' : '#4b5563' }
    },
    series: [{
      name: t('stats.distributionTitle'),
      type: 'pie',
      radius: ['42%', '72%'],
      center: ['34%', '50%'],
      avoidLabelOverlap: true,
      itemStyle: { borderColor: isDark ? '#1f2937' : '#ffffff', borderWidth: 2 },
      label: { show: false },
      data: distribution.value.map(item => ({ name: item.roomName || `#${item.roomId}`, value: item.playerCount }))
    }]
  })
}

const resizeCharts = () => {
  trendChart?.resize()
  distributionChart?.resize()
}

onMounted(() => {
  loadData()
  window.addEventListener('resize', resizeCharts)
})

onUnmounted(() => {
  trendRequestId++
  window.removeEventListener('resize', resizeCharts)
  trendChart?.dispose()
  distributionChart?.dispose()
})
</script>
