import { ref } from 'vue'

export type ToastType = 'success' | 'error' | 'info' | 'warning'

export interface Toast {
  id: string
  type: ToastType
  message: string
  description?: string
  duration?: number
}

// Global state for toasts
export const toasts = ref<Toast[]>([])

let count = 0
const generateId = () => {
  count = (count + 1) % Number.MAX_SAFE_INTEGER
  return Date.now().toString() + '-' + count
}

export const removeToast = (id: string) => {
  const index = toasts.value.findIndex(t => t.id === id)
  if (index !== -1) {
    toasts.value.splice(index, 1)
  }
}

export const addToast = (toast: Omit<Toast, 'id'>) => {
  const id = generateId()
  const duration = toast.duration ?? 3000
  
  toasts.value.push({ ...toast, id })

  if (duration > 0) {
    setTimeout(() => {
      removeToast(id)
    }, duration)
  }
  
  return id
}

// Compatible API with Ant Design's message
export const message = {
  success: (msg: string, duration?: number) => addToast({ type: 'success', message: msg, duration }),
  error: (msg: string, duration?: number) => addToast({ type: 'error', message: msg, duration }),
  info: (msg: string, duration?: number) => addToast({ type: 'info', message: msg, duration }),
  warning: (msg: string, duration?: number) => addToast({ type: 'warning', message: msg, duration }),
}
