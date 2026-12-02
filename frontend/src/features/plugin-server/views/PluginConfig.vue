<template>
  <div class="page-view plugin-config-page">
    <PageHeader :title="t('pluginServer.pcTitle')" :description="t('pluginServer.pcDesc')">
      <template #actions>
        <Badge variant="outline">TShock <span class="font-mono ml-1">{{ tshockVersionLabel }}</span></Badge>
        <Badge variant="outline">{{ t('pluginServer.pcFileCount') }} <span class="font-mono ml-1">{{ files.length }}</span></Badge>
        <Badge variant="outline">{{ t('pluginServer.pcPluginConfig') }} <span class="font-mono ml-1">{{ pluginCount }}</span></Badge>
        <Badge variant="outline">{{ t('pluginServer.pcCoreLayer') }} <span class="font-mono ml-1">{{ coreCount }}</span></Badge>
        <Badge :variant="dirty ? 'warning' : 'success'">
          {{ dirty ? t('pluginServer.pcUnsavedChanges') : t('pluginServer.pcSynced') }}
        </Badge>
        <Button size="sm" @click="router.push('/plugin-server/config')" variant="outline">
          <Zap class="mr-2 h-4 w-4" />
          {{ t('pluginServer.pcGoToCoreConfig') }}
        </Button>
        <Button size="sm" @click="router.back()" variant="outline">
          <ArrowLeft class="mr-2 h-4 w-4" />
          {{ t('pluginServer.pcBack') }}
        </Button>
        <Button size="sm" :disabled="loadingList" @click="loadFiles" variant="outline">
          <Loader2 v-if="loadingList" class="mr-2 h-4 w-4 animate-spin" />
          <RefreshCw v-else class="mr-2 h-4 w-4" />
          {{ t('pluginServer.pcRefreshList') }}
        </Button>
      </template>
    </PageHeader>

    <section v-if="isTShock6" class="surface-panel compat-panel">
      <strong>{{ t('pluginServer.pcTshock6Warning') }}</strong>
      <p>{{ t('pluginServer.pcTshock6WarningDesc') }}</p>
    </section>

    <section class="guide-grid">
      <article class="guide guide--plugin">
        <span class="guide__eyebrow">{{ t('pluginServer.pcGuidePluginWhen') }}</span>
        <h2>{{ t('pluginServer.pcGuidePluginTitle') }}</h2>
        <p>{{ t('pluginServer.pcGuidePluginDesc') }}</p>
      </article>
      <article class="guide guide--core">
        <span class="guide__eyebrow">{{ t('pluginServer.pcGuideCoreWhen') }}</span>
        <h2>{{ t('pluginServer.pcGuideCoreTitle') }}</h2>
        <p>{{ t('pluginServer.pcGuideCoreDesc') }}</p>
      </article>
      <article class="guide guide--reload">
        <span class="guide__eyebrow">{{ t('pluginServer.pcGuideReloadWhen') }}</span>
        <h2>{{ t('pluginServer.pcGuideReloadTitle') }}</h2>
        <p>{{ t('pluginServer.pcGuideReloadDesc') }}</p>
      </article>
    </section>

    <section class="status-strip">
      <article class="status-cell">
        <span class="status-cell__label">{{ t('pluginServer.pcCurrentFile') }}</span>
        <strong class="status-cell__value file-name" :title="selectedPath || t('pluginServer.pcNotSelected')">{{ selectedPath || t('pluginServer.pcNotSelected') }}</strong>
        <span class="status-cell__note">{{ t('pluginServer.pcSelectHint') }}</span>
      </article>
      <article class="status-cell">
        <span class="status-cell__label">{{ t('pluginServer.pcCurrentGroup') }}</span>
        <strong class="status-cell__value">{{ selectedFile ? scopeLabel(selectedFile.scope) : '--' }}</strong>
        <span class="status-cell__note">{{ selectedScopeNote }}</span>
      </article>
      <article class="status-cell">
        <span class="status-cell__label">{{ t('pluginServer.pcEffectMethod') }}</span>
        <strong class="status-cell__value">{{ selectedFile ? reloadLabel(selectedFile.reloadHint) : '--' }}</strong>
        <span class="status-cell__note">{{ selectedReloadNote }}</span>
      </article>
      <article class="status-cell">
        <span class="status-cell__label">{{ t('pluginServer.pcPluginOwner') }}</span>
        <strong class="status-cell__value">{{ selectedFile?.pluginName || '--' }}</strong>
        <span class="status-cell__note">{{ t('pluginServer.pcOwnerHint') }}</span>
      </article>
    </section>

    <section class="workspace">
      <aside class="surface-panel sidebar">
        <div class="section-head">
          <div>
            <h2 class="section-head__title">{{ t('pluginServer.pcFileList') }}</h2>
            <p class="section-head__meta">{{ t('pluginServer.pcFileListDesc') }}</p>
          </div>
        </div>
        <div class="summary-grid">
          <div class="summary-chip"><span>{{ t('pluginServer.pcTshockCore') }}</span><strong class="mono">{{ countByScope('tshock-core') }}</strong></div>
          <div class="summary-chip"><span>{{ t('pluginServer.pcSSC') }}</span><strong class="mono">{{ countByScope('ssc') }}</strong></div>
          <div class="summary-chip"><span>{{ t('pluginServer.pcPlugin') }}</span><strong class="mono">{{ countByScope('plugin') }}</strong></div>
          <div class="summary-chip"><span>{{ t('pluginServer.pcUnknown') }}</span><strong class="mono">{{ countByScope('unknown') }}</strong></div>
        </div>
        <div class="relative">
          <div v-if="loadingList" class="absolute inset-0 z-10 flex items-center justify-center bg-background/50 backdrop-blur-sm rounded-lg">
            <Loader2 class="h-8 w-8 animate-spin text-primary" />
          </div>
          
          <div v-if="groups.length" class="group-stack scrollbar">
            <section v-for="group in groups" :key="group.key" class="group">
              <header class="group__head">
                <strong>{{ group.title }}</strong>
                <span class="mono">{{ group.items.length }}</span>
              </header>
              <p class="group__desc">{{ group.desc }}</p>
              <button
                v-for="file in group.items"
                :key="file.relativePath"
                type="button"
                class="file-card"
                :class="{ active: selectedPath === file.relativePath, core: file.scope !== 'plugin' }"
                @click="selectFile(file.relativePath)"
              >
                <div class="file-card__head">
                  <strong :title="file.name">{{ file.name }}</strong>
                  <span class="file-tag" :class="`tag--${file.scope}`">{{ scopeLabel(file.scope) }}</span>
                </div>
                <p class="mono" :title="file.relativePath">{{ file.relativePath }}</p>
                <div class="file-card__meta">
                  <span>{{ formatFileSize(file.size) }}</span>
                  <span>{{ reloadLabel(file.reloadHint) }}</span>
                  <span>{{ file.pluginName || t('pluginServer.pcUnidentified') }}</span>
                </div>
              </button>
            </section>
          </div>
          <div v-else class="panel-empty">{{ t('pluginServer.pcNoEditableFiles') }}</div>
        
        </div>
      </aside>

      <section class="surface-panel editor">
        <div class="section-head">
          <div>
            <h2 class="section-head__title">{{ selectedFile?.name || t('pluginServer.pcNoFileSelected') }}</h2>
            <p class="section-head__meta">
              {{ selectedFile ? `${scopeLabel(selectedFile.scope)} · ${selectedReloadNote}` : t('pluginServer.pcNoFileHint') }}
            </p>
          </div>
          <div class="section-tools actions">
            <Button v-if="selectedPath && dirty" size="sm" variant="outline" @click="loadContent(selectedPath)">
              <RotateCcw class="mr-2 h-4 w-4" />
              {{ t('pluginServer.pcReset') }}
            </Button>
            <Button v-if="selectedPath" size="sm" :disabled="!dirty || saving" @click="save(false)">
              <Loader2 v-if="saving" class="mr-2 h-4 w-4 animate-spin" />
              <Save v-else class="mr-2 h-4 w-4" />
              {{ t('pluginServer.pcSave') }}
            </Button>
            <Button
              v-if="selectedPath && selectedFile?.reloadHint === 'reload-attempt'"
              size="sm"
              variant="default"
              :disabled="!dirty || saving"
              @click="save(true)"
            >
              <Loader2 v-if="saving" class="mr-2 h-4 w-4 animate-spin" />
              <Zap v-else class="mr-2 h-4 w-4" />
              {{ t('pluginServer.pcSaveAndReload') }}
            </Button>
          </div>
        </div>

        <div v-if="selectedFile" class="banner-row">
          <span class="status-pill" :class="selectedFile.scope === 'plugin' ? 'tone-online' : 'tone-warn'">{{ scopeLabel(selectedFile.scope) }}</span>
          <span class="status-pill">{{ t('pluginServer.pcFormat') }} <span class="mono">{{ selectedFile.format.toUpperCase() }}</span></span>
          <span class="status-pill">{{ t('pluginServer.pcOwnerLabel') }} <span class="mono">{{ selectedFile.pluginName || '--' }}</span></span>
          <span class="status-pill">{{ t('pluginServer.pcSize') }} <span class="mono">{{ formatFileSize(selectedFile.size) }}</span></span>
        </div>

        <div v-if="selectedFile && (selectedFile.scope === 'tshock-core' || selectedFile.scope === 'ssc')" class="notice notice--warn">
          <strong>{{ selectedFile.scope === 'ssc' ? t('pluginServer.pcEditSSC') : t('pluginServer.pcEditCore') }}</strong>
          <p>{{ t('pluginServer.pcCoreEditHint') }}</p>
          <Button size="sm" variant="outline" @click="router.push('/plugin-server/config')" class="mt-4">
            <Zap class="mr-2 h-4 w-4" />
            {{ t('pluginServer.pcJumpToCoreConfig') }}
          </Button>
        </div>
        <div v-else-if="selectedFile && selectedFile.scope === 'unknown'" class="notice">
          <strong>{{ t('pluginServer.pcUnknownFile') }}</strong>
          <p>{{ t('pluginServer.pcUnknownHint') }}</p>
        </div>
        <div v-else-if="selectedFile" class="notice notice--ok">
          <strong>{{ t('pluginServer.pcPluginFile') }}</strong>
          <p>{{ t('pluginServer.pcPluginFileHint') }}</p>
        </div>

        <div class="editor-shell">
          <div class="relative h-full w-full">
            <div v-if="loadingContent" class="absolute inset-0 z-10 flex items-center justify-center bg-background/50 backdrop-blur-sm rounded-lg">
              <Loader2 class="h-8 w-8 animate-spin text-primary" />
            </div>
            
            <div v-if="selectedPath" class="editor-host">
              <vue-monaco-editor
                v-model:value="draft"
                :language="language"
                :theme="isDark ? 'vs-dark' : 'vs'"
                :height="editorHeight"
                :options="editorOptions"
                @mount="onEditorMount"
              />
            </div>
            <div v-else class="editor-empty">
              <FileText class="h-16 w-16 text-muted-foreground mb-4" />
              <strong>{{ t('pluginServer.pcNoFileTitle') }}</strong>
              <p>{{ t('pluginServer.pcNoFileDesc') }}</p>
            </div>
          
          </div>
        </div>
      </section>
    </section>
  </div>
</template>

<script setup lang="ts">
import { message } from '@/components/ui/toast'
import { confirmDialog } from '@/components/ui/confirm'
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { ArrowLeft, FileText, RefreshCw, Save, Zap, RotateCcw, Loader2 } from 'lucide-vue-next'
import Badge from '@/components/ui/badge/Badge.vue'
import Button from '@/components/ui/button/Button.vue'
import PageHeader from '@/components/ui/page-header/PageHeader.vue'
import { getPluginConfigs, getPluginConfigContent, savePluginConfig, type PluginConfigFile, type PluginConfigReloadHint, type PluginConfigScope } from '@/api/pluginConfig'
import { getPluginServerBootstrapStatus } from '@/api/pluginServer'
import { VueMonacoEditor } from '@guolao/vue-monaco-editor'
import { useTheme } from '@/shared/composables/useTheme'

const router = useRouter()
const { t } = useI18n()
const { theme, isDark } = useTheme()
const loadingList = ref(false)
const loadingContent = ref(false)
const saving = ref(false)
const files = ref<PluginConfigFile[]>([])
const selectedPath = ref('')
const original = ref('')
const draft = ref('')
const tshockVersion = ref(t('pluginServer.pcUnidentifiedLabel'))

const dirty = computed(() => original.value !== draft.value)
const selectedFile = computed(() => files.value.find(file => file.relativePath === selectedPath.value) || null)
const pluginCount = computed(() => files.value.filter(file => file.scope === 'plugin').length)
const coreCount = computed(() => files.value.filter(file => file.scope === 'tshock-core' || file.scope === 'ssc').length)
const isTShock6 = computed(() => /^v?6/i.test(tshockVersion.value))
const tshockVersionLabel = computed(() => tshockVersion.value || t('pluginServer.pcUnidentifiedLabel'))
const language = computed(() => {
  switch (selectedFile.value?.format) {
    case 'json': return 'json'
    case 'xml': return 'xml'
    case 'ini': return 'ini'
    case 'yml':
    case 'yaml': return 'yaml'
    case 'toml': return 'toml'
    default: return 'plaintext'
  }
})
const selectedScopeNote = computed(() => {
  switch (selectedFile.value?.scope) {
    case 'tshock-core': return t('pluginServer.pcScopeCore')
    case 'ssc': return t('pluginServer.pcScopeSSC')
    case 'plugin': return t('pluginServer.pcScopePlugin')
    case 'unknown': return t('pluginServer.pcScopeUnknown')
    default: return t('pluginServer.pcScopeDefault')
  }
})
const selectedReloadNote = computed(() => {
  switch (selectedFile.value?.reloadHint) {
    case 'restart-recommended': return t('pluginServer.pcReloadRestart')
    case 'reload-attempt': return t('pluginServer.pcReloadAttempt')
    case 'unknown': return t('pluginServer.pcReloadUnknown')
    default: return t('pluginServer.pcReloadDefault')
  }
})

const groups = computed(() => [
  { key: 'tshock-core' as PluginConfigScope, title: t('pluginServer.pcTshockCore'), desc: t('pluginServer.pcGroupCoreDesc'), items: files.value.filter(file => file.scope === 'tshock-core') },
  { key: 'ssc' as PluginConfigScope, title: t('pluginServer.pcSSC'), desc: t('pluginServer.pcGroupSSCDesc'), items: files.value.filter(file => file.scope === 'ssc') },
  { key: 'plugin' as PluginConfigScope, title: t('pluginServer.pcPlugin'), desc: t('pluginServer.pcGroupPluginDesc'), items: files.value.filter(file => file.scope === 'plugin') },
  { key: 'unknown' as PluginConfigScope, title: t('pluginServer.pcUnknown'), desc: t('pluginServer.pcGroupUnknownDesc'), items: files.value.filter(file => file.scope === 'unknown') }
].filter(group => group.items.length > 0))

const editorHeight = computed(() => {
  if (typeof window === 'undefined') return '560px'
  return window.innerWidth < 768 ? '360px' : '620px'
})

const editorOptions = computed(() => ({
  automaticLayout: true,
  wordWrap: 'on',
  minimap: { enabled: typeof window !== 'undefined' ? window.innerWidth >= 768 : true },
  fontSize: typeof window !== 'undefined' && window.innerWidth < 768 ? 13 : 14,
  scrollBeyondLastLine: false,
  tabSize: 2,
  insertSpaces: true
}))

const scopeLabel = (scope: PluginConfigScope) => {
  switch (scope) {
    case 'tshock-core': return t('pluginServer.pcTshockCore')
    case 'ssc': return t('pluginServer.pcSSC')
    case 'plugin': return t('pluginServer.pcPlugin')
    default: return t('pluginServer.pcUnknown')
  }
}

const reloadLabel = (hint: PluginConfigReloadHint) => {
  switch (hint) {
    case 'restart-recommended': return t('pluginServer.pcReloadLabelRestart')
    case 'reload-attempt': return t('pluginServer.pcReloadLabelReload')
    default: return t('pluginServer.pcReloadLabelUnknown')
  }
}

const countByScope = (scope: PluginConfigScope) => files.value.filter(file => file.scope === scope).length

const formatFileSize = (bytes: number) => {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`
}

const onEditorMount = (editor: any) => {
  if (language.value === 'json') {
    setTimeout(() => editor.getAction('editor.action.formatDocument')?.run(), 100)
  }
}

const loadBootstrap = async () => {
  try {
    const res = await getPluginServerBootstrapStatus()
    if (res.success && res.data?.tshockVersion) tshockVersion.value = res.data.tshockVersion
  } catch (error) {
    console.error('Failed to load bootstrap status:', error)
  }
}

const loadContent = async (path: string) => {
  loadingContent.value = true
  try {
    const res = await getPluginConfigContent(path)
    if (res.success && res.data) {
      selectedPath.value = res.data.relativePath
      original.value = res.data.content
      draft.value = res.data.content
    }
  } catch (error: any) {
    console.error('Failed to load file content:', error)
    message.error(t('pluginServer.pcLoadContentFailed'))
  } finally {
    loadingContent.value = false
  }
}

const ensureSelected = async () => {
  if (!files.value.length) {
    selectedPath.value = ''
    original.value = ''
    draft.value = ''
    return
  }
  if (files.value.some(file => file.relativePath === selectedPath.value)) return
  const first = files.value.find(file => file.scope === 'plugin') || files.value[0]
  if (first) await loadContent(first.relativePath)
}

const loadFiles = async () => {
  loadingList.value = true
  try {
    const res = await getPluginConfigs()
    if (res.success && res.data) {
      files.value = res.data.files || []
      await ensureSelected()
    }
  } catch (error: any) {
    console.error('Failed to load config files:', error)
    message.error(t('pluginServer.pcLoadListFailed'))
  } finally {
    loadingList.value = false
  }
}

const selectFile = async (path: string) => {
  if (path === selectedPath.value) return
  if (dirty.value && !(await confirmDialog({ description: t('pluginServer.pcUnsavedConfirm') }))) return
  await loadContent(path)
}

const save = async (hotReload: boolean) => {
  if (!selectedPath.value) return
  if (language.value === 'json') {
    try { JSON.parse(draft.value) } catch { message.error(t('pluginServer.pcJsonError')); return }
  }
  saving.value = true
  try {
    const res = await savePluginConfig(selectedPath.value, draft.value, hotReload)
    if (res.success && res.data) {
      original.value = draft.value
      message.success(res.data.message || t('pluginServer.pcSaveSuccess'))
      await loadFiles()
    }
  } catch (error: any) {
    console.error('Failed to save config:', error)
    message.error(error.response?.data?.message || t('pluginServer.pcSaveFailed'))
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  await Promise.all([loadFiles(), loadBootstrap()])
})
</script>

<style scoped>
.plugin-config-page{min-width:0;overflow-x:clip;padding-bottom:2rem}
.status-pill{display:inline-flex;align-items:center;gap:4px;padding:4px 10px;border-radius:999px;font-size:11px;font-weight:600;background:hsl(var(--muted));color:hsl(var(--muted-foreground));border:1px solid hsl(var(--border))}
.status-pill .mono{font-weight:700;color:hsl(var(--foreground))}
.tone-warn{background:hsl(40 70% 50%/0.12);color:hsl(40 70% 50%);border-color:hsl(40 70% 50%/0.25)}
.tone-online{background:hsl(142 70% 40%/0.12);color:hsl(142 70% 40%);border-color:hsl(142 70% 40%/0.25)}
.status-strip{display:grid;grid-template-columns:repeat(4,1fr);gap:12px;margin:16px 0}
.status-cell{padding:14px 16px;border:1px solid hsl(var(--border));border-radius:var(--radius);background:hsl(var(--card))}
.status-cell__label{font-size:11px;font-weight:600;text-transform:uppercase;letter-spacing:.08em;color:hsl(var(--muted-foreground))}
.status-cell__value{display:block;margin:6px 0 4px;font-size:15px;font-weight:700;color:hsl(var(--foreground))}
.status-cell__note{font-size:11px;color:hsl(var(--muted-foreground));line-height:1.5}
.section-head{display:flex;flex-wrap:wrap;justify-content:space-between;align-items:flex-start;gap:12px;margin-bottom:14px}
.section-head__title{font-size:16px;font-weight:700;margin:0;color:hsl(var(--foreground))}
.section-head__meta{margin:2px 0 0;font-size:12px;color:hsl(var(--muted-foreground))}
.section-tools{display:flex;flex-wrap:wrap;gap:6px}
.panel-empty{padding:32px;text-align:center;color:hsl(var(--muted-foreground));font-size:13px}

.banner-row,.actions{display:flex;flex-wrap:wrap;gap:8px}
.compat-panel{padding:16px 18px;background:hsl(var(--muted))}
.compat-panel p,.guide p,.group__desc,.file-card p,.file-card__meta,.notice p{margin:0;color:hsl(var(--muted-foreground));line-height:1.7}
.guide-grid{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:12px}
.guide{padding:18px;border:1px solid hsl(var(--border));border-radius:var(--radius);background:hsl(var(--card))}
.guide--plugin{border-left:3px solid hsl(var(--primary))}
.guide--core{border-left:3px solid hsl(40 70% 50%)}
.guide--reload{border-left:3px solid hsl(210 80% 60%)}
.guide__eyebrow{font-size:11px;font-weight:700;letter-spacing:.14em;text-transform:uppercase;color:hsl(var(--muted-foreground))}
.guide h2{margin:10px 0 8px;font-size:18px;line-height:1.3}
.workspace{display:grid;grid-template-columns:minmax(320px,380px) minmax(0,1fr);gap:12px;align-items:start}
.sidebar,.editor{min-width:0;padding:18px}
.editor{overflow:hidden}
.summary-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px;margin:14px 0}
.summary-chip,.group,.notice{border:1px solid hsl(var(--border));border-radius:var(--radius);background:hsl(var(--card))}
.summary-chip{padding:12px}
.summary-chip span,.group__desc,.file-card p,.file-card__meta,.status-cell__note,.section-head__meta{font-size:12px;color:hsl(var(--muted-foreground));line-height:1.6}
.summary-chip strong{display:block;margin-top:6px;color:hsl(var(--foreground))}
.group-stack{display:flex;flex-direction:column;gap:12px;max-height:680px;min-width:0;overflow-x:hidden;overflow-y:auto;padding-right:2px}
.group{padding:12px}
.group__head,.file-card__head{display:flex;justify-content:space-between;gap:10px;align-items:flex-start}
.file-card{display:block;width:100%;min-width:0;margin-top:10px;padding:12px;border:1px solid hsl(var(--border));border-radius:var(--radius);background:hsl(var(--card));text-align:left;color:inherit;cursor:pointer;transition:border-color .2s ease,transform .2s ease}
.file-card:hover{border-color:hsl(var(--primary)/0.4)}
.file-card.active{border-color:hsl(var(--primary)/0.6);background:hsl(var(--primary)/0.08)}
.file-card.core{border-color:hsl(40 70% 50% / 0.3)}
.file-card p{margin-top:5px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.file-card__meta{display:flex;flex-wrap:wrap;gap:10px;margin-top:8px}
.file-tag{display:inline-flex;align-items:center;min-height:24px;padding:0 8px;border-radius:999px;font-size:12px;font-weight:700}
.tag--tshock-core,.tag--ssc{background:hsl(40 70% 50% / 0.15);color:hsl(40 70% 50%)}
.tag--plugin{background:hsl(var(--primary)/0.12);color:hsl(var(--primary))}
.tag--unknown{background:hsl(210 80% 60% / 0.12);color:hsl(210 80% 60%)}
.notice{display:grid;gap:8px;padding:14px 16px;margin:12px 0}
.notice--warn{background:hsl(40 70% 50% / 0.1);border-color:hsl(40 70% 50% / 0.25)}
.notice--ok{background:hsl(var(--primary)/0.08);border-color:hsl(var(--primary)/0.2)}
.editor-shell{min-height:520px}
.editor-host{min-width:0;max-width:100%;border:1px solid hsl(var(--border));border-radius:var(--radius);overflow:hidden}
.editor-empty{min-height:520px;display:grid;place-items:center;gap:10px;padding:24px;border:1px dashed hsl(var(--border));border-radius:var(--radius);background:hsl(var(--muted));text-align:center}
.editor-empty__icon{font-size:32px;color:hsl(var(--primary))}
.file-name{display:block;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font-size:16px}
.mono{font-family:ui-monospace,SFMono-Regular,Menlo,Monaco,Consolas,"Liberation Mono","Courier New",monospace;font-variant-numeric:tabular-nums}

@media (max-width:1180px){.guide-grid,.workspace{grid-template-columns:1fr}}
@media (max-width:768px){.sidebar,.editor{padding:16px}.summary-grid{grid-template-columns:1fr}.editor-shell,.editor-empty{min-height:360px}}
</style>
