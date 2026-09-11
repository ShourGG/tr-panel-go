export function buildAuthenticatedWebSocketUrl(path: string): string {
  if (typeof window === 'undefined') {
    return path
  }

  const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
  const baseUrl = `${protocol}//${window.location.host}`
  const resolvedPath = path.startsWith('ws://') || path.startsWith('wss://')
    ? path
    : `${path.startsWith('/') ? '' : '/'}${path}`
  const url = new URL(resolvedPath, baseUrl)
  const token = localStorage.getItem('token')?.trim()

  if (token) {
    url.searchParams.set('token', token)
  }

  return url.toString()
}
