<template>
  <div>
    <h3 class="text-sm font-semibold text-foreground mb-3">
      {{ t('pluginServer.serverDetails') }}
    </h3>
    <div class="grid grid-cols-2 md:grid-cols-3 gap-4">
      <!-- Server Name -->
      <div class="text-sm">
        <div class="text-muted-foreground mb-1">{{ t('pluginServer.serverNameLabel') }}</div>
        <div class="font-medium text-foreground">
          {{ serverName }}
        </div>
      </div>
      <!-- World File -->
      <div class="text-sm">
        <div class="text-muted-foreground mb-1">{{ t('pluginServer.worldFile') }}</div>
        <div class="font-medium text-foreground font-mono text-xs">
          {{ worldFile }}
        </div>
      </div>
      <!-- TShock Version -->
      <div class="text-sm">
        <div class="text-muted-foreground mb-1">{{ t('pluginServer.tshockVersion') }}</div>
        <div class="font-medium text-foreground">
          {{ tshockVersion }}
        </div>
      </div>
      <!-- Server IP -->
      <div class="text-sm">
        <div class="text-muted-foreground mb-1">{{ t('pluginServer.serverIp') }}</div>
        <div class="font-medium text-foreground font-mono text-xs">
          {{ serverIp }}
        </div>
      </div>
      <!-- Last Start Time -->
      <div class="text-sm">
        <div class="text-muted-foreground mb-1">{{ t('pluginServer.lastStart') }}</div>
        <div class="font-medium text-foreground text-xs">
          {{ lastStartTime }}
        </div>
      </div>
      <!-- Log Size -->
      <div class="text-sm">
        <div class="text-muted-foreground mb-1">{{ t('pluginServer.logSizeLabel') }}</div>
        <div class="font-medium text-foreground">
          {{ logSize }}
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'

const { t } = useI18n()

defineProps<{
  serverName: string
  worldFile: string
  tshockVersion: string
  serverIp: string
  lastStartTime: string
  logSize: string
}>()
</script>
