import api from './client'
// One row of GET /players and GET /players/banned. Field names must match the
// json tags of PlayerListItem in api/player.go (checked by
// test/contracts/player-list.test.mjs). playTime is in seconds and already
// includes the session that is still in progress.
export interface PlayerListItem {
  id: number
  name: string
  ip: string
  roomId: number
  roomName: string
  roomType: string
  roomTypeText: string
  loginCount: number
  playTime: number
  status: string
  online: boolean
  banned: boolean
  lastSeen?: string
  joinTime?: string
  banReason?: string
  banTime?: string
  operator?: string
}
interface PlayerListResponse {
  success: boolean
  data?: PlayerListItem[]
  error?: string
  message?: string
}
export function getPlayers(status?: string, roomId?: number) {
  const params: any = {}
  if (status) params.status = status
  if (roomId) params.roomId = roomId
  return api.get<PlayerListResponse>('/players', { params })
}
export function getBannedPlayers(roomId?: number) {
  return api.get<PlayerListResponse>('/players/banned', {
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