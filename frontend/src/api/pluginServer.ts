import api from './client'
export type PluginServerRoomId = number | string
export interface PluginServer {
  id: number
  name: string
  port: number
  maxPlayers: number
  password?: string
  worldFile: string
  status: 'running' | 'stopped'
  pid?: number
  startTime?: string
  createdAt: string
  updatedAt: string
  worldSize: number      
  worldName: string      
  difficulty: number     
  seed?: string          
  worldEvil: string      
  serverName: string     
}
export type PluginServerSetupStep =
  | 'install-required'
  | 'runtime-required'
  | 'config-error'
  | 'unsupported-storage'
  | 'start-required'
  | 'creating-database'
  | 'schema-initializing'
  | 'awaiting-admin-binding'
  | 'ready'

export interface Plugin {
  name: string
  size: number
  enabled: boolean
  uploadTime: string
}

export interface PluginServerBootstrapStatus {
  installed: boolean
  runtimeReady: boolean
  configExists: boolean
  storageType: string
  dbPath: string
  dbExists: boolean
  schemaReady: boolean
  missingTables: string[]
  serverRunning: boolean
  setupToken: string
  setupStep: PluginServerSetupStep
  hint: string
  tshockVersion: string
  roomId?: number
  scope?: 'room' | 'plugin-server'
}
export interface ApiResponse<T = any> {
  success: boolean
  data?: T
  message?: string
  error?: string
}
export function getPluginServer(): Promise<ApiResponse<PluginServer>> {
  return api.get('/plugin-server')
}
export function getPluginServerBootstrapStatus(roomId?: PluginServerRoomId): Promise<ApiResponse<PluginServerBootstrapStatus>> {
  return api.get('/plugin-server/bootstrap-status', {
    params: roomId === undefined || roomId === null || roomId === '' ? undefined : { roomId }
  })
}
export function startPluginServer(): Promise<ApiResponse> {
  return api.post('/plugin-server/start')
}
export function stopPluginServer(): Promise<ApiResponse> {
  return api.post('/plugin-server/stop')
}
export function restartPluginServer(): Promise<ApiResponse> {
  return api.post('/plugin-server/restart')
}
export function updatePluginServerConfig(data: {
  port?: number
  maxPlayers?: number
  password?: string
  worldName?: string
  worldSize?: number
  difficulty?: number
  seed?: string
  worldEvil?: string
  serverName?: string
}): Promise<ApiResponse> {
  return api.put('/plugin-server/config', data)
}
export function checkPluginServerConfig(): Promise<ApiResponse<{ exists: boolean }>> {
  return api.get('/plugin-server/tshock-config/check')
}
export function initializePluginServerConfig(): Promise<ApiResponse> {
  return api.post('/plugin-server/tshock-config/initialize')
}
export function getPluginServerConfig(): Promise<ApiResponse<any>> {
  return api.get('/plugin-server/tshock-config')
}
export function savePluginServerConfig(config: any | string): Promise<ApiResponse> {
  if (typeof config === 'string') {
    return api.put('/plugin-server/tshock-config', config, {
      headers: {
        'Content-Type': 'application/json'
      },
      transformRequest: [(data) => data] 
    })
  }
  return api.put('/plugin-server/tshock-config', config)
}
export function detectTShockVersion(): Promise<ApiResponse<{ version: string; detected: boolean; message: string }>> {
  return api.get('/plugin-server/tshock-version')
}
export function getPluginServerLogs(fileName?: string): Promise<ApiResponse<{ logs: string }>> {
  const params = fileName ? { file: fileName } : {}
  return api.get('/plugin-server/logs', { params })
}
export function getPluginServerLogFiles(): Promise<ApiResponse<{ files: Array<{ name: string; size: number; modTime: number }> }>> {
  return api.get('/logs/server/0/files')
}
export function sendPluginServerCommand(command: string): Promise<ApiResponse> {
  return api.post('/plugin-server/command', { command })
}
export function getGlobalPlugins(): Promise<ApiResponse<Plugin[]>> {
  return api.get('/plugin-server/plugins')
}
export function uploadPlugin(file: File): Promise<ApiResponse> {
  const formData = new FormData()
  formData.append('file', file)
  return api.post('/plugin-server/plugins', formData, {
    headers: {
      'Content-Type': 'multipart/form-data'
    }
  })
}
export function deletePlugin(name: string): Promise<ApiResponse> {
  return api.delete(`/plugin-server/plugins/${encodeURIComponent(name)}`)
}
export function togglePlugin(name: string, enabled: boolean): Promise<ApiResponse> {
  return api.put(`/plugin-server/plugins/${encodeURIComponent(name)}/toggle`, { enabled })
}
export function copyPluginToRoom(pluginName: string, roomId: number): Promise<ApiResponse> {
  return api.post(`/plugin-server/plugins/${encodeURIComponent(pluginName)}/copy-to-room`, {
    roomId
  })
}
