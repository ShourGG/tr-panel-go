<template>
  <div class="page-view">
    <div class="page-header">
      <div>
        <h1 class="page-header__title">{{ t('backup.title') }}</h1>
        <p class="page-header__description">{{ t('backup.subtitle') }}</p>
      </div>
      <div class="page-header__actions">
        <input type="file" ref="fileInput" class="hidden" accept=".zip" @change="handleFileUploadChange" />
        <Button variant="outline" @click="triggerUpload" :loading="uploading">
          <Upload class="w-4 h-4 mr-2" /> {{ t('backup.upload') }}
        </Button>
        <Button @click="handleCreateBackup" :loading="creating">
          <Plus class="w-4 h-4 mr-2" /> {{ t('backup.create') }}
        </Button>
      </div>
    </div>

    <div v-if="loading && backups.length === 0" class="flex items-center justify-center py-24">
      <Loader2 class="w-8 h-8 animate-spin text-primary" />
    </div>

    <div
      v-else-if="backups.length === 0"
      class="flex flex-col items-center justify-center py-24 bg-card/40 backdrop-blur-md rounded-xl border border-border border-dashed"
    >
      <div class="w-16 h-16 bg-secondary rounded-full flex items-center justify-center mb-6">
        <Database class="w-8 h-8 text-muted-foreground" />
      </div>
      <h3 class="text-lg font-semibold mb-1">{{ t('backup.noBackups') }}</h3>
      <p class="text-sm text-muted-foreground mb-6">{{ t('backup.createToProtect') }}</p>
      <Button @click="handleCreateBackup">{{ t('backup.create') }}</Button>
    </div>

    <Card v-else class="bg-card/40 backdrop-blur-md overflow-hidden border-border">
      <div class="overflow-x-auto custom-scrollbar">
        <table class="w-full text-left text-sm whitespace-nowrap">
          <thead class="bg-muted/50 text-muted-foreground font-medium text-xs uppercase tracking-wider">
            <tr>
              <th class="px-6 py-4 border-b border-border">{{ t('backup.nameSource') }}</th>
              <th class="px-6 py-4 border-b border-border">{{ t('backup.serverType') }}</th>
              <th class="px-6 py-4 border-b border-border">{{ t('backup.file') }}</th>
              <th class="px-6 py-4 border-b border-border">{{ t('backup.size') }}</th>
              <th class="px-6 py-4 border-b border-border">{{ t('common.time') }}</th>
              <th class="px-6 py-4 border-b border-border text-right">{{ t('common.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border">
            <tr v-for="backup in backups" :key="backup.id" class="hover:bg-muted/30 transition-colors">
              <td class="px-6 py-4 align-top">
                <div class="flex items-start gap-3">
                  <div class="w-8 h-8 rounded bg-primary/10 text-primary flex items-center justify-center shrink-0 mt-0.5">
                    <Archive class="w-4 h-4" />
                  </div>
                  <div class="flex flex-col max-w-[260px] sm:max-w-sm truncate">
                    <span class="font-medium text-foreground truncate" :title="backup.name">{{ backup.name }}</span>
                    <div class="flex items-center gap-2 mt-1 text-xs text-muted-foreground flex-wrap">
                      <span v-if="backup.roomId" class="font-mono bg-secondary px-1 py-0.5 rounded">
                        {{ t('schedule.roomId', { id: backup.roomId }) }}
                      </span>
                      <span class="truncate">{{ backup.roomName || t('backup.unknownRoom') }}</span>
                    </div>
                    <div class="flex flex-wrap gap-2 mt-2">
                      <Badge variant="outline">{{ getMetadataSourceLabel(backup.metadataSource) }}</Badge>
                      <Badge
                        v-if="backup.uploadStatus"
                        :variant="getUploadStatusBadgeVariant(backup.uploadStatus)"
                      >
                        {{ getUploadStatusLabel(backup.uploadStatus) }}
                      </Badge>
                    </div>
                    <div
                      v-if="backup.lastVerifiedAt || backup.uploadError || backup.remoteUrl"
                      class="text-[11px] text-muted-foreground mt-2 space-y-1"
                    >
                      <div v-if="backup.lastVerifiedAt">
                        {{ t('backup.lastVerifiedAt') }}: {{ formatDate(backup.lastVerifiedAt) }}
                      </div>
                      <a
                        v-if="backup.remoteUrl"
                        :href="backup.remoteUrl"
                        target="_blank"
                        rel="noreferrer"
                        class="text-primary hover:underline break-all"
                      >
                        {{ backup.remoteUrl }}
                      </a>
                      <div
                        v-if="backup.uploadError"
                        class="text-destructive break-all"
                        :title="backup.uploadError"
                      >
                        {{ backup.uploadError }}
                      </div>
                    </div>
                  </div>
                </div>
              </td>
              <td class="px-6 py-4 align-top">
                <Badge :variant="getServerTypeBadgeVariant(backup.serverType)">
                  {{ getServerTypeName(backup.serverType) }}
                </Badge>
              </td>
              <td
                class="px-6 py-4 font-mono text-xs text-muted-foreground truncate max-w-[180px] align-top"
                :title="backup.worldFile"
              >
                {{ backup.worldFile || '-' }}
              </td>
              <td class="px-6 py-4 text-muted-foreground align-top">
                {{ formatSize(backup.size) }}
              </td>
              <td class="px-6 py-4 text-muted-foreground align-top">
                {{ formatDate(backup.createdAt) }}
              </td>
              <td class="px-6 py-4 text-right align-top">
                <div class="flex justify-end gap-2 flex-wrap">
                  <Button size="sm" variant="default" class="h-8" @click="handleRestoreClick(backup)">
                    <RotateCcw class="w-3.5 h-3.5 mr-1.5" /> {{ t('backup.restore') }}
                  </Button>
                  <Button
                    v-if="canSyncRemote(backup)"
                    size="icon"
                    variant="ghost"
                    class="h-8 w-8 text-primary hover:text-primary hover:bg-primary/10"
                    :title="t('backup.remoteSync')"
                    :loading="isRowActionLoading(backup.id, 'sync')"
                    @click="handleSyncRemote(backup)"
                  >
                    <Upload class="w-4 h-4" />
                  </Button>
                  <Button
                    v-if="canVerifyRemote(backup)"
                    size="icon"
                    variant="ghost"
                    class="h-8 w-8 text-green-600 hover:text-green-600 hover:bg-green-500/10"
                    :title="t('backup.remoteVerify')"
                    :loading="isRowActionLoading(backup.id, 'verify')"
                    @click="handleVerifyRemote(backup)"
                  >
                    <CheckCircle2 class="w-4 h-4" />
                  </Button>
                  <Button
                    size="icon"
                    variant="ghost"
                    class="h-8 w-8 text-primary hover:text-primary hover:bg-primary/10"
                    :title="t('common.download')"
                    @click="handleDownload(backup)"
                  >
                    <Download class="w-4 h-4" />
                  </Button>
                  <Button
                    size="icon"
                    variant="ghost"
                    class="h-8 w-8 text-destructive hover:text-destructive hover:bg-destructive/10"
                    :title="t('common.delete')"
                    @click="handleDelete(backup)"
                  >
                    <Trash2 class="w-4 h-4" />
                  </Button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </Card>

    <Dialog v-model="createModalVisible" :title="t('backup.create')">
      <div class="space-y-4">
        <div class="space-y-2">
          <label class="text-sm font-medium">{{ t('backup.selectRoom') }}</label>
          <select
            v-model="createForm.roomId"
            class="flex h-10 w-full items-center justify-between rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background focus:outline-none focus:ring-2 focus:ring-ring disabled:cursor-not-allowed disabled:opacity-50"
          >
            <option :value="null" disabled>{{ t('backup.selectRoomPlaceholder') }}</option>
            <option v-for="room in rooms" :key="room.id" :value="room.id">
              {{ room.name }} ({{ t('schedule.roomId', { id: room.id }) }})
            </option>
          </select>
        </div>
      </div>
      <template #footer>
        <Button variant="outline" @click="createModalVisible = false">{{ t('common.cancel') }}</Button>
        <Button @click="handleCreateSubmit" :loading="creating" :disabled="!createForm.roomId">
          {{ t('backup.create') }}
        </Button>
      </template>
    </Dialog>

    <Dialog v-model="restoreModalVisible" :title="t('backup.restore')" class="sm:max-w-3xl" :close-on-outside="false">
      <div class="space-y-6">
        <div v-if="currentBackup" class="bg-muted/30 p-4 rounded-lg border border-border">
          <h4 class="text-sm font-medium mb-3 flex items-center gap-2">
            <Archive class="w-4 h-4 text-primary" /> {{ t('backup.fileInfo') }}
          </h4>
          <div class="grid grid-cols-1 sm:grid-cols-2 gap-3 text-sm">
            <div>
              <span class="text-muted-foreground">{{ t('backup.fileName') }}:</span>
              <span class="font-medium ml-1">{{ currentBackup.name }}</span>
            </div>
            <div>
              <span class="text-muted-foreground">{{ t('backup.serverType') }}:</span>
              <span class="font-medium ml-1">{{ getServerTypeName(currentBackup.serverType) }}</span>
            </div>
            <div>
              <span class="text-muted-foreground">{{ t('backup.originalRoom') }}:</span>
              <span class="font-medium ml-1">{{ currentBackup.roomName || t('backup.unknownRoom') }}</span>
            </div>
            <div>
              <span class="text-muted-foreground">{{ t('common.time') }}:</span>
              <span class="font-medium ml-1">{{ formatDate(currentBackup.createdAt) }}</span>
            </div>
          </div>
        </div>

        <div class="space-y-3">
          <label class="text-sm font-medium">{{ t('backup.selectTarget') }}</label>
          <p class="text-xs text-muted-foreground">{{ t('backup.selectTargetHint') }}</p>
          <div class="grid grid-cols-1 sm:grid-cols-2 gap-3 max-h-[220px] overflow-y-auto p-1 custom-scrollbar">
            <button
              v-for="room in restoreRooms"
              :key="room.id"
              type="button"
              class="border rounded-lg p-3 text-left transition-all"
              :class="[
                selectedRestoreRoomId === room.id ? 'border-primary bg-primary/5 ring-1 ring-primary' : 'border-border hover:border-primary/50',
                room.status !== 'stopped' ? 'opacity-80' : ''
              ]"
              @click="handleSelectRestoreRoom(room.id)"
            >
              <div class="flex items-center justify-between gap-2 mb-2">
                <span class="font-medium text-sm truncate" :title="room.name">{{ room.name }}</span>
                <Badge :variant="room.status === 'stopped' ? 'secondary' : 'warning'" class="text-[10px] px-1 py-0 h-4">
                  {{ room.status === 'stopped' ? t('backup.canRestore') : t('backup.needStop') }}
                </Badge>
              </div>
              <div class="flex items-center gap-2 text-xs text-muted-foreground flex-wrap">
                <span>{{ t('common.port') }}: {{ room.port }}</span>
                <Badge :variant="room.serverType === currentBackup?.serverType ? 'success' : 'outline'">
                  {{ getServerTypeName(room.serverType) }}
                </Badge>
              </div>
            </button>
          </div>
        </div>

        <div v-if="selectedRestoreRoom" class="space-y-4">
          <div v-if="checking" class="flex flex-col items-center justify-center py-10">
            <Loader2 class="w-8 h-8 animate-spin text-primary mb-4" />
            <p class="text-sm text-muted-foreground">{{ t('backup.checking') }}</p>
          </div>

          <div
            v-else-if="restoreCheckError"
            class="p-4 bg-destructive/10 text-destructive rounded-lg border border-destructive/20"
          >
            <div class="flex gap-3">
              <XCircle class="w-5 h-5 shrink-0 mt-0.5" />
              <div>
                <div class="font-medium text-sm mb-1">{{ t('backup.restoreFailed') }}</div>
                <p class="text-sm whitespace-normal break-words">{{ restoreCheckError }}</p>
              </div>
            </div>
          </div>

          <template v-else-if="restoreCheckResult">
            <div
              v-if="restoreCheckResult.fatalIssues.length > 0"
              class="p-4 bg-destructive/10 text-destructive rounded-lg border border-destructive/20"
            >
              <div class="flex gap-3">
                <XCircle class="w-5 h-5 shrink-0 mt-0.5" />
                <div>
                  <div class="font-medium text-sm mb-2">{{ t('backup.fatalIssues') }}</div>
                  <ul class="list-disc list-inside text-sm space-y-1">
                    <li v-for="issue in restoreCheckResult.fatalIssues" :key="issue">{{ issue }}</li>
                  </ul>
                </div>
              </div>
            </div>

            <div
              v-if="restoreCheckResult.warnings.length > 0"
              class="p-4 bg-amber-500/10 text-amber-700 dark:text-amber-400 rounded-lg border border-amber-500/20"
            >
              <div class="flex gap-3">
                <AlertTriangle class="w-5 h-5 shrink-0 mt-0.5" />
                <div>
                  <div class="font-medium text-sm mb-2">{{ t('backup.warnings') }}</div>
                  <ul class="list-disc list-inside text-sm space-y-1">
                    <li v-for="warning in restoreCheckResult.warnings" :key="warning">{{ warning }}</li>
                  </ul>
                </div>
              </div>
            </div>

            <div class="space-y-3">
              <h4 class="text-sm font-medium">{{ t('backup.analysis') }}</h4>
              <div
                v-for="check in restoreCheckResult.checks"
                :key="check.key"
                class="border border-border rounded-lg p-3 bg-background/80"
              >
                <div class="flex items-start justify-between gap-3">
                  <div class="min-w-0">
                    <div class="font-medium text-sm">{{ check.label }}</div>
                    <p class="text-xs text-muted-foreground mt-1 whitespace-normal break-words">
                      {{ check.detail }}
                    </p>
                  </div>
                  <Badge :variant="getAnalysisStatusVariant(check.status)">
                    {{ getAnalysisStatusLabel(check.status) }}
                  </Badge>
                </div>
              </div>
            </div>
          </template>
        </div>
      </div>

      <template #footer>
        <Button variant="outline" @click="restoreModalVisible = false">{{ t('common.cancel') }}</Button>
        <Button variant="destructive" :disabled="!canSubmitRestore" :loading="restoring" @click="handleRestore">
          {{ restoreSubmitLabel }}
        </Button>
      </template>
    </Dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  AlertTriangle,
  Archive,
  CheckCircle2,
  Database,
  Download,
  Loader2,
  Plus,
  RotateCcw,
  Trash2,
  Upload,
  XCircle,
} from 'lucide-vue-next'

import { message } from '@/components/ui/toast'
import { confirmDialog } from '@/components/ui/confirm'
import { getRooms } from '@/api/room'
import {
  analyzeBackup,
  createBackup,
  deleteBackup,
  downloadBackup,
  getBackups,
  restoreBackup,
  syncBackupToRemote,
  type BackupAnalysisCheck,
  type BackupRestoreAnalysis,
  type BackupSummary,
  type BackupUploadStatus,
  uploadBackup,
  verifyBackupRemote,
} from '@/api/backup'

import Card from '@/components/ui/card/Card.vue'
import Button from '@/components/ui/button/Button.vue'
import Badge from '@/components/ui/badge/Badge.vue'
import Dialog from '@/components/ui/dialog/Dialog.vue'

interface RoomItem {
  id: number
  name: string
  serverType: string
  status: string
  port: number
}

type RowAction = 'sync' | 'verify'

const { t } = useI18n()

const backups = ref<BackupSummary[]>([])
const rooms = ref<RoomItem[]>([])
const loading = ref(false)
const uploading = ref(false)
const fileInput = ref<HTMLInputElement | null>(null)
const rowActionKey = ref<string>('')

const createModalVisible = ref(false)
const creating = ref(false)
const createForm = ref<{ roomId: number | null }>({ roomId: null })

const restoreModalVisible = ref(false)
const checking = ref(false)
const restoring = ref(false)
const currentBackup = ref<BackupSummary | null>(null)
const restoreCheckResult = ref<BackupRestoreAnalysis | null>(null)
const restoreCheckError = ref('')
const selectedRestoreRoomId = ref<number | null>(null)

const selectedRestoreRoom = computed(() => {
  return rooms.value.find(room => room.id === selectedRestoreRoomId.value) || null
})

const restoreRooms = computed(() => {
  const currentServerType = currentBackup.value?.serverType || ''
  return [...rooms.value].sort((left, right) => {
    const leftRank = left.serverType === currentServerType ? 0 : 1
    const rightRank = right.serverType === currentServerType ? 0 : 1
    if (leftRank !== rightRank) {
      return leftRank - rightRank
    }
    return left.id - right.id
  })
})

const canSubmitRestore = computed(() => {
  if (!selectedRestoreRoom.value || !restoreCheckResult.value) {
    return false
  }
  return selectedRestoreRoom.value.status === 'stopped' && restoreCheckResult.value.canRestore && !checking.value
})

const restoreSubmitLabel = computed(() => {
  if (checking.value) {
    return t('backup.checking')
  }
  return t('backup.overwriteRestore')
})

const normalizeRestoreAnalysis = (analysis: BackupRestoreAnalysis): BackupRestoreAnalysis => ({
  ...analysis,
  fatalIssues: analysis.fatalIssues || [],
  warnings: analysis.warnings || [],
  checks: analysis.checks || [],
})

const loadData = async () => {
  loading.value = true
  try {
    const [backupsRes, roomsRes] = await Promise.all([getBackups(), getRooms()])
    if (backupsRes.success) {
      backups.value = backupsRes.data || []
    }
    if (roomsRes.success) {
      rooms.value = roomsRes.data || []
    }
  } catch (error) {
    console.error('Failed to load backup data', error)
  } finally {
    loading.value = false
  }
}

const handleCreateBackup = () => {
  createForm.value = { roomId: null }
  createModalVisible.value = true
}

const handleCreateSubmit = async () => {
  if (!createForm.value.roomId) {
    return
  }

  creating.value = true
  try {
    const res = await createBackup({
      roomId: createForm.value.roomId,
    })
    if (res.success) {
      message.success(t('backup.backupTriggered'))
      createModalVisible.value = false
      await loadData()
    }
  } catch (error: any) {
    message.error(error.message || t('common.error'))
  } finally {
    creating.value = false
  }
}

const triggerUpload = () => {
  fileInput.value?.click()
}

const handleFileUploadChange = async (event: Event) => {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) {
    return
  }

  uploading.value = true
  try {
    const res = await uploadBackup(file)
    if (res.success) {
      message.success(t('backup.backupTriggered'))
      await loadData()
    }
  } catch (error: any) {
    message.error(error.message || t('common.error'))
  } finally {
    uploading.value = false
    if (fileInput.value) {
      fileInput.value.value = ''
    }
  }
}

const handleDelete = async (backup: BackupSummary) => {
  if (!(await confirmDialog({ title: t('common.delete'), description: t('backup.deleteConfirm', { name: backup.name }), variant: 'destructive' }))) {
    return
  }

  try {
    const res = await deleteBackup(backup.id)
    if (res.success) {
      message.success(t('backup.deleteSuccess'))
      await loadData()
    }
  } catch (error: any) {
    message.error(error.message || t('common.error'))
  }
}

const handleDownload = async (backup: BackupSummary) => {
  try {
    await downloadBackup(backup.id, backup.name)
  } catch (error: any) {
    message.error(error.message || t('backup.downloadFailed'))
  }
}

const handleRestoreClick = async (backup: BackupSummary) => {
  currentBackup.value = backup
  restoreCheckResult.value = null
  restoreCheckError.value = ''
  restoreModalVisible.value = true

  const preferredRoom = rooms.value.find(room => room.id === backup.roomId)
  selectedRestoreRoomId.value = preferredRoom?.id || null
  if (preferredRoom) {
    await loadRestoreAnalysis(preferredRoom.id)
  }
}

const handleSelectRestoreRoom = async (roomId: number) => {
  selectedRestoreRoomId.value = roomId
  restoreCheckError.value = ''
  await loadRestoreAnalysis(roomId)
}

const loadRestoreAnalysis = async (targetRoomId: number) => {
  if (!currentBackup.value) {
    return
  }

  checking.value = true
  restoreCheckResult.value = null
  restoreCheckError.value = ''
  try {
    const res = await analyzeBackup(currentBackup.value.id, { targetRoomId })
    if (res.success) {
      restoreCheckResult.value = normalizeRestoreAnalysis(res.data)
    }
  } catch (error: any) {
    restoreCheckError.value = error.message || t('backup.restoreFailed')
    message.error(restoreCheckError.value)
  } finally {
    checking.value = false
  }
}

const handleRestore = async () => {
  if (!currentBackup.value || !selectedRestoreRoomId.value || !restoreCheckResult.value || !selectedRestoreRoom.value) {
    return
  }

  if (selectedRestoreRoom.value.status !== 'stopped') {
    message.warning(t('backup.needStopFirst'))
    return
  }

  if (!restoreCheckResult.value.canRestore) {
    message.warning(t('backup.restoreFailed'))
    return
  }

  const confirmMessage = restoreCheckResult.value.requiresForce
    ? t('backup.forceRestoreConfirm', { id: selectedRestoreRoom.value.id })
    : t('backup.restoreConfirm', { id: selectedRestoreRoom.value.id })
  if (!(await confirmDialog({ title: t('backup.restore'), description: confirmMessage, variant: restoreCheckResult.value.requiresForce ? 'destructive' : 'default' }))) {
    return
  }

  restoring.value = true
  try {
    const res = await restoreBackup(currentBackup.value.id, {
      targetRoomId: selectedRestoreRoomId.value,
      force: restoreCheckResult.value.requiresForce,
    })
    if (res.success) {
      message.success(t('backup.restoreSuccess'))
      restoreModalVisible.value = false
      await loadData()
    }
  } catch (error: any) {
    message.error(error.message || t('backup.restoreFailed'))
  } finally {
    restoring.value = false
  }
}

const handleSyncRemote = async (backup: BackupSummary) => {
  const actionKey = buildRowActionKey(backup.id, 'sync')
  rowActionKey.value = actionKey
  try {
    const res = await syncBackupToRemote(backup.id)
    if (res.success) {
      message.success(t('backup.remoteSyncSuccess'))
      await loadData()
    }
  } catch (error: any) {
    message.error(error.message || t('common.error'))
  } finally {
    rowActionKey.value = ''
  }
}

const handleVerifyRemote = async (backup: BackupSummary) => {
  const actionKey = buildRowActionKey(backup.id, 'verify')
  rowActionKey.value = actionKey
  try {
    const res = await verifyBackupRemote(backup.id)
    if (res.success) {
      message.success(t('backup.remoteVerifySuccess'))
      await loadData()
    }
  } catch (error: any) {
    message.error(error.message || t('common.error'))
  } finally {
    rowActionKey.value = ''
  }
}

const buildRowActionKey = (backupId: string, action: RowAction) => `${action}:${backupId}`

const isRowActionLoading = (backupId: string, action: RowAction) => {
  return rowActionKey.value === buildRowActionKey(backupId, action)
}

const canSyncRemote = (backup: BackupSummary) => {
  return backup.uploadStatus === 'pending' || backup.uploadStatus === 'failed'
}

const canVerifyRemote = (backup: BackupSummary) => {
  return backup.uploadStatus === 'uploaded' && !!backup.remoteKey
}

const getMetadataSourceLabel = (source?: string) => {
  switch (source) {
    case 'manifest':
      return t('backup.metadataManifest')
    case 'archive':
      return t('backup.metadataArchive')
    case 'filename':
      return t('backup.metadataFilename')
    case 'invalid':
      return t('backup.metadataInvalid')
    default:
      return t('backup.metadataUnknown')
  }
}

const getUploadStatusLabel = (status?: BackupUploadStatus) => {
  switch (status) {
    case 'pending':
      return t('backup.uploadStatusPending')
    case 'uploaded':
      return t('backup.uploadStatusUploaded')
    case 'failed':
      return t('backup.uploadStatusFailed')
    case 'local_only':
    default:
      return t('backup.uploadStatusLocalOnly')
  }
}

const getUploadStatusBadgeVariant = (status?: BackupUploadStatus) => {
  switch (status) {
    case 'pending':
      return 'warning'
    case 'uploaded':
      return 'success'
    case 'failed':
      return 'destructive'
    case 'local_only':
    default:
      return 'outline'
  }
}

const getAnalysisStatusLabel = (status: BackupAnalysisCheck['status']) => {
  switch (status) {
    case 'success':
      return t('backup.analysisSuccess')
    case 'warning':
      return t('backup.analysisWarning')
    case 'fatal':
      return t('backup.analysisFatal')
  }
}

const getAnalysisStatusVariant = (status: BackupAnalysisCheck['status']) => {
  switch (status) {
    case 'success':
      return 'success'
    case 'warning':
      return 'warning'
    case 'fatal':
      return 'destructive'
  }
}

const formatSize = (bytes: number) => {
  if (!bytes) {
    return '-'
  }
  const unit = 1024
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB']
  const index = Math.floor(Math.log(bytes) / Math.log(unit))
  return `${parseFloat((bytes / Math.pow(unit, index)).toFixed(2))} ${sizes[index]}`
}

const formatDate = (dateStr?: string) => {
  if (!dateStr) {
    return '-'
  }
  return new Date(dateStr).toLocaleString()
}

const getServerTypeName = (type?: string) => {
  const mapping: Record<string, string> = {
    vanilla: 'Vanilla',
    tmodloader: 'tModLoader',
    tshock: 'TShock',
  }
  if (!type) {
    return 'Unknown'
  }
  return mapping[type] || type
}

const getServerTypeBadgeVariant = (type?: string) => {
  if (type === 'tmodloader') {
    return 'secondary'
  }
  if (type === 'tshock') {
    return 'default'
  }
  return 'outline'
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
