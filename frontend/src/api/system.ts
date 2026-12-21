import api from './client'
export function getSystemInfo() {
  return api.get('/system/info')
}
export function getCpuUsage() {
  return api.get('/system/cpu')
}
export function getMemoryUsage() {
  return api.get('/system/memory')
}
export function getPanelStatus() {
  return api.get('/system/panel-status')
}
export function getUpdateInfo() {
  return api.get('/system/update-info')
}
export type RoomServerType = 'vanilla' | 'tmodloader' | 'tshock'

export type InstalledGameStatus = Record<RoomServerType, boolean> & {
  anyInstalled: boolean
  installedVersions?: Partial<Record<RoomServerType, string>>
  // Server types whose installation could not be determined (a TShock whose
  // .NET runtime check timed out), with the reason. Their flag is false.
  checkErrors?: Partial<Record<RoomServerType, string>>
  // A stable code per checkErrors entry ('runtime-check-timeout').
  checkErrorCodes?: Partial<Record<RoomServerType, string>>
}

export function checkGameInstalled() {
  return api.get<{ success: boolean; data: InstalledGameStatus }>('/game/check', { timeout: 10000 })
}
