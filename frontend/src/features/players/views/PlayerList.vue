<template>
  <div class="page-view">
    <!-- Header & Filters -->
    <div class="page-header">
      <div>
        <h1 class="page-header__title">{{ t('players.title') }}</h1>
        <p class="page-header__description">{{ t('players.subtitle') }}</p>
      </div>
      
      <div class="page-header__actions flex-col sm:flex-row">
        <select
          v-model="selectedRoomId"
          @change="loadPlayers"
          class="flex h-10 w-full sm:w-48 items-center justify-between rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-ring focus:ring-offset-2 disabled:cursor-not-allowed disabled:opacity-50"
        >
          <option :value="null">{{ t('players.allRooms') }}</option>
          <option v-for="room in rooms" :key="room.id" :value="room.id">
            #{{ room.id }} - {{ room.name }}
          </option>
        </select>

        <div class="relative group flex-1 sm:w-64">
          <Search class="absolute left-3 top-2.5 h-5 w-5 text-muted-foreground" />
          <input
            v-model="searchKeyword"
            :placeholder="t('players.searchPlaceholder')"
            class="flex h-10 w-full rounded-md border border-input bg-background pl-10 pr-3 py-2 text-sm ring-offset-background placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 disabled:cursor-not-allowed disabled:opacity-50"
          />
        </div>
      </div>
    </div>

    <!-- Tabs -->
    <div class="mb-6 flex p-1 bg-muted/50 rounded-lg w-fit border border-border">
      <button
        v-for="tab in tabList"
        :key="tab.key"
        @click="onTabChange(tab.key)"
        class="px-4 py-1.5 rounded-md text-sm font-medium transition-all duration-200"
        :class="activeTab === tab.key ? 'bg-background text-foreground shadow-sm' : 'text-muted-foreground hover:text-foreground'"
      >
        {{ tab.tab }}
      </button>
    </div>

    <!-- Main Content Container -->
    <Card class="bg-card/40 backdrop-blur-md overflow-hidden">
      
      <!-- Online Players -->
      <div v-if="activeTab === 'online'" class="overflow-x-auto">
        <table class="w-full text-left text-sm whitespace-nowrap">
          <thead class="bg-muted/50 text-muted-foreground font-medium text-xs uppercase tracking-wider">
            <tr>
              <th class="px-6 py-4 border-b border-border">{{ t('players.playerName') }}</th>
              <th class="px-6 py-4 border-b border-border">{{ t('players.room') }}</th>
              <th class="px-6 py-4 border-b border-border">{{ t('common.status') }}</th>
              <th class="px-6 py-4 border-b border-border">{{ t('players.joinTime') }}</th>
              <th class="px-6 py-4 border-b border-border text-right">{{ t('common.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border">
            <tr v-for="player in filteredOnlinePlayers" :key="player.id" class="hover:bg-muted/30 transition-colors">
              <td class="px-6 py-4">
                <div class="flex items-center gap-3">
                  <div class="w-8 h-8 rounded-full bg-secondary flex items-center justify-center text-secondary-foreground font-bold">
                    {{ player.name.charAt(0).toUpperCase() }}
                  </div>
                  <div>
                    <div class="font-medium text-foreground">{{ player.name }}</div>
                    <div class="text-xs text-muted-foreground font-mono">{{ player.ip || t('players.unknownIp') }}</div>
                  </div>
                </div>
              </td>
              <td class="px-6 py-4 text-muted-foreground">
                #{{ player.roomId }} - {{ player.roomName }}
              </td>
              <td class="px-6 py-4">
                <Badge variant="success" class="gap-1.5">
                  <span class="w-1.5 h-1.5 rounded-full bg-green-500 animate-pulse"></span>
                  {{ t('common.online') }}
                </Badge>
                <!-- A banned player who is still connected is online too. -->
                <Badge v-if="player.banned" variant="destructive" class="ml-2">{{ t('players.bannedStatus') }}</Badge>
              </td>
              <td class="px-6 py-4 text-muted-foreground">
                {{ formatTime(player.joinTime) }}
              </td>
              <td class="px-6 py-4 text-right">
                <div class="flex justify-end gap-2">
                  <Button variant="outline" size="sm" @click="handleKick(player)">{{ t('common.kick') }}</Button>
                  <Button v-if="player.banned" variant="outline" size="sm" @click="handleUnban(player)">{{ t('common.unban') }}</Button>
                  <Button v-else variant="destructive" size="sm" @click="handleToggleBan(player)">{{ t('common.ban') }}</Button>
                </div>
              </td>
            </tr>
            <tr v-if="filteredOnlinePlayers.length === 0">
              <td colspan="5" class="px-6 py-12 text-center text-muted-foreground">{{ t('players.noOnline') }}</td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- All Players -->
      <div v-if="activeTab === 'all'" class="overflow-x-auto">
        <table class="w-full text-left text-sm whitespace-nowrap">
          <thead class="bg-muted/50 text-muted-foreground font-medium text-xs uppercase tracking-wider">
            <tr>
              <th class="px-6 py-4 border-b border-border">{{ t('players.playerName') }}</th>
              <th class="px-6 py-4 border-b border-border">{{ t('common.status') }}</th>
              <th class="px-6 py-4 border-b border-border">{{ t('players.lastRoom') }}</th>
              <th class="px-6 py-4 border-b border-border">{{ t('players.playtime') }}</th>
              <th class="px-6 py-4 border-b border-border text-right">{{ t('common.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border">
            <tr v-for="player in filteredAllPlayers" :key="player.id" class="hover:bg-muted/30 transition-colors">
              <td class="px-6 py-4">
                <div class="flex items-center gap-3">
                  <div class="w-8 h-8 rounded-full bg-secondary flex items-center justify-center text-secondary-foreground font-bold">
                    {{ player.name.charAt(0).toUpperCase() }}
                  </div>
                  <div>
                    <div class="font-medium text-foreground">{{ player.name }}</div>
                    <div class="text-xs text-muted-foreground font-mono">{{ player.ip || t('players.unknownIp') }}</div>
                  </div>
                </div>
              </td>
              <td class="px-6 py-4">
                <Badge v-if="player.banned" variant="destructive">{{ t('players.bannedStatus') }}</Badge>
                <Badge v-else-if="player.online" variant="success">{{ t('common.online') }}</Badge>
                <Badge v-else variant="secondary">{{ t('common.offline') }}</Badge>
              </td>
              <td class="px-6 py-4 text-muted-foreground">
                {{ player.roomName ? `#${player.roomId} - ${player.roomName}` : '-' }}
              </td>
              <td class="px-6 py-4 text-muted-foreground">
                {{ formatDuration(player.playTime, t) }}
              </td>
              <td class="px-6 py-4 text-right">
                <div class="flex justify-end gap-2">
                  <Button 
                    v-if="player.banned"
                    variant="outline" 
                    size="sm" 
                    @click="handleUnban(player)"
                  >
                    {{ t('common.unban') }}
                  </Button>
                  <Button 
                    v-else
                    variant="destructive" 
                    size="sm" 
                    @click="handleToggleBan(player)"
                  >
                    {{ t('common.ban') }}
                  </Button>
                </div>
              </td>
            </tr>
            <tr v-if="filteredAllPlayers.length === 0">
              <td colspan="5" class="px-6 py-12 text-center text-muted-foreground">{{ t('players.noPlayers') }}</td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- Banned Players -->
      <div v-if="activeTab === 'banned'" class="overflow-x-auto">
        <table class="w-full text-left text-sm whitespace-nowrap">
          <thead class="bg-muted/50 text-muted-foreground font-medium text-xs uppercase tracking-wider">
            <tr>
              <th class="px-6 py-4 border-b border-border">{{ t('players.playerName') }}</th>
              <th class="px-6 py-4 border-b border-border">{{ t('players.room') }}</th>
              <th class="px-6 py-4 border-b border-border">{{ t('players.banReason') }}</th>
              <th class="px-6 py-4 border-b border-border">{{ t('players.banTime') }}</th>
              <th class="px-6 py-4 border-b border-border text-right">{{ t('common.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border">
            <tr v-for="player in filteredBannedPlayers" :key="player.id" class="hover:bg-muted/30 transition-colors">
              <td class="px-6 py-4">
                <div class="flex items-center gap-3">
                  <div class="w-8 h-8 rounded-full bg-destructive/10 flex items-center justify-center text-destructive font-bold">
                    {{ player.name.charAt(0).toUpperCase() }}
                  </div>
                  <div>
                    <div class="font-medium text-foreground">{{ player.name }}</div>
                    <div class="text-xs text-muted-foreground font-mono">{{ player.ip || t('players.unknownIp') }}</div>
                  </div>
                </div>
              </td>
              <td class="px-6 py-4 text-muted-foreground">
                {{ player.roomName || '-' }}
              </td>
              <td class="px-6 py-4 text-muted-foreground max-w-xs truncate" :title="player.banReason || ''">
                {{ player.banReason || t('players.defaultBanReason') }}
              </td>
              <td class="px-6 py-4 text-muted-foreground">
                {{ player.banTime ? formatTime(player.banTime) : '-' }}
              </td>
              <td class="px-6 py-4 text-right">
                <Button variant="outline" size="sm" @click="handleUnban(player)">
                  {{ t('common.unban') }}
                </Button>
              </td>
            </tr>
            <tr v-if="filteredBannedPlayers.length === 0">
              <td colspan="5" class="px-6 py-12 text-center text-muted-foreground">{{ t('players.noBanned') }}</td>
            </tr>
          </tbody>
        </table>
      </div>

    </Card>

    <!-- Ban Modal -->
    <Dialog v-model="banModalVisible" :title="t('players.banPlayer')">
      <div class="space-y-4">
        <p class="text-sm text-muted-foreground">
          {{ t('players.banConfirm', { name: currentPlayer?.name }) }}
        </p>
        <div class="space-y-2">
          <label class="text-sm font-medium">{{ t('players.banReason') }}</label>
          <input 
            v-model="banReason" 
            type="text" 
            :placeholder="t('players.banReasonPlaceholder')"
            class="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2"
          />
        </div>
      </div>
      <template #footer>
        <Button variant="outline" @click="banModalVisible = false">{{ t('common.cancel') }}</Button>
        <Button variant="destructive" @click="handleBanSubmit" :loading="banning">{{ t('players.banPlayer') }}</Button>
      </template>
    </Dialog>
  </div>
</template>

<script setup lang="ts">
import { message } from '@/components/ui/toast'
import { confirmDialog } from '@/components/ui/confirm'
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { Search } from 'lucide-vue-next'
import { getRooms } from '@/api/room'
import { 
  getPlayers, 
  getBannedPlayers,
  kickPlayer, 
  banPlayer, 
  unbanPlayer,
  type PlayerListItem
} from '@/api/player'
import { formatDuration } from '@/utils/duration'
import { runPlayerAction, type PlayerActionHandlers } from '@/features/players/utils/playerAction'

import Card from '@/components/ui/card/Card.vue'
import Button from '@/components/ui/button/Button.vue'
import Badge from '@/components/ui/badge/Badge.vue'
import Dialog from '@/components/ui/dialog/Dialog.vue'

const { t } = useI18n()

const tabList = computed(() => [
  { key: 'online', tab: t('players.tabs.online') },
  { key: 'all', tab: t('players.tabs.all') },
  { key: 'banned', tab: t('players.tabs.banned') }
])

const activeTab = ref('online')
const searchKeyword = ref('')
const selectedRoomId = ref<number | null>(null)
const rooms = ref<any[]>([])

const loading = ref(false)
const onlinePlayers = ref<PlayerListItem[]>([])
const allPlayersData = ref<PlayerListItem[]>([])

const banModalVisible = ref(false)
const banning = ref(false)
const banReason = ref('')
const currentPlayer = ref<any>(null)
let refreshTimer: any = null
let playersRequestInFlight = false

const onTabChange = (key: string) => {
  activeTab.value = key
  searchKeyword.value = ''
  loadPlayers()
}

const filteredOnlinePlayers = computed(() => {
  if (!searchKeyword.value) return onlinePlayers.value
  const kw = searchKeyword.value.toLowerCase()
  return onlinePlayers.value.filter(p => 
    p.name.toLowerCase().includes(kw) || 
    (p.ip && p.ip.toLowerCase().includes(kw)) ||
    (p.roomName && p.roomName.toLowerCase().includes(kw))
  )
})

const filteredAllPlayers = computed(() => {
  const players = allPlayersData.value.filter(p => !p.banned)
  if (!searchKeyword.value) return players
  const kw = searchKeyword.value.toLowerCase()
  return players.filter(p =>
    p.name.toLowerCase().includes(kw) || 
    (p.ip && p.ip.toLowerCase().includes(kw))
  )
})

const filteredBannedPlayers = computed(() => {
  const players = allPlayersData.value.filter(p => p.banned)
  if (!searchKeyword.value) return players
  const kw = searchKeyword.value.toLowerCase()
  return players.filter(p =>
    p.name.toLowerCase().includes(kw) ||
    (p.ip && p.ip.toLowerCase().includes(kw)) ||
    (p.banReason && p.banReason.toLowerCase().includes(kw))
  )
})

const formatTime = (timeStr?: string) => {
  if (!timeStr) return '-'
  return new Date(timeStr).toLocaleString()
}

const loadRooms = async () => {
  try {
    const res = await getRooms()
    if (res.success) {
      rooms.value = res.data || []
    }
  } catch (error) {
    console.error('Failed to load rooms', error)
  }
}

const loadPlayers = async (options: { silent?: boolean } = {}) => {
  if (playersRequestInFlight) {
    return
  }

  playersRequestInFlight = true
  try {
    if (activeTab.value === 'online') {
      await loadOnlinePlayers(options)
    } else {
      await loadAllPlayers(options)
    }
  } finally {
    playersRequestInFlight = false
  }
}

const loadOnlinePlayers = async (options: { silent?: boolean } = {}) => {
  const { silent = false } = options
  if (!silent) {
    loading.value = true
  }

  try {
    const params: any = { status: 'online' }
    if (selectedRoomId.value) params.roomId = selectedRoomId.value
    const res = await getPlayers(params.status, params.roomId)
    if (res.success) {
      onlinePlayers.value = res.data || []
    }
  } catch (error) {
    console.error('Failed to load online players:', error)
  } finally {
    if (!silent) {
      loading.value = false
    }
  }
}

const loadAllPlayers = async (options: { silent?: boolean } = {}) => {
  const { silent = false } = options
  if (!silent) {
    loading.value = true
  }

  try {
    const rid = selectedRoomId.value || undefined
    const [resAll, resBanned] = await Promise.all([
      getPlayers('all', rid),
      getBannedPlayers(rid)
    ])
    
    let combined: PlayerListItem[] = []
    if (resAll.success) combined = [...combined, ...(resAll.data || [])]
    if (resBanned.success) {
      const bannedIds = new Set(combined.map(p => p.id))
      const extraBanned = (resBanned.data || []).filter(p => !bannedIds.has(p.id))
      combined = [...combined, ...extraBanned]
      
      // Update banned status
      const bannedNames = new Set((resBanned.data || []).map(p => p.name))
      combined.forEach(p => {
        if (bannedNames.has(p.name)) p.banned = true
      })
    }
    allPlayersData.value = combined
  } catch (error) {
    console.error('Failed to load players:', error)
  } finally {
    if (!silent) {
      loading.value = false
    }
  }
}

// Every kick, ban and unban reloads the list afterwards, also when it failed:
// a 409 means the row's room is out of date (see utils/playerAction.ts).
const playerActionHandlers: PlayerActionHandlers = {
  succeeded: () => message.success(t('common.success')),
  failed: text => message.error(text || t('common.error')),
  reload: () => loadPlayers()
}

const handleKick = async (player: any) => {
  if (await confirmDialog({ title: t('common.kick'), description: `${t('common.kick')} ${player.name}?`, variant: 'destructive' })) {
    await runPlayerAction(() => kickPlayer(player.id, player.roomId), playerActionHandlers)
  }
}

const handleToggleBan = (player: any) => {
  currentPlayer.value = player
  banReason.value = ''
  banModalVisible.value = true
}

const handleBanSubmit = async () => {
  banning.value = true
  try {
    const outcome = await runPlayerAction(
      () => banPlayer(currentPlayer.value.id, banReason.value, currentPlayer.value.roomId),
      playerActionHandlers
    )
    // A stale row would send the same room again and get the same 409: close
    // the dialog so the ban is retried from the reloaded row.
    if (outcome !== 'failed') banModalVisible.value = false
  } finally {
    banning.value = false
  }
}

const handleUnban = async (player: any) => {
  if (await confirmDialog({ title: t('common.unban'), description: `${t('common.unban')} ${player.name}?` })) {
    await runPlayerAction(() => unbanPlayer(player.id, player.roomId), playerActionHandlers)
  }
}

const startPlayersRefreshTimer = () => {
  if (refreshTimer) {
    return
  }

  refreshTimer = setInterval(() => {
    if (document.hidden) {
      return
    }

    void loadPlayers({ silent: true })
  }, 10000)
}

const stopPlayersRefreshTimer = () => {
  if (refreshTimer) {
    clearInterval(refreshTimer)
    refreshTimer = null
  }
}

onMounted(() => {
  void loadRooms()
  void loadPlayers()
  startPlayersRefreshTimer()
})

onUnmounted(() => {
  stopPlayersRefreshTimer()
})
</script>
