import api from './client'

interface ServerModeResponse {
  success: boolean
  data: {
    mode: 'rooms' | 'plugin-server'
  }
  message?: string
  error?: string
}

export function getServerMode() {
  return api<ServerModeResponse>({
    url: '/user/server-mode',
    method: 'get'
  })
}

export function updateServerMode(mode: 'rooms' | 'plugin-server') {
  return api<ServerModeResponse>({
    url: '/user/server-mode',
    method: 'put',
    data: { mode }
  })
}
