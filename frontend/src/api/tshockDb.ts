import api from './client'
export interface TShockUser {
  id: number
  username: string
  password: string
  uuid: string
  usergroup: string
  registered: string
  lastAccessed: string
  knownIPs: string
}
export interface TShockBan {
  ticketNumber: number
  identifier: string
  reason: string
  banningUser: string
  date: number
  expiration: number
  dateStr: string
  expirationStr: string
  isActive: boolean
  banType: string
}
export interface TShockRegion {
  id: number
  name: string
  x: number
  y: number
  width: number
  height: number
  worldId: number | string
  z: number
  owner: string
  groups: string
  users: string
  locked: number
}
export interface TShockWarp {
  id: number
  name: string
  x: number
  y: number
  worldId: number | string
}
export interface TShockLog {
  id: number
  username: string
  ip: string
  command: string
  date: string
}
export type TShockRoomId = number | string

type TShockQueryParams = Record<string, unknown>

const withRoomId = (params?: TShockQueryParams, roomId?: TShockRoomId): TShockQueryParams | undefined => {
  if (roomId === undefined || roomId === null || roomId === '') {
    return params
  }
  return { ...params, roomId }
}

export function getTShockStats(roomId?: TShockRoomId) {
  return api({
    url: '/tshock-db/stats',
    method: 'get',
    params: withRoomId(undefined, roomId)
  })
}
export function getTShockUsers(params?: {
  page?: number
  pageSize?: number
  search?: string
  group?: string
  roomId?: TShockRoomId
}) {
  return api({
    url: '/tshock-db/users',
    method: 'get',
    params
  })
}
export function createTShockUser(data: {
  username: string
  password: string
  uuid?: string
  usergroup: string
}, roomId?: TShockRoomId) {
  return api({
    url: '/tshock-db/users',
    method: 'post',
    data,
    params: withRoomId(undefined, roomId)
  })
}
export function updateTShockUser(data: {
  id: number
  uuid: string
  usergroup: string
}, roomId?: TShockRoomId) {
  return api({
    url: '/tshock-db/users',
    method: 'put',
    data,
    params: withRoomId(undefined, roomId)
  })
}
export function deleteTShockUser(id: number, roomId?: TShockRoomId) {
  return api({
    url: `/tshock-db/users/${id}`,
    method: 'delete',
    params: withRoomId(undefined, roomId)
  })
}
export function getTShockBans(params?: {
  page?: number
  pageSize?: number
  activeOnly?: boolean
  banType?: string
  roomId?: TShockRoomId
}) {
  return api({
    url: '/tshock-db/bans',
    method: 'get',
    params
  })
}
export function addTShockBan(data: {
  identifier: string
  reason: string
  banningUser: string
  duration: number
}, roomId?: TShockRoomId) {
  return api({
    url: '/tshock-db/bans',
    method: 'post',
    data,
    params: withRoomId(undefined, roomId)
  })
}
export function removeTShockBan(ticketNumber: number, roomId?: TShockRoomId) {
  return api({
    url: `/tshock-db/bans/${ticketNumber}`,
    method: 'delete',
    params: withRoomId(undefined, roomId)
  })
}
export function getTShockRegions(roomId?: TShockRoomId) {
  return api({
    url: '/tshock-db/regions',
    method: 'get',
    params: withRoomId(undefined, roomId)
  })
}
export function getTShockWarps(roomId?: TShockRoomId) {
  return api({
    url: '/tshock-db/warps',
    method: 'get',
    params: withRoomId(undefined, roomId)
  })
}
export function getTShockLogs(params?: {
  page?: number
  pageSize?: number
  username?: string
  roomId?: TShockRoomId
}) {
  return api({
    url: '/tshock-db/logs',
    method: 'get',
    params
  })
}
