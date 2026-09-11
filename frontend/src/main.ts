import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import router from './router'
import './styles/index.css'
import { useTheme } from '@/shared/composables/useTheme'
import { loader } from '@guolao/vue-monaco-editor'
loader.config({
  paths: {
    vs: 'https://cdn.jsdelivr.net/npm/monaco-editor@0.53.0/min/vs'
  }
})
const { initTheme } = useTheme()
initTheme()
import { i18n } from './locales'
const app = createApp(App)
const pinia = createPinia()
app.use(pinia)
app.use(router)
app.use(i18n)
app.mount('#app')
router.isReady().then(() => {
  setTimeout(() => {
    const loader = document.getElementById('appLoader')
    if (loader) {
      loader.classList.add('loaded')
    }
  }, 500)
})
