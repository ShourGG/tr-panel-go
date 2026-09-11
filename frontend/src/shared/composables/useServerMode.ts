import { message } from '@/components/ui/toast'
import { ref, computed } from 'vue'
import { getServerMode, updateServerMode } from '@/api/serverMode'
// import { message } from 'ant-design-vue'



type ServerMode = 'rooms' | 'plugin-server'
type StoredModeCache = {
  mode: ServerMode
  loadedAt: number
}

const MODE_STORAGE_KEY = 'panel_server_mode_cache'
const MODE_CACHE_MS = 300000

const readStoredModeCache = (): StoredModeCache | null => {
  if (typeof window === 'undefined') return null

  try {
    const raw = localStorage.getItem(MODE_STORAGE_KEY)
    if (!raw) return null

    const parsed = JSON.parse(raw) as Partial<StoredModeCache>
    if ((parsed.mode === 'rooms' || parsed.mode === 'plugin-server') && typeof parsed.loadedAt === 'number') {
      return {
        mode: parsed.mode,
        loadedAt: parsed.loadedAt
      }
    }
  } catch (error) {
    console.warn('读取面板模式缓存失败:', error)
  }

  return null
}

const writeStoredModeCache = (mode: ServerMode, loadedAt: number) => {
  if (typeof window === 'undefined') return

  localStorage.setItem(MODE_STORAGE_KEY, JSON.stringify({ mode, loadedAt }))
}

const clearStoredModeCache = () => {
  if (typeof window === 'undefined') return

  localStorage.removeItem(MODE_STORAGE_KEY)
}

const initialModeCache = readStoredModeCache()
const loading = ref(false)
const currentMode = ref<ServerMode>(initialModeCache?.mode || 'rooms')
const initialized = ref(Boolean(initialModeCache))
const lastLoadedAt = ref(initialModeCache?.loadedAt || 0)

let modeLoadPromise: Promise<void> | null = null

const applyModeState = (mode: ServerMode, loadedAt = Date.now()) => {
  currentMode.value = mode
  initialized.value = true
  lastLoadedAt.value = loadedAt
  writeStoredModeCache(mode, loadedAt)
}

export function useServerMode() {
  const loadMode = async (force = false) => {
    if (!localStorage.getItem('token')) {
      currentMode.value = 'rooms'
      initialized.value = false
      lastLoadedAt.value = 0
      clearStoredModeCache()
      return
    }

    if (!force && initialized.value && Date.now() - lastLoadedAt.value < MODE_CACHE_MS) return
    if (modeLoadPromise && !force) return modeLoadPromise

    try {
      modeLoadPromise = (async () => {
        const res = await getServerMode()
        if (res.success) {
          applyModeState(res.data.mode)
        }
      })()

      await modeLoadPromise
    } catch (error) {
      console.error('加载模式失败:', error)
    } finally {
      if (modeLoadPromise) {
        await modeLoadPromise.catch(() => undefined)
        modeLoadPromise = null
      }
    }
  }

  const refreshModeInBackground = () => {
    if (modeLoadPromise || !localStorage.getItem('token')) return

    void loadMode()
  }

  const switchMode = async (mode: ServerMode, options?: { silent?: boolean }) => {
    if (loading.value) return false
    loading.value = true
    try {
      const res = await updateServerMode(mode)
      if (res.success) {
        applyModeState(mode)
        if (!options?.silent) {
          message.success('模式切换成功')
        }
        return true
      } else {
        if (!options?.silent) {
          message.error(res.error || '切换失败')
        }
        return false
      }
    } catch (error: any) {
      if (!options?.silent) {
        message.error('切换失败: ' + error.message)
      }
      return false
    } finally {
      loading.value = false
    }
  }

  const isRoomsMode = computed(() => currentMode.value === 'rooms')
  const isPluginServerMode = computed(() => currentMode.value === 'plugin-server')

  return {
    currentMode,
    loading,
    initialized,
    lastLoadedAt,
    loadMode,
    refreshModeInBackground,
    switchMode,
    isRoomsMode,
    isPluginServerMode
  }
}
