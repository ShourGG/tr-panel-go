import api from './client'
export interface ScheduledTask {
  id: number
  name: string
  type: string
  enabled: boolean
  cronExpression: string
  params: string
  description: string
  createdAt: string
  updatedAt: string
  lastRunAt?: string
  nextRunAt?: string
  lastRunStatus?: string
  lastRunError?: string
  runCount: number
  successCount: number
  failedCount: number
}
export interface TaskExecutionLog {
  id: number
  taskId: number
  status: string
  startedAt: string
  finishedAt?: string
  duration?: number
  errorMessage?: string
  output?: string
}
export const getTasks = () => {
  return api.get('/tasks')
}
export const getTask = (id: number) => {
  return api.get(`/tasks/${id}`)
}
export const createTask = (data: {
  name: string
  type: string
  cronExpression: string
  params: any
  description?: string
  enabled?: boolean
}) => {
  return api.post('/tasks', data)
}
export const updateTask = (id: number, data: {
  name?: string
  type?: string
  cronExpression?: string
  params?: any
  description?: string
  enabled?: boolean
}) => {
  return api.put(`/tasks/${id}`, data)
}
export const deleteTask = (id: number) => {
  return api.delete(`/tasks/${id}`)
}
export const toggleTask = (id: number, enabled: boolean) => {
  return api.post(`/tasks/${id}/toggle`, { enabled })
}
export const executeTask = (id: number) => {
  return api.post(`/tasks/${id}/execute`)
}
export const getTaskLogs = (id: number, limit?: number) => {
  return api.get(`/tasks/${id}/logs`, {
    params: { limit }
  })
}
export const deleteTaskLogs = (id: number) => {
  return api.delete(`/tasks/${id}/logs`)
}