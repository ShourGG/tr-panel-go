import { computed, onMounted, onUnmounted, ref } from 'vue'

const viewportWidth = ref(typeof window !== 'undefined' ? window.innerWidth : 1440)
let listenerBound = false
let activeConsumers = 0

const syncViewportWidth = () => {
  if (typeof window === 'undefined') return
  viewportWidth.value = window.innerWidth
}

const bindViewportListener = () => {
  if (listenerBound || typeof window === 'undefined') return
  window.addEventListener('resize', syncViewportWidth, { passive: true })
  listenerBound = true
}

const unbindViewportListener = () => {
  if (!listenerBound || typeof window === 'undefined' || activeConsumers > 0) return
  window.removeEventListener('resize', syncViewportWidth)
  listenerBound = false
}

export function useViewport(mobileBreakpoint = 768, narrowBreakpoint = 390) {
  onMounted(() => {
    activeConsumers += 1
    syncViewportWidth()
    bindViewportListener()
  })

  onUnmounted(() => {
    activeConsumers = Math.max(0, activeConsumers - 1)
    unbindViewportListener()
  })

  return {
    viewportWidth,
    isMobileViewport: computed(() => viewportWidth.value < mobileBreakpoint),
    isNarrowViewport: computed(() => viewportWidth.value < narrowBreakpoint)
  }
}
