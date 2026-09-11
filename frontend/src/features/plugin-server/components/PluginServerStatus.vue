<template>
  <Card class="bg-card/40 backdrop-blur-md">
    <CardHeader class="flex flex-row items-center justify-between pb-2">
      <CardTitle class="text-base font-semibold">{{ t('pluginServer.pluginServerStatus') }}</CardTitle>
      <Button variant="ghost" size="icon" class="h-8 w-8 text-muted-foreground" @click="$emit('refresh')" :disabled="loading">
        <RefreshCw class="w-4 h-4" :class="{ 'animate-spin': loading }" />
      </Button>
    </CardHeader>
    <CardContent>
      <div v-if="loading && !pluginServer" class="grid grid-cols-2 md:grid-cols-4 gap-4 animate-pulse">
        <div v-for="i in 4" :key="i" class="space-y-2">
          <div class="h-3 w-16 bg-muted rounded"></div>
          <div class="h-6 w-24 bg-muted rounded"></div>
        </div>
      </div>
      <div v-else class="grid grid-cols-2 md:grid-cols-4 gap-4 sm:gap-6">
        <!-- Status -->
        <div class="flex flex-col gap-1">
          <span class="text-sm font-medium text-muted-foreground">{{ t('pluginServer.status') }}</span>
          <div class="flex items-center text-2xl font-bold">
            <span class="relative flex h-3 w-3 mr-2.5">
              <span v-if="pluginServer?.status === 'running'" class="animate-ping absolute inline-flex h-full w-full rounded-full bg-emerald-400 opacity-75"></span>
              <span class="relative inline-flex rounded-full h-3 w-3" :class="pluginServer?.status === 'running' ? 'bg-emerald-500' : 'bg-zinc-500'"></span>
            </span>
            {{ pluginServer?.status === 'running' ? t('pluginServer.running') : t('pluginServer.stopped') }}
          </div>
        </div>
        <!-- Port -->
        <div class="flex flex-col gap-1">
          <span class="text-sm font-medium text-muted-foreground">{{ t('pluginServer.port') }}</span>
          <div class="text-2xl font-bold font-mono">
            {{ pluginServer?.port || 7778 }}
          </div>
        </div>
        <!-- Uptime -->
        <div class="flex flex-col gap-1">
          <span class="text-sm font-medium text-muted-foreground">{{ t('pluginServer.uptime') }}</span>
          <div class="text-2xl font-bold font-mono">
            {{ uptime }}
          </div>
        </div>
        <!-- Players -->
        <div class="flex flex-col gap-1">
          <span class="text-sm font-medium text-muted-foreground">{{ t('pluginServer.onlinePlayers') }}</span>
          <div class="text-2xl font-bold font-mono">
            {{ playerCount }}
          </div>
        </div>
      </div>
    </CardContent>
  </Card>
</template>

<script setup lang="ts">
import { computed, ref, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { RefreshCw } from 'lucide-vue-next'
import type { PluginServer } from '@/api/pluginServer'

import Card from '@/components/ui/card/Card.vue'
import CardHeader from '@/components/ui/card/CardHeader.vue'
import CardTitle from '@/components/ui/card/CardTitle.vue'
import CardContent from '@/components/ui/card/CardContent.vue'
import Button from '@/components/ui/button/Button.vue'

interface Props {
  pluginServer: PluginServer | null
  loading?: boolean
}
const props = defineProps<Props>()

const { t } = useI18n()

const emit = defineEmits<{
  refresh: []
}>()

const currentTime = ref(Date.now())
let timer: number | null = null

onMounted(() => {
  timer = window.setInterval(() => {
    currentTime.value = Date.now()
  }, 1000)
})

onUnmounted(() => {
  if (timer) {
    clearInterval(timer)
  }
})

const uptime = computed(() => {
  if (!props.pluginServer?.startTime || props.pluginServer.status !== 'running') {
    return '--'
  }
  const start = new Date(props.pluginServer.startTime).getTime()
  const diff = currentTime.value - start
  const hours = Math.floor(diff / (1000 * 60 * 60))
  const minutes = Math.floor((diff % (1000 * 60 * 60)) / (1000 * 60))
  
  if (hours > 0) {
    return `${hours}h ${minutes}m`
  } else {
    return `${minutes}m`
  }
})

const playerCount = computed(() => {
  const max = props.pluginServer?.maxPlayers || 8
  return `0/${max}`
})
</script>