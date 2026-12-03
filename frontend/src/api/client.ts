import axios, { type AxiosInstance, type AxiosRequestConfig, type AxiosResponse } from 'axios'
import { message } from '@/components/ui/toast'

const API_BASE_URL = import.meta.env.VITE_API_BASE_URL || '/api'

type RequestConfig<D = any> = AxiosRequestConfig<D> & { suppressErrorToast?: boolean }

interface ApiClient {
  <T = any, D = any>(config: RequestConfig<D>): Promise<T>
  get<T = any>(url: string, config?: RequestConfig): Promise<T>
  delete<T = any>(url: string, config?: RequestConfig): Promise<T>
  post<T = any, D = any>(url: string, data?: D, config?: RequestConfig<D>): Promise<T>
  put<T = any, D = any>(url: string, data?: D, config?: RequestConfig<D>): Promise<T>
  patch<T = any, D = any>(url: string, data?: D, config?: RequestConfig<D>): Promise<T>
}

const AUTH_WHITELIST = new Set(['/login', '/register'])
let redirectingToLogin = false

const handleUnauthorized = () => {
  localStorage.removeItem('token')
  localStorage.removeItem('userInfo')

  if (typeof window === 'undefined') {
    return
  }

  if (AUTH_WHITELIST.has(window.location.pathname) || redirectingToLogin) {
    return
  }

  redirectingToLogin = true
  message.error('登录已过期，请重新登录')
  window.location.assign('/login')
}

const instance: AxiosInstance = axios.create({
  baseURL: API_BASE_URL,
  timeout: 300000,
  headers: {
    'Content-Type': 'application/json'
  }
})

const getErrorMessage = (error: any) => {
  if (error?.response?.data) {
    return error.response.data.error || error.response.data.message || error.message || '请求失败'
  }
  return error?.message || '请求失败'
}

instance.interceptors.request.use(
  config => {
    const token = localStorage.getItem('token')
    if (token) {
      config.headers.Authorization = `Bearer ${token}`
    }
    return config
  },
  error => Promise.reject(error)
)

instance.interceptors.response.use(
  (response: AxiosResponse) => {
    const responseData = response.data

    if (responseData instanceof Blob) {
      return responseData
    }

    if (typeof responseData === 'string' && responseData.includes('<!DOCTYPE')) {
      return Promise.reject(new Error('API 返回了 HTML 页面，请检查后端路由配置'))
    }

    if (responseData && typeof responseData === 'object' && 'success' in responseData) {
      if (responseData.success) {
        return responseData
      }
      return Promise.reject(new Error(responseData.error || responseData.message || '请求失败'))
    }

    if (responseData && typeof responseData === 'object' && 'code' in responseData) {
      const { code, data, message: msg } = responseData
      if (code === 0 || code === 200) {
        return data
      }
      if (code === 401) {
        handleUnauthorized()
      }
      return Promise.reject(new Error(msg || '请求失败'))
    }

    return responseData
  },
  error => {
    if (error.response?.status === 401) {
      handleUnauthorized()
      return Promise.reject(new Error(getErrorMessage(error)))
    }
    if (error.config?.suppressErrorToast) {
      return Promise.reject(new Error(getErrorMessage(error)))
    }
    if (error.response) {
      const { status, data } = error.response
      const errorText = data?.error || data?.message || error.message || '请求失败'
      if (status === 403) {
        message.error(errorText || '没有权限访问此资源')
      } else if (status === 404) {
        message.error(errorText || '请求的资源不存在')
      } else if (status >= 500) {
        message.error(errorText)
      } else {
        message.error(errorText)
      }
    } else if (error.request) {
      message.error('网络错误，请检查网络连接')
    } else {
      message.error('请求配置错误')
    }

    return Promise.reject(new Error(getErrorMessage(error)))
  }
)

const api = (<T = any, D = any>(config: RequestConfig<D>) => instance.request<any, T, D>(config)) as ApiClient

api.get = <T = any>(url: string, config?: RequestConfig) => instance.get<any, T>(url, config)
api.delete = <T = any>(url: string, config?: RequestConfig) => instance.delete<any, T>(url, config)
api.post = <T = any, D = any>(url: string, data?: D, config?: RequestConfig<D>) =>
  instance.post<any, T, D>(url, data, config)
api.put = <T = any, D = any>(url: string, data?: D, config?: RequestConfig<D>) =>
  instance.put<any, T, D>(url, data, config)
api.patch = <T = any, D = any>(url: string, data?: D, config?: RequestConfig<D>) =>
  instance.patch<any, T, D>(url, data, config)

export default api
