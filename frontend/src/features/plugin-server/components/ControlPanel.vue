<template>
  <div class="space-y-4">
    <!-- Main Control Buttons -->
    <div class="space-y-3">
      <!-- Start Button -->
      <Button
        v-if="status !== 'running'"
        variant="default"
        class="w-full h-12 text-base bg-emerald-600 hover:bg-emerald-700 text-white shadow-sm"
        :loading="loading"
        @click="$emit('start')"
      >
        <Play class="w-5 h-5 mr-2" />
        <span>{{ t('pluginServer.startServer') }}</span>
      </Button>

      <!-- Stop Button -->
      <Button
        v-if="status === 'running'"
        variant="destructive"
        class="w-full h-12 text-base shadow-sm"
        :loading="loading"
        @click="handleStop"
      >
        <Square class="w-5 h-5 mr-2 fill-current" />
        <span>{{ t('pluginServer.stopServer') }}</span>
      </Button>

      <!-- Restart Button -->
      <Button
        v-if="status === 'running'"
        variant="outline"
        class="w-full h-12 text-base shadow-sm bg-background/50 backdrop-blur"
        :loading="loading"
        @click="handleRestart"
      >
        <RefreshCw class="w-5 h-5 mr-2" />
        <span>{{ t('pluginServer.restartServer') }}</span>
      </Button>
    </div>

    <div class="h-px bg-border"></div>

    <!-- Secondary Actions -->
    <div class="grid grid-cols-2 gap-3">
      <Button @click="$emit('view-logs')" variant="secondary" class="w-full">
        <Terminal class="w-4 h-4 mr-2" />
        {{ t('pluginServer.logs') }}
      </Button>
      <Button @click="$emit('config')" variant="secondary" class="w-full">
        <Settings class="w-4 h-4 mr-2" />
        {{ t('pluginServer.config') }}
      </Button>
    </div>

    <div class="h-px bg-border"></div>

    <!-- Quick Information -->
    <div class="text-sm text-muted-foreground space-y-3 pt-1">
      <div class="flex justify-between items-center">
        <span>{{ t('pluginServer.processId') }}</span>
        <span class="font-mono bg-muted px-2 py-0.5 rounded text-xs">{{ pid || '--' }}</span>
      </div>
      <div class="flex justify-between items-center">
        <span>{{ t('pluginServer.maxPlayers') }}</span>
        <span class="font-mono bg-muted px-2 py-0.5 rounded text-xs">{{ maxPlayers }}</span>
      </div>
      <div class="flex justify-between items-center">
        <span>{{ t('pluginServer.autoRefresh') }}</span>
        <Badge :variant="autoRefresh ? 'success' : 'secondary'" class="text-[10px]">
          {{ autoRefresh ? t('pluginServer.on') : t('pluginServer.off') }}
        </Badge>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { Play, Square, RefreshCw, Terminal, Settings } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import Button from '@/components/ui/button/Button.vue'
import Badge from '@/components/ui/badge/Badge.vue'
import { confirmDialog } from '@/components/ui/confirm'

defineProps<{
  status: string
  loading: boolean
  isMobileView: boolean
  pid: number | string
  maxPlayers: number
  autoRefresh: boolean
}>()

const emit = defineEmits<{
  start: []
  stop: []
  restart: []
  'view-logs': []
  config: []
}>()

const { t } = useI18n()

const handleStop = async () => {
  if (await confirmDialog({ title: t('pluginServer.stopBtn'), description: t('pluginServer.confirmStop'), variant: 'destructive' })) {
    emit('stop')
  }
}

const handleRestart = async () => {
  if (await confirmDialog({ description: t('pluginServer.confirmRestart') })) {
    emit('restart')
  }
}
</script>