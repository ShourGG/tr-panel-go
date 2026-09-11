import api from './client'

const API_BASE_URL = import.meta.env.VITE_API_BASE_URL || '/api'

interface UploadFileOptions {
  extract?: boolean
}

const getFallbackDownloadName = (path: string, archive: boolean) => {
  const rawName = path.split('/').filter(Boolean).pop() || 'download'
  if (archive && !rawName.toLowerCase().endsWith('.zip')) {
    return `${rawName}.zip`
  }
  return rawName
}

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

export function listFiles(path: string = '') {
  return api({
    url: '/files',
    method: 'get',
    params: { path }
  })
}
export function readFile(path: string) {
  return api({
    url: '/files/read',
    method: 'get',
    params: { path }
  })
}
export function writeFile(path: string, content: string) {
  return api({
    url: '/files/write',
    method: 'post',
    data: { path, content }
  })
}
export function uploadFile(path: string, file: any, options: UploadFileOptions = {}) {
  const formData = new FormData()
  formData.append('file', file)
  formData.append('path', path)
  if (options.extract) {
    formData.append('extract', 'true')
  }
  return api({
    url: '/files/upload',
    method: 'post',
    data: formData,
    headers: {
      'Content-Type': 'multipart/form-data'
    }
  })
}
export function extractFile(path: string, overwrite: boolean = false) {
  return api({
    url: '/files/extract',
    method: 'post',
    data: { path, overwrite }
  })
}

export async function downloadManagedFile(path: string, archive: boolean = false) {
  const fallbackName = getFallbackDownloadName(path, archive)
  const response = await api.post<{
    success: boolean
    data: {
      ticket: string
      downloadUrl: string
      fileName?: string
      expiresAt: string
      mode?: string
    }
  }>('/files/download-ticket', {
    path,
    archive
  })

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

export function deleteFile(path: string) {
  return api({
    url: '/files',
    method: 'delete',
    params: { path }
  })
}

export function renameFile(oldPath: string, newPath: string) {
  return api({
    url: '/files/rename',
    method: 'post',
    data: { oldPath, newPath }
  })
}
