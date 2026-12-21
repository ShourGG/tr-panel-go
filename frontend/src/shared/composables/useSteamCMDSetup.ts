import { computed, onMounted, onUnmounted, ref } from 'vue'
import { getSteamCMDStatus, installSteamCMD, type SteamCMDSetupStatus } from '@/api/workshop'

const POLL_INTERVAL_MS = 1500
const STATUS_RETRY_DELAYS_MS = [1500, 3000, 6000, 12000, 24000]

export function useSteamCMDSetup() {
  const steamcmdStatus = ref({
    os: '',
    installed: false,
    needsRepair: false,
    setupAction: '',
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
  const statusRetrying = ref(false)
  const startError = ref('')
  const submitting = ref(false)
  const steamcmdReady = computed(() => statusKnown.value && steamcmdStatus.value.installed &&
    steamcmdStatus.value.depsInstalled && !setup.value?.running)
  // SteamCMD is ready but the 32-bit runtime libraries are missing: the setup
  // installs only them and does not download SteamCMD again.
  const dependenciesOnlySetup = computed(() => statusKnown.value && steamcmdStatus.value.setupAction === 'dependencies')
  const installingSteamCMD = computed(() => submitting.value || !!setup.value?.running)
  const canStartSteamCMDSetup = computed(() => statusKnown.value && !statusError.value &&
    !statusLoading.value && !installingSteamCMD.value && !steamcmdReady.value)
  const setupError = computed(() => submitting.value ? '' :
    startError.value || (setup.value?.done && !setup.value.success ? setup.value.error : ''))
  let pollTimer: ReturnType<typeof setTimeout> | undefined
  let retryCount = 0
  let disposed = false

  function stopPolling() {
    clearTimeout(pollTimer)
    pollTimer = undefined
  }

  async function fetchSteamCMDStatus() {
    if (disposed || statusLoading.value || submitting.value) return
    stopPolling()
    statusLoading.value = true
    try {
      const { data } = await getSteamCMDStatus()
      if (disposed) return
      steamcmdStatus.value = {
        os: data.os,
        installed: data.ready ?? data.installed,
        needsRepair: !!data.needs_repair,
        setupAction: data.setup_action ?? '',
        depsInstalled: data.deps_installed,
        depsCommands: data.deps_commands ?? [],
        downloadedMods: data.downloaded_mods,
        path: (data.launcher_exists ?? data.installed) ? data.path : '',
        detail: data.message ?? ''
      }
      setup.value = data.setup ?? null
      statusKnown.value = true
      statusError.value = ''
      statusRetrying.value = false
      retryCount = 0
      if (setup.value?.running || steamcmdReady.value) startError.value = ''
      if (setup.value?.running) pollTimer = setTimeout(fetchSteamCMDStatus, POLL_INTERVAL_MS)
    } catch (error) {
      if (disposed) return
      statusError.value = error instanceof Error ? error.message || error.name : String(error)
      statusRetrying.value = retryCount < STATUS_RETRY_DELAYS_MS.length
      if (statusRetrying.value) {
        pollTimer = setTimeout(fetchSteamCMDStatus, STATUS_RETRY_DELAYS_MS[retryCount])
        retryCount++
      }
    } finally {
      if (!disposed) statusLoading.value = false
    }
  }

  async function loadSteamCMDStatus() {
    if (disposed || statusLoading.value || submitting.value) return
    retryCount = 0
    await fetchSteamCMDStatus()
  }

  async function startSteamCMDSetup() {
    if (disposed || !canStartSteamCMDSetup.value) return
    submitting.value = true
    startError.value = ''
    try {
      const response = await installSteamCMD()
      if (!disposed && response.data) setup.value = response.data
    } catch (error) {
      if (!disposed) startError.value = error instanceof Error ? error.message : String(error)
    } finally {
      if (!disposed) submitting.value = false
    }
    await loadSteamCMDStatus()
  }

  onMounted(loadSteamCMDStatus)
  onUnmounted(() => {
    disposed = true
    stopPolling()
  })

  return { steamcmdStatus, statusLoading, statusKnown, statusError, statusRetrying, steamcmdReady, setup, setupError,
    installingSteamCMD, canStartSteamCMDSetup, dependenciesOnlySetup, loadSteamCMDStatus, startSteamCMDSetup }
}
