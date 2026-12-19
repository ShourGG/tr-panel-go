// Kick, ban and unban from a row of the player list.
//
// The request names the row's room (see playerActionConfig in
// src/api/player.ts). The backend refuses with 409 when the row no longer
// matches the server: the player left that room ("玩家所在房间已变化，请重试"),
// is in no room the panel can act on, or the room's process changed. Sending
// the same request again only gets the same refusal, so every failure reloads
// the list, and a 409 is reported as 'stale' so the ban dialog closes instead
// of retrying with the old row. The admin then acts on the reloaded row.

export type PlayerActionOutcome = 'done' | 'failed' | 'stale'

export interface PlayerActionReply {
  success?: boolean
  message?: string
  error?: string
}

export interface PlayerActionHandlers {
  // Called once the server accepted the action.
  succeeded: () => void
  // Called with the server's error text, '' when it sent none.
  failed: (text: string) => void
  // Reloads the player list. Not awaited: the list loads in the background.
  reload: () => unknown
}

const errorText = (error: unknown): string => {
  const text = (error as { message?: unknown } | null | undefined)?.message
  return typeof text === 'string' ? text : ''
}

// isStalePlayerRow reports whether a failed action was refused because the
// row it was clicked in is out of date (HTTP 409, ApiError.status).
export const isStalePlayerRow = (error: unknown): boolean =>
  (error as { status?: unknown } | null | undefined)?.status === 409

export async function runPlayerAction(
  request: () => Promise<PlayerActionReply | undefined>,
  handlers: PlayerActionHandlers
): Promise<PlayerActionOutcome> {
  let reply: PlayerActionReply | undefined
  try {
    reply = await request()
  } catch (error) {
    handlers.failed(errorText(error))
    void handlers.reload()
    return isStalePlayerRow(error) ? 'stale' : 'failed'
  }
  if (reply?.success) {
    handlers.succeeded()
    void handlers.reload()
    return 'done'
  }
  handlers.failed(reply?.message || reply?.error || '')
  void handlers.reload()
  return 'failed'
}
