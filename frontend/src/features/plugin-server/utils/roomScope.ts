export type RoomIdQueryValue = string | null | Array<string | null> | undefined

export function parseRoomIdQuery(value: RoomIdQueryValue): number | undefined {
  const raw = Array.isArray(value) ? value[0] : value
  if (typeof raw !== 'string' || !/^\d+$/.test(raw)) {
    return undefined
  }

  const roomId = Number(raw)
  return Number.isSafeInteger(roomId) && roomId > 0 ? roomId : undefined
}
