import { createI18n } from 'vue-i18n'
import zhCN from './zh-CN'
import enUS from './en-US'

// Try to get user preferred language from localStorage, default to zh-CN
const savedLang = localStorage.getItem('terraria-panel-lang')
const defaultLang = savedLang || 'zh-CN'

export const i18n = createI18n({
  legacy: false, // Use Composition API mode
  locale: defaultLang,
  fallbackLocale: 'en-US',
  messages: {
    'zh-CN': zhCN,
    'en-US': enUS
  }
})

export const switchLanguage = (lang: 'zh-CN' | 'en-US') => {
  i18n.global.locale.value = lang
  localStorage.setItem('terraria-panel-lang', lang)
  // Optional: Reload the page if some components don't react to language change
  // window.location.reload()
}
