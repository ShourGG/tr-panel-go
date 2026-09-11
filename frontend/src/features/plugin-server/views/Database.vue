<template>
  <div class="page-view">
    <PageHeader :title="t('pluginServer.dbManage')" :description="t('pluginServer.dbManageDesc')" />

    <!-- Stats Cards -->
    <div class="grid grid-cols-2 lg:grid-cols-5 gap-3 sm:gap-4">
      <!-- Users -->
      <Card 
        class="bg-card hover:bg-muted/50 transition-colors cursor-pointer border border-border/50" 
        @click="activeTab = 'users'"
        :class="{'ring-2 ring-primary ring-offset-1': activeTab === 'users'}"
      >
        <CardContent class="p-4 sm:p-6">
          <div class="flex items-center justify-between mb-2">
            <span class="text-xs sm:text-sm font-medium text-muted-foreground">{{ t('pluginServer.playerAccounts') }}</span>
            <UsersIcon class="w-4 h-4 text-primary" />
          </div>
          <div v-if="statsLoading" class="h-8 w-16 bg-muted animate-pulse rounded"></div>
          <div v-else class="text-2xl sm:text-3xl font-bold text-primary">
            {{ stats.userCount || 0 }}
          </div>
        </CardContent>
      </Card>

      <!-- Active Bans -->
      <Card 
        class="bg-card hover:bg-muted/50 transition-colors cursor-pointer border border-border/50" 
        @click="activeTab = 'bans'"
        :class="{'ring-2 ring-primary ring-offset-1': activeTab === 'bans'}"
      >
        <CardContent class="p-4 sm:p-6">
          <div class="flex items-center justify-between mb-2">
            <span class="text-xs sm:text-sm font-medium text-muted-foreground">{{ t('pluginServer.activeBans') }}</span>
            <Ban class="w-4 h-4 text-red-500" />
          </div>
          <div v-if="statsLoading" class="h-8 w-16 bg-muted animate-pulse rounded"></div>
          <div v-else class="text-2xl sm:text-3xl font-bold text-red-500">
            {{ stats.activeBanCount || 0 }}
          </div>
        </CardContent>
      </Card>

      <!-- Regions -->
      <Card 
        class="bg-card hover:bg-muted/50 transition-colors cursor-pointer border border-border/50" 
        @click="activeTab = 'regions'"
        :class="{'ring-2 ring-primary ring-offset-1': activeTab === 'regions'}"
      >
        <CardContent class="p-4 sm:p-6">
          <div class="flex items-center justify-between mb-2">
            <span class="text-xs sm:text-sm font-medium text-muted-foreground">{{ t('pluginServer.protectedRegions') }}</span>
            <Map class="w-4 h-4 text-emerald-500" />
          </div>
          <div v-if="statsLoading" class="h-8 w-16 bg-muted animate-pulse rounded"></div>
          <div v-else class="text-2xl sm:text-3xl font-bold text-emerald-500">
            {{ stats.regionCount || 0 }}
          </div>
        </CardContent>
      </Card>

      <!-- Warps -->
      <Card 
        class="bg-card hover:bg-muted/50 transition-colors cursor-pointer border border-border/50" 
        @click="activeTab = 'warps'"
        :class="{'ring-2 ring-primary ring-offset-1': activeTab === 'warps'}"
      >
        <CardContent class="p-4 sm:p-6">
          <div class="flex items-center justify-between mb-2">
            <span class="text-xs sm:text-sm font-medium text-muted-foreground">{{ t('pluginServer.warpPoints') }}</span>
            <Rocket class="w-4 h-4 text-secondary" />
          </div>
          <div v-if="statsLoading" class="h-8 w-16 bg-muted animate-pulse rounded"></div>
          <div v-else class="text-2xl sm:text-3xl font-bold text-secondary">
            {{ stats.warpCount || 0 }}
          </div>
        </CardContent>
      </Card>

      <!-- Total Bans -->
      <Card 
        class="bg-card hover:bg-muted/50 transition-colors cursor-pointer border border-border/50" 
        @click="activeTab = 'logs'"
        :class="{'ring-2 ring-primary ring-offset-1': activeTab === 'logs'}"
      >
        <CardContent class="p-4 sm:p-6">
          <div class="flex items-center justify-between mb-2">
            <span class="text-xs sm:text-sm font-medium text-muted-foreground">{{ t('pluginServer.totalBans') }}</span>
            <History class="w-4 h-4 text-amber-500" />
          </div>
          <div v-if="statsLoading" class="h-8 w-16 bg-muted animate-pulse rounded"></div>
          <div v-else class="text-2xl sm:text-3xl font-bold text-amber-500">
            {{ stats.totalBanCount || 0 }}
          </div>
        </CardContent>
      </Card>
    </div>

    <!-- Main Content Tabs Area -->
    <div class="bg-card/40 backdrop-blur-md rounded-lg shadow-sm border border-border overflow-hidden flex flex-col">
      <!-- Custom Tabs Navigation -->
      <div class="flex overflow-x-auto border-b border-border bg-muted/20">
        <button 
          v-for="tab in tabs" 
          :key="tab.id"
          @click="activeTab = tab.id"
          class="px-4 py-3 text-sm font-medium whitespace-nowrap border-b-2 transition-colors"
          :class="activeTab === tab.id ? 'border-primary text-primary bg-muted/10' : 'border-transparent text-muted-foreground hover:text-foreground hover:border-muted-foreground/30'"
        >
          {{ tab.name }}
        </button>
      </div>

      <!-- Tab Content -->
      <div class="p-4 sm:p-6 min-h-[500px]">
        <KeepAlive>
          <component 
            :is="activeComponent" 
            @refresh-stats="loadStats"
          />
        </KeepAlive>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, markRaw } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { Users as UsersIcon, Ban, Map, Rocket, History } from 'lucide-vue-next'
import { getTShockStats } from '@/api/tshockDb'

import Card from '@/components/ui/card/Card.vue'
import CardContent from '@/components/ui/card/CardContent.vue'
import PageHeader from '@/components/ui/page-header/PageHeader.vue'

import Users from './Users.vue'
import Bans from './Bans.vue'
import Regions from './Regions.vue'
import Warps from './Warps.vue'
import Logs from './Logs.vue'
import { parseRoomIdQuery } from '../utils/roomScope'

const { t } = useI18n()
const route = useRoute()

const roomId = computed<number | undefined>(() => parseRoomIdQuery(route.query.roomId))

const activeTab = ref('users')
const statsLoading = ref(false)
const stats = ref<any>({})

const tabs = [
  { id: 'users', name: t('pluginServer.usersTab'), component: markRaw(Users) },
  { id: 'bans', name: t('pluginServer.bansTab'), component: markRaw(Bans) },
  { id: 'regions', name: t('pluginServer.regionsTab'), component: markRaw(Regions) },
  { id: 'warps', name: t('pluginServer.warpsTab'), component: markRaw(Warps) },
  { id: 'logs', name: t('pluginServer.logsTab'), component: markRaw(Logs) }
]

const activeComponent = computed(() => {
  const tab = tabs.find(t => t.id === activeTab.value)
  return tab ? tab.component : null
})

const loadStats = async () => {
  statsLoading.value = true
  try {
    const res = await getTShockStats(roomId.value)
    if (res.success) {
      stats.value = res.data
    }
  } catch (error) {
    console.error('loadStats failed:', error)
  } finally {
    statsLoading.value = false
  }
}

onMounted(() => {
  loadStats()
})
</script>
