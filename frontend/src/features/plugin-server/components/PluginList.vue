<template>
  <Card class="bg-card/40 backdrop-blur-md">
    <CardHeader class="flex flex-row items-center justify-between pb-4">
      <CardTitle class="text-base sm:text-lg font-semibold">{{ t('pluginServer.globalPluginManage') }}</CardTitle>
      <div class="flex gap-2">
        <Button variant="outline" size="sm" @click="$emit('refresh')" :disabled="loading">
          <RefreshCw class="w-4 h-4" :class="{ 'animate-spin': loading, 'mr-2': true }" />
          <span class="hidden sm:inline">{{ t('pluginServer.refresh') }}</span>
        </Button>
        <Button variant="default" size="sm" @click="$emit('upload')">
          <Upload class="w-4 h-4 mr-1 sm:mr-2" />
          <span class="hidden sm:inline">{{ t('pluginServer.uploadPlugin') }}</span>
          <span class="sm:hidden">{{ t('pluginServer.upload') }}</span>
        </Button>
      </div>
    </CardHeader>

    <CardContent>
      <!-- Loading State -->
      <div v-if="loading && plugins.length === 0" class="flex flex-col items-center justify-center py-12 text-muted-foreground">
        <Loader2 class="w-8 h-8 animate-spin mb-4" />
        <p>{{ t('pluginServer.loadingPluginList') }}</p>
      </div>

      <!-- Empty State -->
      <div v-else-if="plugins.length === 0" class="flex flex-col items-center justify-center py-12 text-muted-foreground border border-dashed border-border rounded-lg bg-muted/20">
        <PackageX class="w-10 h-10 mb-4 opacity-50" />
        <p>{{ t('pluginServer.noPlugins') }}</p>
        <p class="text-xs mt-1 opacity-60">{{ t('pluginServer.noPluginsHint') }}</p>
      </div>

      <!-- Desktop Table -->
      <div v-else-if="!isMobile" class="rounded-md border border-border overflow-hidden">
        <table class="w-full text-sm text-left">
          <thead class="bg-muted/50 text-muted-foreground border-b border-border">
            <tr>
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.pluginName') }}</th>
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.fileSize') }}</th>
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.statusLabel') }}</th>
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.uploadTime') }}</th>
              <th class="px-4 py-3 font-medium text-right">{{ t('pluginServer.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border">
            <tr v-for="plugin in plugins" :key="plugin.name" class="hover:bg-muted/30 transition-colors">
              <td class="px-4 py-3 font-medium text-foreground">
                <div class="flex items-center gap-2">
                  <FileCode2 class="w-4 h-4 text-muted-foreground" />
                  {{ plugin.name }}
                </div>
              </td>
              <td class="px-4 py-3 text-muted-foreground">{{ formatFileSize(plugin.size) }}</td>
              <td class="px-4 py-3">
                <Badge :variant="plugin.enabled ? 'success' : 'secondary'">
                  {{ plugin.enabled ? t('pluginServer.enabledStatus') : t('pluginServer.disabledStatus') }}
                </Badge>
              </td>
              <td class="px-4 py-3 text-muted-foreground">{{ formatDateTime(plugin.uploadTime) }}</td>
              <td class="px-4 py-3 text-right">
                <div class="flex items-center justify-end gap-2">
                  <Button variant="outline" size="sm" @click="$emit('toggle', plugin)" class="h-7 text-xs">
                    {{ plugin.enabled ? t('pluginServer.disableAction') : t('pluginServer.enableAction') }}
                  </Button>
                  <Button variant="destructive" size="sm" @click="handleDelete(plugin)" class="h-7 text-xs">
                    {{ t('pluginServer.deleteAction') }}
                  </Button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- Mobile Cards -->
      <div v-else class="space-y-3">
        <div
          v-for="plugin in plugins"
          :key="plugin.name"
          class="p-3 rounded-lg border border-border bg-card shadow-sm"
        >
          <div class="space-y-3">
            <!-- Plugin Info -->
            <div class="flex items-start gap-3">
              <div class="mt-1">
                <FileCode2 class="w-5 h-5 text-muted-foreground" />
              </div>
              <div class="min-w-0 flex-1">
                <div class="font-medium text-foreground truncate">
                  {{ plugin.name }}
                </div>
                <div class="text-xs text-muted-foreground mt-1">
                  {{ formatFileSize(plugin.size) }} • {{ formatDateTime(plugin.uploadTime, true) }}
                </div>
              </div>
            </div>
            <!-- Status & Actions -->
            <div class="flex items-center justify-between gap-2 pt-2 border-t border-border">
              <Badge :variant="plugin.enabled ? 'success' : 'secondary'" class="text-xs">
                {{ plugin.enabled ? t('pluginServer.enableAction') : t('pluginServer.disableAction') }}
              </Badge>
              <div class="flex gap-2 shrink-0">
                <Button variant="outline" size="sm" @click="$emit('toggle', plugin)" class="h-7 text-xs">
                  {{ plugin.enabled ? t('pluginServer.disableAction') : t('pluginServer.enableAction') }}
                </Button>
                <Button variant="destructive" size="sm" @click="handleDelete(plugin)" class="h-7 text-xs">
                  {{ t('pluginServer.deleteAction') }}
                </Button>
              </div>
            </div>
          </div>
        </div>
      </div>
    </CardContent>
  </Card>
</template>

<script setup lang="ts">
import { ref, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { RefreshCw, Upload, FileCode2, PackageX, Loader2 } from 'lucide-vue-next'
import type { Plugin } from '@/api/pluginServer'

import Card from '@/components/ui/card/Card.vue'
import CardHeader from '@/components/ui/card/CardHeader.vue'
import CardTitle from '@/components/ui/card/CardTitle.vue'
import CardContent from '@/components/ui/card/CardContent.vue'
import Button from '@/components/ui/button/Button.vue'
import Badge from '@/components/ui/badge/Badge.vue'

interface Props {
  plugins: Plugin[]
  loading?: boolean
}

defineProps<Props>()

const { t } = useI18n()

const emit = defineEmits<{
  refresh: []
  upload: []
  toggle: [plugin: Plugin]
  delete: [plugin: Plugin]
}>()

const isMobile = ref(window.innerWidth < 768)

const handleResize = () => {
  isMobile.value = window.innerWidth < 768
}

onMounted(() => {
  window.addEventListener('resize', handleResize)
})

onUnmounted(() => {
  window.removeEventListener('resize', handleResize)
})

const formatFileSize = (bytes: number): string => {
  if (bytes === 0) return '0 B'
  const k = 1024
  const sizes = ['B', 'KB', 'MB', 'GB']
  const i = Math.floor(Math.log(bytes) / Math.log(k))
  return Math.round((bytes / Math.pow(k, i)) * 100) / 100 + ' ' + sizes[i]
}

const formatDateTime = (dateStr: string, mobile = false): string => {
  const date = new Date(dateStr)
  const year = date.getFullYear()
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  const hours = String(date.getHours()).padStart(2, '0')
  const minutes = String(date.getMinutes()).padStart(2, '0')
  
  if (mobile) {
    return `${month}-${day} ${hours}:${minutes}`
  }
  return `${year}-${month}-${day} ${hours}:${minutes}`
}

const handleDelete = (plugin: Plugin) => {
  if (confirm(t('pluginServer.confirmDeletePlugin', { name: plugin.name }))) {
    emit('delete', plugin)
  }
}
</script>