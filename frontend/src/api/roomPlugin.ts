import api from './client'

export interface RoomPlugin {
  name: string
  size: number
  enabled: boolean
  uploadTime: string
}

export interface PluginStoreItem {
  Name: string
  AssemblyName: string
  Author?: string
  Repository?: string
  GitHubURL?: string
  Version?: string
  Description?: Record<string, string>
}

export interface PluginInstallProgress {
  id: string
  pluginName: string
  status: string
  stage?: string
  progress: number
  message: string
  startTime?: string | null
}

export interface PluginStoreResponse {
  plugins: PluginStoreItem[]
  total: number
  fromCache?: boolean
  cacheTime?: string | null
  stale?: boolean
  warning?: string
}

export interface PluginInstallResponse {
  message: string
  progressId: string
}

export function getRoomPlugins(roomId: number) {
  return api.get<{ success: boolean; data: RoomPlugin[] }>(`/rooms/${roomId}/plugins`)
}

export function uploadRoomPlugin(roomId: number, file: File) {
  const formData = new FormData()
  formData.append('file', file)
  return api.post(`/rooms/${roomId}/plugins`, formData, {
    headers: {
      'Content-Type': 'multipart/form-data'
    }
  })
}

export function deleteRoomPlugin(roomId: number, pluginName: string) {
  return api.delete(`/rooms/${roomId}/plugins/${encodeURIComponent(pluginName)}`)
}

export function getRoomPluginStore(refresh: boolean = false) {
  return api.get<PluginStoreResponse>('/plugins/store', {
    params: refresh ? { refresh: true } : undefined
  })
}

export function installRoomPluginFromStore(roomId: number, pluginId: string) {
  return api.post<PluginInstallResponse>(`/rooms/${roomId}/plugins/store/${encodeURIComponent(pluginId)}/install`)
}

export function getRoomPluginInstallProgress(progressId: string) {
  return api.get<PluginInstallProgress>(`/plugins/install-progress/${encodeURIComponent(progressId)}`)
}
