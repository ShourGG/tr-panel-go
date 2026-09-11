import api from './client'

export interface AuthUser {
  id: number
  username: string
  role: string
  customUid?: string
  createdAt?: string
  updatedAt?: string
}

interface ApiResponse<T> {
  success: boolean
  data?: T
  message?: string
  error?: string
}

interface CheckHasUsersResponse {
  success: boolean
  hasUsers: boolean
  userCount?: number
  message?: string
  error?: string
}

const CHECK_USERS_CACHE_KEY = 'auth_check_users_cache'
const CHECK_USERS_CACHE_TTL = 30000

const readCheckUsersCache = (): CheckHasUsersResponse | null => {
  if (typeof window === 'undefined') {
    return null
  }

  const raw = sessionStorage.getItem(CHECK_USERS_CACHE_KEY)
  if (!raw) {
    return null
  }

  try {
    const parsed = JSON.parse(raw) as { expiresAt: number, data: CheckHasUsersResponse }
    if (parsed.expiresAt > Date.now()) {
      return parsed.data
    }
  } catch (error) {
    console.debug('读取用户检查缓存失败:', error)
  }

  sessionStorage.removeItem(CHECK_USERS_CACHE_KEY)
  return null
}

const writeCheckUsersCache = (data: CheckHasUsersResponse) => {
  if (typeof window === 'undefined') {
    return
  }

  sessionStorage.setItem(CHECK_USERS_CACHE_KEY, JSON.stringify({
    expiresAt: Date.now() + CHECK_USERS_CACHE_TTL,
    data
  }))
}

export function checkHasUsers() {
  const cached = readCheckUsersCache()
  if (cached) {
    return Promise.resolve(cached)
  }

  return api.get<CheckHasUsersResponse>('/auth/check-users', {
    headers: {
      Accept: 'application/json',
      'Cache-Control': 'no-cache'
    }
  }).then(data => {
    if (data.success) {
      writeCheckUsersCache(data)
    }
    return data
  })
}
export function register(data: {
  username: string
  password: string
}) {
  return api.post('/auth/register', data)
}
export function login(username: string, password: string) {
  return api.post<ApiResponse<{ token: string, user: AuthUser }>>('/auth/login', { username, password })
}
export function getCurrentUser() {
  return api.get<ApiResponse<AuthUser>>('/auth/me')
}
export function updateCurrentUserProfile(customUid: string) {
  return api.put<ApiResponse<AuthUser>>('/auth/profile', { customUid })
}
export function changeCurrentUserPassword(currentPassword: string, newPassword: string) {
  return api.put<ApiResponse<null>>('/auth/password', { currentPassword, newPassword })
}
export function getToken() {
  return localStorage.getItem('token')
}
export function setToken(token: string) {
  localStorage.setItem('token', token)
}
export function removeToken() {
  localStorage.removeItem('token')
}
export function getUserInfo(): AuthUser | null {
  const userInfo = localStorage.getItem('userInfo')
  return userInfo ? JSON.parse(userInfo) : null
}
export function setUserInfo(userInfo: AuthUser) {
  localStorage.setItem('userInfo', JSON.stringify(userInfo))
}
export function removeUserInfo() {
  localStorage.removeItem('userInfo')
}
