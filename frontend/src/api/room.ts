import api from './client'
export function getRooms() {
  return api.get('/rooms')
}
export function getAvailableWorlds(serverType: string) {
  return api.get('/rooms/worlds', { params: { serverType } })
}
export function createRoom(data: any) {
  return api.post('/rooms', data)
}
export function updateRoom(id: number, data: any) {
  return api.put(`/rooms/${id}`, data)
}
export function startRoom(id: number) {
  return api.post(`/rooms/${id}/start`)
}
export function stopRoom(id: number) {
  return api.post(`/rooms/${id}/stop`)
}
export function restartRoom(id: number) {
  return api.post(`/rooms/${id}/restart`)
}
export function sendRoomCommand(id: number, command: string) {
  return api.post(`/rooms/${id}/command`, { command })
}
export function deleteRoom(id: number) {
  return api.delete(`/rooms/${id}`)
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
