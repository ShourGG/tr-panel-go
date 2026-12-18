// Pure helpers for the .tmod upload flow. No imports, so contract tests can load
// this module in a vm without a bundler.

export type Translate = (key: string, named?: Record<string, unknown>) => string

// 'library': opened from the page header, no other dialog stays open.
// 'profileEditor': opened from inside the profile create/edit dialog.
export type ModUploadContext = 'library' | 'profileEditor'

const AXIOS_STATUS_TEXT = /^Request failed with status code \d+$/

// Maps a rejected upload (an ApiError, see toApiError in api/client.ts) to the
// text shown in the modal's inline alert. A failure without a response has
// status 0 and axios' code. Check order matters: axios reports both timeouts
// and aborted requests as ECONNABORTED, and only the timeout mentions "timeout".
// The upload request itself has no client timeout (uploadMod), so timeouts come
// from a reverse proxy (408/504) or from the network stack.
export function modUploadErrorMessage(error: unknown, t: Translate): string {
  const e = (error ?? {}) as { code?: unknown; status?: unknown; message?: unknown }
  const code = typeof e.code === 'string' ? e.code : ''
  // 0: sent but no response arrived; undefined: never sent.
  const status = typeof e.status === 'number' ? e.status : undefined
  const message = typeof e.message === 'string' ? e.message.trim() : ''
  // True when the response carried no server text (e.g. a proxy's HTML error page).
  const genericStatusText = !message || AXIOS_STATUS_TEXT.test(message)

  if (code === 'ETIMEDOUT' || (code === 'ECONNABORTED' && /timeout/i.test(message))) {
    return t('mods.uploadErrorTimeout')
  }
  // The panel checks the file header; explain what a valid .tmod file is in the UI language.
  if (code === 'MOD_UPLOAD_INVALID_FORMAT') {
    return t('mods.uploadErrorInvalidFormat')
  }
  // A bare 413 comes from a reverse proxy; the panel's JSON 413 (MOD_UPLOAD_TOO_LARGE)
  // keeps its own text, which names the configured limit and MOD_UPLOAD_MAX_MB.
  if (status === 413 && genericStatusText) {
    return t('mods.uploadErrorTooLarge')
  }
  if ((status === 408 || status === 504) && genericStatusText) {
    return t('mods.uploadErrorTimeout')
  }
  if (code === 'ERR_NETWORK' || code === 'ECONNABORTED' || status === 0) {
    return t('mods.uploadErrorNetwork')
  }
  if (status && genericStatusText) {
    return t('mods.uploadFailedWithStatus', { status })
  }
  // Server-provided text (e.g. "只能上传 .tmod 文件", "保存文件失败") is passed through.
  return message || t('mods.uploadFailed')
}

// An upload only adds the file to the global mod library. Rooms load the mods
// ticked in their own mod profile, regenerated on every start/restart, so the
// text must never claim the mod is enabled. `alreadySelected` covers re-uploading
// a mod that the profile being edited already ticks.
export function modUploadSuccessMessage(
  context: ModUploadContext,
  name: string,
  t: Translate,
  options: { alreadySelected?: boolean } = {}
): string {
  if (context === 'profileEditor') {
    return t(options.alreadySelected ? 'mods.uploadSuccessProfileEditorSelected' : 'mods.uploadSuccessProfileEditor', { name })
  }
  return t('mods.uploadSuccessLibrary', { name })
}

// The backend replies with the stored mod name (file name without .tmod).
export function uploadedModName(response: unknown, fileName: string): string {
  const name = (response as { data?: { name?: unknown } } | null | undefined)?.data?.name
  return typeof name === 'string' && name.trim() ? name.trim() : fileName.replace(/\.tmod$/i, '')
}
