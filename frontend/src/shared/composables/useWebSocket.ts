import { ref, onUnmounted } from 'vue'
import { buildAuthenticatedWebSocketUrl } from '@/shared/lib/websocket'

export function useWebSocket(url: string, options: { autoConnect?: boolean } = { autoConnect: true }) {
  const status = ref<'connecting' | 'connected' | 'disconnected'>('disconnected')
  const messages = ref<any[]>([])
  let ws: WebSocket | null = null
  let reconnectTimer: any = null
  let retryCount = 0
  const maxRetries = 5

  const connect = () => {
    if (ws) return
    status.value = 'connecting'

    ws = new WebSocket(buildAuthenticatedWebSocketUrl(url))
    
    ws.onopen = () => {
      status.value = 'connected'
      retryCount = 0
    }
    
    ws.onmessage = (event) => {
      try {
        const data = JSON.parse(event.data)
        messages.value.push(data)
      } catch (e) {
        // If not JSON, push raw string
        messages.value.push(event.data)
      }
    }
    
    ws.onerror = (e) => {
      console.error('WebSocket error', e)
      // status will be updated in onclose
    }
    
    ws.onclose = () => {
      status.value = 'disconnected'
      ws = null
      if (retryCount < maxRetries) {
        retryCount++
        // 固定 3 秒重连，保持日志流恢复节奏可预期。
        reconnectTimer = setTimeout(connect, 3000)
      }
    }
  }

  const send = (data: any) => {
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(typeof data === 'string' ? data : JSON.stringify(data))
    }
  }

  const disconnect = () => {
    if (reconnectTimer) clearTimeout(reconnectTimer)
    if (ws) {
      ws.close()
      ws = null
    }
    status.value = 'disconnected'
  }

  if (options.autoConnect) {
    connect()
  }

  onUnmounted(() => {
    disconnect()
  })

  return { status, messages, send, connect, disconnect }
}
