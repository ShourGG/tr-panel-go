import api from './client'
export function getPlayers(status?: string, roomId?: number) {
  const params: any = {}
  if (status) params.status = status
  if (roomId) params.roomId = roomId
  return api.get('/players', { params })
}
export function getBannedPlayers(roomId?: number) {
  return api.get('/players/banned', {
    params: roomId ? { roomId } : undefined
  })
}
export function kickPlayer(id: number) {
  return api.post(`/players/${id}/kick`)
}
export function banPlayer(id: number, reason?: string) {
  return api.post(`/players/${id}/ban`, { reason })
}
export function unbanPlayer(id: number) {
  return api.post(`/players/${id}/unban`)
}