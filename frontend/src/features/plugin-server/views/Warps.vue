<template>
  <div class="page-view">
    <!-- Toolbar -->
    <div class="flex justify-end">
      <Button variant="outline" @click="loadWarps">
        <RefreshCw class="w-4 h-4 mr-2" />
        {{ t('pluginServer.refresh') }}
      </Button>
    </div>

    <!-- Table -->
    <div class="rounded-md border border-border bg-card overflow-hidden">
      <div class="overflow-x-auto">
        <table class="w-full text-sm text-left">
          <thead class="bg-muted/50 text-muted-foreground border-b border-border">
            <tr>
              <th class="px-4 py-3 font-medium w-[80px]">ID</th>
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.warpName') }}</th>
              <th class="px-4 py-3 font-medium min-w-[200px]">{{ t('pluginServer.coordinates') }}</th>
              <th class="px-4 py-3 font-medium w-[150px]">{{ t('pluginServer.worldId') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border">
            <tr v-if="loading">
              <td colspan="4" class="px-4 py-8 text-center text-muted-foreground">
                <Loader2 class="w-6 h-6 animate-spin mx-auto mb-2" />
                {{ t('pluginServer.loadingWarps') }}
              </td>
            </tr>
            <tr v-else-if="paginatedWarps.length === 0">
              <td colspan="4" class="px-4 py-8 text-center text-muted-foreground">
                <div class="flex flex-col items-center justify-center opacity-60">
                  <Rocket class="w-10 h-10 mb-2" />
                  {{ t('pluginServer.noWarpRecords') }}
                </div>
              </td>
            </tr>
            <tr v-for="record in paginatedWarps" :key="record.id" class="hover:bg-muted/30 transition-colors">
              <td class="px-4 py-3 text-muted-foreground">{{ record.id }}</td>
              <td class="px-4 py-3 font-medium text-foreground">{{ record.name }}</td>
              <td class="px-4 py-3">
                <div class="flex items-center gap-2">
                  <Badge variant="outline" class="bg-primary/10 text-primary border-primary/20 font-mono">
                    X: {{ record.x }}
                  </Badge>
                  <Badge variant="outline" class="bg-emerald-500/10 text-emerald-500 border-emerald-500/20 font-mono">
                    Y: {{ record.y }}
                  </Badge>
                </div>
              </td>
              <td class="px-4 py-3 text-muted-foreground font-mono">{{ record.worldId }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <!-- Pagination -->
      <div class="flex items-center justify-between px-4 py-3 border-t border-border bg-muted/20">
        <div class="text-xs text-muted-foreground">
          {{ t('pluginServer.totalWarps', { n: warps.length }) }}</div>
        <div class="flex items-center gap-2">
          <Button 
            variant="outline" 
            size="sm" 
            class="h-8 text-xs"
            :disabled="currentPage <= 1"
            @click="currentPage--"
          >
            {{ t('pluginServer.prevPage') }}
          </Button>
          <span class="text-xs font-medium px-2">{{ currentPage }} / {{ totalPages || 1 }}</span>
          <Button 
            variant="outline" 
            size="sm" 
            class="h-8 text-xs"
            :disabled="currentPage >= totalPages"
            @click="currentPage++"
          >
            {{ t('pluginServer.nextPage') }}
          </Button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { message } from '@/components/ui/toast'
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { RefreshCw, Rocket, Loader2 } from 'lucide-vue-next'
import { getTShockWarps, type TShockWarp } from '@/api/tshockDb'

import Button from '@/components/ui/button/Button.vue'
import Badge from '@/components/ui/badge/Badge.vue'
import { parseRoomIdQuery } from '../utils/roomScope'


const { t } = useI18n()
const route = useRoute()

const roomId = computed<number | undefined>(() => parseRoomIdQuery(route.query.roomId))

const loading = ref(false)
const warps = ref<TShockWarp[]>([])

const currentPage = ref(1)
const pageSize = 20

const totalPages = computed(() => Math.ceil(warps.value.length / pageSize))

const paginatedWarps = computed(() => {
  const start = (currentPage.value - 1) * pageSize
  const end = start + pageSize
  return warps.value.slice(start, end)
})

const loadWarps = async () => {
  loading.value = true
  try {
    const res = await getTShockWarps(roomId.value)
    if (res.success) {
      warps.value = res.data?.warps || []
    } else {
      message.error(res.error || t('pluginServer.getWarpsFailed'))
    }
  } catch (error: any) {
    message.error(error.message)
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  loadWarps()
})
</script>
