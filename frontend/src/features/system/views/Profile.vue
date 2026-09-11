<template>
  <div class="page-view profile-page">
    <PageHeader :title="t('profile.title')" :description="t('profile.subtitle')">
      <template #actions>
        <Badge variant="outline">{{ roleLabel }}</Badge>
        <Badge :variant="uidNeedsSetup ? 'warning' : 'success'">{{ uidStatusLabel }}</Badge>
        <Button size="sm" @click="loadProfile" :disabled="loadingProfile">
          <Loader2 v-if="loadingProfile" class="mr-2 h-4 w-4 animate-spin" />
          <RefreshCw v-else class="mr-2 h-4 w-4" />
          {{ t('common.refresh') }}
        </Button>
      </template>
    </PageHeader>

    <section class="status-strip profile-strip">
      <div class="status-cell">
        <span class="status-cell__label">{{ t('profile.username') }}</span>
        <strong class="status-cell__value mono">{{ profile.username || t('common.unknown') }}</strong>
      </div>
      <div class="status-cell">
        <span class="status-cell__label">{{ t('profile.customUid') }}</span>
        <strong class="status-cell__value mono">{{ currentUid || t('profile.notSet') }}</strong>
      </div>
      <div class="status-cell">
        <span class="status-cell__label">{{ t('profile.panelMode') }}</span>
        <strong class="status-cell__value">{{ panelModeLabel }}</strong>
      </div>
      <div class="status-cell">
        <span class="status-cell__label">{{ t('profile.sessionStatus') }}</span>
        <strong class="status-cell__value">{{ tokenState }}</strong>
      </div>
    </section>

    <section class="profile-shell">
      <aside class="profile-panel identity-panel">
        <div class="identity-top">
          <div class="profile-avatar">{{ avatarLetter }}</div>
          <div class="identity-copy">
            <div class="identity-copy__eyebrow">{{ t('profile.currentAccount') }}</div>
            <h2>{{ profile.username || t('common.unknown') }}</h2>
            <p>{{ roleLabel }} · {{ themeLabel }}</p>
          </div>
        </div>

        <div class="credential-stack">
          <div class="credential-card">
            <span class="credential-card__label">{{ t('profile.username') }}</span>
            <strong class="credential-card__value mono">{{ profile.username || '-' }}</strong>
            <p>{{ t('profile.usernameDesc') }}</p>
          </div>
          <div
            class="credential-card"
            :class="uidNeedsSetup ? 'credential-card--warning' : 'credential-card--ready'"
          >
            <span class="credential-card__label">{{ t('profile.customUid') }}</span>
            <strong class="credential-card__value mono">{{ currentUid || t('profile.notSet') }}</strong>
            <p>{{ uidSummaryText }}</p>
          </div>
        </div>

        <div class="identity-meta">
          <div class="meta-card">
            <span>{{ t('profile.joinedAt') }}</span>
            <strong>{{ createdAtText }}</strong>
          </div>
          <div class="meta-card">
            <span>{{ t('profile.lastUpdated') }}</span>
            <strong>{{ updatedAtText }}</strong>
          </div>
          <div class="meta-card">
            <span>{{ t('profile.currentHost') }}</span>
            <strong>{{ hostText }}</strong>
          </div>
          <div class="meta-card">
            <span>{{ t('profile.browserLang') }}</span>
            <strong>{{ languageText }}</strong>
          </div>
        </div>

        <div
          class="identity-notice"
          :class="uidNeedsSetup ? 'identity-notice--warning' : 'identity-notice--ok'"
        >
          <h3>{{ uidNeedsSetup ? t('profile.uidNeeded') : t('profile.uidReady') }}</h3>
          <p>{{ uidNoticeText }}</p>
        </div>
      </aside>

      <div class="profile-main">
        <section class="profile-panel editor-panel">
          <div class="panel-head">
            <div>
              <div class="panel-eyebrow">{{ t('profile.customUid') }}</div>
              <h2>{{ t('profile.setUid') }}</h2>
            </div>
            <span
              class="panel-state"
              :class="uidDraftValid ? 'panel-state--ok' : 'panel-state--idle'"
            >
              {{ uidDraftStatus }}
            </span>
          </div>

          <div class="editor-layout">
            <form @submit.prevent="handleUpdateProfile" class="editor-form space-y-4">
              <div class="space-y-2">
                <label class="text-sm font-medium leading-none">{{ t('profile.username') }}</label>
                <input type="text" :value="profile.username" disabled class="flex h-9 w-full rounded-md border border-input bg-muted px-3 py-1 text-sm shadow-sm transition-colors cursor-not-allowed opacity-50" />
              </div>
              <div class="space-y-2">
                <label class="text-sm font-medium leading-none">{{ t('profile.newUid') }}</label>
                <div class="relative">
                  <input type="text" v-model="profileForm.customUid" :placeholder="t('profile.uidPlaceholder')" maxlength="32" class="profile-input pr-16" />
                  <span class="absolute right-3 top-2.5 text-xs text-muted-foreground">{{ profileForm.customUid.length }}/32</span>
                </div>
              </div>
              <div class="profile-actions">
                <Button type="submit" :disabled="savingProfile">
                  <Loader2 v-if="savingProfile" class="mr-2 h-4 w-4 animate-spin" />
                  <Save v-else class="mr-2 h-4 w-4" />
                  {{ t('common.save') }}
                </Button>
              </div>
            </form>

            <div class="uid-side">
              <div class="uid-preview">
                <span class="uid-preview__label">{{ t('profile.uidPreview') }}</span>
                <strong class="uid-preview__value mono">{{ uidPreviewText }}</strong>
                <p>{{ t('profile.uidPreviewDesc') }}</p>
              </div>

              <div class="rule-list">
                <div
                  v-for="rule in uidRules"
                  :key="rule.label"
                  class="rule-row"
                  :class="rule.ok ? 'is-ok' : 'is-pending'"
                >
                  <span class="rule-dot" />
                  <span>{{ rule.label }}</span>
                </div>
              </div>
            </div>
          </div>
        </section>

        <div class="profile-secondary">
          <section class="profile-panel security-panel">
            <div class="panel-head">
              <div>
                <div class="panel-eyebrow">PASSWORD</div>
                <h2>{{ t('profile.changePassword') }}</h2>
              </div>
            </div>
            <p class="panel-description">{{ t('profile.changePwdDesc') }}</p>

            <form @submit.prevent="handleChangePassword" class="space-y-4">
              <div class="space-y-2">
                <label class="text-sm font-medium leading-none">{{ t('profile.currentPassword') }}</label>
                <input type="password" v-model="passwordForm.currentPassword" :placeholder="t('profile.currentPwdPlaceholder')" class="profile-input" />
              </div>
              <div class="space-y-2">
                <label class="text-sm font-medium leading-none">{{ t('profile.newPassword') }}</label>
                <input type="password" v-model="passwordForm.newPassword" :placeholder="t('profile.newPwdPlaceholder')" class="profile-input" />
              </div>
              <div class="space-y-2">
                <label class="text-sm font-medium leading-none">{{ t('profile.confirmPassword') }}</label>
                <input type="password" v-model="passwordForm.confirmPassword" :placeholder="t('auth.confirmPasswordPlaceholder')" class="profile-input" />
              </div>
              <div class="profile-actions">
                <Button type="submit" variant="destructive" :disabled="changingPassword">
                  <Loader2 v-if="changingPassword" class="mr-2 h-4 w-4 animate-spin" />
                  <ShieldCheck v-else class="mr-2 h-4 w-4" />
                  {{ t('profile.updatePassword') }}
                </Button>
              </div>
            </form>
          </section>

          <section class="profile-panel session-panel">
            <div class="panel-head">
              <div>
                <div class="panel-eyebrow">SESSION</div>
                <h2>{{ t('profile.sessionInfo') }}</h2>
              </div>
            </div>

            <div class="session-list">
              <div class="session-row">
                <span>{{ t('profile.tokenStatus') }}</span>
                <strong>{{ tokenState }}</strong>
              </div>
              <div class="session-row">
                <span>{{ t('profile.issuedAt') }}</span>
                <strong>{{ issuedAtText }}</strong>
              </div>
              <div class="session-row">
                <span>{{ t('profile.expiresAt') }}</span>
                <strong>{{ expiresAtText }}</strong>
              </div>
              <div class="session-row">
                <span>{{ t('profile.role') }}</span>
                <strong>{{ roleLabel }}</strong>
              </div>
            </div>
          </section>
        </div>
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { message } from '@/components/ui/toast'
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Loader2, RefreshCw, Save, ShieldCheck } from 'lucide-vue-next'
import Badge from '@/components/ui/badge/Badge.vue'
import Button from '@/components/ui/button/Button.vue'
import PageHeader from '@/components/ui/page-header/PageHeader.vue'

import {
  changeCurrentUserPassword,
  getCurrentUser,
  getToken,
  getUserInfo,
  setUserInfo,
  type AuthUser,
  updateCurrentUserProfile
} from '@/api/auth'
import { useServerMode } from '@/shared/composables/useServerMode'
import { useTheme } from '@/shared/composables/useTheme'

type TokenPayload = {
  user_id?: number
  username?: string
  role?: string
  exp?: number
  iat?: number
}

const uidPattern = /^[A-Za-z0-9]+$/

const { t } = useI18n()
const { currentMode, loadMode } = useServerMode()
const { theme } = useTheme()

const loadingProfile = ref(false)
const savingProfile = ref(false)
const changingPassword = ref(false)
const token = ref('')
const profile = ref<AuthUser>({
  id: 0,
  username: '',
  role: 'user',
  customUid: ''
})

const profileForm = reactive({
  customUid: ''
})

const passwordForm = reactive({
  currentPassword: '',
  newPassword: '',
  confirmPassword: ''
})

const decodeBase64Url = (value: string) => {
  const normalized = value.replace(/-/g, '+').replace(/_/g, '/')
  const padded = normalized.padEnd(Math.ceil(normalized.length / 4) * 4, '=')
  return window.atob(padded)
}

const getTokenPayload = (): TokenPayload | null => {
  if (typeof window === 'undefined' || !token.value) return null

  try {
    const [, payload] = token.value.split('.')
    if (!payload) return null
    return JSON.parse(decodeBase64Url(payload)) as TokenPayload
  } catch (error) {
    console.debug('decode token payload failed:', error)
    return null
  }
}

const formatDateTime = (dateLike?: string | number) => {
  if (!dateLike) return '-'
  const date = typeof dateLike === 'number' ? new Date(dateLike * 1000) : new Date(dateLike)
  if (Number.isNaN(date.getTime())) return '-'
  return date.toLocaleString('zh-CN', { hour12: false })
}

const resetPasswordForm = () => {
  passwordForm.currentPassword = ''
  passwordForm.newPassword = ''
  passwordForm.confirmPassword = ''
}

const getPasswordBytes = (value: string) => new TextEncoder().encode(value).length

const syncLocalProfile = (user: AuthUser) => {
  profile.value = user
  profileForm.customUid = user.customUid || ''
  setUserInfo(user)
}

const loadProfile = async () => {
  loadingProfile.value = true
  try {
    token.value = getToken() || ''
    const res = await getCurrentUser()
    if (res.success && res.data) {
      syncLocalProfile(res.data)
    } else {
      const fallbackUser = getUserInfo()
      if (fallbackUser) {
        syncLocalProfile(fallbackUser)
      }
    }
  } catch (error: any) {
    const fallbackUser = getUserInfo()
    if (fallbackUser) {
      syncLocalProfile(fallbackUser)
    }
    message.error(error.message || t('common.error'))
  } finally {
    loadingProfile.value = false
  }
}

const currentUsername = computed(() => (profile.value.username || '').trim())
const currentUsernameNormalized = computed(() => currentUsername.value.toLowerCase())
const currentUid = computed(() => (profile.value.customUid || '').trim())
const currentUidNormalized = computed(() => currentUid.value.toLowerCase())
const uidNeedsSetup = computed(() => !currentUid.value || currentUidNormalized.value === currentUsernameNormalized.value)
const uidStatusLabel = computed(() => {
  if (!currentUid.value) return t('profile.uidNotSet')
  if (currentUidNormalized.value === currentUsernameNormalized.value) return t('profile.uidNeedsAdjust')
  return t('profile.uidCanLogin')
})
const uidSummaryText = computed(() => {
  if (!currentUid.value) return t('profile.uidSummaryNone')
  if (currentUidNormalized.value === currentUsernameNormalized.value) return t('profile.uidSummaryDup')
  return t('profile.uidSummaryOk')
})
const uidNoticeText = computed(() => {
  if (!currentUid.value) return t('profile.uidNoticeNone')
  if (currentUidNormalized.value === currentUsernameNormalized.value) return t('profile.uidNoticeDup')
  return t('profile.uidNoticeOk')
})

const draftUid = computed(() => profileForm.customUid.trim())
const uidRules = computed(() => [
  {
    label: t('profile.uidRule1'),
    ok: draftUid.value.length >= 3 && draftUid.value.length <= 32
  },
  {
    label: t('profile.uidRule2'),
    ok: draftUid.value !== '' && uidPattern.test(draftUid.value)
  },
  {
    label: t('profile.uidRule3'),
    ok: draftUid.value !== '' && draftUid.value.toLowerCase() !== currentUsernameNormalized.value
  }
])
const uidDraftValid = computed(() => uidRules.value.every(rule => rule.ok))
const uidDraftStatus = computed(() => {
  if (!draftUid.value) return t('profile.uidDraftPending')
  if (uidDraftValid.value) return t('profile.uidDraftOk')
  return t('profile.uidDraftAdjust')
})
const uidPreviewText = computed(() => draftUid.value || currentUid.value || 'Shour01')

const handleUpdateProfile = async () => {
  const customUid = profileForm.customUid.trim()
  if (!customUid) {
    message.error(t('profile.uidRule1'))
    return
  }
  if (customUid.length < 3 || customUid.length > 32) {
    message.error(t('profile.uidRule1'))
    return
  }
  if (!uidPattern.test(customUid)) {
    message.error(t('profile.uidRule2'))
    return
  }
  if (customUid.toLowerCase() === currentUsernameNormalized.value) {
    message.error(t('profile.uidRule3'))
    return
  }

  savingProfile.value = true
  try {
    const res = await updateCurrentUserProfile(customUid)
    if (res.success && res.data) {
      syncLocalProfile(res.data)
      message.success(t('profile.profileUpdated'))
    }
  } catch (error: any) {
    message.error(error.message || t('common.error'))
  } finally {
    savingProfile.value = false
  }
}

const handleChangePassword = async () => {
  if (!passwordForm.currentPassword || !passwordForm.newPassword || !passwordForm.confirmPassword) {
    message.error(t('auth.requireUserPwd'))
    return
  }
  if (passwordForm.newPassword !== passwordForm.confirmPassword) {
    message.error(t('profile.pwdMismatch'))
    return
  }
  if (passwordForm.newPassword.length < 8) {
    message.error(t('profile.pwdTooShort'))
    return
  }
  if (getPasswordBytes(passwordForm.newPassword) > 72) {
    message.error(t('profile.pwdTooLong'))
    return
  }
  if (passwordForm.currentPassword === passwordForm.newPassword) {
    message.error(t('profile.pwdSameAsOld'))
    return
  }

  changingPassword.value = true
  try {
    const res = await changeCurrentUserPassword(passwordForm.currentPassword, passwordForm.newPassword)
    if (res.success) {
      resetPasswordForm()
      message.success(res.message || t('profile.pwdChanged'))
    }
  } catch (error: any) {
    message.error(error.message || t('common.error'))
  } finally {
    changingPassword.value = false
  }
}

const tokenPayload = computed(() => getTokenPayload())
const role = computed(() => profile.value.role || tokenPayload.value?.role || 'user')
const roleLabel = computed(() => role.value === 'admin' ? t('profile.admin') : t('profile.normalUser'))
const avatarLetter = computed(() => (profile.value.username || 'A').charAt(0).toUpperCase())
const tokenExpired = computed(() => {
  const expiresAt = tokenPayload.value?.exp
  return Boolean(expiresAt && expiresAt * 1000 <= Date.now())
})
const tokenState = computed(() => {
  if (!token.value) return t('profile.noToken')
  if (tokenExpired.value) return t('profile.tokenExpired')
  return t('profile.tokenValid')
})
const issuedAtText = computed(() => formatDateTime(tokenPayload.value?.iat))
const expiresAtText = computed(() => formatDateTime(tokenPayload.value?.exp))
const createdAtText = computed(() => formatDateTime(profile.value.createdAt))
const updatedAtText = computed(() => formatDateTime(profile.value.updatedAt))
const panelModeLabel = computed(() => currentMode.value === 'plugin-server' ? t('nav.pluginMode') : t('nav.roomMode'))
const themeLabel = computed(() => theme.value === 'dark' ? t('profile.darkTheme') : theme.value === 'light' ? t('profile.lightTheme') : t('profile.systemTheme'))
const hostText = computed(() => (typeof window !== 'undefined' ? window.location.host : '-'))
const languageText = computed(() => (typeof navigator !== 'undefined' ? navigator.language : '-'))

onMounted(async () => {
  await Promise.all([loadMode(), loadProfile()])
})
</script>

<style scoped>
.mono {
  font-family: 'JetBrains Mono', 'SFMono-Regular', Consolas, monospace;
}

.status-strip {
  display: grid;
  gap: 12px;
}

.status-cell,
.profile-panel {
  border: 1px solid hsl(var(--border));
  border-radius: var(--radius);
  background: hsl(var(--card));
  box-shadow: 0 1px 2px hsl(var(--foreground) / 0.04);
}

.status-cell {
  padding: 14px 16px;
}

.status-cell__label,
.panel-eyebrow {
  color: hsl(var(--muted-foreground));
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.08em;
  text-transform: uppercase;
}

.status-cell__value {
  display: block;
  margin-top: 6px;
  color: hsl(var(--foreground));
  font-size: 15px;
  font-weight: 700;
  overflow-wrap: anywhere;
}

.profile-input {
  display: flex;
  min-height: 40px;
  width: 100%;
  border: 1px solid hsl(var(--input));
  border-radius: 0.5rem;
  background: hsl(var(--background));
  padding: 0.5rem 0.75rem;
  color: hsl(var(--foreground));
  font-size: 0.875rem;
  outline: none;
  transition: border-color 150ms ease, box-shadow 150ms ease;
}

.profile-input::placeholder {
  color: hsl(var(--muted-foreground));
}

.profile-input:focus {
  border-color: hsl(var(--primary));
  box-shadow: 0 0 0 3px hsl(var(--ring) / 0.3);
}

.profile-input:disabled {
  cursor: not-allowed;
  opacity: 0.55;
}

.profile-strip {
  grid-template-columns: repeat(4, minmax(0, 1fr));
}

.profile-shell {
  display: grid;
  grid-template-columns: 320px minmax(0, 1fr);
  gap: 14px;
}

.identity-panel,
.editor-panel,
.security-panel,
.session-panel {
  padding: 20px;
}

.identity-panel,
.profile-main {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.identity-top {
  display: flex;
  align-items: center;
  gap: 16px;
}

.profile-avatar {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 78px;
  height: 78px;
  border-radius: 12px;
  border: 1px solid hsl(var(--border));
  background: hsl(var(--muted));
  color: hsl(var(--foreground));
  font-size: 30px;
  font-weight: 800;
}

.identity-copy__eyebrow,
.credential-card__label,
.meta-card span,
.uid-preview__label {
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.12em;
  text-transform: uppercase;
  color: hsl(var(--muted-foreground));
}

.identity-copy h2,
.panel-head h2,
.identity-notice h3 {
  margin: 0;
  color: hsl(var(--foreground));
}

.identity-copy p,
.credential-card p,
.identity-notice p,
.panel-description,
.uid-preview p {
  margin: 6px 0 0;
  color: hsl(var(--muted-foreground));
  font-size: 13px;
  line-height: 1.7;
}

.credential-stack,
.session-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.credential-card,
.meta-card,
.uid-preview,
.rule-row,
.session-row,
.identity-notice {
  border-radius: var(--radius);
  border: 1px solid hsl(var(--border));
  background: hsl(var(--muted) / 0.45);
}

.credential-card {
  padding: 14px;
}

.credential-card__value,
.uid-preview__value {
  display: block;
  margin-top: 6px;
  color: hsl(var(--foreground));
  font-size: 18px;
  font-weight: 700;
  overflow-wrap: anywhere;
}

.credential-card--warning,
.identity-notice--warning {
  border-color: hsl(38 92% 50% / 0.34);
  background: hsl(38 92% 50% / 0.1);
}

.credential-card--ready,
.identity-notice--ok,
.panel-state--ok {
  border-color: hsl(160 84% 39% / 0.3);
}

.identity-meta {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}

.meta-card,
.session-row {
  padding: 12px 14px;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.meta-card strong,
.session-row strong {
  color: hsl(var(--foreground));
  font-size: 14px;
  overflow-wrap: anywhere;
}

.panel-head {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 12px;
}

.panel-state {
  flex-shrink: 0;
  padding: 8px 12px;
  border-radius: 999px;
  border: 1px solid hsl(var(--border));
  color: hsl(var(--muted-foreground));
  font-size: 12px;
  font-weight: 700;
}

.panel-state--idle {
  background: hsl(var(--muted) / 0.45);
}

.editor-layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 280px;
  gap: 16px;
  margin-top: 16px;
}

.editor-form {
  min-width: 0;
}

.uid-side {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.uid-preview {
  padding: 16px;
}

.rule-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.rule-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 12px;
  color: hsl(var(--muted-foreground));
}

.rule-dot {
  width: 8px;
  height: 8px;
  border-radius: 999px;
  background: hsl(var(--muted-foreground));
}

.rule-row.is-ok {
  color: hsl(var(--foreground));
  border-color: hsl(160 84% 39% / 0.2);
}

.rule-row.is-ok .rule-dot {
  background: hsl(160 84% 39%);
}

.profile-secondary {
  display: grid;
  grid-template-columns: minmax(0, 1.15fr) minmax(280px, 0.85fr);
  gap: 14px;
}

.profile-actions {
  display: flex;
  justify-content: flex-end;
  margin-top: 6px;
}

:deep(.profile-page .ant-form-item) {
  margin-bottom: 14px;
}

:deep(.profile-page .ant-input),
:deep(.profile-page .ant-input-password),
:deep(.profile-page .ant-input-affix-wrapper) {
  min-height: 44px;
  border-radius: 12px;
}

@media (max-width: 1180px) {
  .profile-strip,
  .profile-shell,
  .editor-layout,
  .profile-secondary {
    grid-template-columns: 1fr;
  }
}

@media (max-width: 768px) {
  .identity-panel,
  .editor-panel,
  .security-panel,
  .session-panel {
    padding: 16px;
  }

  .identity-top,
  .panel-head {
    flex-direction: column;
    align-items: flex-start;
  }

  .identity-meta {
    grid-template-columns: 1fr;
  }

  .profile-actions {
    justify-content: stretch;
  }

  .profile-actions > button {
    width: 100%;
  }
}
</style>
