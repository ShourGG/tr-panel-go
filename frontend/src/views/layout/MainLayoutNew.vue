<template>
  <div class="flex h-screen bg-background text-foreground font-sans antialiased overflow-hidden">
    <!-- Sidebar (Desktop) -->
    <aside
      class="hidden lg:flex w-64 flex-col border-r border-border bg-card/50 backdrop-blur-sm z-20"
    >
      <div class="flex h-14 items-center px-4 border-b border-border">
        <img src="/terraria-logo.png" alt="Logo" class="w-6 h-6 mr-3" />
        <div class="flex flex-col">
          <span class="font-semibold text-sm tracking-tight leading-tight">{{ t('nav.panelTitle') }}</span>
          <span class="text-[10px] text-muted-foreground uppercase tracking-wider">{{ panelModeLabel }}</span>
        </div>
      </div>

      <nav class="flex-1 overflow-y-auto py-4 px-3 space-y-6 scrollbar-thin">
        <div class="space-y-1">
          <p class="px-2 text-xs font-medium text-muted-foreground uppercase tracking-wider mb-2">{{ t('nav.overview') }}</p>
          <div
            class="nav-item"
            :class="{ 'nav-item-active': route.path === '/dashboard' || route.path === '/plugin-server' }"
            @click="navigateTo(dashboardEntryPath)"
          >
            <LayoutDashboard class="w-4 h-4 mr-3" />
            <span class="text-sm">{{ t('nav.dashboard') }}</span>
          </div>
        </div>

        <div class="space-y-1" v-if="!isPluginServerMode">
          <p class="px-2 text-xs font-medium text-muted-foreground uppercase tracking-wider mb-2">{{ t('nav.game') }}</p>
          <div class="nav-item" :class="{ 'nav-item-active': route.path.includes('/rooms') }" @click="navigateTo('/rooms')">
            <Server class="w-4 h-4 mr-3" />
            <span class="text-sm">{{ t('nav.rooms') }}</span>
          </div>
          <div class="nav-item" :class="{ 'nav-item-active': route.path.includes('/players') }" @click="navigateTo('/players')">
            <Users class="w-4 h-4 mr-3" />
            <span class="text-sm">{{ t('nav.playerList') }}</span>
          </div>
          <div class="nav-item" :class="{ 'nav-item-active': route.path.includes('/install') }" @click="navigateTo('/install')">
            <Download class="w-4 h-4 mr-3" />
            <span class="text-sm">{{ t('nav.installGame') }}</span>
          </div>
          <div class="nav-item" :class="{ 'nav-item-active': route.path.includes('/modconfig') }" @click="navigateTo('/modconfig')">
            <Settings class="w-4 h-4 mr-3" />
            <span class="text-sm">{{ t('nav.modConfig') }}</span>
          </div>
          <div class="nav-item" :class="{ 'nav-item-active': route.path.includes('/workshop') }" @click="navigateTo('/workshop')">
            <Download class="w-4 h-4 mr-3" />
            <span class="text-sm">{{ t('nav.workshop') }}</span>
          </div>
        </div>

        <div class="space-y-1" v-if="isPluginServerMode">
          <p class="px-2 text-xs font-medium text-muted-foreground uppercase tracking-wider mb-2">{{ t('nav.pluginServer') }}</p>
          <div class="nav-item" :class="{ 'nav-item-active': route.path.includes('/plugin-server/config') }" @click="navigateTo('/plugin-server/config')">
            <Cpu class="w-4 h-4 mr-3" />
            <span class="text-sm">{{ t('nav.pluginConfig') }}</span>
          </div>
          <div class="nav-item" :class="{ 'nav-item-active': route.path.includes('/plugin-config') }" @click="navigateTo('/plugin-config')">
            <Plug class="w-4 h-4 mr-3" />
            <span class="text-sm">{{ t('nav.pluginMods') }}</span>
          </div>
          <div class="nav-item" :class="{ 'nav-item-active': route.path.includes('/tshock-db') }" @click="navigateTo('/tshock-db')">
            <Database class="w-4 h-4 mr-3" />
            <span class="text-sm">{{ t('nav.pluginDatabase') }}</span>
          </div>
        </div>

        <div class="space-y-1">
          <p class="px-2 text-xs font-medium text-muted-foreground uppercase tracking-wider mb-2">{{ t('nav.system') }}</p>
          <div class="nav-item" :class="{ 'nav-item-active': route.path.includes('/stats') }" @click="navigateTo('/stats')">
            <Activity class="w-4 h-4 mr-3" />
            <span class="text-sm">{{ t('nav.stats') }}</span>
          </div>
          <div class="nav-item" :class="{ 'nav-item-active': route.path.includes('/server-logs') || route.path.includes('/plugin-server/console') }" @click="navigateTo(consolePath)">
            <Terminal class="w-4 h-4 mr-3" />
            <span class="text-sm">{{ t('nav.console') }}</span>
          </div>
          <div class="nav-item" :class="{ 'nav-item-active': route.path.includes('/files') }" @click="navigateTo('/files')">
            <Folder class="w-4 h-4 mr-3" />
            <span class="text-sm">{{ t('nav.files') }}</span>
          </div>
          <div class="nav-item" :class="{ 'nav-item-active': route.path.includes('/backup') }" @click="navigateTo('/backup')">
            <Database class="w-4 h-4 mr-3" />
            <span class="text-sm">{{ t('nav.backup') }}</span>
          </div>
          <div class="nav-item" :class="{ 'nav-item-active': route.path.includes('/schedule') }" @click="navigateTo('/schedule')">
            <Clock class="w-4 h-4 mr-3" />
            <span class="text-sm">{{ t('nav.schedule') }}</span>
          </div>
          <div class="nav-item" :class="{ 'nav-item-active': route.path.includes('/system') }" @click="navigateTo('/system')">
            <HardDrive class="w-4 h-4 mr-3" />
            <span class="text-sm">{{ t('nav.monitor') }}</span>
          </div>
        </div>
      </nav>

      <!-- Update banner in sidebar -->
      <div v-if="hasUpdate" class="mx-3 mb-2 px-3 py-2 rounded-lg bg-orange-500/10 border border-orange-500/30 cursor-pointer" @click="showUpgradeDialog = true">
        <div class="flex items-center gap-2">
          <RefreshCw class="w-3.5 h-3.5 text-orange-500 shrink-0" />
          <div class="flex flex-col min-w-0">
            <span class="text-xs font-medium text-orange-600 dark:text-orange-400">v{{ latestVersion }} {{ t('nav.newVersionLabel') }}</span>
            <span class="text-[10px] text-orange-500">{{ t('nav.upgradeNow') }}</span>
          </div>
        </div>
      </div>

      <div class="p-4 border-t border-border">
        <div class="flex items-center justify-between mb-4">
          <div class="flex items-center space-x-3">
            <div class="w-8 h-8 rounded-full bg-secondary flex items-center justify-center text-secondary-foreground font-semibold text-sm">
              {{ (userInfo?.username || 'A')[0].toUpperCase() }}
            </div>
            <div class="flex flex-col">
              <span class="text-sm font-medium leading-none">{{ userInfo?.username || 'Admin' }}</span>
              <span class="text-xs text-muted-foreground mt-1">{{ t('common.online') }}</span>
            </div>
          </div>
          <button @click="handleLogout" class="text-muted-foreground hover:text-foreground transition-colors p-1 rounded-md hover:bg-secondary">
            <LogOut class="w-4 h-4" />
          </button>
        </div>
        <button 
          @click="confirmSwitchPanelMode(modeSwitchTarget)" 
          class="w-full flex items-center justify-center px-3 py-2 text-xs font-medium bg-secondary text-secondary-foreground rounded-md hover:bg-secondary/80 transition-colors"
        >
          <ArrowLeftRight class="w-3 h-3 mr-2" />
          {{ modeSwitchLabel }}
        </button>
      </div>
    </aside>

    <!-- Main Content -->
    <main class="flex-1 flex flex-col min-w-0 bg-background relative">
      <!-- Background pattern for tech feel -->
      <div class="absolute inset-0 pointer-events-none z-0 bg-[linear-gradient(to_right,#80808012_1px,transparent_1px),linear-gradient(to_bottom,#80808012_1px,transparent_1px)] bg-[size:24px_24px]"></div>

      <!-- Topbar (Desktop) -->
      <header class="hidden lg:flex h-14 items-center justify-between px-6 border-b border-border bg-background/80 backdrop-blur-md z-10 sticky top-0">
        <div class="flex flex-col">
          <div class="flex items-center space-x-2">
            <h1 class="text-lg font-semibold tracking-tight">{{ currentPageTitle }}</h1>
            <span class="px-2 py-0.5 rounded text-[10px] font-medium bg-secondary text-secondary-foreground">
              {{ panelModeLabel }}
            </span>
          </div>
        </div>
        
        <div class="flex items-center space-x-2">
          <!-- Version + GitHub + Upgrade -->
          <div class="relative flex items-center">
            <button
              v-if="hasUpdate"
              @click="showUpgradeDialog = true"
              class="flex items-center gap-1.5 px-2.5 py-1.5 rounded-md text-xs font-medium bg-orange-500/10 text-orange-600 dark:text-orange-400 border border-orange-500/30 hover:bg-orange-500/20 transition-colors"
            >
              <RefreshCw class="w-3.5 h-3.5 animate-spin-slow" />
              <span class="px-1.5 py-0.5 rounded bg-secondary/70 text-[10px] uppercase tracking-wide text-foreground">{{ updateChannel }}</span>
              <span>v{{ CURRENT_VERSION }}</span>
              <ArrowRight class="w-3 h-3 text-orange-500" />
              <span class="font-bold">v{{ latestVersion }}</span>
            </button>
            <div v-else class="flex items-center gap-1.5">
              <a
                :href="GITHUB_REPO"
                target="_blank"
                rel="noopener noreferrer"
                class="flex items-center gap-1.5 px-2 py-1.5 rounded-md text-xs text-muted-foreground hover:text-foreground hover:bg-secondary transition-colors"
                :title="t('nav.githubRepo')"
              >
                <Github class="w-3.5 h-3.5" />
                <span>v{{ CURRENT_VERSION }}</span>
              </a>
            </div>
          </div>
          <button @click="toggleLang" class="p-2 rounded-md text-muted-foreground hover:text-foreground hover:bg-secondary transition-colors" :title="t('common.switchLang')">
            <Languages class="w-4 h-4" />
          </button>
          <button @click="toggleTheme" class="p-2 rounded-md text-muted-foreground hover:text-foreground hover:bg-secondary transition-colors" :title="t('common.toggleTheme')">
            <Sun v-if="theme === 'light'" class="w-4 h-4" />
            <Moon v-else-if="theme === 'dark'" class="w-4 h-4" />
            <Monitor v-else class="w-4 h-4" />
          </button>
        </div>
      </header>

      <!-- Mobile Header -->
      <header class="flex lg:hidden h-14 items-center justify-between px-4 border-b border-border bg-background/80 backdrop-blur-md z-10 sticky top-0">
        <div class="flex items-center space-x-3">
          <img src="/terraria-logo.png" alt="Logo" class="w-6 h-6" />
          <span class="font-semibold text-sm">{{ currentPageTitle }}</span>
        </div>
        <div class="flex items-center space-x-2">
          <div class="relative">
            <a
              :href="hasUpdate ? updateUrl : GITHUB_REPO"
              target="_blank"
              rel="noopener noreferrer"
              class="p-2 rounded-md text-muted-foreground hover:text-foreground inline-flex items-center"
            >
              <Github class="w-4 h-4" />
            </a>
            <span v-if="hasUpdate" class="absolute top-1 right-1 w-2 h-2 rounded-full bg-orange-500 ring-1 ring-background animate-pulse"></span>
          </div>
          <button @click="toggleLang" class="p-2 rounded-md text-muted-foreground hover:text-foreground" :title="t('common.switchLang')">
            <Languages class="w-4 h-4" />
          </button>
          <button @click="toggleTheme" class="p-2 rounded-md text-muted-foreground hover:text-foreground" :title="t('common.toggleTheme')">
            <Sun v-if="theme === 'light'" class="w-4 h-4" />
            <Moon v-else-if="theme === 'dark'" class="w-4 h-4" />
            <Monitor v-else class="w-4 h-4" />
          </button>
        </div>
      </header>

      <!-- Page Content -->
      <div class="flex-1 overflow-y-auto p-4 md:p-6 lg:p-8 z-10 scrollbar-thin">
        <div class="max-w-[1600px] mx-auto w-full h-full">
          <router-view v-slot="{ Component }">
            <transition name="fade-slide" mode="out-in">
              <component :is="Component" />
            </transition>
          </router-view>
        </div>
      </div>

      <!-- Mobile Dock -->
      <nav class="flex lg:hidden h-16 items-center justify-around px-2 border-t border-border bg-background/90 backdrop-blur-md z-20 pb-safe">
        <div class="mobile-nav-item" :class="{ 'text-foreground': route.path === dashboardEntryPath }" @click="navigateTo(dashboardEntryPath)">
          <LayoutDashboard class="w-5 h-5 mb-1" />
          <span>{{ t('nav.dashboard') }}</span>
        </div>
        <div v-if="!isPluginServerMode" class="mobile-nav-item" :class="{ 'text-foreground': route.path.includes('/rooms') }" @click="navigateTo('/rooms')">
          <Server class="w-5 h-5 mb-1" />
          <span>{{ t('nav.roomList') }}</span>
        </div>
        <div class="mobile-nav-item" @click="showMobileMenu = true">
          <div class="w-10 h-10 rounded-full bg-primary text-primary-foreground flex items-center justify-center -mt-4 shadow-lg shadow-primary/20">
            <Plus class="w-5 h-5" />
          </div>
        </div>
        <div class="mobile-nav-item" :class="{ 'text-foreground': route.path.includes('/console') }" @click="navigateTo(consolePath)">
          <Terminal class="w-5 h-5 mb-1" />
          <span>{{ t('nav.console') }}</span>
        </div>
        <div class="mobile-nav-item" :class="{ 'text-foreground': route.path.includes('/system') }" @click="navigateTo('/system')">
          <Activity class="w-5 h-5 mb-1" />
          <span>{{ t('nav.system') }}</span>
        </div>
      </nav>
    </main>

    <!-- Mobile Full Menu Overlay -->
    <div v-if="showMobileMenu" class="fixed inset-0 z-50 bg-background/80 backdrop-blur-sm lg:hidden flex flex-col">
      <div class="flex-1 p-6 overflow-y-auto">
        <div class="flex justify-between items-center mb-8">
          <h2 class="text-xl font-bold">{{ t('nav.menu') }}</h2>
          <button @click="showMobileMenu = false" class="p-2 bg-secondary rounded-full">
            <X class="w-5 h-5" />
          </button>
        </div>
        
        <div class="grid grid-cols-2 gap-4">
          <!-- Common items -->
          <button class="mobile-grid-btn" @click="handleQuickAction(dashboardEntryPath)">
            <LayoutDashboard class="w-5 h-5 mb-2 text-muted-foreground" /> {{ t('nav.dashboard') }}
          </button>
          <button class="mobile-grid-btn" @click="handleQuickAction(consolePath)">
            <Terminal class="w-5 h-5 mb-2 text-muted-foreground" /> {{ t('nav.console') }}
          </button>

          <template v-if="!isPluginServerMode">
            <button class="mobile-grid-btn" @click="handleQuickAction('/rooms')">
              <Server class="w-5 h-5 mb-2 text-muted-foreground" /> {{ t('nav.rooms') }}
            </button>
            <button class="mobile-grid-btn" @click="handleQuickAction('/players')">
              <Users class="w-5 h-5 mb-2 text-muted-foreground" /> {{ t('nav.players') }}
            </button>
            <button class="mobile-grid-btn" @click="handleQuickAction('/install')">
              <Download class="w-5 h-5 mb-2 text-muted-foreground" /> {{ t('nav.installGame') }}
            </button>
            <button class="mobile-grid-btn" @click="handleQuickAction('/modconfig')">
              <Settings class="w-5 h-5 mb-2 text-muted-foreground" /> {{ t('nav.modConfig') }}
            </button>
            <button class="mobile-grid-btn" @click="handleQuickAction('/workshop')">
              <Download class="w-5 h-5 mb-2 text-muted-foreground" /> {{ t('nav.workshop') }}
            </button>
          </template>
          
          <template v-else>
            <button class="mobile-grid-btn" @click="handleQuickAction('/plugin-server/config')">
              <Cpu class="w-5 h-5 mb-2 text-muted-foreground" /> {{ t('nav.pluginConfig') }}
            </button>
            <button class="mobile-grid-btn" @click="handleQuickAction('/plugin-config')">
              <Plug class="w-5 h-5 mb-2 text-muted-foreground" /> {{ t('nav.pluginMods') }}
            </button>
          </template>

          <button class="mobile-grid-btn" @click="handleQuickAction('/stats')">
            <Activity class="w-5 h-5 mb-2 text-muted-foreground" /> {{ t('nav.stats') }}
          </button>
          <button class="mobile-grid-btn" @click="handleQuickAction('/files')">
            <Folder class="w-5 h-5 mb-2 text-muted-foreground" /> {{ t('nav.files') }}
          </button>
          <button class="mobile-grid-btn" @click="handleQuickAction('/backup')">
            <Database class="w-5 h-5 mb-2 text-muted-foreground" /> {{ t('nav.backup') }}
          </button>
          <button class="mobile-grid-btn" @click="handleQuickAction('/schedule')">
            <Clock class="w-5 h-5 mb-2 text-muted-foreground" /> {{ t('nav.schedule') }}
          </button>
          <button class="mobile-grid-btn" @click="handleQuickAction('/system')">
            <HardDrive class="w-5 h-5 mb-2 text-muted-foreground" /> {{ t('nav.system') }}
          </button>
        </div>

        <div class="mt-8 pt-8 border-t border-border">
          <button @click="confirmSwitchPanelMode(modeSwitchTarget)" class="w-full flex items-center justify-center py-3 bg-secondary rounded-lg font-medium text-sm">
            <ArrowLeftRight class="w-4 h-4 mr-2" />
            {{ modeSwitchLabel }}
          </button>
        </div>
      </div>
    </div>
    <!-- Upgrade Dialog -->
    <Dialog v-model="showUpgradeDialog" :title="hasUpdate ? t('nav.newVersionLabel') : t('nav.currentVersion')">
      <div class="space-y-4">
        <!-- Version comparison -->
        <div class="flex items-center justify-between p-3 rounded-lg bg-secondary/50">
          <div class="text-center flex-1">
            <div class="text-[10px] text-muted-foreground uppercase mb-1">{{ t('nav.currentVersion') }}</div>
            <div class="flex items-center justify-center gap-2">
              <div class="text-lg font-mono font-bold">v{{ CURRENT_VERSION }}</div>
              <span class="px-1.5 py-0.5 rounded bg-secondary/70 text-[10px] uppercase tracking-wide text-foreground">{{ updateChannel }}</span>
            </div>
          </div>
          <ArrowRight class="w-4 h-4 text-muted-foreground mx-3 shrink-0" />
        <div class="text-center flex-1">
            <div class="text-[10px] text-muted-foreground uppercase mb-1">{{ t('nav.latestVersion') }}</div>
            <div class="text-lg font-mono font-bold" :class="hasUpdate ? 'text-orange-500' : 'text-green-500'">v{{ latestVersion || CURRENT_VERSION }}</div>
          </div>
        </div>

        <div class="space-y-2">
          <div class="text-xs font-medium text-foreground">{{ t('nav.updateAnnouncement') }}</div>
          <div class="max-h-64 overflow-y-auto rounded-lg border border-border bg-secondary/30 p-3">
            <pre class="whitespace-pre-wrap break-words text-xs leading-5 text-foreground/90 font-sans">{{ releaseNotesDisplay }}</pre>
          </div>
        </div>

        <!-- Upgrade status -->
        <div v-if="upgradeStatus === 'upgrading'" class="flex items-center gap-3 p-3 rounded-lg bg-blue-500/10 border border-blue-500/30">
          <Loader2 class="w-5 h-5 text-blue-500 animate-spin shrink-0" />
          <span class="text-sm text-blue-600 dark:text-blue-400">{{ t('nav.upgrading') }}</span>
        </div>

        <div v-else-if="upgradeStatus === 'restarting'" class="flex items-center gap-3 p-3 rounded-lg bg-green-500/10 border border-green-500/30">
          <Loader2 class="w-5 h-5 text-green-500 animate-spin shrink-0" />
          <span class="text-sm text-green-600 dark:text-green-400">{{ t('nav.upgradeReconnecting') }}</span>
        </div>

        <div v-else-if="upgradeStatus === 'success'" class="flex items-center gap-3 p-3 rounded-lg bg-green-500/10 border border-green-500/30">
          <CheckCircle2 class="w-5 h-5 text-green-500 shrink-0" />
          <span class="text-sm text-green-600 dark:text-green-400">{{ t('nav.upgradeSuccess') }}</span>
          <button
            v-if="upgradeMirrorChecksumsNote"
            type="button"
            class="ml-auto shrink-0 px-3 py-1.5 rounded-md text-xs font-medium bg-secondary hover:bg-secondary/80 transition-colors"
            @click="reloadAfterUpgrade"
          >
            {{ t('nav.upgradeReloadNow') }}
          </button>
        </div>

        <!-- The binary was only checked against a mirror's copy of SHA256SUMS: say so, and wait for the user before reloading. -->
        <div
          v-if="(upgradeStatus === 'restarting' || upgradeStatus === 'success') && upgradeMirrorChecksumsNote"
          class="flex items-start gap-2 p-3 rounded-lg bg-amber-500/10 border border-amber-500/30"
          role="alert"
        >
          <AlertTriangle class="w-4 h-4 mt-0.5 text-amber-500 shrink-0" />
          <span class="text-xs text-amber-700 dark:text-amber-400">{{ upgradeMirrorChecksumsNote }}</span>
        </div>

        <!-- Upgrade failed - show fallback -->
        <div v-else-if="upgradeStatus === 'failed'" class="space-y-3">
          <div class="flex items-center gap-2 p-3 rounded-lg bg-red-500/10 border border-red-500/30">
            <XCircle class="w-5 h-5 text-red-500 shrink-0" />
            <div class="text-sm text-red-600 dark:text-red-400">
              <div class="font-medium">{{ t('nav.upgradeFailed') }}</div>
              <div class="text-xs mt-0.5 opacity-80">{{ upgradeError }}</div>
            </div>
          </div>
          <div class="text-xs text-muted-foreground font-medium">{{ t('nav.upgradeFailedTip') }}</div>
          <div class="space-y-2">
            <div class="text-xs font-medium text-foreground">{{ t('nav.upgradeCmd1') }}</div>
            <pre class="text-[11px] font-mono bg-secondary/80 p-2.5 rounded-md select-all cursor-pointer" title="Click to copy">./tr.sh\n# 选 [4] 更新面板</pre>
            <template v-if="manualUpgradeCommand">
              <div class="text-xs font-medium text-foreground mt-2">{{ t('nav.upgradeCmd2') }}</div>
              <pre class="text-[11px] font-mono bg-secondary/80 p-2.5 rounded-md select-all cursor-pointer break-all" title="Click to copy">{{ manualUpgradeCommand }}</pre>
            </template>
          </div>
        </div>
      </div>

      <template #footer>
        <a :href="updateUrl" target="_blank" rel="noopener noreferrer" class="inline-flex items-center text-xs text-muted-foreground hover:text-foreground transition-colors">
          <Github class="w-3 h-3 mr-1" /> Release Notes
        </a>
        <div class="flex-1"></div>
        <button
          v-if="hasUpdate && (upgradeStatus === 'idle' || upgradeStatus === 'failed')"
          @click="handleUpgrade"
          class="inline-flex items-center gap-1.5 px-4 py-2 rounded-md text-sm font-medium bg-primary text-primary-foreground hover:bg-primary/90 transition-colors"
        >
          <Download class="w-4 h-4" />
          {{ t('nav.upgradeNow') }}
        </button>
      </template>
    </Dialog>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { 
  LayoutDashboard, 
  Server, 
  Users, 
  Settings, 
  Download, 
  Folder, 
  Activity, 
  Terminal, 
  HardDrive, 
  Database,
  Clock,
  Cpu,
  Plug,
  Sun, 
  Moon,
  LogOut,
  ArrowLeftRight,
  ArrowRight,
  X,
  Monitor,
  Languages,
  Plus,
  Github,
  RefreshCw,
  Loader2,
  CheckCircle2,
  XCircle,
  AlertTriangle
} from 'lucide-vue-next'
import Dialog from '@/components/ui/dialog/Dialog.vue'
import { confirmDialog } from '@/components/ui/confirm'
import api from '@/api/client'
import { getUpdateInfo } from '@/api/system'
import { buildManualUpgradeCommand } from '@/features/system/utils/panelUpgrade'
// Modal.confirm 适配待接入，当前先使用标准 alert/confirm 和自定义输入弹窗。
import { getUserInfo, removeToken, removeUserInfo } from '@/api/auth'
import { useTheme } from '@/shared/composables/useTheme'
import { useI18n } from 'vue-i18n'
import { switchLanguage } from '@/locales'
import { useServerMode } from '@/shared/composables/useServerMode'

const route = useRoute()
const router = useRouter()
const { currentMode, isPluginServerMode, loadMode, switchMode } = useServerMode()
const { theme, toggleTheme, isDark } = useTheme()
const { t, locale } = useI18n()

const toggleLang = () => {
  const newLang = locale.value === 'zh-CN' ? 'en-US' : 'zh-CN'
  switchLanguage(newLang)
}

const userInfo = ref(getUserInfo())
const showMobileMenu = ref(false)

const CURRENT_VERSION = '1.5.6'
const GITHUB_REPO = 'https://github.com/ShourGG/tr-panel-go'
const latestVersion = ref('')
const hasUpdate = ref(false)
const updateUrl = ref(GITHUB_REPO + '/releases')
const updateDownloadUrl = ref('')
const updateChecksumsUrl = ref('')
const updateLatestTag = ref('')
// The running version as the update check reports it (the backend's own
// version; CURRENT_VERSION until a check has answered).
const updateCurrentVersion = ref(CURRENT_VERSION)
const releaseNotes = ref('')
const updateChannel = ref<'stable' | 'dev'>('stable')
const checkingUpdate = ref(false)
const showUpgradeDialog = ref(false)
const upgradeStatus = ref<'idle' | 'upgrading' | 'restarting' | 'success' | 'failed'>('idle')
const upgradeError = ref('')
// What the installed binary was verified against (POST /system/upgrade):
// false when only a mirror's copy of SHA256SUMS could be fetched, which
// proves the download intact but not that it is GitHub's release.
const upgradeVerifiedByGitHub = ref(true)
const upgradeChecksumsSource = ref('')
let updateTimer: ReturnType<typeof setInterval> | null = null

// Rebuilt from each update check, also while a failed upgrade stays on
// screen: only for a release newer than the running version (the check's own
// hasUpdate, and the same ordering again in buildManualUpgradeCommand), so a
// later check announcing an older release clears it instead of offering a
// downgrade.
const manualUpgradeCommand = computed(() => hasUpdate.value
  ? buildManualUpgradeCommand(updateDownloadUrl.value, updateChecksumsUrl.value, updateLatestTag.value, updateCurrentVersion.value)
  : '')
const upgradeMirrorChecksumsNote = computed(() => upgradeVerifiedByGitHub.value
  ? ''
  : t('nav.upgradeMirrorChecksumsOnly', { source: upgradeChecksumsSource.value || '?' }))

const releaseNotesDisplay = computed(() => {
  const notes = releaseNotes.value.trim()
  return notes || t('nav.updateAnnouncementEmpty')
})

const checkForUpdate = async () => {
  checkingUpdate.value = true
  try {
    const res: any = await getUpdateInfo()
    const data = res?.data || {}
    updateChannel.value = data.channel === 'dev' ? 'dev' : 'stable'
    latestVersion.value = data.latestVersion || CURRENT_VERSION
    updateUrl.value = data.updateUrl || GITHUB_REPO + '/releases'
    updateDownloadUrl.value = data.downloadUrl || ''
    updateChecksumsUrl.value = data.checksumsUrl || ''
    updateLatestTag.value = typeof data.latestTag === 'string' ? data.latestTag : ''
    updateCurrentVersion.value = typeof data.currentVersion === 'string' && data.currentVersion ? data.currentVersion : CURRENT_VERSION
    releaseNotes.value = typeof data.releaseNotes === 'string' ? data.releaseNotes : ''
    hasUpdate.value = !!data.hasUpdate
  } catch {
    // silently fail if offline or rate-limited
  } finally {
    checkingUpdate.value = false
  }
}

const reloadAfterUpgrade = () => window.location.reload()

// The upgrade has finished. The page reloads on its own unless the binary was
// only checked against a mirror's copy of SHA256SUMS: then the note stays up
// until the user reloads.
const finishUpgrade = (reloadDelay: number) => {
  upgradeStatus.value = 'success'
  if (!upgradeMirrorChecksumsNote.value) {
    setTimeout(reloadAfterUpgrade, reloadDelay)
  }
}

const waitForRestart = async (maxWait = 30000) => {
  const start = Date.now()
  const interval = 2000
  while (Date.now() - start < maxWait) {
    await new Promise(r => setTimeout(r, interval))
    try {
      const res = await fetch('/api/system/panel-status', { signal: AbortSignal.timeout(3000) })
      if (res.ok) {
        finishUpgrade(1500)
        return
      }
    } catch { /* service still restarting */ }
  }
  finishUpgrade(1000)
}

const handleUpgrade = async () => {
  upgradeStatus.value = 'upgrading'
  upgradeError.value = ''
  upgradeVerifiedByGitHub.value = true
  upgradeChecksumsSource.value = ''
  try {
    const res = await api.post('/system/upgrade')
    const data = res as any
    if (data.upgraded) {
      upgradeVerifiedByGitHub.value = data.verifiedByGitHub !== false
      upgradeChecksumsSource.value = typeof data.checksumsSource === 'string' ? data.checksumsSource : ''
      upgradeStatus.value = 'restarting'
      waitForRestart()
    } else {
      upgradeStatus.value = 'idle'
    }
  } catch (err: any) {
    upgradeStatus.value = 'failed'
    upgradeError.value = err?.message || err?.error || String(err)
  }
}

const panelModeLabel = computed(() => currentMode.value === 'plugin-server' ? t('nav.pluginMode') : t('nav.roomMode'))
const consolePath = computed(() => isPluginServerMode.value ? '/plugin-server/console' : '/server-logs')
const dashboardEntryPath = computed(() => isPluginServerMode.value ? '/plugin-server' : '/dashboard')
const modeSwitchTarget = computed<'rooms' | 'plugin-server'>(() => isPluginServerMode.value ? 'rooms' : 'plugin-server')
const modeSwitchLabel = computed(() => isPluginServerMode.value ? t('nav.switchToRoom') : t('nav.switchToPlugin'))
const currentPageTitle = computed(() => (route.meta?.title as string) || t('nav.console'))

const navigateTo = (path: string) => {
  router.push(path)
}

const handleQuickAction = (path: string) => {
  showMobileMenu.value = false
  router.push(path)
}

const confirmSwitchPanelMode = async (targetMode: 'rooms' | 'plugin-server') => {
  if (currentMode.value === targetMode) {
    router.push(targetMode === 'plugin-server' ? '/plugin-server' : '/dashboard')
    showMobileMenu.value = false
    return
  }
  
  // 使用浏览器确认框替代 Ant Design Modal，避免引入额外弹窗依赖。
  const isPluginTarget = targetMode === 'plugin-server'
  const msg = isPluginTarget 
    ? t('dashboard.switchToPluginMsg') 
    : t('dashboard.switchToRoomMsg')
    
  if (await confirmDialog({ title: modeSwitchLabel.value, description: msg })) {
    const success = await switchMode(targetMode)
    if (success) {
      showMobileMenu.value = false
      router.push(targetMode === 'plugin-server' ? '/plugin-server' : '/dashboard')
    }
  }
}

const handleLogout = async () => {
  if (await confirmDialog({ title: t('profile.signOut'), description: t('profile.signOutConfirm'), variant: 'destructive' })) {
    removeToken()
    removeUserInfo()
    router.push('/login')
  }
}

onMounted(async () => {
  await loadMode()
  checkForUpdate()
  updateTimer = setInterval(checkForUpdate, 30 * 60 * 1000)
})

onUnmounted(() => {
  if (updateTimer) clearInterval(updateTimer)
})
</script>

<style scoped>
.nav-item {
  @apply flex items-center px-3 py-2 text-muted-foreground rounded-md cursor-pointer transition-colors hover:text-foreground hover:bg-secondary/60;
}
:root.dark .nav-item:hover,
.dark .nav-item:hover {
  background-color: #293832;
}
.nav-item-active {
  @apply text-foreground bg-secondary font-medium;
}

.mobile-nav-item {
  @apply flex flex-col items-center justify-center flex-1 text-muted-foreground text-[10px] font-medium transition-colors;
}

.mobile-grid-btn {
  @apply flex flex-col items-center justify-center p-4 rounded-xl border border-border bg-card/50 text-sm font-medium transition-colors hover:bg-secondary active:scale-95;
}

.scrollbar-thin::-webkit-scrollbar {
  width: 4px;
}
.scrollbar-thin::-webkit-scrollbar-track {
  background: transparent;
}
.scrollbar-thin::-webkit-scrollbar-thumb {
  @apply bg-border rounded-full;
}

.pb-safe {
  padding-bottom: env(safe-area-inset-bottom);
}

.fade-enter-active,
.fade-leave-active {
  transition: opacity 0.15s ease;
}
.fade-enter-from,
.fade-leave-to {
  opacity: 0;
}

@keyframes spin-slow {
  to { transform: rotate(360deg); }
}
.animate-spin-slow {
  animation: spin-slow 3s linear infinite;
}
</style>
