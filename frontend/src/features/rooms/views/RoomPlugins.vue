<template>
  <div class="page-view">
    <!-- Header -->
    <div class="page-header">
      <div class="flex min-w-0 items-center gap-3">
        <button 
          @click="handleBack"
          class="inline-flex h-10 w-10 items-center justify-center rounded-md border border-border bg-background text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
        >
          <ArrowLeft class="w-5 h-5" />
        </button>
        <div>
          <h1 class="page-header__title">{{ t('roomPlugins.title') }}</h1>
          <p class="page-header__description flex items-center gap-2">
            <span class="w-2 h-2 rounded-full bg-green-500"></span>
            {{ t('roomPlugins.roomLabel', { id: roomId }) }}
          </p>
        </div>
      </div>
      <div class="page-header__actions">
        <button 
          @click="loadPlugins"
          class="inline-flex h-10 items-center rounded-md border border-input bg-background px-4 text-sm font-medium text-foreground transition-colors hover:bg-accent"
        >
          <RefreshCw class="w-4 h-4 mr-2" :class="{ 'animate-spin': loading }" />
          {{ t('roomPlugins.refreshList') }}
        </button>
      </div>
    </div>

    <!-- Warning Alert -->
    <div class="rounded-lg border border-amber-500/20 bg-amber-500/10 p-4 flex gap-3">
      <div class="flex h-10 w-10 shrink-0 items-center justify-center rounded-md bg-amber-500/10 text-amber-600 dark:text-amber-400">
        <AlertTriangle class="w-5 h-5" />
      </div>
      <div class="flex-1">
        <h3 class="mb-1 text-sm font-semibold text-amber-700 dark:text-amber-300">{{ t('roomPlugins.safetyWarning') }}</h3>
        <p class="text-sm leading-relaxed text-amber-700/90 dark:text-amber-300/90">
          {{ t('roomPlugins.safetyWarningDesc') }}
        </p>
      </div>
    </div>

    <!-- Custom Tabs -->
    <div class="mb-6 flex w-fit rounded-md border border-border bg-muted/50 p-1">
      <button
        v-for="tab in ['installed', 'store']"
        :key="tab"
        @click="activeTab = tab"
        class="rounded px-4 py-1.5 text-sm font-medium transition-colors"
        :class="activeTab === tab ? 'bg-background text-foreground shadow-sm' : 'text-muted-foreground hover:text-foreground'"
      >
        {{ tab === 'installed' ? t('roomPlugins.installedPlugins') : t('roomPlugins.pluginStore') }}
      </button>
    </div>

    <!-- Tab Content -->
    <div v-if="activeTab === 'installed'" class="space-y-6">
      <!-- Upload Section -->
      <div class="rounded-lg border border-border bg-card/40 p-6 shadow-sm">
        <h3 class="mb-4 flex items-center gap-2 text-base font-semibold text-foreground">
          <UploadCloud class="h-5 w-5" /> {{ t('roomPlugins.uploadPlugin') }}
        </h3>
        <div 
          class="border-2 border-dashed border-border rounded-lg p-12 text-center hover:bg-muted/50 transition-colors cursor-pointer relative"
          @click="triggerFileInput"
          @dragover.prevent="isDragging = true"
          @dragleave.prevent="isDragging = false"
          @drop.prevent="handleDrop"
          :class="{ 'bg-muted': isDragging }"
        >
          <input 
            type="file" 
            ref="fileInputRef" 
            class="hidden" 
            accept=".dll" 
            @change="handleFileSelect" 
          />
          <Upload class="h-10 w-10 text-muted-foreground mx-auto mb-4" />
          <p class="text-base font-medium mb-1 text-zinc-700 dark:text-zinc-300">{{ t('roomPlugins.dragOrClick') }}</p>
          <p class="text-sm text-muted-foreground">{{ t('roomPlugins.dllFormat') }}</p>
        </div>
      </div>

      <!-- Plugins List -->
      <div class="overflow-hidden rounded-lg border border-border bg-card/40 shadow-sm">
        <div class="flex items-center justify-between border-b border-border p-6">
          <h3 class="text-base font-semibold text-foreground">{{ t('roomPlugins.installedPlugins') }}</h3>
          <span class="rounded-full bg-muted px-3 py-1 text-xs font-medium text-muted-foreground">
            {{ t('roomPlugins.pluginCount', { n: plugins.length }) }}
          </span>
        </div>
        
        <div class="w-full overflow-auto">
          <table class="w-full text-sm text-left">
            <thead class="bg-muted/30 border-b border-border">
              <tr>
                <th class="h-12 px-6 font-medium text-muted-foreground">{{ t('roomPlugins.pluginName') }}</th>
                <th class="h-12 px-6 font-medium text-muted-foreground">{{ t('roomPlugins.fileSize') }}</th>
                <th class="h-12 px-6 font-medium text-muted-foreground">{{ t('roomPlugins.uploadTime') }}</th>
                <th class="h-12 px-6 font-medium text-muted-foreground text-right w-[150px]">{{ t('roomPlugins.actions') }}</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-border">
              <tr v-for="record in plugins" :key="record.name" class="hover:bg-muted/20 transition-colors">
                <td class="p-6 font-medium">{{ record.name }}</td>
                <td class="p-6 text-muted-foreground">{{ record.size }}</td>
                <td class="p-6 text-muted-foreground">{{ record.uploadTime }}</td>
                <td class="p-6 text-right">
                  <Button
                    variant="outline"
                    size="sm"
                    class="text-red-500 hover:text-red-600 hover:bg-red-50 dark:hover:bg-red-900/20 border-red-500/20"
                    @click="handleDelete(record)"
                  >
                    <Trash2 class="h-4 w-4 mr-1" /> {{ t('roomPlugins.delete') }}
                  </Button>
                </td>
              </tr>
              <tr v-if="!plugins.length && !loading">
                <td colspan="4" class="p-12 text-center text-muted-foreground">{{ t('roomPlugins.noPluginData') }}</td>
              </tr>
              <tr v-if="loading">
                <td colspan="4" class="p-12 text-center">
                  <Loader2 class="h-6 w-6 animate-spin text-primary mx-auto" />
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </div>

    <!-- Store Tab -->
    <div v-if="activeTab === 'store'" class="space-y-6">
      <!-- Search Toolbar -->
      <div class="flex flex-col items-center justify-between gap-4 rounded-lg border border-border bg-card/40 p-4 shadow-sm md:flex-row">
        <div class="relative w-full md:w-96">
          <input 
            v-model="searchKeyword"
            :placeholder="t('roomPlugins.searchPlaceholder')"
            class="h-10 w-full rounded-md border border-input bg-background pl-10 pr-4 py-2 text-sm text-foreground focus:outline-none focus:ring-2 focus:ring-ring/30 md:w-96"
            @input="filterStorePlugins"
          />
          <Search class="absolute left-4 top-3.5 h-5 w-5 text-muted-foreground" />
        </div>
        
        <div class="flex items-center gap-3">
          <div v-if="storeCacheInfo.fromCache" class="flex items-center gap-2 px-3 py-1.5 bg-primary/10 rounded-lg border border-primary/20">
            <span class="w-2 h-2 rounded-full bg-primary"></span>
            <span class="text-xs font-medium text-primary">缓存 ({{ formatCacheTime(storeCacheInfo.cacheTime) }})</span>
          </div>
          
          <button 
            @click="loadPluginStore(false)" 
            class="inline-flex h-10 w-10 items-center justify-center rounded-md border border-input bg-background text-muted-foreground transition-colors hover:bg-accent"
            :disabled="storeLoading"
          >
            <RefreshCw class="w-5 h-5" :class="{ 'animate-spin': storeLoading }" />
          </button>
          
          <button 
            @click="loadPluginStore(true)" 
            class="inline-flex h-10 items-center rounded-md border border-input bg-foreground px-4 text-sm font-medium text-background transition-colors hover:opacity-90"
            :disabled="storeLoading"
          >
            强制刷新
          </button>
        </div>
      </div>

      <!-- Store Grid -->
      <div class="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-6">
        <div v-if="storeLoading" class="col-span-full flex justify-center py-20">
          <Loader2 class="h-8 w-8 animate-spin mx-auto text-primary" />
        </div>
        
        <div v-else-if="filteredStorePlugins.length === 0" class="col-span-full py-20 text-center text-zinc-500">
          <Inbox class="w-12 h-12 mb-4 mx-auto text-zinc-300" />
          <p>{{ t('roomPlugins.noAvailablePlugins') }}</p>
        </div>

        <div 
          v-else
          v-for="item in filteredStorePlugins" 
          :key="item.Name"
          class="flex flex-col rounded-lg border border-border bg-card/40 p-6 shadow-sm transition-colors hover:border-primary/40"
        >
          <div class="flex justify-between items-start mb-4">
            <h3 class="font-bold text-lg text-zinc-900 dark:text-white truncate pr-4">{{ item.Name }}</h3>
            <Badge v-if="isPluginInstalled(item.Name)" variant="outline" class="bg-green-500/10 text-green-500 border-green-500/20 shrink-0">{{ t('roomPlugins.installed') }}</Badge>
          </div>
          
          <p class="text-sm text-zinc-500 dark:text-zinc-400 mb-6 line-clamp-2 flex-1 h-10">
            {{ item.Description['zh-CN'] || item.Description['en-US'] || t('roomPlugins.noDescription') }}
          </p>
          
          <div class="flex flex-wrap gap-2 mb-6 text-xs text-zinc-500">
            <span class="inline-flex items-center gap-1.5 px-2 py-1 rounded-md bg-zinc-100 dark:bg-zinc-800">
              <UserRound class="w-3 h-3" />
              {{ item.Author }}
            </span>
            <span class="px-2 py-1 rounded-md bg-zinc-100 dark:bg-zinc-800">v{{ item.Version }}</span>
          </div>
          
          <div class="flex gap-3 mt-auto pt-4 border-t border-white/10">
            <button 
              @click="openPluginGitHub(item)"
              class="flex-1 rounded-md border border-input bg-background py-2 text-sm font-medium text-foreground transition-colors hover:bg-accent flex items-center justify-center gap-2"
            >
              <Github class="w-4 h-4" /> {{ t('roomPlugins.source') }}
            </button>
            <button 
              class="flex-1 rounded-md border border-primary/30 bg-primary py-2 text-sm font-semibold text-primary-foreground transition-colors hover:bg-primary/90 disabled:cursor-not-allowed disabled:opacity-50 flex items-center justify-center"
              :disabled="isPluginInstalled(item.Name) || installingPlugins[item.AssemblyName]"
              @click="handleInstallFromStore(item)"
            >
              <Loader2 v-if="installingPlugins[item.AssemblyName]" class="w-4 h-4 animate-spin mr-2" />
              <span>{{ isPluginInstalled(item.Name) ? t('roomPlugins.installed') : t('roomPlugins.install') }}</span>
            </button>
          </div>
        </div>
      </div>
    </div>

    <!-- Download Progress Modal using Dialog -->
    <Dialog
      v-model="showProgressModal"
      :title="t('roomPlugins.installProgress')"
      :closeOnOutside="downloadProgress.status === 'completed' || downloadProgress.status === 'failed'"
      class="max-w-md"
    >
      <div class="py-4">
        <div class="flex items-center gap-4 mb-6">
          <div class="flex h-12 w-12 items-center justify-center rounded-md bg-primary/15 text-primary text-xl">
            <UploadCloud class="h-5 w-5" />
          </div>
          <div>
            <h4 class="font-bold text-lg text-zinc-900 dark:text-white">{{ downloadProgress.pluginName }}</h4>
            <div class="flex items-center gap-2 mt-1">
              <span class="w-2 h-2 rounded-full" 
                :class="{
                  'bg-primary animate-pulse': downloadProgress.status === 'downloading',
                  'bg-[#99CCCC] animate-pulse': downloadProgress.status === 'extracting',
                  'bg-green-500': downloadProgress.status === 'completed',
                  'bg-red-500': downloadProgress.status === 'failed'
                }"
              ></span>
              <span class="text-sm text-zinc-500">{{ getStatusText(downloadProgress.status) }}</span>
            </div>
          </div>
        </div>

        <div class="mb-2 flex justify-between text-xs font-medium text-zinc-500">
          <span>{{ downloadProgress.status === 'failed' ? t('roomPlugins.installFailed') : `${downloadProgress.progress}%` }}</span>
        </div>
        <div class="h-2 bg-zinc-100 dark:bg-zinc-800 rounded-full overflow-hidden mb-4">
          <div 
            class="h-full rounded-full transition-all duration-300"
            :class="{
              'bg-primary': downloadProgress.status !== 'failed' && downloadProgress.status !== 'completed',
              'bg-green-500': downloadProgress.status === 'completed',
              'bg-red-500': downloadProgress.status === 'failed'
            }"
            :style="{ width: `${downloadProgress.progress}%` }"
          ></div>
        </div>
        
        <p class="text-sm text-zinc-500 text-center mb-6">{{ downloadProgress.message }}</p>

        <div class="flex justify-center">
          <Button 
            v-if="downloadProgress.status === 'completed'"
            @click="handleProgressComplete"
            variant="default"
          >
            {{ t('roomPlugins.done') }}
          </Button>
          <Button 
            v-if="downloadProgress.status === 'failed'"
            @click="showProgressModal = false"
            variant="outline"
          >
            {{ t('roomPlugins.close') }}
          </Button>
        </div>
      </div>
    </Dialog>
  </div>
</template>

<script setup lang="ts">
import { message } from '@/components/ui/toast'
import { confirmDialog } from '@/components/ui/confirm'
import { ref, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter, useRoute } from 'vue-router'
import { ArrowLeft, RefreshCw, AlertTriangle, UploadCloud, Upload, Trash2, Search, Loader2, Inbox, Github, UserRound } from 'lucide-vue-next'

import Dialog from '@/components/ui/dialog/Dialog.vue'
import Button from '@/components/ui/button/Button.vue'
import Badge from '@/components/ui/badge/Badge.vue'



import {
  getRoomPlugins,
  uploadRoomPlugin,
  deleteRoomPlugin,
  getRoomPluginStore,
  installRoomPluginFromStore,
  getRoomPluginInstallProgress
} from '@/api/roomPlugin'

const { t } = useI18n()
const router = useRouter()
const route = useRoute()
const roomId = ref<number>(parseInt(route.params.id as string))
const plugins = ref<any[]>([])
const loading = ref<boolean>(false)
const activeTab = ref<string>('installed')
const storePlugins = ref<any[]>([])
const filteredStorePlugins = ref<any[]>([])
const storeLoading = ref<boolean>(false)
const installingPlugins = ref<Record<string, boolean>>({})
const searchKeyword = ref<string>('')
const storeCacheInfo = ref<any>({
  fromCache: false,
  cacheTime: null,
  stale: false
})
const showProgressModal = ref<boolean>(false)
const downloadProgress = ref<any>({
  id: '',
  pluginName: '',
  status: 'idle',
  progress: 0,
  message: '',
  startTime: null
})
let progressCheckInterval: any = null

const isDragging = ref(false)
const fileInputRef = ref<HTMLInputElement | null>(null)

const triggerFileInput = () => {
  if (fileInputRef.value) {
    fileInputRef.value.click()
  }
}

const handleBack = () => {
  router.push('/dashboard')
}

const formatCacheTime = (timeStr: string) => {
  if (!timeStr) return ''
  const date = new Date(timeStr)
  return `${date.getHours().toString().padStart(2, '0')}:${date.getMinutes().toString().padStart(2, '0')}`
}

const getStatusText = (status: string) => {
  const map: Record<string, string> = {
    idle: t('roomPlugins.statusIdle'),
    downloading: t('roomPlugins.statusDownloading'),
    installing: t('roomPlugins.statusInstalling'),
    extracting: t('roomPlugins.statusExtracting'),
    completed: t('roomPlugins.statusCompleted'),
    failed: t('roomPlugins.statusFailed')
  }
  return map[status] || status
}

const loadPlugins = async () => {
  loading.value = true
  try {
    const data = await getRoomPlugins(roomId.value)
    plugins.value = data.data || []
  } catch (error: any) {
    message.error(error.message || t('roomPlugins.loadFailed'))
  } finally {
    loading.value = false
  }
}

const handleFileSelect = async (e: Event) => {
  const target = e.target as HTMLInputElement
  if (target.files && target.files.length > 0) {
    const file = target.files[0]
    await handleFileUpload(file)
  }
  if (fileInputRef.value) {
    fileInputRef.value.value = ''
  }
}

const handleDrop = async (e: DragEvent) => {
  isDragging.value = false
  if (e.dataTransfer?.files && e.dataTransfer.files.length > 0) {
    const file = e.dataTransfer.files[0]
    await handleFileUpload(file)
  }
}

const handleFileUpload = async (file: File) => {
  const isDLL = file.name.toLowerCase().endsWith('.dll')
  if (!isDLL) {
    message.error(t('roomPlugins.dllOnly'))
    return
  }
  const isLt10M = file.size / 1024 / 1024 < 10
  if (!isLt10M) {
    message.error(t('roomPlugins.fileTooLarge'))
    return
  }

  try {
    const data = await uploadRoomPlugin(roomId.value, file)
    message.success(data.message || t('roomPlugins.uploadSuccess'))
    await loadPlugins()
  } catch (error: any) {
    message.error(error.message || t('roomPlugins.uploadFailed'))
  }
}

const handleDelete = async (record: any) => {
  if (await confirmDialog({ title: t('common.delete'), description: t('roomPlugins.confirmDelete', { name: record.name }), variant: 'destructive' })) {
    try {
      const data = await deleteRoomPlugin(roomId.value, record.name)
      message.success(data.message || t('roomPlugins.deleteSuccess'))
      await loadPlugins()
    } catch (error: any) {
      message.error(error.message || t('roomPlugins.deleteFailed'))
    }
  }
}

const loadPluginStore = async (forceRefresh = false) => {
  storeLoading.value = true
  try {
    const res = await getRoomPluginStore(forceRefresh)
    storePlugins.value = res.plugins || []
    storeCacheInfo.value = {
      fromCache: !!res.fromCache,
      cacheTime: res.cacheTime || null,
      stale: !!res.stale,
      warning: res.warning || ''
    }
    filterStorePlugins()
  } catch (error: any) {
    message.error(error.message || t('roomPlugins.loadStoreFailed'))
  } finally {
    storeLoading.value = false
  }
}

const filterStorePlugins = () => {
  if (!searchKeyword.value) {
    filteredStorePlugins.value = storePlugins.value
    return
  }
  
  const kw = searchKeyword.value.toLowerCase()
  filteredStorePlugins.value = storePlugins.value.filter(p => {
    const name = p.Name?.toLowerCase() || ''
    const author = p.Author?.toLowerCase() || ''
    const descZh = p.Description?.['zh-CN']?.toLowerCase() || ''
    const descEn = p.Description?.['en-US']?.toLowerCase() || ''
    
    return name.includes(kw) || author.includes(kw) || descZh.includes(kw) || descEn.includes(kw)
  })
}

const isPluginInstalled = (pluginName: string) => {
  if (!pluginName) return false
  const targetName = pluginName.replace(/\.dll$/i, '').toLowerCase()
  return plugins.value.some(p => {
    if (!p.name) return false
    const installedName = p.name.replace(/\.dll$/i, '').toLowerCase()
    return installedName === targetName || installedName.includes(targetName) || targetName.includes(installedName)
  })
}

const openPluginGitHub = (plugin: any) => {
  const source = String(plugin.GitHubURL || plugin.Repository || '').trim()
  if (source) {
    const url = /^https?:\/\//i.test(source)
      ? source
      : `https://github.com/${source.replace(/^github\.com\//i, '')}`
    window.open(url, '_blank', 'noopener,noreferrer')
  } else {
    message.info(t('roomPlugins.noGitHub'))
  }
}

const handleInstallFromStore = async (plugin: any) => {
  if (isPluginInstalled(plugin.Name)) {
    message.info(t('roomPlugins.alreadyInstalled'))
    return
  }
  
  const pluginId = String(plugin.AssemblyName || plugin.Name || '').trim()
  if (!pluginId) {
    message.error(t('roomPlugins.installFailedMsg', { name: plugin.Name || 'plugin' }))
    return
  }

  installingPlugins.value[pluginId] = true
  
  try {
    const res = await installRoomPluginFromStore(roomId.value, pluginId)
    const progressId = String(res.progressId || '').trim()
    if (progressId) {
      downloadProgress.value = {
        id: progressId,
        pluginName: plugin.Name,
        status: 'downloading',
        progress: 0,
        message: t('roomPlugins.startDownload'),
        startTime: new Date().toISOString()
      }
      showProgressModal.value = true
      startProgressCheck(progressId, pluginId)
    } else {
      throw new Error(t('roomPlugins.installFailedMsg', { name: plugin.Name }))
    }
  } catch (error: any) {
    message.error(error.message || t('roomPlugins.installFailedMsg', { name: plugin.Name }))
    installingPlugins.value[pluginId] = false
  }
}

const startProgressCheck = (progressId: string, pluginId: string) => {
  if (progressCheckInterval) {
    clearInterval(progressCheckInterval)
  }
  
  progressCheckInterval = setInterval(async () => {
    try {
      const res = await getRoomPluginInstallProgress(progressId)
      const { status, progress, message: msg } = res
      downloadProgress.value.status = status
      downloadProgress.value.progress = progress
      if (msg) downloadProgress.value.message = msg
      
      if (status === 'completed') {
        clearInterval(progressCheckInterval)
        progressCheckInterval = null
        handleInstallSuccess()
      } else if (status === 'failed') {
        clearInterval(progressCheckInterval)
        progressCheckInterval = null
        installingPlugins.value[pluginId] = false
      }
    } catch (error: any) {
      console.error('Failed to get progress:', error)
    }
  }, 1000)
}

const handleInstallSuccess = () => {
  downloadProgress.value.status = 'completed'
  downloadProgress.value.progress = 100
  downloadProgress.value.message = t('roomPlugins.installSuccess')
  installingPlugins.value = {}
  void loadPlugins()
}

const handleProgressComplete = () => {
  showProgressModal.value = false
}

onMounted(() => {
  loadPlugins()
  if (activeTab.value === 'store') {
    loadPluginStore(false)
  }
})

onUnmounted(() => {
  if (progressCheckInterval) {
    clearInterval(progressCheckInterval)
  }
})
</script>
