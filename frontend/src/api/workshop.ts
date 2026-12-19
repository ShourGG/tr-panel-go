import api from './client'
export function queryMods(params: {
  page?: number
  pageSize?: number
  searchText?: string
  sortBy?: string
  // Lets the Workshop page abort a search that a newer one replaced.
  signal?: AbortSignal
}) {
  return api({
    url: '/mods/search',
    method: 'get',
    params: {
      query: params.searchText || '',
      searchText: params.searchText || '',
      page: params.page,
      pageSize: params.pageSize,
      sortBy: params.sortBy
    },
    signal: params.signal,
    timeout: 30000,
    // Workshop.vue owns the search error UI: a persistent notice for Steam API
    // key problems, otherwise a single toast.
    suppressErrorToast: true
  })
}
export function getDownloadingMods() {
  return api({
    url: '/mods/downloading',
    method: 'get'
  })
}

export interface SteamCMDSetupStatus {
  running: boolean
  step: number
  total: number
  stepName: string
  done: boolean
  success: boolean
  error: string
}

export interface SteamCMDStatus {
  os: string
  installed: boolean
  launcher_exists?: boolean
  ready?: boolean
  needs_repair?: boolean
  // What POST /steamcmd/install does next; 'dependencies': SteamCMD is ready
  // and only the 32-bit runtime libraries are installed.
  setup_action?: 'none' | 'dependencies' | 'install' | 'repair'
  deps_installed: boolean
  deps_commands?: string[]
  downloaded_mods: number
  path: string
  message?: string
  setup?: SteamCMDSetupStatus
}

export function getSteamCMDStatus() {
  return api<{ success: boolean; data: SteamCMDStatus }>({
    url: '/steamcmd/status',
    method: 'get',
    timeout: 10000,
    suppressErrorToast: true
  })
}

export function installSteamCMD() {
  return api<{ success: boolean; data?: SteamCMDSetupStatus }>({
    url: '/steamcmd/install',
    method: 'post',
    timeout: 10000
  })
}
