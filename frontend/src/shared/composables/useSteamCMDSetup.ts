import { computed, onMounted, onUnmounted, ref } from 'vue'
import { getSteamCMDStatus, installSteamCMD, type SteamCMDSetupStatus } from '@/api/workshop'

const POLL_INTERVAL_MS = 1500

export function useSteamCMDSetup() {
  const steamcmdStatus = ref({
    os: '',
    installed: false,
    needsRepair: false,
    depsInstalled: false,
    depsCommands: [] as string[],
    downloadedMods: 0,
    path: '',
    detail: ''
  })
  const setup = ref<SteamCMDSetupStatus | null>(null)
  const statusLoading = ref(false)
  const statusKnown = ref(false)
  const statusError = ref('')
  const startError = ref('')
  const submitting = ref(false)
  const steamcmdReady = computed(() => statusKnown.value && steamcmdStatus.value.installed &&
    steamcmdStatus.value.depsInstalled && !setup.value?.running)
  const installingSteamCMD = computed(() => submitting.value || (statusKnown.value && !!setup.value?.running))
  const setupError = computed(() => setup.value?.done && !setup.value.success ? setup.value.error : startError.value)
  let pollTimer: ReturnType<typeof setTimeout> | undefined
  let disposed = false

  function stopPolling() {
    clearTimeout(pollTimer)
    pollTimer = undefined
  }

  async function loadSteamCMDStatus() {
    if (disposed || statusLoading.value || submitting.value) return
    stopPolling()
    statusLoading.value = true
    statusError.value = ''
    try {
      const { data } = await getSteamCMDStatus()
      if (disposed) return
      steamcmdStatus.value = {
        os: data.os,
        installed: data.ready ?? data.installed,
        needsRepair: !!data.needs_repair,
        depsInstalled: data.deps_installed,
        depsCommands: data.deps_commands ?? [],
        downloadedMods: data.downloaded_mods,
        path: data.launcher_exists ?? data.installed ? data.path : '',
        detail: data.message ?? ''
      }
      setup.value = data.setup ?? null
      statusKnown.value = true
      if (data.setup?.running || steamcmdReady.value) startError.value = ''
      if (data.setup?.running) pollTimer = setTimeout(loadSteamCMDStatus, POLL_INTERVAL_MS)
    } catch (error) {
      if (!disposed) {
        statusKnown.value = false
        statusError.value = error instanceof Error ? error.message : String(error)
      }
    } finally {
      statusLoading.value = false
    }
  }

  async function startSteamCMDSetup() {
    if (disposed || !statusKnown.value || statusLoading.value || installingSteamCMD.value || steamcmdReady.value) return
    submitting.value = true
    startError.value = ''
    setup.value = null
    try {
      const response = await installSteamCMD()
      if (!disposed) setup.value = response.data ?? null
    } catch (error) {
      if (!disposed) startError.value = error instanceof Error ? error.message : String(error)
    } finally {
      submitting.value = false
    }
    await loadSteamCMDStatus()
  }

  onMounted(loadSteamCMDStatus)
  onUnmounted(() => {
    disposed = true
    stopPolling()
  })

  return { steamcmdStatus, statusLoading, statusKnown, statusError, steamcmdReady, setup, setupError,
    installingSteamCMD, loadSteamCMDStatus, startSteamCMDSetup }
}
