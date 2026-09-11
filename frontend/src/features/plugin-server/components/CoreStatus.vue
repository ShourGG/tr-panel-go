<template>
  <div class="grid grid-cols-2 md:grid-cols-4 gap-3 sm:gap-4">
    <!-- Status -->
    <div class="text-center sm:text-left">
      <div class="text-xs sm:text-sm text-muted-foreground mb-1 sm:mb-2">{{ t('pluginServer.status') }}</div>
      <div class="flex items-center justify-center sm:justify-start">
        <span class="inline-block w-2 h-2 sm:w-3 sm:h-3 rounded-full mr-1 sm:mr-2" :class="statusColor"></span>
        <span class="text-lg sm:text-2xl font-semibold">{{ statusText }}</span>
      </div>
    </div>
    <!-- Online Players -->
    <div class="text-center sm:text-left">
      <div class="text-xs sm:text-sm text-muted-foreground mb-1 sm:mb-2">{{ t('pluginServer.onlinePlayers') }}</div>
      <div class="flex items-center justify-center sm:justify-start">
        <UserOutlined class="mr-1 text-sm sm:text-base" />
        <span class="text-lg sm:text-2xl font-semibold">{{ playerCount }}</span>
      </div>
    </div>
    <!-- Uptime -->
    <div class="text-center sm:text-left">
      <div class="text-xs sm:text-sm text-muted-foreground mb-1 sm:mb-2">{{ t('pluginServer.uptime') }}</div>
      <div class="flex items-center justify-center sm:justify-start">
        <ClockCircleOutlined class="mr-1 text-sm sm:text-base" />
        <span class="text-sm sm:text-xl font-semibold">{{ uptime }}</span>
      </div>
    </div>
    <!-- Port -->
    <div class="text-center sm:text-left">
      <div class="text-xs sm:text-sm text-muted-foreground mb-1 sm:mb-2">{{ t('pluginServer.port') }}</div>
      <div class="flex items-center justify-center sm:justify-start">
        <ApiOutlined class="mr-1 text-sm sm:text-base" />
        <span class="text-lg sm:text-2xl font-semibold">{{ port }}</span>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { User, Clock, Network } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
/* Removed ant-design icons */
const { t } = useI18n()

defineProps<{
  statusText: string
  statusColor: string
  playerCount: string
  uptime: string
  port: string | number
}>()
</script>
