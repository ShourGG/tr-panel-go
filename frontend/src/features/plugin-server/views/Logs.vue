<template>
  <div class="space-y-4">
    <!-- Toolbar -->
    <div class="flex flex-col sm:flex-row items-start sm:items-center gap-2 sm:gap-4">
      <div class="relative flex-1 max-w-[300px] w-full">
        <Search class="absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
        <input
          v-model="searchUsername"
          :placeholder="t('pluginServer.searchUsername')"
          @keydown.enter="loadLogs"
          class="flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 pl-9 text-sm shadow-sm transition-colors file:border-0 file:bg-transparent file:text-sm file:font-medium placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50"
        />
      </div>
      
      <Button variant="outline" @click="loadLogs" class="w-full sm:w-auto">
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
              <th class="px-4 py-3 font-medium min-w-[150px]">{{ t('pluginServer.username') }}</th>
              <th class="px-4 py-3 font-medium min-w-[150px]">{{ t('pluginServer.ipAddressCol') }}</th>
              <th class="px-4 py-3 font-medium min-w-[200px]">{{ t('pluginServer.command') }}</th>
              <th class="px-4 py-3 font-medium min-w-[180px]">{{ t('pluginServer.time') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border">
            <tr v-if="loading">
              <td colspan="5" class="px-4 py-8 text-center text-muted-foreground">
                <Loader2 class="w-6 h-6 animate-spin mx-auto mb-2" />
                {{ t('pluginServer.loadingOpLogs') }}
              </td>
            </tr>
            <tr v-else-if="logs.length === 0">
              <td colspan="5" class="px-4 py-8 text-center text-muted-foreground">
                <div class="flex flex-col items-center justify-center opacity-60">
                  <History class="w-10 h-10 mb-2" />
                  {{ t('pluginServer.noLogRecords') }}
                </div>
              </td>
            </tr>
            <tr v-for="record in logs" :key="record.id" class="hover:bg-muted/30 transition-colors">
              <td class="px-4 py-3 text-muted-foreground">{{ record.id }}</td>
              <td class="px-4 py-3 font-medium">
                <Badge variant="secondary" class="bg-primary/10 text-primary hover:bg-primary/20 font-mono">{{ record.username }}</Badge>
              </td>
              <td class="px-4 py-3 text-muted-foreground font-mono text-xs">{{ record.ip || '-' }}</td>
              <td class="px-4 py-3">
                <code class="text-xs bg-muted px-2 py-1 rounded font-mono text-foreground">
                  {{ record.command }}
                </code>
              </td>
              <td class="px-4 py-3 text-muted-foreground text-xs">{{ record.date }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <!-- Pagination Controls -->
      <div class="flex items-center justify-between px-4 py-3 border-t border-border bg-muted/20">
        <div class="text-xs text-muted-foreground">
          {{ t('pluginServer.totalItems', { n: pagination.total }) }}
        </div>
        <div class="flex items-center gap-2">
          <Button 
            variant="outline" 
            size="sm" 
            class="h-8 text-xs"
            :disabled="pagination.current <= 1"
            @click="changePage(pagination.current - 1)"
          >
            {{ t('pluginServer.prevPage') }}
          </Button>
          <span class="text-xs font-medium px-2">{{ pagination.current }}</span>
          <Button 
            variant="outline" 
            size="sm" 
            class="h-8 text-xs"
            :disabled="logs.length < pagination.pageSize"
            @click="changePage(pagination.current + 1)"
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
import { computed, ref, reactive, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { RefreshCw, Search, Loader2, History } from 'lucide-vue-next'
import { getTShockLogs, type TShockLog } from '@/api/tshockDb'

import Button from '@/components/ui/button/Button.vue'
import Badge from '@/components/ui/badge/Badge.vue'
import { parseRoomIdQuery } from '../utils/roomScope'


const { t } = useI18n()
const route = useRoute()

const roomId = computed<number | undefined>(() => parseRoomIdQuery(route.query.roomId))

const loading = ref(false)
const logs = ref<TShockLog[]>([])
const searchUsername = ref('')

const pagination = reactive({
  current: 1,
  pageSize: 50,
  total: 0
})

const loadLogs = async () => {
  loading.value = true
  try {
    const res = await getTShockLogs({
      page: pagination.current,
      pageSize: pagination.pageSize,
      username: searchUsername.value,
      roomId: roomId.value
    })
    if (res.success) {
      logs.value = res.data?.logs || []
      pagination.total = res.data?.total || 0
    } else {
      message.error(res.error || t('pluginServer.getLogsFailed'))
    }
  } catch (error: any) {
    message.error(error.message)
  } finally {
    loading.value = false
  }
}

const changePage = (page: number) => {
  if (page < 1) return
  pagination.current = page
  loadLogs()
}

onMounted(() => {
  loadLogs()
})
</script>
