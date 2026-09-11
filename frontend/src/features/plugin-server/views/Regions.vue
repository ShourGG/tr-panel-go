<template>
  <div class="page-view">
    <!-- Toolbar -->
    <div class="flex items-center justify-between rounded-lg border border-border bg-card/40 p-4 shadow-sm">
      <div class="flex items-center gap-3">
        <Button variant="outline" @click="loadRegions" :disabled="loading">
          <RefreshCw class="w-4 h-4 mr-2" :class="{ 'animate-spin': loading }" />
          {{ t('pluginServer.refresh') }}
        </Button>
      </div>
    </div>

    <!-- Table -->
    <div class="overflow-hidden rounded-lg border border-border bg-card/40 shadow-sm">
      <div class="overflow-x-auto">
        <table class="w-full text-sm text-left">
          <thead class="text-xs text-muted-foreground uppercase bg-muted/50 border-b border-border">
            <tr>
              <th class="px-4 py-3 font-medium">ID</th>
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.regionName') }}</th>
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.regionRange') }}</th>
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.owner') }}</th>
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.allowedGroups') }}</th>
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.allowedUsers') }}</th>
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.lockStatus') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border">
            <tr v-if="loading && regions.length === 0">
              <td colspan="7" class="px-4 py-8 text-center text-muted-foreground">
                <Loader2 class="w-6 h-6 animate-spin mx-auto mb-2" />
                {{ t('pluginServer.loading') }}
              </td>
            </tr>
            <tr v-else-if="regions.length === 0">
              <td colspan="7" class="px-4 py-8 text-center text-muted-foreground">
                {{ t('pluginServer.noRegionRecords') }}
              </td>
            </tr>
            <tr v-for="record in regions" :key="record.id" class="hover:bg-muted/30 transition-colors">
              <td class="px-4 py-3 font-medium">#{{ record.id }}</td>
              <td class="px-4 py-3">{{ record.name }}</td>
              <td class="px-4 py-3">
                <div class="text-xs space-y-1 text-muted-foreground">
                  <div>{{ t('pluginServer.startPoint') }} ({{ record.x }}, {{ record.y }})</div>
                  <div>{{ t('pluginServer.regionSize') }} {{ record.width }} x {{ record.height }}</div>
                  <div>{{ t('pluginServer.level') }} Z{{ record.z }}</div>
                </div>
              </td>
              <td class="px-4 py-3">{{ record.owner || '-' }}</td>
              <td class="px-4 py-3">
                <Badge v-if="record.groups" variant="secondary">{{ record.groups }}</Badge>
                <span v-else class="text-muted-foreground">-</span>
              </td>
              <td class="px-4 py-3 max-w-[200px] truncate" :title="record.users">
                <Badge v-if="record.users" variant="outline">{{ record.users }}</Badge>
                <span v-else class="text-muted-foreground">-</span>
              </td>
              <td class="px-4 py-3">
                <Badge :variant="record.locked ? 'destructive' : 'default'">
                  {{ record.locked ? t('pluginServer.locked') : t('pluginServer.unlocked') }}
                </Badge>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      
      <!-- Pagination footer info -->
      <div class="flex items-center justify-between px-4 py-3 border-t border-border bg-muted/20" v-if="regions.length > 0">
        <span class="text-sm text-muted-foreground">
          {{ t('pluginServer.totalRegions', { n: regions.length }) }}
        </span>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { message } from '@/components/ui/toast'
import { RefreshCw, Loader2 } from 'lucide-vue-next'
import { getTShockRegions, type TShockRegion } from '@/api/tshockDb'

import Button from '@/components/ui/button/Button.vue'
import Badge from '@/components/ui/badge/Badge.vue'
import { parseRoomIdQuery } from '../utils/roomScope'

const { t } = useI18n()
const route = useRoute()

const roomId = computed<number | undefined>(() => parseRoomIdQuery(route.query.roomId))

const loading = ref(false)
const regions = ref<TShockRegion[]>([])

const loadRegions = async () => {
  loading.value = true
  try {
    const res = await getTShockRegions(roomId.value)
    if (res.success) {
      regions.value = res.data.regions || []
    } else {
      message.error(res.error || t('pluginServer.getRegionsFailed'))
    }
  } catch (error: any) {
    message.error(t('pluginServer.loadFailed') + error.message)
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  loadRegions()
})
</script>
