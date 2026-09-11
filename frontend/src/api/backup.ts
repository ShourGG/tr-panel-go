import api from './client'

const API_BASE_URL = import.meta.env.VITE_API_BASE_URL || '/api'

const resolveDownloadHref = (downloadUrl: string) => {
  if (/^https?:\/\//i.test(downloadUrl)) {
    return downloadUrl
  }
  if (downloadUrl.startsWith('/')) {
    if (/^https?:\/\//i.test(API_BASE_URL)) {
      return new URL(downloadUrl, API_BASE_URL).toString()
    }
    return downloadUrl
  }
  return `${API_BASE_URL.replace(/\/$/, '')}/${downloadUrl.replace(/^\//, '')}`
}

const triggerTicketDownload = (downloadUrl: string, fallbackName: string) => {
  const anchor = document.createElement('a')
  anchor.href = resolveDownloadHref(downloadUrl)
  anchor.download = fallbackName
  anchor.rel = 'noopener'
  document.body.appendChild(anchor)
  anchor.click()
  anchor.remove()
}

const encodeBackupId = (id: string) => encodeURIComponent(id)

export type BackupUploadStatus = 'local_only' | 'pending' | 'uploaded' | 'failed'

export interface BackupSummary {
  id: string
  name: string
  roomId: number
  roomName: string
  type: string
  size: number
  createdAt: string
  serverType?: string
  worldFile?: string
  hasManifest?: boolean
  metadataSource?: string
  detectedWorldFiles?: string[]
  storageType?: string
  remoteBucket?: string
  remoteKey?: string
  remoteUrl?: string
  uploadStatus?: BackupUploadStatus
  uploadError?: string
  checksumSha256?: string
  uploadedAt?: string
  lastVerifiedAt?: string
}

export interface BackupAnalysisCheck {
  key: string
  label: string
  status: 'success' | 'warning' | 'fatal'
  detail: string
}

export interface BackupRestoreAnalysis {
  backup: BackupSummary
  targetRoom: {
    id: number
    name: string
    serverType: string
    worldFile: string
    status: string
  }
  canRestore: boolean
  requiresForce: boolean
  fatalIssues: string[]
  warnings: string[]
  checks: BackupAnalysisCheck[]
}

export interface BackupRecordState {
  id: string
  storageType?: string
  remoteBucket?: string
  remoteKey?: string
  remoteUrl?: string
  uploadStatus?: BackupUploadStatus
  uploadError?: string
  checksumSha256?: string
  uploadedAt?: string
  lastVerifiedAt?: string
}

export function getBackups() {
  return api.get('/backups')
}

export function createBackup(data: { roomId: number; type?: string; note?: string }) {
  return api.post('/backups', data)
}

export function uploadBackup(file: File) {
  const formData = new FormData()
  formData.append('file', file)
  return api.post('/backups/upload', formData, {
    headers: {
      'Content-Type': 'multipart/form-data'
    }
  })
}

export function analyzeBackup(id: string, data: { targetRoomId: number }) {
  const backupId = encodeBackupId(id)
  return api.post<{
    success: boolean
    data: BackupRestoreAnalysis
    error?: string
    message?: string
  }>(`/backups/${backupId}/analyze`, data)
}

export function restoreBackup(id: string, data: { targetRoomId: number; force?: boolean }) {
  const backupId = encodeBackupId(id)
  return api.post(`/backups/${backupId}/restore`, data)
}

export function syncBackupToRemote(id: string) {
  const backupId = encodeBackupId(id)
  return api.post<{
    success: boolean
    data: {
      message: string
      record: BackupRecordState
    }
  }>(`/backups/${backupId}/sync`)
}

export function verifyBackupRemote(id: string) {
  const backupId = encodeBackupId(id)
  return api.post<{
    success: boolean
    data: {
      message: string
      record: BackupRecordState
      result: {
        bucket: string
        key: string
        remoteUrl?: string
        remoteEtag?: string
        remoteSize: number
        checksumSha256?: string
        verifiedAt: string
      }
    }
  }>(`/backups/${backupId}/verify`)
}

export function deleteBackup(id: string) {
  const backupId = encodeBackupId(id)
  return api.delete(`/backups/${backupId}`)
}

export async function downloadBackup(id: string, fallbackName: string = 'backup.zip') {
  const response = await api.post<{
    success: boolean
    data: {
      ticket: string
      downloadUrl: string
      fileName?: string
      expiresAt: string
      mode?: string
    }
  }>(`/backups/${encodeBackupId(id)}/download-ticket`)

  const downloadUrl = response?.data?.downloadUrl
  const fileName = response?.data?.fileName || fallbackName
  if (!downloadUrl) {
    throw new Error('未获取到下载链接')
  }
  triggerTicketDownload(downloadUrl, fileName)
  return {
    fileName,
    expiresAt: response?.data?.expiresAt,
    mode: response?.data?.mode
  }
}
