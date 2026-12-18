import api from './client'
export function getRooms() {
  return api.get('/rooms')
}
export function getAvailableWorlds(serverType: string) {
  return api.get('/rooms/worlds', { params: { serverType } })
}
// Callers that report the error themselves (RoomList and the Dashboard show world
// errors inline or as a long toast, see toastRoomActionError) pass
// { suppressErrorToast: true } so the API client does not toast the same error as well.
export interface RoomRequestOptions {
  suppressErrorToast?: boolean
}
export function createRoom(data: any, options: RoomRequestOptions = {}) {
  return api.post('/rooms', data, options)
}
export function updateRoom(id: number, data: any, options: RoomRequestOptions = {}) {
  return api.put(`/rooms/${id}`, data, options)
}
export function startRoom(id: number, options: RoomRequestOptions = {}) {
  return api.post(`/rooms/${id}/start`, undefined, options)
}
export function stopRoom(id: number, options: RoomRequestOptions = {}) {
  return api.post(`/rooms/${id}/stop`, undefined, options)
}
export function restartRoom(id: number, options: RoomRequestOptions = {}) {
  return api.post(`/rooms/${id}/restart`, undefined, options)
}
export function sendRoomCommand(id: number, command: string) {
  return api.post(`/rooms/${id}/command`, { command })
}
export function deleteRoom(id: number, options: RoomRequestOptions = {}) {
  return api.delete(`/rooms/${id}`, options)
}
export function importWorld(formData: FormData) {
  return api.post('/rooms/import-world', formData, {
    headers: { 'Content-Type': 'multipart/form-data' },
    timeout: 120000 
  })
}
export function deleteRoomAdminToken(id: number) {
  return api.delete(`/rooms/${id}/admin-token`)
}
export function regenerateRoomAdminToken(id: number) {
  return api.post(`/rooms/${id}/admin-token/regenerate`)
}
