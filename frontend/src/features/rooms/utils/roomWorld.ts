// Pure helpers for the room world settings. No imports, so contract tests can
// load this module in a vm without a bundler.

export type RoomEvilType = 'random' | 'corruption' | 'crimson'

export const DEFAULT_ROOM_EVIL_TYPE: RoomEvilType = 'random'
export const ROOM_EVIL_TYPES: readonly RoomEvilType[] = ['random', 'corruption', 'crimson']

// 409 codes whose backend message is already the complete explanation for
// the user (which name or world conflicts and what to do):
// - WORLD_NAME_CONFLICT: creating a room whose new world name is taken.
// - WORLD_VERSION_TOO_NEW: starting a room whose world is newer than the server.
// - WORLD_NOT_FOUND: starting a room whose chosen existing world is gone.
// - WORLD_GENERATION_IN_PROGRESS: starting a room whose shared world is still generating.
// The messages are long instructions, so the room requests are sent without
// the API client's short toast and RoomList keeps them readable instead.
export const ROOM_WORLD_CONFLICT_CODES: readonly string[] = [
  'WORLD_NAME_CONFLICT',
  'WORLD_VERSION_TOO_NEW',
  'WORLD_NOT_FOUND',
  'WORLD_GENERATION_IN_PROGRESS'
]

// How long a start or restart world error stays on screen (the default toast
// closes after 3 seconds; the messages are about 100 characters of advice).
export const ROOM_WORLD_ERROR_TOAST_MS = 20000

export function isRoomWorldConflictError(error: unknown): boolean {
  const { code, status } = (error ?? {}) as { code?: unknown; status?: unknown }
  return status === 409 && typeof code === 'string' && ROOM_WORLD_CONFLICT_CODES.includes(code)
}

// 400 code of a room create or update the backend refuses because of one
// field: a value outside the accepted list, a port or player count out of
// range, or a line break or other control character in a text field. The
// message names the field, so the room dialog shows it next to the form.
export const ROOM_INVALID_PARAMETER_CODE = 'INVALID_ROOM_PARAMETER'

export function isRoomParameterError(error: unknown): boolean {
  const { code, status } = (error ?? {}) as { code?: unknown; status?: unknown }
  return status === 400 && code === ROOM_INVALID_PARAMETER_CODE
}

// Reports a failed room action (create, update, start, restart, stop, delete) once.
// The caller sends the request with { suppressErrorToast: true }, so the API client
// does not toast it as well. A world error is shown for ROOM_WORLD_ERROR_TOAST_MS
// because its message is a long instruction; a request that got no response says
// so; anything else shows the error's own message.
export function toastRoomActionError(
  error: unknown,
  showError: (text: string, durationMs?: number) => void,
  t: (key: string) => string
): void {
  const { message, status } = (error ?? {}) as { message?: unknown; status?: unknown }
  if (isRoomWorldConflictError(error) && typeof message === 'string' && message) {
    showError(message, ROOM_WORLD_ERROR_TOAST_MS)
    return
  }
  if (status === 0) {
    showError(t('rooms.requestNetworkError'))
    return
  }
  showError(typeof message === 'string' && message ? message : t('common.error'))
}

// Only TShock has a world-evil launch option (-worldevil). The vanilla
// dedicated server and tModLoader always pick Corruption or Crimson at random
// when they create a world, so the choice is disabled for them.
export function canChooseRoomEvilType(serverType: string): boolean {
  return serverType === 'tshock'
}

// The evil type to show and save for a server type: the stored choice for
// TShock and always random otherwise. Stored values are read like the
// backend's roomEvilValue reads them (case-insensitive, legacy aliases
// 'corrupt', '1' and '2' included), so the edit dialog shows the evil TShock
// will really get; anything else falls back to random.
export function roomEvilTypeForServer(serverType: string, evilType: string | undefined | null): RoomEvilType {
  if (!canChooseRoomEvilType(serverType)) return DEFAULT_ROOM_EVIL_TYPE
  switch (String(evilType ?? '').trim().toLowerCase()) {
    case 'corruption':
    case 'corrupt':
    case '1':
      return 'corruption'
    case 'crimson':
    case '2':
      return 'crimson'
    default:
      return DEFAULT_ROOM_EVIL_TYPE
  }
}
