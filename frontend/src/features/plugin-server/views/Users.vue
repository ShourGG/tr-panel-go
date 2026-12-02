<template>
  <div class="page-view">
    <!-- Bootstrap Alert Notice -->
    <div v-if="bootstrapNoticeVisible" 
         :class="[
           'flex gap-3 rounded-lg border p-4',
           bootstrapAlertType === 'error' ? 'bg-destructive/10 border-destructive/20 text-destructive' :
           bootstrapAlertType === 'warning' ? 'bg-amber-500/10 border-amber-500/20 text-amber-600 dark:text-amber-500' :
           'bg-primary/10 border-primary/20 text-primary-foreground dark:text-primary'
         ]">
      <div class="flex-shrink-0 mt-0.5">
        <AlertCircle v-if="bootstrapAlertType === 'error' || bootstrapAlertType === 'warning'" class="w-5 h-5" />
        <Info v-else class="w-5 h-5" />
      </div>
      <div class="flex-1 space-y-2">
        <h3 class="font-medium text-base">{{ bootstrapTitle }}</h3>
        <p class="text-sm opacity-90 leading-relaxed">{{ bootstrapDescription }}</p>
        
        <div v-if="bootstrapStatus?.setupToken" class="flex flex-col sm:flex-row sm:items-center gap-2 mt-3">
          <input 
            type="text" 
            :value="bootstrapStatus.setupToken" 
            readonly 
            class="flex-1 bg-background/50 border border-border rounded-md px-3 py-1.5 text-sm font-mono focus:outline-none"
          />
          <Button variant="outline" size="sm" @click="copySetupToken" class="shrink-0">
            <Copy class="w-4 h-4 mr-2" />
            {{ t('pluginServer.copyToken') }}
          </Button>
        </div>
        
        <div class="flex flex-wrap gap-2 mt-3">
          <Button v-if="canManageUsers" variant="default" @click="openCreateModal(true)">
            <Plus class="w-4 h-4 mr-2" />
            {{ needsFirstAdmin ? t('pluginServer.createFirstAdmin') : t('pluginServer.addAccount') }}
          </Button>
          <Button variant="outline" @click="refreshData">
            <RefreshCw class="w-4 h-4 mr-2" />
            {{ t('pluginServer.refreshStatus') }}
          </Button>
        </div>
      </div>
    </div>

    <!-- Toolbar -->
    <div class="flex flex-col gap-3 rounded-lg border border-border bg-card/40 p-4 shadow-sm sm:flex-row sm:items-center">
      <div class="relative flex-1 max-w-[300px]">
        <Search class="absolute left-3 top-1/2 -translate-y-1/2 w-4 h-4 text-muted-foreground" />
        <input 
          v-model="searchKeyword" 
          type="text" 
          :placeholder="t('pluginServer.searchUserPlaceholder')" 
          class="w-full bg-background border border-border rounded-md pl-9 pr-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-primary/20 disabled:opacity-50"
          :disabled="!canManageUsers"
          @keydown.enter="loadUsers"
        />
      </div>
      
      <select 
        v-model="filterGroup" 
        class="bg-background border border-border rounded-md px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-primary/20 disabled:opacity-50 min-w-[150px]"
        :disabled="!canManageUsers"
        @change="loadUsers"
      >
        <option value="">{{ t('pluginServer.allGroups') }}</option>
        <option value="superadmin">{{ t('pluginServer.superAdmin') }}</option>
        <option value="admin">{{ t('pluginServer.admin') }}</option>
        <option value="default">{{ t('pluginServer.defaultGroup') }}</option>
        <option value="guest">{{ t('pluginServer.guest') }}</option>
      </select>
      
      <div class="flex items-center gap-2 sm:ml-auto">
        <Button variant="outline" @click="refreshData" :disabled="loading">
          <RefreshCw class="w-4 h-4 mr-2" :class="{ 'animate-spin': loading }" />
          {{ t('pluginServer.refresh') }}
        </Button>
        <Button variant="default" :disabled="!canManageUsers" @click="openCreateModal(false)">
          <Plus class="w-4 h-4 mr-2" />
          {{ needsFirstAdmin ? t('pluginServer.createFirstAdminShort') : t('pluginServer.addAccount') }}
        </Button>
      </div>
    </div>

    <!-- Table -->
    <div class="overflow-hidden rounded-lg border border-border bg-card/40 shadow-sm">
      <div class="overflow-x-auto">
        <table class="w-full text-sm text-left">
          <thead class="text-xs text-muted-foreground uppercase bg-muted/50 border-b border-border">
            <tr>
              <th class="px-4 py-3 font-medium w-20">ID</th>
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.usernameCol') }}</th>
              <th class="px-4 py-3 font-medium max-w-[200px]">{{ t('pluginServer.uuidCol') }}</th>
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.permGroup') }}</th>
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.registerTime') }}</th>
              <th class="px-4 py-3 font-medium">{{ t('pluginServer.lastLogin') }}</th>
              <th class="px-4 py-3 font-medium text-right">{{ t('pluginServer.operation') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border">
            <tr v-if="(loading || bootstrapLoading) && users.length === 0">
              <td colspan="7" class="px-4 py-12 text-center text-muted-foreground">
                <Loader2 class="w-8 h-8 animate-spin mx-auto mb-3" />
                {{ t('pluginServer.loading') }}
              </td>
            </tr>
            <tr v-else-if="!canManageUsers && users.length === 0">
              <td colspan="7" class="px-4 py-12 text-center text-muted-foreground">
                <AlertCircle class="w-8 h-8 mx-auto mb-3 opacity-50" />
                {{ t('pluginServer.tshockNotReady') }}
              </td>
            </tr>
            <tr v-else-if="users.length === 0">
              <td colspan="7" class="px-4 py-12 text-center text-muted-foreground">
                <SearchX class="w-8 h-8 mx-auto mb-3 opacity-50" />
                {{ t('pluginServer.noTshockAccounts') }}
              </td>
            </tr>
            <tr v-for="record in users" :key="record.id" class="hover:bg-muted/30 transition-colors">
              <td class="px-4 py-3 font-medium">#{{ record.id }}</td>
              <td class="px-4 py-3">
                <Badge variant="outline" class="bg-primary/10 text-primary-foreground dark:text-primary border-primary/20 font-normal">
                  {{ record.username }}
                </Badge>
              </td>
              <td class="px-4 py-3 max-w-[200px] truncate text-muted-foreground" :title="record.uuid">
                {{ record.uuid || '-' }}
              </td>
              <td class="px-4 py-3">
                <Badge :variant="getGroupBadgeVariant(record.usergroup)" class="font-normal">
                  {{ record.usergroup }}
                </Badge>
              </td>
              <td class="px-4 py-3 text-muted-foreground">{{ formatDate(record.registered) }}</td>
              <td class="px-4 py-3 text-muted-foreground">{{ formatDate(record.lastAccessed) }}</td>
              <td class="px-4 py-3 text-right">
                <div class="flex items-center justify-end gap-2">
                  <Button variant="outline" size="sm" @click="showEditModal(record)">
                    {{ t('pluginServer.edit') }}
                  </Button>
                  <Button variant="destructive" size="sm" @click="confirmDelete(record)">
                    {{ t('pluginServer.delete') }}
                  </Button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      
      <!-- Pagination -->
      <div class="flex items-center justify-between px-4 py-3 border-t border-border bg-muted/20" v-if="pagination.total > 0">
        <div class="text-sm text-muted-foreground">
          {{ t('pluginServer.totalItems', { n: pagination.total }) }}
        </div>
        <div class="flex items-center gap-2">
          <Button 
            variant="outline" 
            size="sm" 
            :disabled="pagination.current === 1 || loading"
            @click="handlePageChange(pagination.current - 1)"
          >
            {{ t('pluginServer.prevPage') }}
          </Button>
          <span class="text-sm px-2">{{ t('pluginServer.pageLabel', { n: pagination.current }) }}</span>
          <Button 
            variant="outline" 
            size="sm" 
            :disabled="pagination.current * pagination.pageSize >= pagination.total || loading"
            @click="handlePageChange(pagination.current + 1)"
          >
            {{ t('pluginServer.nextPage') }}
          </Button>
        </div>
      </div>
    </div>

    <!-- Create User Dialog -->
    <Dialog 
      v-model="createModalVisible" 
      :title="needsFirstAdmin ? t('pluginServer.createAdminTitle') : t('pluginServer.addTshockAccount')"
      class="sm:max-w-[500px]"
    >
      <div v-if="needsFirstAdmin" class="mb-6 p-3 bg-primary/10 border border-primary/20 text-primary-foreground dark:text-primary rounded-lg flex gap-3 text-sm">
        <Info class="w-5 h-5 shrink-0" />
        <div>
          <p class="font-medium mb-1">{{ t('pluginServer.firstAdminNotice') }}</p>
          <p class="opacity-90">{{ t('pluginServer.firstAdminDesc') }}</p>
        </div>
      </div>

      <div class="space-y-4">
        <div class="grid grid-cols-4 items-center gap-4">
          <label class="text-right text-sm font-medium">{{ t('pluginServer.usernameRequired') }} <span class="text-destructive">*</span></label>
          <div class="col-span-3">
            <input 
              v-model="createForm.username" 
              type="text" 
              maxlength="32" 
              :placeholder="t('pluginServer.usernamePlaceholder')"
              class="w-full bg-background border border-border rounded-md px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-primary/20"
            />
          </div>
        </div>

        <div class="grid grid-cols-4 items-center gap-4">
          <label class="text-right text-sm font-medium">{{ t('pluginServer.permGroupLabel') }} <span class="text-destructive">*</span></label>
          <div class="col-span-3">
            <select 
              v-model="createForm.usergroup"
              class="w-full bg-background border border-border rounded-md px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-primary/20"
            >
              <option value="superadmin">{{ t('pluginServer.superAdmin') }}</option>
              <option value="admin">{{ t('pluginServer.admin') }}</option>
              <option value="default">{{ t('pluginServer.defaultGroup') }}</option>
              <option value="guest">{{ t('pluginServer.guest') }}</option>
            </select>
          </div>
        </div>

        <div class="grid grid-cols-4 items-center gap-4">
          <label class="text-right text-sm font-medium">{{ t('pluginServer.passwordLabel') }} <span class="text-destructive">*</span></label>
          <div class="col-span-3">
            <input 
              v-model="createForm.password" 
              type="password" 
              :placeholder="t('pluginServer.passwordPlaceholder')"
              class="w-full bg-background border border-border rounded-md px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-primary/20"
            />
          </div>
        </div>

        <div class="grid grid-cols-4 items-center gap-4">
          <label class="text-right text-sm font-medium">{{ t('pluginServer.confirmPasswordLabel') }} <span class="text-destructive">*</span></label>
          <div class="col-span-3">
            <input 
              v-model="createForm.confirmPassword" 
              type="password" 
              :placeholder="t('pluginServer.confirmPasswordPlaceholder')"
              class="w-full bg-background border border-border rounded-md px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-primary/20"
            />
          </div>
        </div>

        <div class="grid grid-cols-4 items-center gap-4">
          <label class="text-right text-sm font-medium">UUID</label>
          <div class="col-span-3">
            <input 
              v-model="createForm.uuid" 
              type="text" 
              :placeholder="t('pluginServer.uuidPlaceholder')"
              class="w-full bg-background border border-border rounded-md px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-primary/20"
            />
          </div>
        </div>

        <div class="grid grid-cols-4 items-center gap-4">
          <div class="col-start-2 col-span-3">
            <p class="text-xs text-muted-foreground">{{ t('pluginServer.passwordHint') }}</p>
          </div>
        </div>
      </div>

      <template #footer>
        <div class="flex justify-end gap-2 pt-4">
          <Button variant="outline" @click="createModalVisible = false">{{ t('pluginServer.cancel') }}</Button>
          <Button variant="default" :disabled="createLoading" @click="handleCreate">
            <Loader2 v-if="createLoading" class="w-4 h-4 mr-2 animate-spin" />
            {{ t('pluginServer.confirm') }}
          </Button>
        </div>
      </template>
    </Dialog>

    <!-- Edit User Dialog -->
    <Dialog 
      v-model="editModalVisible" 
      :title="t('pluginServer.editUser')"
      class="sm:max-w-[500px]"
    >
      <div class="space-y-4">
        <div class="grid grid-cols-4 items-center gap-4">
          <label class="text-right text-sm font-medium">{{ t('pluginServer.usernameCol') }}</label>
          <div class="col-span-3">
            <input 
              v-model="editForm.username" 
              type="text" 
              disabled
              class="w-full bg-muted/50 border border-border rounded-md px-3 py-2 text-sm opacity-70 cursor-not-allowed"
            />
          </div>
        </div>

        <div class="grid grid-cols-4 items-center gap-4">
          <label class="text-right text-sm font-medium">UUID</label>
          <div class="col-span-3">
            <input 
              v-model="editForm.uuid" 
              type="text" 
              placeholder="UUID"
              class="w-full bg-background border border-border rounded-md px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-primary/20"
            />
          </div>
        </div>

        <div class="grid grid-cols-4 items-center gap-4">
          <label class="text-right text-sm font-medium">{{ t('pluginServer.permGroupLabel') }}</label>
          <div class="col-span-3">
            <select 
              v-model="editForm.usergroup"
              class="w-full bg-background border border-border rounded-md px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-primary/20"
            >
              <option value="superadmin">{{ t('pluginServer.superAdmin') }}</option>
              <option value="admin">{{ t('pluginServer.admin') }}</option>
              <option value="default">{{ t('pluginServer.defaultGroup') }}</option>
              <option value="guest">{{ t('pluginServer.guest') }}</option>
            </select>
          </div>
        </div>
      </div>

      <template #footer>
        <div class="flex justify-end gap-2 pt-4">
          <Button variant="outline" @click="editModalVisible = false">{{ t('pluginServer.cancel') }}</Button>
          <Button variant="default" :disabled="editLoading" @click="handleEdit">
            <Loader2 v-if="editLoading" class="w-4 h-4 mr-2 animate-spin" />
            {{ t('pluginServer.confirm') }}
          </Button>
        </div>
      </template>
    </Dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { message } from '@/components/ui/toast'
import { confirmDialog } from '@/components/ui/confirm'
import { Copy, Plus, RefreshCw, Loader2, Search, AlertCircle, Info, SearchX } from 'lucide-vue-next'

import Button from '@/components/ui/button/Button.vue'
import Badge from '@/components/ui/badge/Badge.vue'
import Dialog from '@/components/ui/dialog/Dialog.vue'
import { parseRoomIdQuery } from '../utils/roomScope'

import { getPluginServerBootstrapStatus, type PluginServerBootstrapStatus } from '@/api/pluginServer'
import {
  createTShockUser,
  deleteTShockUser,
  getTShockUsers,
  updateTShockUser,
  type TShockUser
} from '@/api/tshockDb'

const emit = defineEmits(['refresh-stats'])
const { t } = useI18n()
const route = useRoute()

const roomId = computed<number | undefined>(() => parseRoomIdQuery(route.query.roomId))

const loading = ref(false)
const bootstrapLoading = ref(false)
const users = ref<TShockUser[]>([])
const bootstrapStatus = ref<PluginServerBootstrapStatus | null>(null)
const searchKeyword = ref('')
const filterGroup = ref('')
const pagination = reactive({
  current: 1,
  pageSize: 20,
  total: 0
})

const createModalVisible = ref(false)
const createLoading = ref(false)
const createForm = reactive({
  username: '',
  password: '',
  confirmPassword: '',
  uuid: '',
  usergroup: 'admin'
})

const editModalVisible = ref(false)
const editLoading = ref(false)
const editForm = reactive({
  id: 0,
  username: '',
  uuid: '',
  usergroup: ''
})

const canManageUsers = computed(() => {
  const status = bootstrapStatus.value
  return !!status && status.storageType === 'sqlite' && status.dbExists && status.schemaReady
})

const needsFirstAdmin = computed(() => canManageUsers.value && pagination.total === 0)

const bootstrapNoticeVisible = computed(() => {
  const status = bootstrapStatus.value
  if (!status) return false
  return !canManageUsers.value || needsFirstAdmin.value
})

const bootstrapAlertType = computed(() => {
  if (!canManageUsers.value) {
    return bootstrapStatus.value?.setupStep === 'unsupported-storage' ? 'error' : 'warning'
  }
  return 'info'
})

const bootstrapTitle = computed(() => {
  if (!bootstrapStatus.value) return ''
  if (!canManageUsers.value) return t('pluginServer.tshockNotReady')
  if (needsFirstAdmin.value) return t('pluginServer.noAdminAccount')
  return ''
})

const bootstrapDescription = computed(() => {
  const status = bootstrapStatus.value
  if (!status) return ''

  if (!canManageUsers.value) {
    return status.hint || t('pluginServer.dbInitHint')
  }

  if (needsFirstAdmin.value) {
    if (status.setupToken) {
      return t('pluginServer.noAdminDesc1')
    }
    return t('pluginServer.noAdminDesc2')
  }

  return ''
})

const loadBootstrapStatus = async () => {
  bootstrapLoading.value = true
  try {
    const res = await getPluginServerBootstrapStatus(roomId.value)
    if (res.success && res.data) {
      bootstrapStatus.value = res.data
    }
  } catch (error) {
    console.error('loadBootstrapStatus failed:', error)
  } finally {
    bootstrapLoading.value = false
  }
}

const loadUsers = async () => {
  if (!canManageUsers.value) {
    users.value = []
    pagination.total = 0
    return
  }

  loading.value = true
  try {
    const res = await getTShockUsers({
      page: pagination.current,
      pageSize: pagination.pageSize,
      search: searchKeyword.value,
      group: filterGroup.value,
      roomId: roomId.value
    })
    if (res.success) {
      users.value = res.data.users || []
      pagination.total = res.data.total || 0
    }
  } catch (error: any) {
    users.value = []
    pagination.total = 0
    message.error(t('pluginServer.loadFailed') + error.message)
  } finally {
    loading.value = false
  }
}

const refreshData = async () => {
  await loadBootstrapStatus()
  await loadUsers()
}

const handlePageChange = (newPage: number) => {
  pagination.current = newPage
  loadUsers()
}

const resetCreateForm = () => {
  createForm.username = ''
  createForm.password = ''
  createForm.confirmPassword = ''
  createForm.uuid = ''
  createForm.usergroup = needsFirstAdmin.value ? 'superadmin' : 'admin'
}

const openCreateModal = (forceSuperadmin = false) => {
  resetCreateForm()
  if (forceSuperadmin || needsFirstAdmin.value) {
    createForm.usergroup = 'superadmin'
  }
  createModalVisible.value = true
}

const showEditModal = (record: TShockUser) => {
  editForm.id = record.id
  editForm.username = record.username
  editForm.uuid = record.uuid || ''
  editForm.usergroup = record.usergroup
  editModalVisible.value = true
}

const confirmDelete = async (record: TShockUser) => {
  if (await confirmDialog({ title: t('common.delete'), description: t('pluginServer.confirmDeleteUser', { name: record.username }), variant: 'destructive' })) {
    handleDelete(record)
  }
}

const handleCreate = async () => {
  const username = createForm.username.trim()
  const password = createForm.password.trim()
  const confirmPassword = createForm.confirmPassword.trim()

  if (!username) {
    message.error(t('pluginServer.usernameEmpty'))
    return
  }
  if (username.length > 32) {
    message.error(t('pluginServer.usernameTooLong'))
    return
  }
  if (!password) {
    message.error(t('pluginServer.passwordEmpty'))
    return
  }
  if (password.length < 4) {
    message.error(t('pluginServer.passwordTooShort'))
    return
  }
  if (password !== confirmPassword) {
    message.error(t('pluginServer.passwordMismatch'))
    return
  }

  createLoading.value = true
  try {
    const res = await createTShockUser({
      username,
      password,
      uuid: createForm.uuid.trim(),
      usergroup: createForm.usergroup
    }, roomId.value)
    if (res.success) {
      message.success(res.message || t('pluginServer.createSuccess'))
      createModalVisible.value = false
      await refreshData()
      emit('refresh-stats')
    }
  } catch (error: any) {
    message.error(t('pluginServer.createFailed') + error.message)
  } finally {
    createLoading.value = false
  }
}

const handleEdit = async () => {
  editLoading.value = true
  try {
    const res = await updateTShockUser({
      id: editForm.id,
      uuid: editForm.uuid.trim(),
      usergroup: editForm.usergroup
    }, roomId.value)
    if (res.success) {
      message.success(t('pluginServer.updateSuccess'))
      editModalVisible.value = false
      await loadUsers()
      emit('refresh-stats')
    }
  } catch (error: any) {
    message.error(t('pluginServer.updateFailed2') + error.message)
  } finally {
    editLoading.value = false
  }
}

const handleDelete = async (record: TShockUser) => {
  try {
    const res = await deleteTShockUser(record.id, roomId.value)
    if (res.success) {
      message.success(t('pluginServer.deleteSuccess'))
      await refreshData()
      emit('refresh-stats')
    }
  } catch (error: any) {
    message.error(t('pluginServer.deleteFailed') + error.message)
  }
}

const copySetupToken = async () => {
  const token = bootstrapStatus.value?.setupToken?.trim()
  if (!token) return

  try {
    await navigator.clipboard.writeText(token)
    message.success(t('pluginServer.tokenCopied'))
  } catch {
    const textarea = document.createElement('textarea')
    textarea.value = token
    textarea.style.position = 'fixed'
    textarea.style.opacity = '0'
    document.body.appendChild(textarea)
    textarea.select()
    try {
      document.execCommand('copy')
      message.success(t('pluginServer.tokenCopied'))
    } catch {
      message.error(t('pluginServer.copyFailed'))
    }
    document.body.removeChild(textarea)
  }
}

const getGroupBadgeVariant = (group: string): 'default' | 'secondary' | 'destructive' | 'outline' => {
  const lowercaseGroup = group.toLowerCase()
  if (lowercaseGroup === 'superadmin') return 'destructive'
  if (lowercaseGroup === 'admin') return 'default'
  if (lowercaseGroup === 'default') return 'secondary'
  return 'outline'
}

const formatDate = (dateStr: string) => {
  if (!dateStr) return '-'
  try {
    return new Date(dateStr).toLocaleString('zh-CN')
  } catch {
    return dateStr
  }
}

onMounted(() => {
  refreshData()
})
</script>
