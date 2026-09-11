import { computed } from 'vue'
import { useColorMode, usePreferredDark } from '@vueuse/core'

export type Theme = 'light' | 'dark' | 'auto'

// Use @vueuse/core to handle system theme integration smoothly
const colorMode = useColorMode({
  attribute: 'class',
  modes: {
    dark: 'dark',
    light: 'light',
  },
  storageKey: 'terraria-panel-theme',
  emitAuto: true,
})

const preferredDark = usePreferredDark()

// Backward compatibility state
const theme = computed<Theme>({
  get: () => colorMode.value as Theme,
  set: (v: Theme) => { colorMode.value = v }
})

// Reactive property to determine if the UI is actually dark right now
export const isDarkTheme = computed(() => {
  if (colorMode.value === 'auto') {
    return preferredDark.value
  }
  return colorMode.value === 'dark'
})

export function useTheme() {
  const toggleTheme = () => {
    // Cycle: light -> dark -> auto -> light
    if (colorMode.value === 'light') {
      colorMode.value = 'dark'
    } else if (colorMode.value === 'dark') {
      colorMode.value = 'auto'
    } else {
      colorMode.value = 'light'
    }
  }

  const setTheme = (newTheme: Theme) => {
    colorMode.value = newTheme
  }
  
  const initTheme = () => {
    // VueUse colorMode automatically handles initialization based on localStorage / system preference
  }

  return { theme, toggleTheme, setTheme, initTheme, isDark: isDarkTheme }
}

export const getTheme = () => colorMode.value as Theme
