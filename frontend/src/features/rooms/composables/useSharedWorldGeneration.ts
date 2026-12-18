import { computed, onUnmounted, ref } from 'vue'
import {
  createWorld,
  getWorldGenerationTask,
  type CreateWorldRequest,
  type WorldGenerationTask
} from '@/api/world'

export const WORLD_GENERATION_POLL_INTERVAL_MS = 2000
// Transient status failures (network, panel busy) are retried this many times
// in a row before the wait is given up.
export const WORLD_GENERATION_POLL_RETRIES = 5

const errorText = (error: unknown) => {
  const message = (error as { message?: unknown } | null)?.message
  return typeof message === 'string' ? message : ''
}

// Tracks one shared-world generation task. The world must not be offered for
// selection until the task is ready, so onReady is the only place where the
// caller may select it. onFailed is told about every failure (rejected start,
// failed task, abandoned wait) so the caller can report it even when the
// dialog that shows the error inline is closed; the reason may be empty.
export function useSharedWorldGeneration(
  onReady: (task: WorldGenerationTask) => void | Promise<void>,
  onFailed: (reason: string) => void = () => {}
) {
  const task = ref<WorldGenerationTask | null>(null)
  const submitting = ref(false)
  const error = ref('')
  const generating = computed(() => submitting.value || task.value?.status === 'generating')
  let pollTimer: ReturnType<typeof setTimeout> | undefined
  let pollFailures = 0
  let disposed = false

  function stopPolling() {
    clearTimeout(pollTimer)
    pollTimer = undefined
  }

  async function settle(next: WorldGenerationTask) {
    task.value = next
    if (next.status === 'generating') {
      stopPolling()
      pollTimer = setTimeout(pollTask, WORLD_GENERATION_POLL_INTERVAL_MS)
    } else if (next.status === 'ready') {
      await onReady(next)
    } else {
      error.value = next.error || ''
      onFailed(error.value)
    }
  }

  function fail(current: WorldGenerationTask, reason: string) {
    task.value = { ...current, status: 'failed', error: reason }
    error.value = reason
    onFailed(reason)
  }

  async function pollTask() {
    pollTimer = undefined
    const current = task.value
    if (disposed || !current || current.status !== 'generating') return
    try {
      const response = await getWorldGenerationTask(current.id)
      if (disposed || task.value?.id !== current.id) return
      pollFailures = 0
      await settle(response.data)
    } catch (caught) {
      if (disposed || task.value?.id !== current.id) return
      // 404: the panel restarted and forgot the task; waiting longer cannot help.
      const status = (caught as { status?: unknown } | null)?.status
      if (status !== 404 && pollFailures < WORLD_GENERATION_POLL_RETRIES) {
        pollFailures++
        pollTimer = setTimeout(pollTask, WORLD_GENERATION_POLL_INTERVAL_MS)
        return
      }
      fail(current, errorText(caught))
    }
  }

  async function startWorldGeneration(request: CreateWorldRequest) {
    if (disposed || generating.value) return false
    submitting.value = true
    error.value = ''
    task.value = null
    pollFailures = 0
    try {
      const response = await createWorld(request)
      if (disposed) return false
      await settle(response.data)
      return true
    } catch (caught) {
      if (!disposed) {
        error.value = errorText(caught)
        onFailed(error.value)
      }
      return false
    } finally {
      if (!disposed) submitting.value = false
    }
  }

  // Clears a finished task (for example when the dialog is reopened). A
  // running task is kept so its waiting state stays visible.
  function resetWorldGeneration() {
    if (generating.value) return
    task.value = null
    error.value = ''
  }

  onUnmounted(() => {
    disposed = true
    stopPolling()
  })

  return {
    worldGenerationTask: task,
    worldGenerating: generating,
    worldGenerationError: error,
    startWorldGeneration,
    resetWorldGeneration
  }
}
