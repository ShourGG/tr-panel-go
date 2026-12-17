<template>
  <div class="page-view">
    <!-- Header -->
    <div class="page-header">
      <div>
        <h1 class="page-header__title">{{ t('mods.title') }}</h1>
        <p class="page-header__description">{{ t('mods.subtitle') }}</p>
      </div>
      <div class="page-header__actions">
        <Button variant="outline" @click="showUploadDialog = true">
          <Upload class="w-4 h-4 mr-2" /> {{ t('mods.uploadMod') }}
        </Button>
        <Button @click="handleCreateNew">
          <Plus class="w-4 h-4 mr-2" /> {{ t('mods.createProfile') }}
        </Button>
      </div>
    </div>

    <!-- Loading State -->
    <div v-if="loading" class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-6">
      <div v-for="i in 3" :key="i" class="h-48 bg-card animate-pulse rounded-xl border border-border"></div>
    </div>

    <!-- Empty State -->
    <div v-else-if="profiles.length === 0" class="flex flex-col items-center justify-center py-24 bg-card/40 backdrop-blur-md rounded-xl border border-border border-dashed">
      <div class="w-16 h-16 bg-secondary rounded-full flex items-center justify-center mb-6">
        <Package class="w-8 h-8 text-muted-foreground" />
      </div>
      <h3 class="text-lg font-semibold mb-1">{{ t('mods.noProfiles') }}</h3>
      <p class="text-sm text-muted-foreground mb-6">{{ t('mods.createFirst') }}</p>
      <Button @click="handleCreateNew">{{ t('mods.createProfile') }}</Button>
    </div>

    <!-- Profile Grid -->
    <div v-else class="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-6">
      <Card 
        v-for="profile in profiles" 
        :key="profile.id"
        class="group relative overflow-hidden bg-card/40 backdrop-blur-md hover:bg-card transition-all duration-300 border-border flex flex-col"
      >
        <CardHeader class="pb-3 flex flex-row items-start gap-4">
          <div class="w-12 h-12 rounded-lg bg-secondary flex items-center justify-center shrink-0">
            <Package class="w-6 h-6 text-muted-foreground" />
          </div>
          <div class="flex-1 min-w-0">
            <CardTitle class="text-lg font-bold truncate" :title="profile.name">{{ profile.name }}</CardTitle>
            <CardDescription class="mt-1 line-clamp-2 h-10">{{ profile.description || t('mods.noDesc') }}</CardDescription>
          </div>
        </CardHeader>

        <CardContent class="pb-4 flex-1">
          <div class="border-t border-border pt-4">
            <div v-if="profile.mods.length === 0" class="text-sm text-muted-foreground italic text-center py-2">
              {{ t('mods.vanilla') }}
            </div>
            <div v-else class="flex flex-wrap gap-2">
              <Badge 
                v-for="mod in profile.mods.slice(0, 6)" 
                :key="mod.id" 
                :variant="mod.enabled ? 'default' : 'secondary'"
                class="font-mono text-[10px]"
              >
                {{ mod.name }}
              </Badge>
              <Badge v-if="profile.mods.length > 6" variant="outline" class="font-mono text-[10px]">
                {{ t('mods.moreCount', { n: profile.mods.length - 6 }) }}
              </Badge>
            </div>
          </div>
        </CardContent>

        <div class="px-6 py-3 border-t border-border flex justify-between items-center text-xs text-muted-foreground bg-muted/20">
           <span>{{ t('mods.modCount', { n: profile.mods.length }) }}</span>
           <span>{{ formatDate(profile.createdAt) }}</span>
        </div>

        <div class="px-6 py-4 bg-muted/30 border-t border-border relative z-10 flex items-center justify-end gap-2">
           <Button size="sm" variant="secondary" class="h-8 flex-1" @click="handleEdit(profile)">
             <Edit class="w-3.5 h-3.5 mr-1.5" /> {{ t('common.edit') }}
           </Button>
           <Button size="sm" variant="outline" class="h-8 flex-1" @click="handleClone(profile)">
             <Copy class="w-3.5 h-3.5 mr-1.5" /> {{ t('common.copy') }}
           </Button>
           <Button size="icon" variant="ghost" class="h-8 w-8 shrink-0 text-destructive hover:text-destructive hover:bg-destructive/10" :title="t('common.delete')" @click="handleDelete(profile)">
             <Trash2 class="w-4 h-4" />
           </Button>
        </div>
      </Card>
    </div>

    <!-- Create/Edit Modal -->
    <Dialog 
      v-model="showCreateDialog" 
      :title="editingProfile ? t('mods.editProfile') : t('mods.createProfile')"
      class="sm:max-w-3xl"
    >
      <div class="space-y-6">
        <!-- Basic Info -->
        <div class="space-y-4">
          <div class="space-y-2">
            <label class="text-sm font-medium">{{ t('mods.profileName') }}</label>
            <input 
              v-model="formData.name" 
              type="text" 
              :placeholder="t('mods.profileNamePlaceholder')"
              class="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            />
          </div>
          <div class="space-y-2">
            <label class="text-sm font-medium">{{ t('mods.description') }}</label>
            <textarea 
              v-model="formData.description" 
              :placeholder="t('mods.descriptionPlaceholder')"
              class="flex min-h-[80px] w-full rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            ></textarea>
          </div>
        </div>

        <!-- Mod Selection -->
        <div class="grid grid-cols-1 md:grid-cols-2 gap-6 pt-4 border-t border-border">
          
          <!-- Library -->
          <div class="space-y-3">
            <div class="flex items-center justify-between">
              <label class="text-sm font-medium flex items-center gap-2">
                <Library class="w-4 h-4 text-primary" />
                {{ t('mods.availableMods') }}
              </label>
              <div class="flex items-center gap-2">
                <Button size="sm" variant="outline" class="h-6 px-2 text-xs" @click="showUploadDialog = true">
                  <Upload class="w-3 h-3 mr-1" /> {{ t('mods.uploadMod') }}
                </Button>
                <Button size="sm" variant="ghost" class="h-6 px-2 text-xs" @click="loadModsLibrary">
                  <RefreshCw class="w-3 h-3 mr-1" :class="{'animate-spin': loadingMods}" /> {{ t('common.refresh') }}
                </Button>
              </div>
            </div>

            <!-- Upload result while the editor is open: the guidance stays next to the mod list instead of in an auto-dismissed toast.
                 The live region stays mounted so text changes are announced; !mt-0 keeps the empty region from adding a gap. -->
            <div role="status" aria-live="polite" class="!mt-0">
              <p v-if="uploadNotice" class="mt-3 rounded-md border border-emerald-500/20 bg-emerald-500/10 p-2 text-xs text-emerald-700 dark:text-emerald-400">{{ uploadNotice }}</p>
            </div>
            <!-- Upload failure after the upload modal was closed mid-upload while this editor stays open. -->
            <p v-if="uploadErrorNotice" role="alert" aria-live="assertive" class="whitespace-pre-wrap break-words rounded-md border border-destructive/30 bg-destructive/10 p-2 text-xs text-destructive">{{ uploadErrorNotice }}</p>

            <div class="h-[300px] border border-border rounded-md overflow-y-auto bg-background/50 custom-scrollbar p-2">
               <div v-if="loadingMods" class="flex items-center justify-center h-full text-muted-foreground">
                 {{ t('common.loading') }}
               </div>
               <div v-else-if="modsLibrary.length === 0" class="flex flex-col items-center justify-center h-full text-muted-foreground text-sm p-4 text-center">
                 <Package class="w-8 h-8 mb-2 opacity-20" />
                 {{ t('mods.noTmodFiles') }}
               </div>
               <div v-else class="space-y-1">
                 <div 
                   v-for="mod in modsLibrary" 
                   :key="mod.name"
                   class="flex items-center gap-3 p-2 rounded-md hover:bg-secondary/50 cursor-pointer transition-colors group"
                   @click="toggleMod(mod)"
                 >
                   <!-- Custom Checkbox -->
                   <div class="w-4 h-4 rounded border flex items-center justify-center shrink-0" :class="isModSelected(mod.name) ? 'bg-primary border-primary text-primary-foreground' : 'border-input'">
                      <Check v-if="isModSelected(mod.name)" class="w-3 h-3" />
                   </div>

                   <div class="w-8 h-8 rounded bg-secondary shrink-0 overflow-hidden">
                     <img v-if="mod.previewUrl || mod.preview_url" :src="mod.previewUrl || mod.preview_url" @error="handleImageError" class="w-full h-full object-cover" />
                     <div v-else class="w-full h-full flex items-center justify-center text-xs">
                       <Package class="w-4 h-4 text-muted-foreground" />
                     </div>
                   </div>
                   
                   <div class="flex-1 min-w-0">
                     <div class="text-xs font-medium truncate text-foreground">{{ mod.name }}</div>
                     <div class="text-[10px] text-muted-foreground truncate">{{ mod.author || t('mods.unknownAuthor') }}</div>
                   </div>

                   <Button size="icon" variant="ghost" class="w-6 h-6 shrink-0 opacity-0 group-hover:opacity-100 text-destructive hover:text-destructive hover:bg-destructive/10" @click.stop="handleDeleteMod(mod)">
                     <Trash2 class="w-3 h-3" />
                   </Button>
                 </div>
               </div>
            </div>
          </div>

          <!-- Selected -->
          <div class="space-y-3">
             <div class="flex items-center justify-between">
              <label class="text-sm font-medium flex items-center gap-2">
                <CheckSquare class="w-4 h-4 text-emerald-500" />
                {{ t('mods.enabledMods') }}
              </label>
            </div>

            <div class="h-[300px] border border-border rounded-md overflow-y-auto bg-card custom-scrollbar p-2">
               <div v-if="formData.mods.length === 0" class="flex items-center justify-center h-full text-muted-foreground text-sm italic">
                 {{ t('mods.noModsSelected') }}
               </div>
               <div v-else class="space-y-1">
                 <div 
                   v-for="mod in formData.mods" 
                   :key="mod.name"
                   class="flex items-center gap-3 p-2 rounded-md bg-secondary/30 border border-border"
                 >
                   <div class="w-8 h-8 rounded bg-secondary shrink-0 overflow-hidden">
                     <img v-if="getModPreview(mod.name)" :src="getModPreview(mod.name)" @error="handleImageError" class="w-full h-full object-cover" />
                     <div v-else class="w-full h-full flex items-center justify-center text-xs">
                       <Package class="w-4 h-4 text-muted-foreground" />
                     </div>
                   </div>
                   
                   <div class="flex-1 min-w-0">
                     <div class="text-xs font-medium truncate text-foreground">{{ mod.name }}</div>
                   </div>

                   <Button size="icon" variant="ghost" class="w-6 h-6 shrink-0 text-muted-foreground hover:text-destructive hover:bg-destructive/10" @click="removeMod(mod.name)">
                     <X class="w-3.5 h-3.5" />
                   </Button>
                 </div>
               </div>
            </div>
          </div>
        </div>

      </div>
      <template #footer>
        <Button variant="outline" @click="showCreateDialog = false">{{ t('common.cancel') }}</Button>
        <Button @click="handleSave" :loading="saving">{{ editingProfile ? t('mods.saveChanges') : t('mods.createProfile') }}</Button>
      </template>
    </Dialog>

    <ModUploadModal v-model:open="showUploadDialog" @success="handleUploadSuccess" @error="handleUploadError" />
  </div>
</template>

<script setup lang="ts">
import { message } from '@/components/ui/toast'
import { confirmDialog } from '@/components/ui/confirm'
import { ref, reactive, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { 
  Package, Plus, Upload, Edit, Copy, Trash2, Library, CheckSquare, RefreshCw, Check, X 
} from 'lucide-vue-next'
import {
  getModProfiles,
  createModProfile,
  updateModProfile,
  deleteModProfile,
  getModsLibrary,
  deleteMod
} from '@/api/modConfig'
import { modUploadSuccessMessage } from '@/features/mods/utils/modUpload'

import Card from '@/components/ui/card/Card.vue'
import CardHeader from '@/components/ui/card/CardHeader.vue'
import CardTitle from '@/components/ui/card/CardTitle.vue'
import CardDescription from '@/components/ui/card/CardDescription.vue'
import CardContent from '@/components/ui/card/CardContent.vue'
import Button from '@/components/ui/button/Button.vue'
import Badge from '@/components/ui/badge/Badge.vue'
import Dialog from '@/components/ui/dialog/Dialog.vue'
import ModUploadModal from '@/features/mods/components/ModUploadModal.vue'


const { t } = useI18n()
const loading = ref(false)
const loadingMods = ref(false)
const saving = ref(false)
const showCreateDialog = ref(false)
const showUploadDialog = ref(false)
const uploadNoticeMod = ref('')
const uploadErrorNotice = ref('')
const profiles = ref<any[]>([])
const modsLibrary = ref<any[]>([])
const editingProfile = ref<any>(null)

const formData = reactive({
  name: '',
  description: '',
  mods: [] as any[]
})

const loadProfiles = async () => {
  loading.value = true
  try {
    const res = await getModProfiles()
    if (res.data) {
      profiles.value = res.data.map((profile: any) => {
        try {
          if (typeof profile.mods === 'string') {
            profile.mods = JSON.parse(profile.mods)
          }
          if (!Array.isArray(profile.mods)) {
            profile.mods = []
          }
        } catch (error) {
          profile.mods = []
        }
        return profile
      })
    }
  } catch (error: any) {
    message.error(error.message || 'Failed to load profiles')
  } finally {
    loading.value = false
  }
}

const loadModsLibrary = async () => {
  loadingMods.value = true
  try {
    const res = await getModsLibrary()
    if (res.data) {
      modsLibrary.value = res.data
    }
  } catch (error: any) {
    message.error(error.message || 'Failed to load mods')
  } finally {
    loadingMods.value = false
  }
}

const handleCreateNew = () => {
  editingProfile.value = null
  formData.name = ''
  formData.description = ''
  formData.mods = []
  uploadNoticeMod.value = ''
  uploadErrorNotice.value = ''
  showCreateDialog.value = true
  loadModsLibrary()
}

// Derived from the current selection, so the editor notice stays accurate when
// the uploaded mod was already ticked (re-upload) or is ticked afterwards.
const uploadNotice = computed(() => uploadNoticeMod.value
  ? modUploadSuccessMessage('profileEditor', uploadNoticeMod.value, t, { alreadySelected: isModSelected(uploadNoticeMod.value) })
  : '')

const handleUploadSuccess = async ({ name }: { name: string }) => {
  if (showCreateDialog.value) {
    // Keep the result next to the mod list of the still-open profile editor.
    uploadErrorNotice.value = ''
    uploadNoticeMod.value = name
  } else {
    message.success(modUploadSuccessMessage('library', name, t), 6000)
  }
  await loadModsLibrary()
}

// The upload modal reports failures inline while it is open; this only runs when it
// was closed mid-upload, so the latest upload result replaces the editor notice.
const handleUploadError = ({ fileName, message: reason }: { fileName: string; message: string }) => {
  const text = t('mods.uploadFailedNamed', { name: fileName, reason })
  if (showCreateDialog.value) {
    // Keep the result next to the mod list of the still-open profile editor.
    uploadNoticeMod.value = ''
    uploadErrorNotice.value = text
  } else {
    message.error(text)
  }
}

const handleEdit = (profile: any) => {
  editingProfile.value = profile
  formData.name = profile.name
  formData.description = profile.description || ''
  formData.mods = [...(profile.mods || [])]
  uploadNoticeMod.value = ''
  uploadErrorNotice.value = ''
  showCreateDialog.value = true
  loadModsLibrary()
}

const handleClone = (profile: any) => {
  editingProfile.value = null
  formData.name = profile.name + ' (Copy)'
  formData.description = profile.description || ''
  formData.mods = [...(profile.mods || [])]
  uploadNoticeMod.value = ''
  uploadErrorNotice.value = ''
  showCreateDialog.value = true
  loadModsLibrary()
}

const handleDelete = async (profile: any) => {
  if (await confirmDialog({ title: t('common.delete'), description: `${t('common.delete')} "${profile.name}"?`, variant: 'destructive' })) {
    try {
      await deleteModProfile(profile.id)
      message.success(t('common.success'))
      loadProfiles()
    } catch (error: any) {
      message.error(error.message || t('common.error'))
    }
  }
}

const handleSave = async () => {
  if (!formData.name.trim()) {
    message.warning(t('mods.profileName'))
    return
  }
  saving.value = true
  try {
    if (editingProfile.value) {
      await updateModProfile(editingProfile.value.id, {
        name: formData.name,
        description: formData.description,
        mods: formData.mods
      })
      message.success(t('common.success'))
    } else {
      await createModProfile({
        name: formData.name,
        description: formData.description,
        mods: formData.mods
      })
      message.success(t('common.success'))
    }
    showCreateDialog.value = false
    await loadProfiles()
  } catch (error: any) {
    message.error(error.message || t('common.error'))
  } finally {
    saving.value = false
  }
}

const toggleMod = (mod: any) => {
  const index = formData.mods.findIndex(m => m.name === mod.name)
  if (index > -1) {
    formData.mods.splice(index, 1)
  } else {
    formData.mods.push({
      name: mod.name,
      fileName: mod.fileName || '', 
      enabled: true,
      workshopId: mod.workshopId || ''
    })
  }
}

const isModSelected = (modName: string) => {
  return formData.mods.some(m => m.name === modName)
}

const removeMod = (modName: string) => {
  const index = formData.mods.findIndex(m => m.name === modName)
  if (index > -1) {
    formData.mods.splice(index, 1)
  }
}

const handleDeleteMod = async (mod: any) => {
  if (await confirmDialog({ title: t('common.delete'), description: `${t('mods.deleteModConfirm')} "${mod.name}"?`, variant: 'destructive' })) {
    try {
      await deleteMod(mod.name)
      message.success(t('common.success'))
      loadModsLibrary()
    } catch (error: any) {
      message.error(error.message || t('common.error'))
    }
  }
}

const formatDate = (dateStr: string) => {
  if (!dateStr) return '-'
  return new Date(dateStr).toLocaleDateString()
}

const getModPreview = (modName: string) => {
  const mod = modsLibrary.value.find(m => m.name === modName)
  return mod?.preview_url || mod?.previewUrl || ''
}

const handleImageError = (e: Event) => {
  const target = e.target as HTMLImageElement
  target.style.display = 'none'
  if (target.parentElement) {
    const placeholder = target.parentElement.querySelector('div')
    if (placeholder) {
      placeholder.style.display = 'flex'
    }
  }
}

onMounted(() => {
  loadProfiles()
})
</script>

<style scoped>
.custom-scrollbar::-webkit-scrollbar {
  width: 6px;
}
.custom-scrollbar::-webkit-scrollbar-track {
  background: transparent;
}
.custom-scrollbar::-webkit-scrollbar-thumb {
  @apply bg-border rounded-full;
}
</style>
