<template>
  <div class="page-view flex flex-col h-[calc(100vh-4rem)]">
    <!-- Header & Controls -->
    <div class="page-header shrink-0">
      <div>
        <h1 class="page-header__title">{{ t('files.title') }}</h1>
        <p class="page-header__description">{{ t('files.subtitle') }}</p>
      </div>
      
      <div class="page-header__actions">
        <input type="file" ref="fileInput" class="hidden" @change="handleFileChange" />
        <Button variant="default" @click="handleUpload" :loading="uploading">
          <Upload class="w-4 h-4 mr-2" /> {{ t('common.upload') }}
        </Button>
        <Button variant="outline" @click="loadFiles()" :loading="loading">
          <RefreshCw class="w-4 h-4 mr-2" /> {{ t('common.refresh') }}
        </Button>
      </div>
    </div>

    <!-- Navigation & Quick Links -->
    <Card class="mb-6 shrink-0 bg-card/40 backdrop-blur-md">
      <CardContent class="p-4 flex flex-col md:flex-row gap-4 items-center justify-between">
        
        <!-- Room Selector -->
        <div class="relative w-full md:w-72 shrink-0">
          <Folder class="absolute left-3 top-2.5 w-4 h-4 text-muted-foreground" />
          <select
            v-model="selectedRoomId"
            @change="handleRoomChange"
            class="flex h-9 w-full items-center justify-between rounded-md border border-input bg-background pl-9 pr-3 py-2 text-sm ring-offset-background placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-ring disabled:cursor-not-allowed disabled:opacity-50"
          >
            <option :value="null">{{ t('files.serverRoot') }}</option>
            <option v-for="room in rooms" :key="room.id" :value="room.id">
              {{ room.name }} ({{ getServerTypeName(room.serverType) }})
            </option>
          </select>
        </div>

        <!-- Quick Links -->
        <div class="flex gap-2 overflow-x-auto w-full md:w-auto custom-scrollbar pb-1 md:pb-0">
          <Button
            v-for="dir in quickDirs"
            :key="dir.path"
            :variant="currentPath === dir.path ? 'default' : 'outline'"
            size="sm"
            @click="navigateTo(dir.path)"
            class="shrink-0 h-9 font-medium"
          >
            {{ dir.name }}
          </Button>
        </div>
      </CardContent>
    </Card>

    <!-- File Browser Area -->
    <Card class="flex-1 flex flex-col min-h-0 bg-card/40 backdrop-blur-md overflow-hidden">
      <!-- Breadcrumb Bar -->
      <div class="px-4 py-3 border-b border-border bg-muted/20 flex items-center gap-1.5 shrink-0 overflow-x-auto custom-scrollbar text-sm">
        <button 
          @click="navigateUp" 
          class="p-1.5 rounded-md hover:bg-secondary text-muted-foreground hover:text-foreground transition-colors"
          :title="t('files.back')"
        >
          <ArrowUp class="w-4 h-4" />
        </button>
        <div class="w-px h-4 bg-border mx-1"></div>
        <button 
          @click="navigateTo('')" 
          class="flex items-center gap-1 px-2 py-1 rounded-md hover:bg-secondary text-muted-foreground hover:text-foreground transition-colors font-medium whitespace-nowrap"
        >
          <Home class="w-3.5 h-3.5" /> {{ t('files.root') }}
        </button>
        
        <template v-for="(part, index) in breadcrumbs" :key="index">
          <ChevronRight class="w-3.5 h-3.5 text-muted-foreground shrink-0" />
          <button 
            @click="navigateToBreadcrumb(index)"
            class="px-2 py-1 rounded-md hover:bg-secondary transition-colors whitespace-nowrap"
            :class="index === breadcrumbs.length - 1 ? 'text-foreground font-semibold' : 'text-muted-foreground hover:text-foreground'"
          >
            {{ part }}
          </button>
        </template>
      </div>

      <!-- File List -->
      <div class="flex-1 overflow-y-auto custom-scrollbar relative">
        <div v-if="loading && files.length === 0" class="absolute inset-0 flex items-center justify-center bg-background/50 backdrop-blur-sm z-10">
           <div class="flex flex-col items-center gap-3">
             <Loader2 class="w-8 h-8 animate-spin text-primary" />
             <span class="text-sm font-medium text-muted-foreground">{{ t('common.loading') }}</span>
           </div>
        </div>

        <table class="w-full text-left text-sm whitespace-nowrap">
          <thead class="bg-muted/50 text-muted-foreground font-medium text-xs uppercase tracking-wider sticky top-0 z-10 shadow-sm">
            <tr>
              <th class="px-6 py-3">{{ t('files.name') }}</th>
              <th class="px-6 py-3 w-32">{{ t('files.size') }}</th>
              <th class="px-6 py-3 w-48">{{ t('files.modified') }}</th>
              <th class="px-6 py-3 w-24 text-right">{{ t('common.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border">
            <tr v-if="files.length === 0 && !loading">
               <td colspan="4" class="px-6 py-16 text-center">
                 <div class="flex flex-col items-center gap-3 text-muted-foreground">
                   <FolderOpen class="w-12 h-12 opacity-50" />
                   <p>{{ t('files.empty') }}</p>
                 </div>
               </td>
            </tr>
            <tr 
              v-for="file in files" 
              :key="file.name" 
              class="hover:bg-muted/30 transition-colors group cursor-pointer"
              @click="handleRowClick(file)"
            >
              <td class="px-6 py-3 flex items-center gap-3">
                <div class="w-8 h-8 rounded-md flex items-center justify-center shrink-0" :class="file.isDirectory ? 'bg-primary/10 text-primary' : 'bg-secondary text-secondary-foreground'">
                  <Folder v-if="file.isDirectory" class="w-4 h-4 fill-current opacity-80" />
                  <FileText v-else-if="isTextFile(file.name)" class="w-4 h-4" />
                  <FileJson v-else-if="isJsonFile(file.name)" class="w-4 h-4 text-yellow-500" />
                  <FileArchive v-else-if="isArchiveFile(file.name)" class="w-4 h-4 text-purple-500" />
                  <Image v-else-if="isImageFile(file.name)" class="w-4 h-4 text-green-500" />
                  <File v-else class="w-4 h-4 opacity-70" />
                </div>
                <span class="font-medium truncate max-w-[200px] sm:max-w-xs md:max-w-sm lg:max-w-md" :class="file.isDirectory ? 'text-foreground' : 'text-muted-foreground'">
                  {{ file.name }}
                </span>
              </td>
              <td class="px-6 py-3 text-muted-foreground font-mono text-xs">
                {{ file.isDirectory ? '--' : formatSize(file.size) }}
              </td>
              <td class="px-6 py-3 text-muted-foreground text-xs">
                {{ formatDate(file.modifiedAt) }}
              </td>
              <td class="px-6 py-3 text-right">
                <div class="flex justify-end gap-1 opacity-0 group-hover:opacity-100 transition-opacity" @click.stop>
                  <Button v-if="file.isDirectory" size="icon" variant="ghost" class="h-8 w-8 text-primary hover:text-primary/80 hover:bg-primary/10" :title="t('files.downloadArchive')" @click.stop="handleDownload(file, true)">
                    <Download class="w-4 h-4" />
                  </Button>
                  <Button v-else size="icon" variant="ghost" class="h-8 w-8 text-primary hover:text-primary/80 hover:bg-primary/10" :title="t('common.download')" @click.stop="handleDownload(file)">
                    <Download class="w-4 h-4" />
                  </Button>
                  <Button v-if="!file.isDirectory && isZipFile(file.name)" size="icon" variant="ghost" class="h-8 w-8 text-amber-600 hover:text-amber-700 hover:bg-amber-500/10" :title="t('files.extract')" @click.stop="handleExtract(file)">
                    <ArchiveRestore class="w-4 h-4" />
                  </Button>
                  <Button size="icon" variant="ghost" class="h-8 w-8 text-muted-foreground hover:text-foreground" :title="t('common.rename')" @click.stop="showRenameDialog(file)">
                    <Edit2 class="w-4 h-4" />
                  </Button>
                  <Button size="icon" variant="ghost" class="h-8 w-8 text-destructive hover:text-destructive hover:bg-destructive/10" :title="t('common.delete')" @click.stop="handleDelete(file)">
                    <Trash2 class="w-4 h-4" />
                  </Button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </Card>

    <!-- Editor Dialog -->
    <Dialog 
      v-model="editorVisible" 
      :title="editingFile?.name || t('files.editFile')"
      class="sm:max-w-5xl w-[90vw]"
      :closeOnOutside="false"
    >
      <div class="h-[60vh] border border-border rounded-md overflow-hidden bg-[#1e1e1e]">
        <div v-if="loadingFile" class="flex items-center justify-center h-full text-muted-foreground">
          <Loader2 class="w-8 h-8 animate-spin" />
        </div>
        <vue-monaco-editor
          v-else
          v-model:value="fileContent"
          :theme="'vs-dark'"
          :language="getFileLanguage(editingFile?.name)"
          :options="{
            automaticLayout: true,
            minimap: { enabled: false },
            fontSize: 14,
            fontFamily: 'JetBrains Mono, Consolas, monospace',
            scrollBeyondLastLine: false,
            wordWrap: 'on',
            lineNumbersMinChars: 3
          }"
          @mount="handleEditorMount"
        />
      </div>
      <template #footer>
        <div class="flex justify-between w-full">
          <Button v-if="isJsonFile(editingFile?.name)" variant="secondary" @click="formatCode">{{ t('files.formatJson') }}</Button>
          <div v-else></div>
          <div class="flex gap-2">
            <Button variant="outline" @click="editorVisible = false">{{ t('common.cancel') }}</Button>
            <Button @click="handleSaveFile" :loading="savingFile">{{ t('files.saveFile') }}</Button>
          </div>
        </div>
      </template>
    </Dialog>

    <!-- Rename Dialog -->
    <Dialog v-model="renameVisible" :title="t('common.rename')">
      <div class="space-y-4">
        <div class="space-y-2">
          <label class="text-sm font-medium">{{ t('files.newName') }}</label>
          <input 
            v-model="newName" 
            type="text" 
            class="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            @keyup.enter="handleRename"
          />
        </div>
      </div>
      <template #footer>
        <Button variant="outline" @click="renameVisible = false">{{ t('common.cancel') }}</Button>
        <Button @click="handleRename" :loading="renaming">{{ t('common.rename') }}</Button>
      </template>
    </Dialog>

  </div>
</template>

<script setup lang="ts">
import { message } from '@/components/ui/toast'
import { confirmDialog } from '@/components/ui/confirm'
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { 
  Folder, FolderOpen, File, FileText, FileJson, FileArchive, ArchiveRestore, Image,
  Upload, RefreshCw, ArrowUp, Home, ChevronRight, Download, Edit2, Trash2, Loader2
} from 'lucide-vue-next'
import { getRooms } from '@/api/room'
import { 
  listFiles,
  readFile,
  writeFile,
  uploadFile,
  extractFile,
  renameFile,
  deleteFile,
  downloadManagedFile
} from '@/api/file'

import Card from '@/components/ui/card/Card.vue'
import CardContent from '@/components/ui/card/CardContent.vue'
import Button from '@/components/ui/button/Button.vue'
import Dialog from '@/components/ui/dialog/Dialog.vue'

interface FileItem {
  name: string
  isDirectory: boolean
  size: number
  modifiedAt: string
  path: string
}

const { t } = useI18n()

const loading = ref(false)
const uploading = ref(false)
const currentPath = ref('')
const files = ref<FileItem[]>([])
const fileInput = ref<any>(null)

// Rooms
const rooms = ref<any[]>([])
const selectedRoomId = ref<number | null>(null)
const loadingRooms = ref(false)

const quickDirs = computed(() => [
  { name: t('files.root'), path: '' },
  { name: t('files.worlds'), path: 'Worlds' },
  { name: t('files.players'), path: 'Players' },
  { name: t('files.logs'), path: 'logs' },
  { name: t('files.plugins'), path: 'ServerPlugins' }
])

// Editor
const editorVisible = ref(false)
const editingFile = ref<FileItem | null>(null)
const fileContent = ref('')
const loadingFile = ref(false)
const savingFile = ref(false)
let editorInstance: any = null

// Rename
const renameVisible = ref(false)
const renaming = ref(false)
const renameTarget = ref<FileItem | null>(null)
const newName = ref('')

const breadcrumbs = computed(() => {
  if (!currentPath.value) return []
  return currentPath.value.split('/').filter(Boolean)
})

const navigateTo = (path: string) => {
  currentPath.value = path
  loadFiles(path)
}

const navigateUp = () => {
  if (!currentPath.value) return
  const parts = currentPath.value.split('/').filter(Boolean)
  parts.pop()
  navigateTo(parts.join('/'))
}

const navigateToBreadcrumb = (index: number) => {
  const parts = currentPath.value.split('/').filter(Boolean)
  const newParts = parts.slice(0, index + 1)
  navigateTo(newParts.join('/'))
}

const loadFiles = async (path = currentPath.value) => {
  loading.value = true
  try {
    const res = await listFiles(path)
    if (res.success) {
      files.value = Array.isArray(res.data?.files) ? res.data.files : []
      files.value.sort((a, b) => {
        if (a.isDirectory !== b.isDirectory) {
          return a.isDirectory ? -1 : 1
        }
        return a.name.localeCompare(b.name)
      })
    }
  } catch (error: any) {
    message.error(error.message || '加载文件失败')
  } finally {
    loading.value = false
  }
}

const handleRowClick = (file: FileItem) => {
  if (file.isDirectory) {
    const newPath = currentPath.value ? `${currentPath.value}/${file.name}` : file.name
    navigateTo(newPath)
  } else {
    const ext = file.name.split('.').pop()?.toLowerCase() || ''
    const textExts = ['json', 'txt', 'log', 'yaml', 'yml', 'xml', 'csv', 'md', 'conf', 'cfg', 'config', 'ini']
    if (textExts.includes(ext)) {
      openEditor(file)
    } else {
      handleDownload(file)
    }
  }
}

const openEditor = async (file: FileItem) => {
  editingFile.value = file
  editorVisible.value = true
  loadingFile.value = true
  fileContent.value = ''
  
  try {
    const filePath = currentPath.value ? `${currentPath.value}/${file.name}` : file.name
    const res = await readFile(filePath)
    if (res.success) {
      fileContent.value = typeof res.data?.content === 'string' ? res.data.content : ''
    } else {
      message.error(res.message || '读取文件失败')
      editorVisible.value = false
    }
  } catch (error: any) {
    message.error(error.message || '读取文件失败')
    editorVisible.value = false
  } finally {
    loadingFile.value = false
  }
}

const handleSaveFile = async () => {
  if (!editingFile.value) return
  savingFile.value = true
  try {
    const filePath = currentPath.value ? `${currentPath.value}/${editingFile.value.name}` : editingFile.value.name
    const res = await writeFile(filePath, fileContent.value)

    if (res.success) {
      message.success('文件保存成功')
      editorVisible.value = false
      loadFiles()
    } else {
      message.error(res.message || '保存文件失败')
    }
  } catch (error: any) {
    message.error(error.message || '保存文件失败')
  } finally {
    savingFile.value = false
  }
}

const handleEditorMount = (editor: any) => {
  editorInstance = editor
  editor.addCommand(2048 | 49, () => { // Ctrl/Cmd + S
    handleSaveFile()
  })
}

const handleUpload = () => {
  if (fileInput.value) {
    fileInput.value.click()
  }
}

const handleFileChange = async (e: any) => {
  const file = e.target.files?.[0]
  if (!file) return
  
  uploading.value = true
  try {
    const res = await uploadFile(currentPath.value, file)
    if (res.success) {
      message.success('文件上传成功')
      loadFiles()
    } else {
      message.error(res.message || '上传失败')
    }
  } catch (error: any) {
    message.error(error.message || '上传失败')
  } finally {
    uploading.value = false
    if (fileInput.value) {
      fileInput.value.value = ''
    }
  }
}

const handleDelete = async (file: FileItem) => {
  if (!(await confirmDialog({ title: t('common.delete'), description: `确定要删除 ${file.isDirectory ? '文件夹' : '文件'} "${file.name}" 吗？`, variant: 'destructive' }))) return
  try {
    const filePath = currentPath.value ? `${currentPath.value}/${file.name}` : file.name
    const res = await deleteFile(filePath)
    if (res.success) {
      message.success('删除成功')
      loadFiles()
    } else {
      message.error(res.message || '删除失败')
    }
  } catch (error: any) {
    message.error(error.message || '删除失败')
  }
}

const showRenameDialog = (file: FileItem) => {
  renameTarget.value = file
  newName.value = file.name
  renameVisible.value = true
}

const handleRename = async () => {
  if (!renameTarget.value || !newName.value.trim() || newName.value === renameTarget.value.name) {
    renameVisible.value = false
    return
  }
  
  renaming.value = true
  try {
    const oldPath = currentPath.value ? `${currentPath.value}/${renameTarget.value.name}` : renameTarget.value.name
    const newPath = currentPath.value ? `${currentPath.value}/${newName.value.trim()}` : newName.value.trim()
    
    const res = await renameFile(oldPath, newPath)
    if (res.success) {
      message.success('重命名成功')
      renameVisible.value = false
      loadFiles()
    } else {
      message.error(res.message || '重命名失败')
    }
  } catch (error: any) {
    message.error(error.message || '重命名失败')
  } finally {
    renaming.value = false
  }
}

const handleDownload = async (file: FileItem, archive = false) => {
  try {
    const filePath = currentPath.value ? `${currentPath.value}/${file.name}` : file.name
    await downloadManagedFile(filePath, archive)
  } catch (error: any) {
    message.error(error.message || '下载失败')
  }
}

const handleExtract = async (file: FileItem) => {
  if (!isZipFile(file.name)) return

  const filePath = currentPath.value ? `${currentPath.value}/${file.name}` : file.name
  try {
    await extractFile(filePath, false)
    message.success(t('files.extractSuccess'))
    await loadFiles()
  } catch (error: any) {
    const errorMessage = error?.message || ''
    if (!/同名文件|已存在/.test(errorMessage)) {
      message.error(errorMessage || t('files.extractFailed'))
      return
    }

    if (!(await confirmDialog({ description: t('files.overwriteExtractConfirm', { name: file.name }), variant: 'destructive' }))) return
    try {
      await extractFile(filePath, true)
      message.success(t('files.extractSuccess'))
      await loadFiles()
    } catch (overwriteError: any) {
      message.error(overwriteError?.message || t('files.extractFailed'))
    }
  }
}

const formatSize = (bytes: number) => {
  if (bytes === 0) return '0 B'
  const k = 1024
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.floor(Math.log(bytes) / Math.log(k))
  return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i]
}

const formatDate = (dateStr: string) => {
  if (!dateStr) return '-'
  return new Date(dateStr).toLocaleString()
}

const isTextFile = (name: string) => {
  const ext = name.split('.').pop()?.toLowerCase() || ''
  return ['txt', 'log', 'md', 'csv', 'conf', 'cfg', 'ini'].includes(ext)
}

const isJsonFile = (name: string | undefined) => {
  if (!name) return false
  return name.toLowerCase().endsWith('.json')
}

const isArchiveFile = (name: string) => {
  const ext = name.split('.').pop()?.toLowerCase() || ''
  return ['zip', 'tar', 'gz', 'rar', '7z', 'bak'].includes(ext)
}

const isZipFile = (name: string) => name.toLowerCase().endsWith('.zip')

const isImageFile = (name: string) => {
  const ext = name.split('.').pop()?.toLowerCase() || ''
  return ['png', 'jpg', 'jpeg', 'gif', 'webp', 'svg', 'ico'].includes(ext)
}

const getFileLanguage = (filename: string | undefined): string => {
  if (!filename) return 'plaintext'
  const ext = filename.split('.').pop()?.toLowerCase() || ''
  const langMap: Record<string, string> = {
    json: 'json',
    txt: 'plaintext',
    conf: 'ini',
    config: 'ini',
    cfg: 'ini',
    log: 'log',
    md: 'markdown',
    yml: 'yaml',
    yaml: 'yaml',
    xml: 'xml',
    js: 'javascript',
    ts: 'typescript',
    html: 'html',
    css: 'css',
    sh: 'shell',
    bat: 'bat',
    ps1: 'powershell'
  }
  return langMap[ext] || 'plaintext'
}

const formatCode = () => {
  if (!isJsonFile(editingFile.value?.name)) return
  try {
    const formatted = JSON.stringify(JSON.parse(fileContent.value), null, 2)
    fileContent.value = formatted
    message.success('格式化成功')
  } catch (error) {
    message.error('无效的 JSON')
  }
}

const loadRooms = async () => {
  loadingRooms.value = true
  try {
    const res = await getRooms()
    rooms.value = res.data || []
  } catch (error) {
    console.error('Failed to load rooms:', error)
  } finally {
    loadingRooms.value = false
  }
}

const handleRoomChange = () => {
  if (selectedRoomId.value) {
    navigateTo(`rooms/room-${selectedRoomId.value}`)
  } else {
    navigateTo('')
  }
}

const getServerTypeName = (type: string) => {
  const map: Record<string, string> = {
    'vanilla': 'Vanilla',
    'tmodloader': 'tModLoader',
    'tshock': 'TShock'
  }
  return map[type] || type
}

onMounted(() => {
  loadRooms()
  loadFiles()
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
