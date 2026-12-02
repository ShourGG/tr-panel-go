<template>
  <div class="page-view">
    <!-- Toolbar -->
    <div class="page-header rounded-lg border border-border bg-card/40 p-4 shadow-sm">
      <div class="flex flex-wrap items-center gap-3">
        <!-- Filter Type -->
        <select 
          v-model="filterType"
          @change="loadBans"
          class="bg-background border border-border text-foreground text-sm rounded-lg focus:ring-primary focus:border-primary block p-2.5"
        >
          <option value="">{{ t('pluginServer.allTypes') }}</option>
          <option value="ip">{{ t('pluginServer.ipBan') }}</option>
          <option value="uuid">{{ t('pluginServer.uuidBan') }}</option>
          <option value="name">{{ t('pluginServer.nameBan') }}</option>
          <option value="acc">{{ t('pluginServer.accBan') }}</option>
        </select>
        
        <!-- Active Only Toggle -->
        <label class="flex items-center gap-2 cursor-pointer text-sm text-foreground">
          <input 
            type="checkbox" 
            v-model="activeOnly" 
            @change="loadBans"
            class="w-4 h-4 text-primary bg-background border-border rounded focus:ring-primary focus:ring-2"
          >
          <span>{{ t('pluginServer.activeOnly') }}</span>
        </label>
      </div>

      <div class="flex items-center gap-3">
        <Button variant="outline" @click="loadBans" :disabled="loading">
          <RefreshCw class="w-4 h-4 mr-2" :class="{ 'animate-spin': loading }" />
          {{ t('pluginServer.refresh') }}
        </Button>
        <Button @click="showAddModal">
          <Plus class="w-4 h-4 mr-2" />
          {{ t('pluginServer.addBan') }}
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
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.banTarget') }}</th>
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.reason') }}</th>
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.executor') }}</th>
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.banTime') }}</th>
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.expireTime') }}</th>
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.statusLabel') }}</th>
              <th class="px-4 py-3 font-medium text-right">{{ t('pluginServer.operation') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border">
            <tr v-if="loading && bans.length === 0">
              <td colspan="8" class="px-4 py-8 text-center text-muted-foreground">
                <Loader2 class="w-6 h-6 animate-spin mx-auto mb-2" />
                {{ t('pluginServer.loading') }}
              </td>
            </tr>
            <tr v-else-if="bans.length === 0">
              <td colspan="8" class="px-4 py-8 text-center text-muted-foreground">
                {{ t('pluginServer.noBanRecords') }}
              </td>
            </tr>
            <tr v-for="record in bans" :key="record.ticketNumber" class="hover:bg-muted/30 transition-colors">
              <td class="px-4 py-3 font-medium">#{{ record.ticketNumber }}</td>
              <td class="px-4 py-3">
                <div class="flex flex-col gap-1">
                  <div class="flex items-center">
                    <Badge :variant="getBanTypeBadgeVariant(record.banType)">
                      {{ record.banType?.toUpperCase() || t('pluginServer.unknown') }}
                    </Badge>
                  </div>
                  <span class="text-xs text-muted-foreground font-mono">{{ record.identifier }}</span>
                </div>
              </td>
              <td class="px-4 py-3 max-w-[200px] truncate" :title="record.reason">
                {{ record.reason || '-' }}
              </td>
              <td class="px-4 py-3">{{ record.banningUser }}</td>
              <td class="px-4 py-3 text-muted-foreground">{{ record.dateStr || '-' }}</td>
              <td class="px-4 py-3 text-muted-foreground">{{ record.expirationStr || t('pluginServer.permanent') }}</td>
              <td class="px-4 py-3">
                <Badge :variant="record.isActive ? 'destructive' : 'secondary'">
                  {{ record.isActive ? t('pluginServer.active') : t('pluginServer.expired') }}
                </Badge>
              </td>
              <td class="px-4 py-3 text-right">
                <Button 
                  v-if="record.isActive"
                  variant="destructive" 
                  size="sm" 
                  @click="handleUnban(record)"
                >
                  <Unlock class="w-3 h-3 mr-1" />
                  {{ t('pluginServer.unban') }}
                </Button>
                <span v-else class="text-muted-foreground text-sm">-</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      
      <!-- Pagination -->
      <div class="flex items-center justify-between px-4 py-3 border-t border-border bg-muted/20" v-if="pagination.total > 0">
        <span class="text-sm text-muted-foreground">
          {{ t('pluginServer.totalRecords', { n: pagination.total }) }}
        </span>
        <div class="flex items-center gap-2">
          <Button 
            variant="outline" 
            size="sm" 
            :disabled="pagination.current === 1 || loading"
            @click="changePage(pagination.current - 1)"
          >
            {{ t('pluginServer.prevPage') }}
          </Button>
          <span class="text-sm px-2 text-foreground">
            {{ pagination.current }} / {{ Math.ceil(pagination.total / pagination.pageSize) }}
          </span>
          <Button 
            variant="outline" 
            size="sm" 
            :disabled="pagination.current >= Math.ceil(pagination.total / pagination.pageSize) || loading"
            @click="changePage(pagination.current + 1)"
          >
            {{ t('pluginServer.nextPage') }}
          </Button>
        </div>
      </div>
    </div>

    <!-- Add Ban Modal -->
    <Dialog v-model="addModalVisible" :title="t('pluginServer.addBanTitle')">
      <div class="space-y-4 py-4">
        <div class="space-y-2">
          <label class="text-sm font-medium text-foreground">{{ t('pluginServer.banType') }}</label>
          <div class="flex gap-4">
            <label class="flex items-center gap-2 cursor-pointer text-sm">
              <input type="radio" v-model="addForm.type" value="ip" class="text-primary focus:ring-primary bg-background border-border">
              <span>{{ t('pluginServer.ipAddress') }}</span>
            </label>
            <label class="flex items-center gap-2 cursor-pointer text-sm">
              <input type="radio" v-model="addForm.type" value="uuid" class="text-primary focus:ring-primary bg-background border-border">
              <span>{{ t('pluginServer.uuid') }}</span>
            </label>
            <label class="flex items-center gap-2 cursor-pointer text-sm">
              <input type="radio" v-model="addForm.type" value="name" class="text-primary focus:ring-primary bg-background border-border">
              <span>{{ t('pluginServer.characterName') }}</span>
            </label>
            <label class="flex items-center gap-2 cursor-pointer text-sm">
              <input type="radio" v-model="addForm.type" value="acc" class="text-primary focus:ring-primary bg-background border-border">
              <span>{{ t('pluginServer.accountName') }}</span>
            </label>
          </div>
        </div>

        <div class="space-y-2">
          <label class="text-sm font-medium text-foreground">{{ t('pluginServer.banTargetLabel') }}</label>
          <input 
            v-model="addForm.target" 
            type="text" 
            :placeholder="t('pluginServer.banTargetPlaceholder')"
            class="w-full bg-background border border-border rounded-lg px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-primary/50"
          >
        </div>

        <div class="space-y-2">
          <label class="text-sm font-medium text-foreground">{{ t('pluginServer.banReason') }}</label>
          <textarea 
            v-model="addForm.reason" 
            rows="3"
            :placeholder="t('pluginServer.banReasonPlaceholder')"
            class="w-full bg-background border border-border rounded-lg px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-primary/50 resize-none"
          ></textarea>
        </div>

        <div class="space-y-2">
          <label class="text-sm font-medium text-foreground">{{ t('pluginServer.banDuration') }}</label>
          <div class="flex gap-4 mb-2">
            <label class="flex items-center gap-2 cursor-pointer text-sm">
              <input type="radio" v-model="addForm.durationType" value="permanent" class="text-primary focus:ring-primary bg-background border-border">
              <span>{{ t('pluginServer.permanentBan') }}</span>
            </label>
            <label class="flex items-center gap-2 cursor-pointer text-sm">
              <input type="radio" v-model="addForm.durationType" value="temporary" class="text-primary focus:ring-primary bg-background border-border">
              <span>{{ t('pluginServer.temporaryBan') }}</span>
            </label>
          </div>
          <div v-if="addForm.durationType === 'temporary'" class="flex items-center gap-2">
            <input 
              v-model.number="addForm.duration" 
              type="number" 
              min="1"
              class="w-full bg-background border border-border rounded-lg px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-primary/50"
            >
            <span class="text-sm text-muted-foreground whitespace-nowrap">{{ t('pluginServer.minutes') }}</span>
          </div>
        </div>

        <div class="space-y-2">
          <label class="text-sm font-medium text-foreground">{{ t('pluginServer.executorLabel') }}</label>
          <input 
            v-model="addForm.banningUser" 
            type="text" 
            :placeholder="t('pluginServer.executorPlaceholder')"
            class="w-full bg-background border border-border rounded-lg px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-primary/50"
          >
        </div>
      </div>
      
      <template #footer>
        <div class="flex justify-end gap-3 pt-4">
          <Button variant="outline" @click="addModalVisible = false">{{ t('pluginServer.cancel') }}</Button>
          <Button @click="handleAdd" :disabled="addLoading">
            <Loader2 v-if="addLoading" class="w-4 h-4 mr-2 animate-spin" />
            {{ t('pluginServer.confirmBan') }}
          </Button>
        </div>
      </template>
    </Dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, reactive, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { message } from '@/components/ui/toast'
import { confirmDialog } from '@/components/ui/confirm'
import { RefreshCw, Plus, Unlock, Loader2 } from 'lucide-vue-next'
import { getTShockBans, addTShockBan, removeTShockBan, type TShockBan } from '@/api/tshockDb'

import Button from '@/components/ui/button/Button.vue'
import Dialog from '@/components/ui/dialog/Dialog.vue'
import Badge from '@/components/ui/badge/Badge.vue'
import { parseRoomIdQuery } from '../utils/roomScope'

const emit = defineEmits(['refresh-stats'])
const { t } = useI18n()
const route = useRoute()

const roomId = computed<number | undefined>(() => parseRoomIdQuery(route.query.roomId))

const loading = ref(false)
const bans = ref<TShockBan[]>([])
const filterType = ref('')
const activeOnly = ref(true)

const pagination = reactive({
  current: 1,
  pageSize: 20,
  total: 0
})

const addModalVisible = ref(false)
const addLoading = ref(false)
const addForm = reactive({
  type: 'ip',
  target: '',
  reason: '',
  durationType: 'permanent',
  duration: 60,
  banningUser: 'Admin'
})

const loadBans = async () => {
  loading.value = true
  try {
    const res = await getTShockBans({
      page: pagination.current,
      pageSize: pagination.pageSize,
      activeOnly: activeOnly.value,
      banType: filterType.value,
      roomId: roomId.value
    })
    if (res.success) {
      bans.value = res.data.bans || []
      pagination.total = res.data.total
    }
  } catch (error: any) {
    message.error(t('pluginServer.loadFailed') + error.message)
  } finally {
    loading.value = false
  }
}

const changePage = (page: number) => {
  if (page < 1 || page > Math.ceil(pagination.total / pagination.pageSize)) return
  pagination.current = page
  loadBans()
}

const showAddModal = () => {
  addForm.type = 'ip'
  addForm.target = ''
  addForm.reason = ''
  addForm.durationType = 'permanent'
  addForm.duration = 60
  addForm.banningUser = 'Admin'
  addModalVisible.value = true
}

const handleAdd = async () => {
  if (!addForm.target || !addForm.reason) {
    message.error(t('pluginServer.fillComplete'))
    return
  }

  addLoading.value = true
  try {
    const identifier = `${addForm.type}:${addForm.target}`
    const duration = addForm.durationType === 'permanent' ? 0 : addForm.duration
    const res = await addTShockBan({
      identifier,
      reason: addForm.reason,
      banningUser: addForm.banningUser,
      duration
    }, roomId.value)
    if (res.success) {
      message.success(t('pluginServer.banSuccess'))
      addModalVisible.value = false
      loadBans()
      emit('refresh-stats')
    } else {
      message.error(res.error || t('pluginServer.banFailed'))
    }
  } catch (error: any) {
    message.error(t('pluginServer.banFailed') + ': ' + error.message)
  } finally {
    addLoading.value = false
  }
}

const handleUnban = async (record: TShockBan) => {
  if (!(await confirmDialog({ description: t('pluginServer.confirmUnban') }))) return
  try {
    const res = await removeTShockBan(record.ticketNumber, roomId.value)
    if (res.success) {
      message.success(t('pluginServer.unbanSuccess'))
      loadBans()
      emit('refresh-stats')
    } else {
      message.error(res.error || t('pluginServer.unbanFailed'))
    }
  } catch (error: any) {
    message.error(t('pluginServer.unbanFailed') + ': ' + error.message)
  }
}

const getBanTypeBadgeVariant = (type: string) => {
  const map: Record<string, any> = {
    ip: 'destructive',
    uuid: 'warning',
    name: 'default',
    acc: 'secondary'
  }
  return map[type] || 'default'
}

onMounted(() => {
  loadBans()
})
</script>
