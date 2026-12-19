import api from './client'
export interface StatsOverview {
  totalPlayers: number
  onlinePlayers: number
  todayActive: number
  weekActive: number
  monthActive: number
  bannedPlayers: number
}
export interface PlayerRanking {
  rank: number
  playerId: number
  playerName: string
  value: number
  valueStr?: string
}
export interface PlayerDetail {
  id: number
  name: string
  ip?: string
  roomId: number
  roomName?: string
  status: string
  totalPlayTime: number
  playTimeStr?: string
  loginCount: number
  lastLoginTime?: string
  lastLogoutTime?: string
  firstSeen: string
  isBanned: boolean
}
export interface TrendData {
  dates: string[]
  activePlayers: number[]
  totalPlayTime: number[]
}
export interface TrendQuery {
  range: `${number}${'h' | 'd' | 'w' | 'm'}`
  granularity: 'hour' | 'day' | 'week' | 'month'
}
export interface RoomDistribution {
  roomId: number
  roomName: string
  playerCount: number
}
export interface PlayerSession {
  id: number
  playerId: number
  playerName?: string
  roomId: number
  roomName?: string
  joinTime: string
  leaveTime?: string
  duration: number
  ipAddress?: string
  createdAt: string
}
interface ApiResponse<T = any> {
  success: boolean
  data?: T
  error?: string
  message?: string
}
// The browser's zone, so "today" and the trend's hours, days, weeks and
// months are the viewer's rather than the server's. tz is the IANA name;
// tzOffset (minutes east of UTC) is the backend's fallback when it cannot use
// the name. Without either the backend uses its own zone.
export function statsTimeZoneParams(now: Date = new Date()): { tz?: string; tzOffset: number } {
  // getTimezoneOffset() is UTC minus local time; `|| 0` avoids sending -0.
  const params: { tz?: string; tzOffset: number } = { tzOffset: -now.getTimezoneOffset() || 0 }
  try {
    const tz = Intl.DateTimeFormat().resolvedOptions().timeZone
    if (tz) params.tz = tz
  } catch {
    // No Intl time zone support: the offset alone still places the buckets.
  }
  return params
}
export function getStatsOverview() {
  return api<ApiResponse<StatsOverview>>({
    url: '/stats/overview',
    method: 'get',
    params: statsTimeZoneParams()
  })
}
export function getRankings(type: string = 'playtime', limit: number = 10) {
  return api<ApiResponse<{ rankings: PlayerRanking[]; type: string }>>({
    url: '/stats/rankings',
    method: 'get',
    params: { type, limit }
  })
}
export function getPlayerList(
  page: number = 1,
  pageSize: number = 20,
  sortBy: string = 'totalPlayTime',
  order: string = 'desc',
  search: string = ''
) {
  return api<ApiResponse<{
    players: PlayerDetail[]
    total: number
    page: number
    pageSize: number
  }>>({
    url: '/stats/players',
    method: 'get',
    params: { page, pageSize, sortBy, order, search }
  })
}
export function getTrends(params: TrendQuery) {
  return api<ApiResponse<TrendData>>({
    url: '/stats/trends',
    method: 'get',
    params: { ...params, ...statsTimeZoneParams() }
  })
}
export function getDistribution() {
  return api<ApiResponse<RoomDistribution[]>>({
    url: '/stats/distribution',
    method: 'get'
  })
}
export function getPlayerSessions(
  playerId: number,
  page: number = 1,
  pageSize: number = 20
) {
  return api<ApiResponse<{
    sessions: PlayerSession[]
    total: number
    page: number
    pageSize: number
  }>>({
    url: `/stats/sessions/${playerId}`,
    method: 'get',
    params: { page, pageSize }
  })
}
