import { reactive } from 'vue'

export interface ConfirmOptions {
  title?: string
  description: string
  confirmText?: string
  cancelText?: string
  variant?: 'default' | 'destructive'
}

interface ConfirmState {
  open: boolean
  title: string
  description: string
  confirmText: string
  cancelText: string
  variant: 'default' | 'destructive'
}

export const confirmState = reactive<ConfirmState>({
  open: false,
  title: '',
  description: '',
  confirmText: '',
  cancelText: '',
  variant: 'default',
})

let resolver: ((value: boolean) => void) | null = null

export function confirmDialog(options: ConfirmOptions | string): Promise<boolean> {
  if (resolver) {
    resolver(false)
    resolver = null
  }

  const normalized: ConfirmOptions = typeof options === 'string'
    ? { description: options }
    : options

  confirmState.title = normalized.title || ''
  confirmState.description = normalized.description
  confirmState.confirmText = normalized.confirmText || ''
  confirmState.cancelText = normalized.cancelText || ''
  confirmState.variant = normalized.variant || 'default'
  confirmState.open = true

  return new Promise<boolean>((resolve) => {
    resolver = resolve
  })
}

export function resolveConfirm(result: boolean) {
  confirmState.open = false
  if (resolver) {
    const fn = resolver
    resolver = null
    fn(result)
  }
}
