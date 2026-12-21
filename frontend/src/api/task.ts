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
// The schedule page shows the error of these calls itself (for example the
// TASK_ROOM_* 400s of create and update), so the API client must not toast
// the same text a second time.
const reportedByCaller = { suppressErrorToast: true }
export const createTask = (data: {
  name: string
  type: string
  cronExpression: string
  params: any
  description?: string
  enabled?: boolean
}) => {
  return api.post('/tasks', data, reportedByCaller)
}
export const updateTask = (id: number, data: {
  name?: string
  type?: string
  cronExpression?: string
  params?: any
  description?: string
  enabled?: boolean
}) => {
  return api.put(`/tasks/${id}`, data, reportedByCaller)
}
export const deleteTask = (id: number) => {
  return api.delete(`/tasks/${id}`, reportedByCaller)
}
export const toggleTask = (id: number, enabled: boolean) => {
  return api.post(`/tasks/${id}/toggle`, { enabled }, reportedByCaller)
}
export const executeTask = (id: number) => {
  return api.post(`/tasks/${id}/execute`, undefined, reportedByCaller)
}
export const getTaskLogs = (id: number, limit?: number) => {
  return api.get(`/tasks/${id}/logs`, {
    params: { limit }
  })
}
export const deleteTaskLogs = (id: number) => {
  return api.delete(`/tasks/${id}/logs`)
}