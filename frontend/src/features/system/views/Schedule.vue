<template>
  <div class="page-view">
    <!-- Header -->
    <div class="page-header">
      <div>
        <h1 class="page-header__title">{{ t('schedule.title') }}</h1>
        <p class="page-header__description">{{ t('schedule.subtitle') }}</p>
      </div>
      <div class="page-header__actions">
        <Button @click="showCreateModal">
          <Plus class="w-4 h-4 mr-2" /> {{ t('schedule.createTask') }}
        </Button>
      </div>
    </div>

    <!-- Loading State -->
    <div v-if="loading && schedules.length === 0" class="flex items-center justify-center py-24">
      <Loader2 class="w-8 h-8 animate-spin text-primary" />
    </div>

    <!-- Empty State -->
    <div v-else-if="schedules.length === 0" class="flex flex-col items-center justify-center py-24 bg-card/40 backdrop-blur-md rounded-xl border border-border border-dashed">
      <div class="w-16 h-16 bg-secondary rounded-full flex items-center justify-center mb-6">
        <Clock class="w-8 h-8 text-muted-foreground" />
      </div>
      <h3 class="text-lg font-semibold mb-1">{{ t('schedule.noTasks') }}</h3>
      <p class="text-sm text-muted-foreground mb-6">{{ t('schedule.noTasksDesc') }}</p>
      <Button @click="showCreateModal">{{ t('schedule.createTask') }}</Button>
    </div>

    <!-- Schedules List -->
    <Card v-else class="bg-card/40 backdrop-blur-md overflow-hidden border-border">
      <div class="overflow-x-auto custom-scrollbar">
        <table class="w-full text-left text-sm whitespace-nowrap">
          <thead class="bg-muted/50 text-muted-foreground font-medium text-xs uppercase tracking-wider">
            <tr>
              <th class="px-6 py-4 border-b border-border w-16">{{ t('common.enable') }}</th>
              <th class="px-6 py-4 border-b border-border">{{ t('schedule.taskName') }}</th>
              <th class="px-6 py-4 border-b border-border">{{ t('common.status') }}</th>
              <th class="px-6 py-4 border-b border-border">{{ t('schedule.cronExpr') }}</th>
              <th class="px-6 py-4 border-b border-border">{{ t('schedule.targetRoom') }}</th>
              <th class="px-6 py-4 border-b border-border">{{ t('schedule.actionType') }}</th>
              <th class="px-6 py-4 border-b border-border text-right">{{ t('common.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border">
            <tr v-for="schedule in schedules" :key="schedule.id" class="hover:bg-muted/30 transition-colors" :class="{'opacity-60': !schedule.enabled}">
              <td class="px-6 py-4">
                <Switch 
                  :model-value="schedule.enabled" 
                  @change="(val) => handleToggleStatus(schedule, val)" 
                />
              </td>
              <td class="px-6 py-4">
                <div class="flex flex-col max-w-[200px] truncate">
                  <span class="font-medium text-foreground truncate" :title="schedule.name">{{ schedule.name }}</span>
                  <span class="text-xs text-muted-foreground mt-0.5" v-if="getTaskRoomId(schedule)">{{ t('schedule.roomId', { id: getTaskRoomId(schedule) }) }}</span>
                  <span class="text-xs text-muted-foreground mt-0.5" v-else>{{ t('schedule.allRooms') }}</span>
                </div>
              </td>
              <td class="px-6 py-4">
                <Badge :variant="schedule.enabled ? 'success' : 'secondary'" class="font-normal">
                  {{ schedule.enabled ? t('schedule.enabled') : t('schedule.disabled') }}
                </Badge>
              </td>
              <td class="px-6 py-4 font-mono text-xs text-muted-foreground">
                {{ schedule.cronExpression }}
              </td>
              <td class="px-6 py-4 text-xs text-muted-foreground">
                {{ getTaskRoomId(schedule) ? t('schedule.roomId', { id: getTaskRoomId(schedule) }) : t('schedule.allRooms') }}
              </td>
              <td class="px-6 py-4">
                <div class="flex items-center gap-2">
                  <Badge :variant="getActionBadgeVariant(schedule.type)">
                    {{ getActionTypeName(schedule.type) }}
                  </Badge>
                  <span class="text-xs text-muted-foreground max-w-[120px] truncate" :title="getTaskPayload(schedule)" v-if="['broadcast', 'custom_command'].includes(schedule.type)">
                    {{ getTaskPayload(schedule) }}
                  </span>
                </div>
              </td>
              <td class="px-6 py-4 text-right">
                <div class="flex justify-end gap-2">
                  <Button variant="outline" size="sm" @click="handleRunNow(schedule)">
                     <Play class="w-3.5 h-3.5" />
                  </Button>
                  <Button size="icon" variant="ghost" class="h-8 w-8 text-muted-foreground hover:text-foreground" :title="t('common.edit')" @click="showEditModal(schedule)">
                    <Edit2 class="w-4 h-4" />
                  </Button>
                  <Button size="icon" variant="ghost" class="h-8 w-8 text-destructive hover:text-destructive hover:bg-destructive/10" :title="t('common.delete')" @click="handleDelete(schedule)">
                    <Trash2 class="w-4 h-4" />
                  </Button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </Card>

    <!-- Create/Edit Modal -->
    <Dialog v-model="modalVisible" :title="isEditMode ? t('schedule.editTask') : t('schedule.createTask')" class="sm:max-w-xl">
      <div class="space-y-6">
        <div class="grid grid-cols-2 gap-4">
          <div class="space-y-2 col-span-2">
            <label class="text-sm font-medium">{{ t('schedule.taskName') }}</label>
            <input 
              v-model="formData.name" 
              type="text" 
              :placeholder="t('schedule.taskNamePlaceholder')"
              class="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            />
          </div>

          <div class="space-y-2">
            <label class="text-sm font-medium">{{ t('schedule.targetRoom') }} <span class="text-muted-foreground font-normal">({{ t('schedule.targetRoomOpt') }})</span></label>
            <select
              v-model="formData.roomId"
              class="flex h-10 w-full items-center justify-between rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background focus:outline-none focus:ring-2 focus:ring-ring disabled:cursor-not-allowed disabled:opacity-50"
            >
              <option :value="null">{{ t('schedule.allRooms') }}</option>
              <option v-for="room in rooms" :key="room.id" :value="room.id">
                {{ t('schedule.roomId', { id: room.id }) }} - {{ room.name }}
              </option>
            </select>
          </div>

          <div class="space-y-2">
            <label class="text-sm font-medium">{{ t('schedule.cronExpr') }}</label>
            <input 
              v-model="formData.cronExpression" 
              type="text" 
              :placeholder="t('schedule.cronPlaceholder')"
              class="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 font-mono text-sm ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            />
            <div class="text-[10px] text-muted-foreground flex gap-3 mt-1">
              <span>{{ t('schedule.cronHint') }}</span>
              <span>{{ t('schedule.cronHint2') }}</span>
              <span>{{ t('schedule.cronHint3') }}</span>
            </div>
          </div>

          <div class="space-y-2">
            <label class="text-sm font-medium">{{ t('schedule.actionType') }}</label>
            <select
              v-model="formData.type"
              class="flex h-10 w-full items-center justify-between rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background focus:outline-none focus:ring-2 focus:ring-ring disabled:cursor-not-allowed disabled:opacity-50"
            >
              <option value="backup">{{ t('schedule.backup') }}</option>
              <option value="restart">{{ t('schedule.restart') }}</option>
              <option value="cleanup_backup">{{ t('schedule.cleanupBackup') }}</option>
              <option value="cleanup_log">{{ t('schedule.cleanupLog') }}</option>
              <option value="broadcast">{{ t('schedule.broadcast') }}</option>
              <option value="custom_command">{{ t('schedule.command') }}</option>
            </select>
          </div>

          <div v-if="formData.type === 'broadcast' || formData.type === 'custom_command'" class="space-y-2 col-span-2">
            <label class="text-sm font-medium">{{ t('schedule.payload') }}</label>
            <input 
              v-model="formData.payload"
              type="text" 
              :placeholder="t('schedule.payloadPlaceholder')"
              class="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            />
            <p class="text-[10px] text-muted-foreground">{{ t('schedule.payloadHint') }}</p>
          </div>

          <div v-if="formData.type === 'cleanup_backup' || formData.type === 'cleanup_log'" class="space-y-2">
            <label class="text-sm font-medium">{{ t('schedule.daysToKeep') }}</label>
            <input
              v-model.number="formData.daysToKeep"
              type="number"
              min="1"
              class="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            />
          </div>

          <div class="flex items-center gap-3 pt-2">
            <Switch v-model="formData.enabled" />
            <label class="text-sm font-medium">{{ t('schedule.enableNow') }}</label>
          </div>
        </div>
      </div>
      <template #footer>
        <Button variant="outline" @click="modalVisible = false">{{ t('common.cancel') }}</Button>
        <Button @click="handleSave" :loading="saving">{{ isEditMode ? t('schedule.saveChanges') : t('schedule.createTask') }}</Button>
      </template>
    </Dialog>
  </div>
</template>

<script setup lang="ts">
import { message } from '@/components/ui/toast'
import { confirmDialog } from '@/components/ui/confirm'
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { Clock, Plus, Trash2, Edit2, Play, Loader2 } from 'lucide-vue-next'
import { getRooms } from '@/api/room'
import {
  createTask,
  deleteTask,
  executeTask,
  getTasks,
  toggleTask,
  updateTask,
  type ScheduledTask
} from '@/api/task'

import Card from '@/components/ui/card/Card.vue'
import Button from '@/components/ui/button/Button.vue'
import Badge from '@/components/ui/badge/Badge.vue'
import Dialog from '@/components/ui/dialog/Dialog.vue'
import Switch from '@/components/ui/switch/Switch.vue'

const { t } = useI18n()

type TaskType = 'backup' | 'restart' | 'cleanup_backup' | 'cleanup_log' | 'broadcast' | 'custom_command'

interface TaskParams {
  roomId?: number
  roomIds?: number[]
  command?: string
  message?: string
  daysToKeep?: number
  backupType?: string
  note?: string
}

interface TaskForm {
  id: number | undefined
  name: string
  roomId: number | null
  cronExpression: string
  type: TaskType
  payload: string
  daysToKeep: number
  enabled: boolean
}

const schedules = ref<ScheduledTask[]>([])
const rooms = ref<any[]>([])
const loading = ref(false)

// Modal state
const modalVisible = ref(false)
const saving = ref(false)
const isEditMode = ref(false)
const formData = ref<TaskForm>({
  id: undefined,
  name: '',
  roomId: null as number | null,
  cronExpression: '0 0 0 * * *',
  type: 'backup',
  payload: '',
  daysToKeep: 7,
  enabled: true
})

const parseParams = (task: ScheduledTask): TaskParams => {
  if (!task.params) return {}
  if (typeof task.params === 'object') return task.params as unknown as TaskParams
  try {
    const parsed = JSON.parse(task.params)
    return parsed && typeof parsed === 'object' ? parsed : {}
  } catch {
    return {}
  }
}

const getTaskRoomId = (task: ScheduledTask) => {
  const params = parseParams(task)
  return params.roomId || params.roomIds?.[0] || null
}

const getTaskPayload = (task: ScheduledTask) => {
  const params = parseParams(task)
  return params.command || params.message || ''
}

const loadData = async () => {
  loading.value = true
  try {
    const [schedulesRes, roomsRes] = await Promise.all([
      getTasks(),
      getRooms()
    ])
    if (schedulesRes.success) schedules.value = schedulesRes.data || []
    if (roomsRes.success) rooms.value = roomsRes.data || []
  } catch (error) {
    console.error('Failed to load schedule data', error)
  } finally {
    loading.value = false
  }
}

const showCreateModal = () => {
  isEditMode.value = false
  formData.value = {
    id: undefined,
    name: '',
    roomId: null,
    cronExpression: '0 0 0 * * *',
    type: 'backup',
    payload: '',
    daysToKeep: 7,
    enabled: true
  }
  modalVisible.value = true
}

const showEditModal = (item: ScheduledTask) => {
  const params = parseParams(item)
  isEditMode.value = true
  formData.value = {
    id: item.id,
    name: item.name,
    roomId: params.roomId || params.roomIds?.[0] || null,
    cronExpression: item.cronExpression,
    type: item.type as TaskType,
    payload: params.command || params.message || '',
    daysToKeep: params.daysToKeep || 7,
    enabled: item.enabled
  }
  modalVisible.value = true
}

const buildParams = (): TaskParams => {
  const params: TaskParams = {}
  if (formData.value.type === 'backup') {
    if (formData.value.roomId) params.roomIds = [formData.value.roomId]
    params.backupType = 'full'
  } else if (formData.value.roomId) {
    params.roomId = formData.value.roomId
  }

  if (formData.value.type === 'broadcast') params.message = formData.value.payload.trim()
  if (formData.value.type === 'custom_command') params.command = formData.value.payload.trim()
  if (formData.value.type === 'cleanup_backup' || formData.value.type === 'cleanup_log') {
    params.daysToKeep = formData.value.daysToKeep
  }
  return params
}

const handleSave = async () => {
  if (!formData.value.name.trim() || !formData.value.cronExpression.trim()) {
    message.error(t('schedule.nameRequired'))
    return
  }

  if (formData.value.cronExpression.trim().split(/\s+/).length !== 6) {
    message.error(t('schedule.cronInvalid'))
    return
  }

  if (['restart', 'broadcast', 'custom_command'].includes(formData.value.type) && !formData.value.roomId) {
    message.error(t('schedule.roomRequired'))
    return
  }

  if (['broadcast', 'custom_command'].includes(formData.value.type) && !formData.value.payload.trim()) {
    message.error(t('schedule.payloadRequired'))
    return
  }

  if (['cleanup_backup', 'cleanup_log'].includes(formData.value.type) && formData.value.daysToKeep < 1) {
    message.error(t('schedule.daysRequired'))
    return
  }

  const payload = {
    name: formData.value.name.trim(),
    type: formData.value.type,
    cronExpression: formData.value.cronExpression.trim(),
    params: buildParams(),
    enabled: formData.value.enabled
  }

  saving.value = true
  try {
    if (isEditMode.value) {
      const res = await updateTask(formData.value.id!, payload)
      if (res.success) {
        message.success(t('schedule.updateSuccess'))
        modalVisible.value = false
        await loadData()
      } else {
        message.error(res.message || res.error || t('common.error'))
      }
    } else {
      const res = await createTask(payload)
      if (res.success) {
        message.success(t('schedule.saveSuccess'))
        modalVisible.value = false
        await loadData()
      } else {
        message.error(res.message || res.error || t('common.error'))
      }
    }
  } catch (error: any) {
    message.error(error.message || t('common.error'))
  } finally {
    saving.value = false
  }
}

const handleDelete = async (item: ScheduledTask) => {
  if (await confirmDialog({ title: t('common.delete'), description: t('schedule.deleteConfirm', { name: item.name }), variant: 'destructive' })) {
    try {
      const res = await deleteTask(item.id)
      if (res.success) {
        message.success(t('schedule.deleteSuccess'))
        await loadData()
      } else {
        message.error(res.message || res.error || t('common.error'))
      }
    } catch (error: any) {
      message.error(error.message || t('common.error'))
    }
  }
}

const handleToggleStatus = async (item: ScheduledTask, newValue: boolean) => {
  item.enabled = newValue // Optimistic UI update
  try {
    const res = await toggleTask(item.id, newValue)
    if (!res.success) {
      item.enabled = !newValue
      message.error(res.message || res.error || t('schedule.toggleFailed'))
    }
  } catch (error: any) {
    item.enabled = !newValue // Revert
    message.error(error.message || t('schedule.toggleFailed'))
  }
}

const handleRunNow = async (item: ScheduledTask) => {
  if (await confirmDialog({ description: t('schedule.runConfirm', { name: item.name }) })) {
    try {
      const res = await executeTask(item.id)
      if (res.success) {
        message.success(t('schedule.runSuccess'))
      } else {
        message.error(res.message || res.error || t('schedule.runFailed'))
      }
    } catch (error: any) {
      message.error(error.message || t('schedule.runFailed'))
    }
  }
}

const formatDate = (dateStr: string) => {
  if (!dateStr) return '-'
  return new Date(dateStr).toLocaleString()
}

const getActionTypeName = (type: string) => {
  const map: Record<string, string> = {
    'backup': t('schedule.backup'),
    'restart': t('schedule.restart'),
    'cleanup_backup': t('schedule.cleanupBackup'),
    'cleanup_log': t('schedule.cleanupLog'),
    'broadcast': t('schedule.broadcast'),
    'custom_command': t('schedule.command')
  }
  return map[type] || type
}

const getActionBadgeVariant = (type: string) => {
  const map: Record<string, 'default' | 'secondary' | 'destructive' | 'outline' | 'success' | 'warning'> = {
    'backup': 'default',
    'restart': 'warning',
    'cleanup_backup': 'secondary',
    'cleanup_log': 'secondary',
    'broadcast': 'success',
    'custom_command': 'outline'
  }
  return map[type] || 'secondary'
}

onMounted(() => {
  loadData()
})
</script>

<style scoped>
.custom-scrollbar::-webkit-scrollbar {
  width: 6px;
  height: 6px;
}
.custom-scrollbar::-webkit-scrollbar-track {
  background: transparent;
}
.custom-scrollbar::-webkit-scrollbar-thumb {
  @apply bg-border rounded-full;
}
</style>
