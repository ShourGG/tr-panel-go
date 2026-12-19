// Pure helpers for the Workshop page. Keep this module free of imports so the
// contract tests can transpile and run it without Vue, axios or the toast UI.

// Stable backend error codes returned by GET /api/mods/search (HTTP 503).
export const STEAM_API_KEY_MISSING = 'STEAM_API_KEY_MISSING'
export const STEAM_API_KEY_INVALID = 'STEAM_API_KEY_INVALID'
export const STEAM_API_KEY_DOC_URL = 'https://steamcommunity.com/dev/apikey'

export type SteamApiKeyNotice = 'missing' | 'invalid'

export interface WorkshopSearchFailure {
  keyNotice: SteamApiKeyNotice | null
  toastMessage: string | null
}

export interface WorkshopSearchErrorMessages {
  // Shown when the error carries no usable message.
  fallback: string
  // Shown when the request got no HTTP response (status 0: network failure or timeout).
  network: string
}

interface RequestErrorDetails {
  code?: unknown
  status?: unknown
  message?: unknown
}

const errorDetails = (error: unknown): RequestErrorDetails =>
  (error && typeof error === 'object' ? error : {}) as RequestErrorDetails

// The text of the single toast for a failed Workshop request (search or
// download), or null when the API client already reported it: an expired
// session (HTTP 401) gets its own toast before the redirect to the login page.
export function workshopFailureToast(error: unknown, messages: WorkshopSearchErrorMessages): string | null {
  const details = errorDetails(error)
  if (details.status === 401) {
    return null
  }
  if (details.status === 0) {
    return messages.network
  }
  const text = typeof details.message === 'string' ? details.message.trim() : ''
  return text || messages.fallback
}

// Key problems become a persistent notice without a toast; every other
// failure produces at most one toast.
export function classifyWorkshopSearchError(error: unknown, messages: WorkshopSearchErrorMessages): WorkshopSearchFailure {
  const details = errorDetails(error)
  if (details.code === STEAM_API_KEY_MISSING) {
    return { keyNotice: 'missing', toastMessage: null }
  }
  if (details.code === STEAM_API_KEY_INVALID) {
    return { keyNotice: 'invalid', toastMessage: null }
  }
  return { keyNotice: null, toastMessage: workshopFailureToast(error, messages) }
}

export interface LatestRequest {
  signal: AbortSignal
  isLatest(): boolean
}

// Only the newest Workshop search may update the page. Typing fast or changing
// the page, sort or filter starts a new search while an older one can still be
// in flight; begin() aborts the previous request, and isLatest() lets a late
// response or error of an older request be dropped instead of replacing newer
// results or ending the newer request's loading state.
export function createLatestRequestTracker() {
  let latest = 0
  let controller: AbortController | null = null
  return {
    begin(): LatestRequest {
      controller?.abort()
      const current = new AbortController()
      controller = current
      const id = ++latest
      return { signal: current.signal, isLatest: () => id === latest }
    },
    // Abort the request in flight and drop its result (the page is closing).
    cancel(): void {
      controller?.abort()
      controller = null
      latest++
    },
  }
}

export interface WorkshopStaleResult {
  // When Steam returned these results; null if the backend sent no valid time.
  cachedAt: Date | null
}

// GET /api/mods/search answers with cached results flagged stale: true (and
// cachedAt) when Steam could not be reached. Configuration errors (missing or
// rejected key, request rejected by Steam) never fall back to cached results.
// Returns null for live results.
export function workshopStaleResult(data: unknown): WorkshopStaleResult | null {
  if (!data || typeof data !== 'object' || (data as { stale?: unknown }).stale !== true) {
    return null
  }
  const raw = (data as { cachedAt?: unknown }).cachedAt
  const cachedAt = typeof raw === 'string' && raw ? new Date(raw) : null
  return { cachedAt: cachedAt && !Number.isNaN(cachedAt.getTime()) ? cachedAt : null }
}

// Type filter of the Workshop page. mod_type comes from the backend's
// classifyWorkshopModSide (api/mod.go): server, both, client, nosync or unknown.
// 'all' (and any unexpected value) applies no filter.
export function filterWorkshopModsByType<T extends { mod_type?: unknown }>(mods: T[], filter: string): T[] {
  if (filter === 'server' || filter === 'both') {
    return mods.filter(mod => mod.mod_type === filter)
  }
  return mods
}

// The type filter runs on one page of results and can empty it, so pagination
// depends on the search total rather than on the mods left on this page;
// otherwise the user could not move past an emptied page.
export function showWorkshopPagination(loading: boolean, totalMods: number): boolean {
  return !loading && totalMods > 0
}

// Mirrors the backend's isValidWorkshopID (api/mod.go).
const WORKSHOP_ID_RE = /^\d{6,20}$/
const URL_SCHEME_RE = /^[a-z][a-z0-9+.-]*:\/\//i

// Accepts a numeric Workshop ID or a steamcommunity.com link that carries
// ?id=<Workshop ID>. Returns null for anything else.
export function parseWorkshopIdInput(input: string): string | null {
  const value = String(input ?? '').trim()
  if (!value) return null
  if (WORKSHOP_ID_RE.test(value)) return value

  let url: URL
  try {
    url = new URL(URL_SCHEME_RE.test(value) ? value : `https://${value}`)
  } catch {
    return null
  }
  if (url.protocol !== 'https:' && url.protocol !== 'http:') return null
  const host = url.hostname.toLowerCase()
  if (host !== 'steamcommunity.com' && !host.endsWith('.steamcommunity.com')) return null

  const id = url.searchParams.get('id')
  return id !== null && WORKSHOP_ID_RE.test(id) ? id : null
}

export interface DownloadStateLike {
  status?: string
  message?: string
}

export type DirectInstallStatus<S extends DownloadStateLike> =
  | { kind: 'idle' }
  | { kind: 'installed'; id: string }
  | { kind: 'progress'; id: string; state: S }

// A direct install has no card to show progress on. The download state can
// disappear between polls (for example after the backend clears a failed job),
// so a missing state is treated as idle instead of being dereferenced.
export function resolveDirectInstallStatus<S extends DownloadStateLike>(
  id: string,
  installedIds: { has(value: string): boolean },
  states: Record<string, S | undefined>
): DirectInstallStatus<S> {
  if (!id) return { kind: 'idle' }
  if (installedIds.has(id)) return { kind: 'installed', id }
  const state = states[id]
  if (!state) return { kind: 'idle' }
  return { kind: 'progress', id, state }
}
