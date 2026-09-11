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
          <h1 class="text-xl font-bold tracking-tight">{{ t('auth.createAccount') }}</h1>
          <p class="mt-1 text-sm text-muted-foreground">{{ t('auth.registerSubtitle') }}</p>
        </div>

        <form @submit.prevent="handleRegister" class="space-y-4">
          <div>
            <label class="auth-label" for="register-username">{{ t('auth.username') }}</label>
            <div class="relative">
              <User class="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
              <input id="register-username" v-model="formData.username" required minlength="3" maxlength="20" autocomplete="username" type="text" :placeholder="t('auth.usernamePlaceholder')" class="auth-input auth-input--with-icon" />
            </div>
          </div>

          <div>
            <label class="auth-label" for="register-password">{{ t('auth.password') }}</label>
            <div class="relative">
              <Lock class="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
              <input id="register-password" v-model="formData.password" required minlength="8" autocomplete="new-password" type="password" :placeholder="t('auth.passwordPlaceholder')" class="auth-input auth-input--with-icon" />
            </div>
          </div>

          <div>
            <label class="auth-label" for="register-confirm-password">{{ t('auth.confirmPassword') }}</label>
            <div class="relative">
              <Lock class="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
              <input id="register-confirm-password" v-model="formData.confirmPassword" required autocomplete="new-password" type="password" :placeholder="t('auth.confirmPasswordPlaceholder')" class="auth-input auth-input--with-icon" />
            </div>
          </div>

          <button type="submit" :disabled="loading" class="auth-submit">
            <span v-if="loading" class="mr-2 h-4 w-4 animate-spin rounded-full border-2 border-primary-foreground/30 border-t-primary-foreground"></span>
            {{ t('auth.registerBtn') }}
          </button>

          <p class="text-center text-sm text-muted-foreground">
            {{ t('auth.hasAccount') }}
            <button type="button" class="ml-1 font-medium text-primary hover:underline" @click="$router.push('/login')">
              {{ t('auth.signInNow') }}
            </button>
          </p>
        </form>
      </section>
    </main>
  </div>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { Languages, Lightbulb, LightbulbOff, Lock, Monitor, User } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { message } from '@/components/ui/toast'
import { register } from '@/api/auth'
import { useTheme } from '@/shared/composables/useTheme'

const router = useRouter()
const { theme, toggleTheme } = useTheme()
const { t, locale } = useI18n()

const formData = reactive({ username: '', password: '', confirmPassword: '' })
const loading = ref(false)

const toggleLang = () => {
  locale.value = locale.value === 'zh-CN' ? 'en-US' : 'zh-CN'
  localStorage.setItem('terraria-panel-lang', locale.value as string)
}

const toggleThemeHandler = () => toggleTheme()

const handleRegister = async () => {
  if (formData.password !== formData.confirmPassword) {
    message.error(t('auth.pwdMismatch'))
    return
  }

  loading.value = true
  try {
    const res = await register({ username: formData.username, password: formData.password })
    if (res.success) {
      if (res.data && res.data.token) {
        localStorage.setItem('token', res.data.token)
        localStorage.setItem('userInfo', JSON.stringify(res.data.user))
        message.success(t('auth.registerSuccess'))
        setTimeout(() => { window.location.href = '/dashboard' }, 1000)
      } else {
        message.success(t('auth.registerRedirect'))
        setTimeout(() => router.push('/login'), 1500)
      }
    } else {
      message.error(res.message || t('auth.registerFailed'))
    }
  } catch (error: any) {
    message.error(error.message || t('auth.registerFailed'))
  } finally {
    loading.value = false
  }
}
</script>
