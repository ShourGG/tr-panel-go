<template>
  <div class="auth-page relative">
    <div class="auth-toolbar">
      <button class="auth-toolbar__button" type="button" @click="toggleLang" :title="t('common.switchLang')">
        <Languages class="h-4 w-4" />
        <span class="sr-only">{{ t('common.switchLang') }}</span>
      </button>
      <button class="auth-toolbar__button" type="button" @click="toggleThemeHandler" :title="t('common.toggleTheme')">
        <Lightbulb v-if="theme === 'dark'" class="h-4 w-4" />
        <LightbulbOff v-else-if="theme === 'light'" class="h-4 w-4" />
        <Monitor v-else class="h-4 w-4" />
        <span class="sr-only">{{ t('common.toggleTheme') }}</span>
      </button>
    </div>

    <main class="auth-shell">
      <section class="auth-panel">
        <div class="auth-brand">
          <img src="/terraria-logo.png" alt="Terraria Panel" class="auth-brand__logo" />
          <div>
            <div class="auth-brand__title">Terraria Panel</div>
            <div class="auth-brand__subtitle">{{ t('auth.platformDesc') }}</div>
          </div>
        </div>

        <div class="mb-6">
          <h1 class="text-xl font-bold tracking-tight">{{ t('auth.welcomeBack') }}</h1>
          <p class="mt-1 text-sm text-muted-foreground">{{ t('auth.loginSubtitle') }}</p>
        </div>

        <form @submit.prevent="handleLogin" class="space-y-4">
          <div>
            <label class="auth-label" for="login-username">{{ t('auth.username') }}</label>
            <div class="relative">
              <User class="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
              <input id="login-username" v-model="formData.username" required autocomplete="username" type="text" :placeholder="t('auth.usernamePlaceholder')" class="auth-input auth-input--with-icon" />
            </div>
          </div>

          <div>
            <label class="auth-label" for="login-password">{{ t('auth.password') }}</label>
            <div class="relative">
              <Lock class="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
              <input id="login-password" v-model="formData.password" required autocomplete="current-password" type="password" :placeholder="t('auth.passwordPlaceholder')" class="auth-input auth-input--with-icon" />
            </div>
          </div>

          <div class="flex items-center justify-between gap-3 text-sm">
            <label class="flex items-center gap-2 text-muted-foreground">
              <input v-model="formData.remember" type="checkbox" class="h-4 w-4 rounded border-input text-primary focus:ring-ring" />
              <span>{{ t('auth.rememberMe') }}</span>
            </label>
            <span class="text-muted-foreground/70">{{ t('auth.forgotPassword') }}</span>
          </div>

          <button type="submit" :disabled="loading" class="auth-submit">
            <span v-if="loading" class="mr-2 h-4 w-4 animate-spin rounded-full border-2 border-primary-foreground/30 border-t-primary-foreground"></span>
            {{ t('auth.loginBtn') }}
          </button>

          <p class="text-center text-sm text-muted-foreground">
            {{ t('auth.noAccount') }}
            <button type="button" class="ml-1 font-medium text-primary hover:underline" @click="$router.push('/register')">
              {{ t('auth.signUpNow') }}
            </button>
          </p>
        </form>
      </section>
    </main>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Languages, Lightbulb, LightbulbOff, Lock, Monitor, User } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { message } from '@/components/ui/toast'
import { login, setToken, setUserInfo } from '@/api/auth'
import { useTheme } from '@/shared/composables/useTheme'

const router = useRouter()
const route = useRoute()
const { theme, toggleTheme } = useTheme()
const { t, locale } = useI18n()

const formData = reactive({ username: '', password: '', remember: false })
const loading = ref(false)

const toggleLang = () => {
  locale.value = locale.value === 'zh-CN' ? 'en-US' : 'zh-CN'
  localStorage.setItem('terraria-panel-lang', locale.value as string)
}

const toggleThemeHandler = () => toggleTheme()

onMounted(() => {
  const savedUsername = localStorage.getItem('rememberedUsername')
  if (savedUsername) {
    formData.username = savedUsername
    formData.remember = true
  }
})

const handleLogin = async () => {
  if (!formData.username || !formData.password) {
    message.error(t('auth.requireUserPwd'))
    return
  }

  loading.value = true
  try {
    const res = await login(formData.username, formData.password)
    if (res.success) {
      setToken(res.data.token)
      setUserInfo(res.data.user)
      message.success(t('auth.loginSuccess'))

      if (formData.remember) {
        localStorage.setItem('rememberedUsername', formData.username)
      } else {
        localStorage.removeItem('rememberedUsername')
      }

      const redirect = route.query.redirect as string
      router.push(redirect || '/dashboard')
    } else {
      message.error(res.message || t('auth.loginFailed'))
    }
  } catch (error: any) {
    message.error(error.message || t('auth.loginFailed'))
  } finally {
    loading.value = false
  }
}
</script>
