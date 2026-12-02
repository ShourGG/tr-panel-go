<template>
  <Card class="bg-card/40 backdrop-blur-md h-full flex flex-col">
    <CardHeader class="pb-4">
      <CardTitle class="text-base font-semibold">{{ t('pluginServer.controlPanel') }}</CardTitle>
    </CardHeader>
    <CardContent class="flex-1 flex flex-col space-y-4">
      <!-- Main Control Buttons -->
      <div class="grid grid-cols-1 sm:grid-cols-2 gap-2">
        <!-- Start Button -->
        <Button
          v-if="pluginServer?.status !== 'running'"
          variant="default"
          :loading="loading"
          @click="$emit('start')"
          class="w-full bg-emerald-600 hover:bg-emerald-700 text-white sm:col-span-2"
        >
          <Play class="w-4 h-4 mr-2" />
          {{ t('pluginServer.startServer') }}
        </Button>

        <!-- Stop Button -->
        <Button
          v-if="pluginServer?.status === 'running'"
          variant="destructive"
          :loading="loading"
          @click="handleStop"
          class="w-full"
        >
          <Square class="w-4 h-4 mr-2 fill-current" />
          {{ t('pluginServer.stop') }}
        </Button>

        <!-- Restart Button -->
        <Button
          v-if="pluginServer?.status === 'running'"
          variant="outline"
          :loading="loading"
          @click="handleRestart"
          class="w-full"
        >
          <RefreshCw class="w-4 h-4 mr-2" />
          {{ t('pluginServer.restart') }}
        </Button>
      </div>

      <!-- Secondary Buttons -->
      <div class="grid grid-cols-2 gap-2">
        <Button @click="$emit('view-logs')" variant="secondary" size="sm" class="w-full">
          <Terminal class="w-4 h-4 mr-2" />
          {{ t('pluginServer.logs') }}
        </Button>
        <Button @click="$emit('config')" variant="secondary" size="sm" class="w-full">
          <Settings class="w-4 h-4 mr-2" />
          {{ t('pluginServer.config') }}
        </Button>
      </div>

      <div class="flex-1"></div>

      <!-- Server Info (Compact) -->
      <div v-if="pluginServer" class="text-xs text-muted-foreground space-y-2 pt-4 border-t border-border">
        <div class="flex justify-between items-center">
          <span>{{ t('pluginServer.portColon') }}</span>
          <span class="font-mono bg-muted px-1.5 py-0.5 rounded">{{ pluginServer.port }}</span>
        </div>
        <div class="flex justify-between items-center">
          <span>{{ t('pluginServer.maxPlayersColon') }}</span>
          <span class="font-mono bg-muted px-1.5 py-0.5 rounded">{{ pluginServer.maxPlayers }}</span>
        </div>
        <div v-if="pluginServer.pid" class="flex justify-between items-center">
          <span>{{ t('pluginServer.processIdColon') }}</span>
          <span class="font-mono bg-muted px-1.5 py-0.5 rounded">{{ pluginServer.pid }}</span>
        </div>
      </div>
    </CardContent>
  </Card>
</template>

<script setup lang="ts">
import { Play, Square, RefreshCw, Terminal, Settings } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import type { PluginServer } from '@/api/pluginServer'

import Card from '@/components/ui/card/Card.vue'
import CardHeader from '@/components/ui/card/CardHeader.vue'
import CardTitle from '@/components/ui/card/CardTitle.vue'
import CardContent from '@/components/ui/card/CardContent.vue'
import Button from '@/components/ui/button/Button.vue'
import { confirmDialog } from '@/components/ui/confirm'

interface Props {
  pluginServer: PluginServer | null
  loading?: boolean
}

defineProps<Props>()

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