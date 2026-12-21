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
// Kick, ban and unban act on the room of the list row they are clicked in:
// roomId is that row's roomId. The online list of one room shows a player in
// that room even when a same-named player joined another room later, so
// without it the action went to that other room. The backend refuses with
// 409 when the player is no longer in the room. PlayerList shows the error
// itself, so the API client does not toast it as well.
const playerActionConfig = (roomId?: number) => ({
  params: roomId && roomId > 0 ? { roomId } : undefined,
  suppressErrorToast: true
})
export function kickPlayer(id: number, roomId?: number) {
  return api.post(`/players/${id}/kick`, undefined, playerActionConfig(roomId))
}
export function banPlayer(id: number, reason?: string, roomId?: number) {
  return api.post(`/players/${id}/ban`, { reason }, playerActionConfig(roomId))
}
export function unbanPlayer(id: number, roomId?: number) {
  return api.post(`/players/${id}/unban`, undefined, playerActionConfig(roomId))
}