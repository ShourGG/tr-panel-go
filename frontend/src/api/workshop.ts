import api from './client'
export function queryMods(params: {
  page?: number
  pageSize?: number
  searchText?: string
  sortBy?: string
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
    timeout: 30000
  })
}
export function getDownloadingMods() {
  return api({
    url: '/mods/downloading',
    method: 'get'
  })
}

export function getSteamCMDStatus() {
  return api({
    url: '/steamcmd/status',
    method: 'get'
  })
}

export function installSteamCMD() {
  return api({
    url: '/steamcmd/install',
    method: 'post',
    timeout: 300000
  })
}
