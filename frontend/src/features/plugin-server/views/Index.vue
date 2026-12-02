<template>
  <div class="page-view pb-8">
    <PageHeader :title="t('pluginServer.pluginHome')" :description="t('pluginServer.pluginHomeDesc')">
      <template #actions>
        <Button variant="default" :loading="controlLoading" @click="handlePrimaryAction">
          <RefreshCw v-if="pluginServer?.status === 'running'" class="w-4 h-4 mr-2" />
          <PlayCircle v-else class="w-4 h-4 mr-2" />
          {{ pluginServer?.status === 'running' ? t('pluginServer.restartPluginServer') : t('pluginServer.startPluginServer') }}
        </Button>
        <Button variant="destructive" :disabled="pluginServer?.status !== 'running'" :loading="controlLoading" @click="handleStop">
          <Power class="w-4 h-4 mr-2" />
          {{ t('pluginServer.stopBtn') }}
        </Button>
        <Button variant="outline" @click="openConfigPanel">
          <Settings class="w-4 h-4 mr-2" />
          {{ configActionLabel }}
        </Button>
      </template>
    </PageHeader>

    <!-- TShock 6.x Warning -->
    <div v-if="isTShock6" class="bg-amber-500/10 border border-amber-500/20 text-amber-600 dark:text-amber-400 p-4 rounded-lg flex gap-3">
      <AlertTriangle class="w-5 h-5 shrink-0" />
      <div>
        <h3 class="font-medium text-sm">{{ t('pluginServer.tshock6Warning') }}</h3>
        <p class="text-sm opacity-90 mt-1">{{ t('pluginServer.tshock6WarningDesc') }}</p>
      </div>
    </div>

    <!-- Setup Guide / Quick Actions Grid -->
    <div class="grid grid-cols-1 md:grid-cols-3 gap-4">
      <Card class="h-full cursor-pointer border-primary/20 bg-card/40 backdrop-blur-md transition-colors hover:border-primary/50" @click="openConfigPanel">
        <CardContent class="p-5">
          <div class="text-xs font-semibold uppercase text-muted-foreground mb-1">{{ t('pluginServer.viewServerBody') }}</div>
          <h2 class="text-lg font-bold flex items-center gap-2 mb-2">
            <Server class="w-5 h-5 text-primary" />
            {{ t('pluginServer.startAndWorld') }}
          </h2>
          <p class="text-xs text-muted-foreground mb-4">{{ t('pluginServer.serverBodyDesc') }}</p>
          <Button variant="secondary" size="sm" class="w-full">{{ t('pluginServer.modifyConfig') }}</Button>
        </CardContent>
      </Card>

      <Card class="h-full cursor-pointer border-border bg-card/40 backdrop-blur-md transition-colors hover:border-primary/50" @click="router.push('/plugin-server/config')">
        <CardContent class="p-5">
          <div class="text-xs font-semibold uppercase text-muted-foreground mb-1">{{ t('pluginServer.viewCoreLayer') }}</div>
          <h2 class="text-lg font-bold flex items-center gap-2 mb-2">
            <Settings2 class="w-5 h-5 text-primary" />
            {{ t('pluginServer.tshockCoreConfig') }}
          </h2>
          <p class="text-xs text-muted-foreground mb-4">{{ t('pluginServer.coreLayerDesc') }}</p>
          <Button variant="secondary" size="sm" class="w-full">{{ t('pluginServer.openCoreConfig') }}</Button>
        </CardContent>
      </Card>

      <Card class="h-full cursor-pointer border-primary/20 bg-card/40 backdrop-blur-md transition-colors hover:border-primary/50" @click="router.push('/plugin-config')">
        <CardContent class="p-5">
          <div class="text-xs font-semibold uppercase text-muted-foreground mb-1">{{ t('pluginServer.viewPluginBehavior') }}</div>
          <h2 class="text-lg font-bold flex items-center gap-2 mb-2">
            <FileCode class="w-5 h-5 text-primary" />
            {{ t('pluginServer.pluginConfigFiles') }}
          </h2>
          <p class="text-xs text-muted-foreground mb-4">{{ t('pluginServer.pluginBehaviorDesc') }}</p>
          <Button variant="secondary" size="sm" class="w-full">{{ t('pluginServer.enterPluginConfig') }}</Button>
        </CardContent>
      </Card>
    </div>

    <!-- Bootstrap Warning -->
    <div v-if="showSetupBanner" class="bg-primary/10 border border-primary/20 text-primary-foreground dark:text-primary p-4 rounded-lg flex gap-3">
      <Info class="w-5 h-5 shrink-0" />
      <div class="w-full">
        <h3 class="font-medium text-sm">{{ bootstrapHeadline }}</h3>
        <p class="text-sm opacity-90 mt-1 mb-3">{{ bootstrapHint }}</p>
        <Button variant="default" size="sm" @click="handleBootstrapAction">{{ bootstrapActionLabel }}</Button>
      </div>
    </div>

    <!-- Dashboard Widget -->
    <Dashboard 
      :plugin-server="pluginServer" 
      :loading="statusLoading"
      :control-loading="controlLoading"
      :server-ip="serverIp"
      :tshock-version="tshockVersion"
      :log-size="logSize"
      @refresh="loadPluginServer"
      @start="startServer"
      @stop="stopServer"
      @restart="restartServer"
      @view-logs="router.push('/plugin-server/console')"
      @config="openConfigPanel"
    />

    <!-- Plugins Widget -->
    <PluginList 
      :plugins="plugins"
      :loading="pluginsLoading"
      @refresh="loadPlugins"
      @upload="uploadModalVisible = true"
      @toggle="handleToggle"
      @delete="confirmDeletePlugin"
    />

    <!-- Modals -->
    <PluginConfigModal
      v-model:open="configModalVisible"
      :pluginServer="pluginServer"
      @success="handleConfigSuccess"
    />

    <PluginUploadModal
      v-model:open="uploadModalVisible"
      @success="handleUploadSuccess"
    />

    <PluginLogModal
      v-model:open="logModalVisible"
      :pluginServer="pluginServer"
    />
  </div>
</template>

<script setup lang="ts">
import { message } from '@/components/ui/toast'
import { confirmDialog } from '@/components/ui/confirm'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { 
  PlayCircle, 
  Power, 
  RefreshCw, 
  Settings, 
  AlertTriangle, 
  Server, 
  Settings2, 
  FileCode, 
  Info 
} from 'lucide-vue-next'

import {
  deletePlugin,
  getGlobalPlugins,
  getPluginServer,
  getPluginServerBootstrapStatus,
  startPluginServer,
  stopPluginServer,
  restartPluginServer,
  togglePlugin,

  type Plugin,
  type PluginServer as PluginServerType
} from '@/api/pluginServer'

import Button from '@/components/ui/button/Button.vue'
import Card from '@/components/ui/card/Card.vue'
import CardContent from '@/components/ui/card/CardContent.vue'
import PageHeader from '@/components/ui/page-header/PageHeader.vue'

import Dashboard from '@/features/plugin-server/components/Dashboard.vue'
import PluginList from '@/features/plugin-server/components/PluginList.vue'
import PluginConfigModal from '@/features/plugin-server/components/PluginConfigModal.vue'
import PluginUploadModal from '@/features/plugin-server/components/PluginUploadModal.vue'
import PluginLogModal from '@/features/plugin-server/components/PluginLogModal.vue'

const router = useRouter()
const { t } = useI18n()

// UI State
const configModalVisible = ref(false)
const uploadModalVisible = ref(false)
const logModalVisible = ref(false)
const statusLoading = ref(false)
const controlLoading = ref(false)
const pluginsLoading = ref(false)

// Data State
const pluginServer = ref<PluginServerType | null>(null)
const tshockVersion = ref('--')
const serverIp = ref('--')
const logSize = ref('--')
const plugins = ref<Plugin[]>([])
const bootstrapStatus = ref<any>(null)

let statusTimer: number | null = null
let pluginServerRequestInFlight = false

// Computed Properties
const isTShock6 = computed(() => {
  return typeof tshockVersion.value === 'string' && /^v?6(?:\.|$)/i.test(tshockVersion.value.trim())
})

const needsConfig = computed(() => {
  if (!bootstrapStatus.value) return false
  return bootstrapStatus.value.setupStep === 'needs-config'
})

const showSetupBanner = computed(() => {
  if (!bootstrapStatus.value) return false
  return bootstrapStatus.value.setupStep !== 'ready'
})

const bootstrapHeadline = computed(() => {
  if (!bootstrapStatus.value) return ''
  switch (bootstrapStatus.value.setupStep) {
    case 'needs-config': return t('pluginServer.needsConfigPort')
    case 'install-required': return t('pluginServer.bootstrapInstallRequired')
    case 'runtime-required': return t('pluginServer.bootstrapRuntimeRequired')
    case 'config-error': return t('pluginServer.bootstrapConfigError')
    case 'unsupported-storage': return t('pluginServer.unsupportedStorage')
    case 'start-required': return t('pluginServer.bootstrapStartRequired')
    case 'creating-database': return t('pluginServer.bootstrapCreatingDatabase')
    case 'schema-initializing': return t('pluginServer.bootstrapSchemaInitializing')
    case 'awaiting-admin-binding': return t('pluginServer.bootstrapAwaitingAdmin')
    default: return ''
  }
})

const bootstrapHint = computed(() => {
  if (!bootstrapStatus.value) return ''
  return bootstrapStatus.value.hint || ''
})

const configActionLabel = computed(() => {
  return needsConfig.value ? t('pluginServer.immediateConfig') : t('pluginServer.quickSetupBtn')
})

const bootstrapActionLabel = computed(() => {
  switch (bootstrapStatus.value?.setupStep) {
    case 'install-required': return t('pluginServer.bootstrapGoInstall')
    case 'runtime-required':
    case 'creating-database':
    case 'schema-initializing': return t('pluginServer.bootstrapRefresh')
    case 'config-error':
    case 'unsupported-storage': return t('pluginServer.bootstrapGoConsole')
    case 'start-required': return t('pluginServer.bootstrapStart')
    case 'awaiting-admin-binding': return t('pluginServer.bootstrapGoConfig')
    default: return configActionLabel.value
  }
})

const handleBootstrapAction = () => {
  switch (bootstrapStatus.value?.setupStep) {
    case 'install-required':
      router.push('/install')
      break
    case 'runtime-required':
    case 'creating-database':
    case 'schema-initializing':
      loadBootstrapStatus()
      break
    case 'config-error':
    case 'unsupported-storage':
      router.push('/plugin-server/console')
      break
    case 'start-required':
      startServer()
      break
    default:
      openConfigPanel()
      break
  }
}

const loadBootstrapStatus = async () => {
  try {
    const res = await getPluginServerBootstrapStatus()
    if (res.success) {
      bootstrapStatus.value = res.data
    }
  } catch (error) {
    // Ignore
  }
}

const loadPluginServer = async (options: { silent?: boolean } = {}) => {
  if (pluginServerRequestInFlight) {
    return
  }

  const { silent = false } = options
  pluginServerRequestInFlight = true
  if (!silent) {
    statusLoading.value = true
  }

  try {
    const res = await getPluginServer()
    if (res.success && res.data) {
      pluginServer.value = res.data
      tshockVersion.value = (res as any).tshockVersion || '--'
      serverIp.value = (res as any).serverIp || '--'
      logSize.value = (res as any).logSize || '--'
    } else if (res.error === '需要先配置端口') {
      bootstrapStatus.value = { setupStep: 'needs-config', hint: res.error }
    }
  } catch (error: any) {
    message.error(error.message || t('pluginServer.loadStatusFailed2'))
  } finally {
    pluginServerRequestInFlight = false
    if (!silent) {
      statusLoading.value = false
    }
  }
}

const loadPlugins = async () => {
  pluginsLoading.value = true
  try {
    const res = await getGlobalPlugins()
    if (res.success) {
      plugins.value = Array.isArray(res.data) ? res.data : []
      plugins.value.sort((a, b) => b.uploadTime.localeCompare(a.uploadTime))
    } else {
      plugins.value = []
    }
  } catch (error: any) {
    message.error(error.message || t('pluginServer.loadPluginsFailed'))
  } finally {
    pluginsLoading.value = false
  }
}

const refreshData = async () => {
  await Promise.all([
    loadPluginServer(),
    loadPlugins(),
    loadBootstrapStatus()
  ])
}

const handlePrimaryAction = () => {
  if (pluginServer.value?.status === 'running') {
    restartServer()
  } else {
    startServer()
  }
}

const startServer = async () => {
  if (needsConfig.value) {
    message.warning(t('pluginServer.configPortFirst'))
    openConfigPanel()
    return
  }
  if (!pluginServer.value?.serverName || !pluginServer.value?.worldName) {
    message.warning(t('pluginServer.completeServerInfo'))
    openConfigPanel()
    return
  }
  controlLoading.value = true
  try {
    const res = await startPluginServer()
    if (res.success) {
      message.success(t('pluginServer.startRequestSent'))
    } else {
      message.error(res.error || t('pluginServer.startFailed'))
    }
  } catch (error: any) {
    message.error(error.message || t('pluginServer.startFailed'))
  } finally {
    controlLoading.value = false
  }
}

const stopServer = async () => {
  controlLoading.value = true
  try {
    const res = await stopPluginServer()
    if (res.success) {
      message.success(t('pluginServer.stopRequestSent'))
    } else {
      message.error(res.error || t('pluginServer.stopFailed'))
    }
  } catch (error: any) {
    message.error(error.message || t('pluginServer.stopFailed'))
  } finally {
    controlLoading.value = false
  }
}

const restartServer = async () => {
  controlLoading.value = true
  try {
    const res = await restartPluginServer()
    if (res.success) {
      message.success(t('pluginServer.restartRequestSent'))
    } else {
      message.error(res.error || t('pluginServer.restartFailed'))
    }
  } catch (error: any) {
    message.error(error.message || t('pluginServer.restartFailed'))
  } finally {
    controlLoading.value = false
  }
}

const handleToggle = async (plugin: Plugin) => {
  if (pluginServer.value?.status === 'running') {
    if (!(await confirmDialog({ description: t('pluginServer.toggleConfirmRunning') }))) {
      return
    }
  }
  
  try {
    const enabled = !plugin.enabled
    const res = await togglePlugin(plugin.name, enabled)
    if (res.success) {
      message.success(t('pluginServer.pluginToggled', { action: enabled ? t('pluginServer.toggledOn') : t('pluginServer.toggled') }))
      if (pluginServer.value?.status === 'running') {
        await restartServer()
      } else {
        await loadPlugins()
      }
    } else {
      message.error(res.error || t('pluginServer.operationFailed'))
    }
  } catch (error: any) {
    message.error(error.message || t('pluginServer.operationFailed'))
  }
}

const confirmDeletePlugin = async (plugin: Plugin) => {
  const description = pluginServer.value?.status === 'running'
    ? `${t('pluginServer.confirmDeleteGlobal', { name: plugin.name })}\n${t('pluginServer.confirmForceDelete')}`
    : t('pluginServer.confirmDeleteGlobal', { name: plugin.name })
  if (!(await confirmDialog({ title: t('pluginServer.deleteAction'), description, variant: 'destructive' }))) {
    return
  }
  
  try {
    const res = await deletePlugin(plugin.name)
    if (res.success) {
      message.success(t('pluginServer.deleteSuccess'))
      await loadPlugins()
    } else {
      message.error(res.error || t('pluginServer.deleteFailed'))
    }
  } catch (error: any) {
    message.error(error.message || t('pluginServer.deleteFailed'))
  }
}

const handleStop = async () => {
  if (await confirmDialog({ title: t('pluginServer.stopBtn'), description: t('pluginServer.confirmForceStop'), variant: 'destructive' })) {
    stopServer()
  }
}

const openConfigPanel = () => {
  configModalVisible.value = true
}

const handleConfigSuccess = () => {
  loadPluginServer()
  loadBootstrapStatus()
}

const handleUploadSuccess = () => {
  loadPlugins()
}

onMounted(() => {
  void refreshData()

  statusTimer = window.setInterval(() => {
    if (document.hidden) {
      return
    }

    void loadPluginServer({ silent: true })
  }, 5000)

})

onUnmounted(() => {
  if (statusTimer) {
    clearInterval(statusTimer)
    statusTimer = null
  }
})
</script>
