import api from './client'

export interface LogApiResponse<TLogs> {
  success: boolean
  data: {
    logs: TLogs
  }
  message?: string
  error?: string
}

export function getPanelLogs(lines: number = 500): Promise<LogApiResponse<string[]>> {
  return api.get('/logs/panel', { params: { lines } })
}

export function getServerLogs(roomId: string | number, lines: number = 500): Promise<LogApiResponse<string>> {
  return api.get(`/logs/server/${roomId}`, { params: { lines } })
}

export function getRecentActivities() {
  return api.get('/logs/activity')
}