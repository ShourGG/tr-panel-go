import type { AxiosProgressEvent } from 'axios'
import api from './client'
export function getModProfiles() {
  return api({
    url: '/modconfig/profiles',
    method: 'get'
  })
}
export function createModProfile(data: {
  name: string
  description?: string
  mods?: any[]
}) {
  return api({
    url: '/modconfig/profiles',
    method: 'post',
    data
  })
}
export function updateModProfile(id: number, data: {
  name?: string
  description?: string
  mods?: any[]
}) {
  return api({
    url: `/modconfig/profiles/${id}`,
    method: 'put',
    data
  })
}
export function deleteModProfile(id: number) {
  return api({
    url: `/modconfig/profiles/${id}`,
    method: 'delete'
  })
}
export function getModsLibrary() {
  return api({
    url: '/mods',
    method: 'get'
  })
}
export function downloadMod(data: {
  workshopId: string
  title: string
  previewUrl?: string
  description?: string
  author?: string
}) {
  return api({
    url: '/mods',
    method: 'post',
    data: {
      workshopId: data.workshopId,
      name: data.title,
      previewUrl: data.previewUrl || ''
    },
    timeout: 300000,
    // The Workshop page (the only caller) shows exactly one toast per failure.
    suppressErrorToast: true
  })
}
export function deleteMod(modName: string) {
  return api({
    url: `/mods/${modName}`,
    method: 'delete'
  })
}

export function uploadMod(
  file: File,
  onUploadProgress?: (event: AxiosProgressEvent) => void,
  signal?: AbortSignal
) {
  const formData = new FormData()
  formData.append('file', file)
  return api.post('/mods/upload', formData, {
    headers: { 'Content-Type': 'multipart/form-data' },
    onUploadProgress,
    // No client timeout: big mods on a slow uplink can take longer than the default
    // 5 minutes. Stalls surface as network errors; the modal can abort via `signal`.
    timeout: 0,
    signal,
    // ModUploadModal shows failures inline; a global toast would only duplicate them.
    suppressErrorToast: true
  })
}
