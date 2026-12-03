<template>
  <div class="page-view">
    <!-- Page Header -->
    <div class="page-header">
      <div>
        <h1 class="page-header__title">{{ t('rooms.title') }}</h1>
        <p class="page-header__description">{{ t('rooms.subtitle') }}</p>
      </div>
      <div class="page-header__actions">
        <Button variant="outline" @click="showImportModal">
          <Upload class="w-4 h-4 mr-2" /> {{ t('rooms.importWorld') }}
        </Button>
        <Button @click="showCreateModal">
          <Plus class="w-4 h-4 mr-2" /> {{ t('rooms.createRoom') }}
        </Button>
      </div>
    </div>

    <!-- Loading State -->
    <div v-if="loading && rooms.length === 0" class="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-6">
      <div v-for="i in 6" :key="i" class="h-64 bg-card animate-pulse rounded-xl border border-border"></div>
    </div>

    <!-- Empty State -->
    <div v-else-if="rooms.length === 0" class="flex flex-col items-center justify-center py-24 bg-card/40 backdrop-blur-md rounded-xl border border-border border-dashed">
      <div class="w-16 h-16 bg-secondary rounded-full flex items-center justify-center mb-6">
        <Server class="w-8 h-8 text-muted-foreground" />
      </div>
      <h3 class="text-lg font-semibold mb-1">{{ t('rooms.noRooms') }}</h3>
      <p class="text-sm text-muted-foreground mb-6">{{ t('rooms.createFirst') }}</p>
      <Button @click="showCreateModal">{{ t('rooms.createRoom') }}</Button>
    </div>

    <!-- Rooms Grid -->
    <div v-else class="grid grid-cols-1 lg:grid-cols-2 xl:grid-cols-3 gap-6">
      <Card 
        v-for="room in rooms" 
        :key="room.id"
        class="group relative overflow-hidden bg-card/40 backdrop-blur-md hover:bg-card transition-all duration-300 border-border"
        :class="{
          'border-green-500/30': room.serverType === 'tshock',
          'border-purple-500/30': room.serverType === 'tmodloader',
          'border-primary/30': room.serverType === 'vanilla'
        }"
      >
        <!-- Card Header -->
        <CardHeader class="pb-3 relative z-10 flex flex-row items-start justify-between gap-3">
          <div class="min-w-0 flex-1">
            <CardTitle class="text-base font-bold tracking-tight truncate mb-2" :title="room.name">
              {{ room.name }}
            </CardTitle>
            <div class="flex items-center gap-2 flex-wrap">
              <Badge :variant="getTypeBadgeVariant(room.serverType)">{{ getServerTypeText(room.serverType) }}</Badge>
              <Badge variant="outline" class="font-mono text-[10px]">{{ room.port }}</Badge>
            </div>
          </div>
          <div class="shrink-0">
             <Badge :variant="getStatusBadgeVariant(room.status)" class="gap-1.5 rounded-sm capitalize">
               <span class="w-1.5 h-1.5 rounded-full" :class="getStatusDotClass(room.status)"></span>
               {{ getRoomStatusLabel(room.status) }}
             </Badge>
          </div>
        </CardHeader>

        <!-- Card Content -->
        <CardContent class="pb-4 relative z-10">
          <div class="grid grid-cols-2 gap-4 text-sm mb-4">
             <div class="flex flex-col">
               <span class="text-xs text-muted-foreground mb-1">{{ t('dashboard.players') }}</span>
               <span class="font-medium">{{ room.onlinePlayers || 0 }} <span class="text-muted-foreground text-xs font-normal">/ {{ room.maxPlayers || 8 }}</span></span>
             </div>
             <div class="flex flex-col">
               <span class="text-xs text-muted-foreground mb-1">{{ t('rooms.worldName') }}</span>
               <span class="font-medium truncate" :title="getWorldDisplayName(room.worldFile)">{{ getWorldDisplayName(room.worldFile) }}</span>
             </div>
          </div>
          
          <div class="text-xs text-muted-foreground">
             {{ t('common.time') }}: {{ new Date(room.createdAt).toLocaleDateString() }}
          </div>
        </CardContent>

        <!-- Card Footer / Actions -->
        <div class="px-6 py-4 bg-muted/30 border-t border-border relative z-10 flex items-center justify-between">
          <div class="flex items-center gap-2">
             <Button v-if="!isRoomActive(room.status)" size="sm" variant="default" class="h-8 bg-emerald-500 hover:bg-emerald-600 text-white" @click="handleStart(room)" :loading="actionLoadingId === room.id">
               <Play class="w-3.5 h-3.5 mr-1.5" /> {{ t('rooms.start') }}
             </Button>
             <template v-else>
               <Button size="sm" variant="destructive" class="h-8" @click="handleStop(room)" :loading="actionLoadingId === room.id">
                 <Power class="w-3.5 h-3.5 mr-1.5" /> {{ t('rooms.stop') }}
               </Button>
               <Button size="sm" variant="outline" class="h-8" @click="handleRestart(room)" :loading="actionLoadingId === room.id">
                 <RefreshCw class="w-3.5 h-3.5 mr-1.5" /> {{ t('rooms.restart') }}
               </Button>
             </template>
          </div>
          
          <div class="flex items-center gap-1">
             <Button size="icon" variant="ghost" class="h-8 w-8 text-primary" :title="t('rooms.console')" @click="$router.push({ path: `/rooms/${room.id}/logs`, query: { name: room.name } })">
               <Terminal class="w-4 h-4" />
             </Button>
             <Button size="icon" variant="ghost" class="h-8 w-8 text-muted-foreground" :title="t('rooms.settings')" @click="showEditModal(room)">
               <Settings class="w-4 h-4" />
             </Button>
             <Button size="icon" variant="ghost" class="h-8 w-8 text-destructive hover:text-destructive hover:bg-destructive/10" :title="t('rooms.delete')" @click="handleDelete(room)" :disabled="isRoomActive(room.status)">
               <Trash2 class="w-4 h-4" />
             </Button>
          </div>
        </div>
      </Card>
    </div>

    <!-- Create/Edit Modal -->
    <Dialog 
      v-model="createModalVisible" 
      :title="isEditMode ? t('rooms.editRoom') : t('rooms.createRoom')"
    >
      <div class="space-y-4">
        <div class="space-y-2">
          <label class="text-sm font-medium">{{ t('rooms.roomName') }}</label>
          <input 
            v-model="formData.name" 
            type="text" 
            class="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background file:border-0 file:bg-transparent file:text-sm file:font-medium placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 disabled:cursor-not-allowed disabled:opacity-50"
            :placeholder="t('rooms.roomName')"
          />
        </div>

        <div v-if="!isEditMode" class="space-y-2">
          <div class="text-sm font-medium">{{ t('rooms.serverType') }}</div>
          <div class="grid grid-cols-3 gap-2" role="group" :aria-label="t('rooms.serverType')">
            <button
              v-for="type in roomServerTypes"
              :key="type"
              type="button"
              class="min-w-0 px-2 py-2 text-sm border rounded-md transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50"
              :class="formData.serverType === type ? 'bg-primary text-primary-foreground border-primary' : 'bg-background enabled:hover:bg-muted'"
              :disabled="installedServers?.[type] !== true || savingRoom"
              :aria-pressed="formData.serverType === type"
              @click="selectCreateServerType(type)"
            >
              <span class="block break-words">{{ getServerTypeText(type) }}</span>
              <span v-if="installedServers" class="block break-words text-xs opacity-80">
                {{ installedServers[type] ? (installedServers.installedVersions?.[type] || t('rooms.serverVersionUnknown')) : t('rooms.serverNotInstalled') }}
              </span>
            </button>
          </div>
          <p v-if="serverStatusLoading" class="text-sm text-muted-foreground" role="status">
            {{ t('rooms.serverStatusLoading') }}
          </p>
          <div v-else-if="serverStatusError" class="flex flex-wrap items-center gap-2">
            <p class="text-sm text-destructive" role="alert">{{ t('rooms.serverStatusError') }}</p>
            <Button type="button" size="sm" variant="outline" @click="loadInstalledServers">
              {{ t('common.refresh') }}
            </Button>
          </div>
          <div v-else-if="installedServers && !canCreateRoom" class="space-y-2">
            <p class="text-sm text-muted-foreground">{{ t('rooms.noInstalledServers') }}</p>
            <Button type="button" size="sm" variant="outline" @click="goToServerInstall">
              {{ t('rooms.goToServerInstall') }}
            </Button>
          </div>
        </div>

        <div class="grid grid-cols-2 gap-4">
          <div class="space-y-2">
            <label class="text-sm font-medium">{{ t('common.port') }}</label>
            <input 
              v-model.number="formData.port" 
              type="number" 
              min="1024" max="65535"
              class="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2"
            />
          </div>
          <div class="space-y-2">
            <label class="text-sm font-medium">{{ t('rooms.maxPlayers') }}</label>
            <input 
              v-model.number="formData.maxPlayers" 
              type="number" 
              min="1" max="255"
              class="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2"
            />
          </div>
        </div>

        <div class="space-y-2">
          <label class="text-sm font-medium">{{ t('rooms.password') }} ({{ t('schedule.targetRoomOpt') }})</label>
          <input 
            v-model="formData.password" 
            type="password" 
            class="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2"
          />
        </div>

        <div class="border-t border-border pt-4 space-y-4">
          <div class="space-y-2">
            <label class="text-sm font-medium">{{ t('rooms.worldMode') }}</label>
            <div class="grid grid-cols-2 gap-2">
              <button
                type="button"
                class="px-3 py-2 text-sm border rounded-md transition-colors"
                :class="formData.worldMode === 'new' ? 'bg-primary text-primary-foreground border-primary' : 'bg-background hover:bg-muted'"
                :disabled="isEditMode"
                @click="formData.worldMode = 'new'"
              >
                {{ t('rooms.createNewWorld') }}
              </button>
              <button
                type="button"
                class="px-3 py-2 text-sm border rounded-md transition-colors"
                :class="formData.worldMode === 'existing' ? 'bg-primary text-primary-foreground border-primary' : 'bg-background hover:bg-muted'"
                :disabled="isEditMode"
                @click="formData.worldMode = 'existing'; loadAvailableWorlds()"
              >
                {{ t('rooms.useExistingWorld') }}
              </button>
            </div>
          </div>

          <div v-if="formData.worldMode === 'new'" class="space-y-2">
            <label class="text-sm font-medium">{{ t('rooms.worldName') }}</label>
            <input
              v-model="formData.worldName"
              type="text"
              :disabled="isEditMode"
              :placeholder="t('rooms.worldNamePlaceholder')"
              class="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-60"
            />
          </div>

          <div v-else class="space-y-2">
            <div class="flex items-center justify-between gap-3">
              <label class="text-sm font-medium">{{ t('rooms.existingWorld') }}</label>
              <div v-if="!isEditMode" class="flex items-center gap-2">
                <Button variant="ghost" size="sm" @click="loadAvailableWorlds">
                  <RefreshCw class="w-3.5 h-3.5 mr-1" /> {{ t('common.refresh') }}
                </Button>
                <Button v-if="formData.serverType !== 'tmodloader'" variant="outline" size="sm" @click="showWorldCreateModal">
                  <Plus class="w-3.5 h-3.5 mr-1" /> {{ t('rooms.createSharedWorld') }}
                </Button>
              </div>
            </div>
            <select
              v-model="formData.worldFile"
              :disabled="isEditMode"
              class="flex h-10 w-full items-center justify-between rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background focus:outline-none focus:ring-2 focus:ring-ring disabled:opacity-60"
            >
              <option value="">{{ t('rooms.selectExistingWorld') }}</option>
              <option v-for="world in availableWorlds" :key="world.name" :value="world.name">
                {{ world.name }} · {{ world.source }}
              </option>
            </select>
          </div>

          <div class="grid grid-cols-2 gap-4">
            <div class="space-y-2">
              <label class="text-sm font-medium">{{ t('rooms.worldSize') }}</label>
              <select
                v-model="formData.worldSize"
                :disabled="isEditMode"
                class="flex h-10 w-full items-center justify-between rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background focus:outline-none focus:ring-2 focus:ring-ring disabled:opacity-60"
              >
                <option value="small">{{ t('rooms.small') }}</option>
                <option value="medium">{{ t('rooms.medium') }}</option>
                <option value="large">{{ t('rooms.large') }}</option>
              </select>
            </div>
            <div class="space-y-2">
              <label class="text-sm font-medium">{{ t('rooms.difficulty') }}</label>
              <select
                v-model="formData.difficulty"
                :disabled="isEditMode"
                class="flex h-10 w-full items-center justify-between rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background focus:outline-none focus:ring-2 focus:ring-ring disabled:opacity-60"
              >
                <option value="journey">{{ t('rooms.difficultyJourney') }}</option>
                <option value="normal">{{ t('rooms.difficultyNormal') }}</option>
                <option value="expert">{{ t('rooms.difficultyExpert') }}</option>
                <option value="master">{{ t('rooms.difficultyMaster') }}</option>
              </select>
            </div>
          </div>

          <div class="grid grid-cols-2 gap-4">
            <div class="space-y-2">
              <label class="text-sm font-medium">{{ t('rooms.evilType') }}</label>
              <select
                v-model="formData.evilType"
                :disabled="isEditMode"
                class="flex h-10 w-full items-center justify-between rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background focus:outline-none focus:ring-2 focus:ring-ring disabled:opacity-60"
              >
                <option value="corruption">{{ t('rooms.corruption') }}</option>
                <option value="crimson">{{ t('rooms.crimson') }}</option>
              </select>
            </div>
            <div class="space-y-2">
              <label class="text-sm font-medium">{{ t('rooms.seed') }}</label>
              <input
                v-model="formData.seed"
                type="text"
                :disabled="isEditMode"
                :placeholder="t('rooms.seedPlaceholder')"
                class="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-60"
              />
            </div>
          </div>

          <div v-if="formData.serverType === 'tmodloader'" class="space-y-2">
            <label class="text-sm font-medium">{{ t('rooms.modProfile') }}</label>
            <select
              v-model="formData.modProfile"
              :disabled="isEditMode"
              class="flex h-10 w-full items-center justify-between rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background focus:outline-none focus:ring-2 focus:ring-ring disabled:opacity-60"
            >
              <option value="">{{ t('rooms.vanillaMods') }}</option>
              <option v-for="profile in modProfiles" :key="profile.id" :value="String(profile.id)">
                {{ profile.name }}
              </option>
            </select>
            <p class="text-xs text-muted-foreground">{{ t('rooms.modProfileHint') }}</p>
          </div>
        </div>
      </div>
      <template #footer>
        <Button variant="outline" @click="createModalVisible = false">{{ t('common.cancel') }}</Button>
        <Button @click="handleSave" :loading="savingRoom" :disabled="!isEditMode && !canCreateRoom">
          {{ isEditMode ? t('common.save') : t('rooms.createRoom') }}
        </Button>
      </template>
    </Dialog>

    <Dialog v-model="worldCreateModalVisible" :title="t('rooms.createSharedWorld')">
      <div class="space-y-4">
        <div class="space-y-2">
          <label class="text-sm font-medium">{{ t('rooms.worldName') }}</label>
          <input v-model="worldCreateForm.name" type="text" :placeholder="t('rooms.worldNamePlaceholder')" class="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm" />
        </div>
        <div class="space-y-2">
          <label class="text-sm font-medium">{{ t('rooms.worldFilename') }}</label>
          <input v-model="worldCreateForm.filename" type="text" placeholder="shared-world.wld" class="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm" />
        </div>
        <div class="grid grid-cols-2 gap-4">
          <div class="space-y-2">
            <label class="text-sm font-medium">{{ t('rooms.worldSize') }}</label>
            <select v-model.number="worldCreateForm.size" class="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm">
              <option :value="1">{{ t('rooms.small') }}</option>
              <option :value="2">{{ t('rooms.medium') }}</option>
              <option :value="3">{{ t('rooms.large') }}</option>
            </select>
          </div>
          <div class="space-y-2">
            <label class="text-sm font-medium">{{ t('rooms.seed') }}</label>
            <input v-model="worldCreateForm.seed" type="text" :placeholder="t('rooms.seedPlaceholder')" class="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm" />
          </div>
        </div>
      </div>
      <template #footer>
        <Button variant="outline" @click="worldCreateModalVisible = false">{{ t('common.cancel') }}</Button>
        <Button @click="handleCreateSharedWorld" :loading="creatingWorld">{{ t('rooms.createSharedWorld') }}</Button>
      </template>
    </Dialog>

    <!-- Import Modal -->
    <Dialog 
      v-model="importModalVisible" 
      :title="t('rooms.importWorld')"
    >
      <div class="space-y-4">
        <p class="text-sm text-muted-foreground">{{ t('rooms.importDesc') }}</p>
        <div class="border-2 border-dashed border-border rounded-xl p-8 text-center bg-card hover:bg-muted/50 transition-colors">
           <input type="file" ref="fileInput" accept=".wld,.twld" class="hidden" @change="handleImportFileChange" />
          <div class="flex flex-col items-center gap-2 cursor-pointer" @click="$refs.fileInput.click()">
            <Upload class="w-8 h-8 text-muted-foreground" />
            <span class="text-sm font-medium">{{ selectedImportFileName || t('rooms.selectWld') }}</span>
          </div>
        </div>
      </div>
      <template #footer>
        <Button variant="outline" @click="importModalVisible = false">{{ t('common.cancel') }}</Button>
        <Button @click="handleImportWorld" :loading="importingWorld" :disabled="!selectedImportFile">{{ t('common.upload') }}</Button>
      </template>
    </Dialog>
  </div>
</template>

<script setup lang="ts">
import { message } from '@/components/ui/toast'
import { confirmDialog } from '@/components/ui/confirm'
import { computed, ref, onMounted, onUnmounted, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { 
  Server, Plus, Upload, Play, Power, RefreshCw, Terminal, Settings, Trash2 
} from 'lucide-vue-next'
import { getRooms, createRoom, updateRoom, deleteRoom, startRoom, stopRoom, restartRoom, getAvailableWorlds } from '@/api/room'
import { createWorld, importWorld } from '@/api/world'
import { getModProfiles } from '@/api/modConfig'
import { checkGameInstalled, type InstalledGameStatus, type RoomServerType } from '@/api/system'

import Card from '@/components/ui/card/Card.vue'
import CardHeader from '@/components/ui/card/CardHeader.vue'
import CardTitle from '@/components/ui/card/CardTitle.vue'
import CardContent from '@/components/ui/card/CardContent.vue'
import Button from '@/components/ui/button/Button.vue'
import Badge from '@/components/ui/badge/Badge.vue'
import Dialog from '@/components/ui/dialog/Dialog.vue'

const router = useRouter()
const { t } = useI18n()
const rooms = ref<any[]>([])
const loading = ref(false)
const actionLoadingId = ref<number | null>(null)
let refreshInterval: any = null
let roomListRequestInFlight = false

// Modals
const createModalVisible = ref(false)
const importModalVisible = ref(false)
const isEditMode = ref(false)
const savingRoom = ref(false)
const roomServerTypes = ['vanilla', 'tmodloader', 'tshock'] as const
const installedServers = ref<InstalledGameStatus | null>(null)
const serverStatusLoading = ref(false)
const serverStatusError = ref(false)
let serverStatusRequest = 0
const importingWorld = ref(false)
const worldCreateModalVisible = ref(false)
const creatingWorld = ref(false)
const availableWorlds = ref<Array<{ name: string; source: string }>>([])
const modProfiles = ref<Array<{ id: number; name: string }>>([])

const fileInput = ref<any>(null)
const selectedImportFile = ref<File | null>(null)
const selectedImportFileName = ref('')

const formData = ref({
  id: undefined as number | undefined,
  name: '',
  port: 7777,
  maxPlayers: 8,
  password: '',
  serverType: '' as RoomServerType | '',
  worldMode: 'new' as 'new' | 'existing',
  worldName: '',
  worldFile: '',
  worldSize: 'medium',
  difficulty: 'normal',
  evilType: 'corruption',
  seed: '',
  modProfile: ''
})
const canCreateRoom = computed(() => {
  const type = formData.value.serverType
  return !!type && installedServers.value?.[type] === true
})

const worldCreateForm = ref({
  name: '',
  filename: '',
  size: 2,
  seed: ''
})

const getWorldDisplayName = (worldFile?: string) => {
  if (!worldFile) return t('rooms.newWorld')
  return worldFile.replace(/\.(twld|wld)$/i, '')
}

const loadAvailableWorlds = async () => {
  const type = formData.value.serverType
  if (!type) return
  try {
    const res = await getAvailableWorlds(type)
    if (res.success && formData.value.serverType === type) {
      availableWorlds.value = Array.isArray(res.data) ? res.data : []
    }
  } catch (error: any) {
    if (formData.value.serverType === type) {
      message.error(error.message || t('common.error'))
    }
  }
}

const loadModProfiles = async () => {
  if (formData.value.serverType !== 'tmodloader') return
  try {
    const res = await getModProfiles()
    if (res.success) {
      modProfiles.value = Array.isArray(res.data) ? res.data : []
    }
  } catch (error: any) {
    message.error(error.message || t('common.error'))
  }
}

const loadData = async (options: { silent?: boolean } = {}) => {
  if (roomListRequestInFlight) {
    return
  }

  const { silent = false } = options
  roomListRequestInFlight = true
  if (!silent) {
    loading.value = true
  }

  try {
    const res = await getRooms()
    if (res.success && res.data) {
      rooms.value = res.data
    }
  } catch (error) {
    console.error('加载房间失败', error)
  } finally {
    roomListRequestInFlight = false
    if (!silent) {
      loading.value = false
    }
  }
}

const selectCreateServerType = (type: RoomServerType) => {
  if (installedServers.value?.[type] !== true || formData.value.serverType === type) return
  formData.value.worldFile = ''
  formData.value.modProfile = ''
  availableWorlds.value = []
  formData.value.serverType = type
}

const loadInstalledServers = async () => {
  const request = ++serverStatusRequest
  const isCurrent = () => request === serverStatusRequest && createModalVisible.value && !isEditMode.value
  serverStatusLoading.value = true
  serverStatusError.value = false
  installedServers.value = null

  try {
    const res = await checkGameInstalled()
    if (!isCurrent()) return
    if (!res?.success || !res.data || !roomServerTypes.every(type => typeof res.data[type] === 'boolean')) {
      serverStatusError.value = true
      return
    }
    installedServers.value = res.data
    const preferredType = roomServerTypes.find(type => res.data[type])
    if (preferredType) selectCreateServerType(preferredType)
  } catch {
    if (isCurrent()) serverStatusError.value = true
  } finally {
    if (isCurrent()) serverStatusLoading.value = false
  }
}

const goToServerInstall = () => {
  createModalVisible.value = false
  void router.push({ name: 'Install' })
}

const showCreateModal = () => {
  isEditMode.value = false
  formData.value = {
    id: undefined,
    name: '',
    port: 7777,
    maxPlayers: 8,
    password: '',
    serverType: '',
    worldMode: 'new',
    worldName: '',
    worldFile: '',
    worldSize: 'medium',
    difficulty: 'normal',
    evilType: 'corruption',
    seed: '',
    modProfile: ''
  }
  availableWorlds.value = []
  createModalVisible.value = true
  void loadInstalledServers()
}

const showEditModal = (room: any) => {
  isEditMode.value = true
  formData.value = {
    id: room.id,
    name: room.name,
    port: room.port,
    maxPlayers: room.maxPlayers,
    password: room.password || '',
    serverType: room.serverType,
    worldMode: 'existing',
    worldName: getWorldDisplayName(room.worldFile),
    worldFile: room.worldFile || '',
    worldSize: room.worldSize || 'medium',
    difficulty: room.difficulty || 'normal',
    evilType: room.evilType || 'corruption',
    seed: room.seed || '',
    modProfile: room.modProfile || ''
  }
  void loadAvailableWorlds()
  void loadModProfiles()
  createModalVisible.value = true
}

const handleSave = async () => {
  if (savingRoom.value || (!isEditMode.value && !canCreateRoom.value)) return
  if (!formData.value.name) {
    message.warning(t('rooms.roomName'))
    return
  }

  const worldFile = formData.value.worldMode === 'existing'
    ? formData.value.worldFile.trim()
    : formData.value.worldName.trim()
  if (!worldFile) {
    message.warning(t('rooms.worldNameRequired'))
    return
  }

  savingRoom.value = true
  try {
    const payload = {
      id: formData.value.id,
      name: formData.value.name,
      port: formData.value.port,
      maxPlayers: formData.value.maxPlayers,
      password: formData.value.password,
      serverType: formData.value.serverType,
      worldFile,
      worldSize: formData.value.worldSize,
      difficulty: formData.value.difficulty,
      evilType: formData.value.evilType,
      seed: formData.value.seed,
      modProfile: formData.value.modProfile
    }
    if (isEditMode.value) {
      await updateRoom(formData.value.id!, payload)
      message.success(t('common.success'))
    } else {
      await createRoom(payload)
      message.success(t('common.success'))
    }
    createModalVisible.value = false
    loadData()
  } catch (error: any) {
    message.error(error.message || t('common.error'))
  } finally {
    savingRoom.value = false
  }
}

const showWorldCreateModal = () => {
  worldCreateForm.value = {
    name: '',
    filename: '',
    size: 2,
    seed: ''
  }
  worldCreateModalVisible.value = true
}

const handleCreateSharedWorld = async () => {
  if (!worldCreateForm.value.name.trim() || !worldCreateForm.value.filename.trim()) {
    message.warning(t('rooms.worldCreateRequired'))
    return
  }
  creatingWorld.value = true
  try {
    const res = await createWorld({
      name: worldCreateForm.value.name.trim(),
      filename: worldCreateForm.value.filename.trim(),
      size: worldCreateForm.value.size,
      seed: worldCreateForm.value.seed.trim() || undefined
    })
    if (res.success) {
      message.success(t('rooms.worldCreateStarted'))
      formData.value.worldMode = 'existing'
      formData.value.worldFile = worldCreateForm.value.filename.endsWith('.wld')
        ? worldCreateForm.value.filename
        : `${worldCreateForm.value.filename}.wld`
      worldCreateModalVisible.value = false
      await loadAvailableWorlds()
    }
  } catch (error: any) {
    message.error(error.message || t('common.error'))
  } finally {
    creatingWorld.value = false
  }
}

const handleDelete = async (room: any) => {
  const confirmed = await confirmDialog({
    title: t('rooms.delete'),
    description: t('rooms.deleteConfirm'),
    variant: 'destructive',
  })
  if (!confirmed) return
  try {
    await deleteRoom(room.id)
    message.success(t('common.success'))
    loadData()
  } catch (error: any) {
    message.error(error.message || t('common.error'))
  }
}

const handleStart = async (room: any) => {
  actionLoadingId.value = room.id
  try {
    await startRoom(room.id)
    message.success(t('common.success'))
    loadData()
  } catch (error: any) {
    message.error(error.message || t('common.error'))
  } finally {
    actionLoadingId.value = null
  }
}

const handleStop = async (room: any) => {
  actionLoadingId.value = room.id
  try {
    await stopRoom(room.id)
    message.success(t('common.success'))
    loadData()
  } catch (error: any) {
    message.error(error.message || t('common.error'))
  } finally {
    actionLoadingId.value = null
  }
}

const handleRestart = async (room: any) => {
  actionLoadingId.value = room.id
  try {
    await restartRoom(room.id)
    message.success(t('common.success'))
    loadData()
  } catch (error: any) {
    message.error(error.message || t('common.error'))
  } finally {
    actionLoadingId.value = null
  }
}

const showImportModal = () => {
  selectedImportFile.value = null
  selectedImportFileName.value = ''
  if (fileInput.value) fileInput.value.value = ''
  importModalVisible.value = true
}

const handleImportFileChange = (e: any) => {
  const file = e.target.files?.[0]
  if (file) {
    selectedImportFile.value = file
    selectedImportFileName.value = file.name
  }
}

const handleImportWorld = async () => {
  if (!selectedImportFile.value) return
  importingWorld.value = true
  try {
    const fd = new FormData()
    fd.append('file', selectedImportFile.value)
    await importWorld(fd as any)
    message.success(t('common.success'))
    importModalVisible.value = false
    loadData()
  } catch (error: any) {
    message.error(error.message || t('common.error'))
  } finally {
    importingWorld.value = false
  }
}

const getServerTypeText = (type: string) => {
  const map: Record<string, string> = {
    'vanilla': t('dashboard.vanilla'),
    'tmodloader': t('dashboard.tmodloader'),
    'tshock': t('dashboard.tshock')
  }
  return map[type] || type
}

const getTypeBadgeVariant = (type: string) => {
  if (type === 'tmodloader') return 'secondary'
  if (type === 'tshock') return 'default'
  return 'outline'
}

const isRoomActive = (status: string) => status === 'running' || status === 'preparing'

const getRoomStatusLabel = (status: string) => {
  if (status === 'preparing') return t('rooms.preparing')
  if (status === 'running') return t('rooms.online')
  return t('rooms.offline')
}

const getStatusBadgeVariant = (status: string) => {
  if (status === 'running') return 'success'
  if (status === 'preparing') return 'warning'
  return 'secondary'
}

const getStatusDotClass = (status: string) => {
  if (status === 'running') return 'bg-green-500'
  if (status === 'preparing') return 'bg-yellow-500 animate-pulse'
  return 'bg-muted-foreground'
}

watch(() => formData.value.serverType, () => {
  void loadAvailableWorlds()
  void loadModProfiles()
})

const startRoomListRefreshTimer = () => {
  if (refreshInterval) {
    return
  }

  refreshInterval = setInterval(() => {
    if (document.hidden) {
      return
    }

    void loadData({ silent: true })
  }, 5000)
}

const stopRoomListRefreshTimer = () => {
  if (refreshInterval) {
    clearInterval(refreshInterval)
    refreshInterval = null
  }
}

onMounted(() => {
  void loadData()
  startRoomListRefreshTimer()
})

onUnmounted(() => {
  ++serverStatusRequest
  stopRoomListRefreshTimer()
})
</script>
