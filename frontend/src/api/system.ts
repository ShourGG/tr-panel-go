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
export function checkGameInstalled() {
  return api.get('/game/check')
}
