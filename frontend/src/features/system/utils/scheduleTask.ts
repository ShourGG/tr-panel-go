export type ScheduleTaskType = 'backup' | 'restart' | 'cleanup_backup' | 'cleanup_log' | 'broadcast' | 'custom_command'

export interface ScheduleTaskParams {
  roomId?: number
  roomIds?: number[]
  command?: string
  message?: string
  daysToKeep?: number
  backupType?: string
  note?: string
}

export interface ScheduleTaskTargetForm {
  roomId: number | null
  type: ScheduleTaskType
  payload: string
  daysToKeep: number
}

// roomIds: [0] is the backend's explicit "all rooms" sentinel
// (scheduler.AllRoomsRoomID). Pages up to v1.5.5 sent no room field for
// "all rooms" instead, which made a log cleanup clean only the panel log.
export const ALL_ROOMS_ROOM_ID = 0

// These types act on a running server, so the page keeps asking for one room.
const ROOM_REQUIRED_TASK_TYPES: readonly ScheduleTaskType[] = ['restart', 'broadcast', 'custom_command']

export const scheduleTaskRequiresRoom = (type: ScheduleTaskType) => ROOM_REQUIRED_TASK_TYPES.includes(type)

// The params sent for a task. Every type uses roomIds, so "all rooms" means
// the same thing for every task type.
export function buildScheduleTaskParams(form: ScheduleTaskTargetForm): ScheduleTaskParams {
  const params: ScheduleTaskParams = {
    roomIds: [form.roomId ? form.roomId : ALL_ROOMS_ROOM_ID]
  }
  if (form.type === 'backup') params.backupType = 'full'
  if (form.type === 'broadcast') params.message = form.payload.trim()
  if (form.type === 'custom_command') params.command = form.payload.trim()
  if (form.type === 'cleanup_backup' || form.type === 'cleanup_log') {
    params.daysToKeep = form.daysToKeep
  }
  return params
}

const toStoredRoomId = (value: unknown): number | null => {
  if (typeof value !== 'number' && typeof value !== 'string') return null
  const roomId = Number(value)
  return Number.isInteger(roomId) && roomId > 0 ? roomId : null
}

// The room a stored task targets, or null for all rooms. Like the backend
// (scheduler.ParseTaskRoomSelection), a non-null roomIds wins over the legacy
// scalar roomId, a bare roomIds value such as 5 counts as [5], and 0 or no
// room means all rooms.
export function scheduleTaskRoomId(params: ScheduleTaskParams): number | null {
  const stored: unknown = params.roomIds ?? params.roomId
  return toStoredRoomId(Array.isArray(stored) ? stored[0] : stored)
}
