import api from './client'

export function getManagedWorlds() {
  return api.get('/worlds')
}

export interface CreateWorldRequest {
  name: string
  size: number
  seed?: string
  filename: string
}

export function createWorld(data: CreateWorldRequest) {
  return api.post('/worlds', data)
}

export function deleteManagedWorld(filename: string) {
  return api.delete(`/worlds/${encodeURIComponent(filename)}`)
}

export function importWorld(data: FormData) {
  return api.post('/worlds/import', data, {
    headers: {
      'Content-Type': 'multipart/form-data'
    }
  })
}
