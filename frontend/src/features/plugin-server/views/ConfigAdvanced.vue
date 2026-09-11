<template>
  <section class="config-advanced-section">
    <div class="config-advanced-heading">
      <div class="min-w-0">
        <div class="section-eyebrow">TShock Advanced</div>
        <h3>{{ t('pluginServer.caTitle') }}</h3>
        <p>{{ t('pluginServer.caDesc') }}</p>
      </div>
      <div class="config-toolbar-actions">
        <Button size="sm" variant="outline" @click="handleRefresh" :disabled="loading">
          <RefreshCw class="w-4 h-4 mr-2" :class="{ 'animate-spin': loading }" />
          {{ t('pluginServer.caReload') }}
        </Button>
        <Button size="sm" variant="default" @click="handleSave" :disabled="loading || saving">
          <Save class="w-4 h-4 mr-2" :class="{ 'animate-spin': saving }" />
          {{ t('pluginServer.caSaveConfig') }}
        </Button>
      </div>
    </div>

    <!-- 搜索与过滤器 -->
    <div class="filter-bar flex flex-col sm:flex-row gap-4 mb-6">
      <div class="relative flex-1">
        <Search class="absolute left-3 top-1/2 -translate-y-1/2 w-4 h-4 text-muted-foreground" />
        <input 
          v-model="searchQuery" 
          :placeholder="t('pluginServer.caSearchPlaceholder')" 
          class="config-input h-10 w-full rounded-md border border-input bg-background pl-9 pr-4 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-ring/30"
        />
      </div>
      <div class="flex flex-wrap gap-2">
        <button 
          v-for="cat in categoryOptions" 
          :key="cat.value"
          @click="activeCategory = cat.value"
          class="config-filter-button rounded-md px-4 py-2 text-sm font-medium transition-colors"
          :class="activeCategory === cat.value ? 'bg-primary text-primary-foreground shadow-sm' : 'border border-border bg-background text-muted-foreground hover:bg-muted/50'"
        >
          {{ cat.label }}
        </button>
      </div>
    </div>

    <!-- 加载与空状态 -->
    <div v-if="loading && !configItems.length" class="config-state rounded-lg border border-border bg-card/40 py-12 text-center text-muted-foreground">
      <Loader2 class="w-8 h-8 mx-auto mb-3 animate-spin text-primary/50" />
      <p class="text-sm">{{ t('pluginServer.caLoading') }}</p>
    </div>

    <div v-else-if="!filteredItems.length" class="config-state rounded-lg border border-border bg-card/40 py-12 text-center text-muted-foreground">
      <p class="text-sm">{{ t('pluginServer.caNoMatch') }}</p>
    </div>

    <!-- 配置项列表 -->
    <div v-else class="space-y-6">
      <div 
        v-for="group in groupedFilteredItems" 
        :key="group.category" 
          class="config-group overflow-hidden rounded-lg border border-border bg-card shadow-sm"
      >
        <div class="group-header bg-muted/30 px-6 py-4 border-b border-border flex items-center gap-3">
            <div class="p-2 bg-primary/10 text-primary rounded-md">
            <component :is="getCategoryIcon(group.category)" class="w-5 h-5" />
          </div>
          <h3 class="text-lg font-semibold">{{ getCategoryLabel(group.category) }}</h3>
        </div>
        
        <div class="divide-y divide-border">
          <div 
            v-for="item in group.items" 
            :key="item.key" 
            class="config-item p-6 hover:bg-muted/10 transition-colors flex flex-col md:flex-row gap-6 items-start"
          >
            <div class="item-info flex-1">
              <div class="flex items-center gap-2 mb-1">
                <span class="font-medium text-base text-foreground">{{ item.meta.label }}</span>
                <Badge variant="outline" class="font-mono text-[10px] text-muted-foreground py-0 uppercase">{{ item.key }}</Badge>
              </div>
              <p class="text-sm text-muted-foreground leading-relaxed">{{ item.meta.desc }}</p>
              <div v-if="item.meta.warning" class="mt-2 text-xs text-amber-500 bg-amber-500/10 px-3 py-2 rounded-md inline-flex items-center gap-2">
                <AlertCircle class="w-3.5 h-3.5 shrink-0" />
                <span>{{ item.meta.warning }}</span>
              </div>
            </div>
            
            <div class="item-control w-full md:w-64 shrink-0 flex justify-end">
              <Switch 
                v-if="item.meta.type === 'boolean'" 
                :model-value="Boolean(configData[item.key])"
                @update:model-value="val => updateConfigValue(item.key, val)"
              />
              
              <input 
                v-else-if="item.meta.type === 'number'"
                type="number"
                :value="configData[item.key]"
                @input="e => updateConfigValue(item.key, Number(e.target.value))"
                class="h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-ring/30"
                :min="item.meta.min"
                :max="item.meta.max"
              />
              
              <select 
                v-else-if="item.meta.type === 'select' && item.meta.options"
                :value="configData[item.key]"
                @change="e => updateConfigValue(item.key, e.target.value)"
                class="h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-ring/30"
              >
                <option v-for="opt in item.meta.options" :key="opt.value" :value="opt.value">
                  {{ opt.label }}
                </option>
              </select>
              
              <input 
                v-else-if="item.meta.type === 'string'"
                type="text"
                :value="configData[item.key]"
                @input="e => updateConfigValue(item.key, e.target.value)"
                class="h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-ring/30"
              />
              
              <input 
                v-else-if="item.meta.type === 'array'"
                type="text"
                :value="Array.isArray(configData[item.key]) ? configData[item.key].join(', ') : configData[item.key]"
                @input="e => updateConfigValue(item.key, e.target.value.split(',').map(s => s.trim()).filter(Boolean))"
                :placeholder="t('pluginServer.caArrayPlaceholder')"
                class="h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-ring/30"
              />
              
              <div v-else-if="item.meta.type === 'color'" class="w-full flex items-center gap-2">
                <input 
                  type="color"
                  :value="rgbToHex(configData[item.key])"
                  @input="e => updateConfigValue(item.key, hexToRgb(e.target.value))"
                  class="w-10 h-10 p-1 bg-background border border-border rounded-md cursor-pointer"
                />
                <input 
                  type="text"
                  :value="Array.isArray(configData[item.key]) ? configData[item.key].join(', ') : configData[item.key]"
                  @input="e => {
                    const parts = e.target.value.split(',').map(Number);
                    if (parts.length === 3 && !parts.some(isNaN)) updateConfigValue(item.key, parts);
                  }"
                  class="flex-1 bg-background border border-border rounded-md px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-primary/20 font-mono text-xs"
                />
              </div>
              
              <div v-else class="text-xs text-muted-foreground bg-muted/50 px-3 py-2 rounded-lg border border-border">
                {{ t('pluginServer.caComplexType') }}
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { message } from '@/components/ui/toast'
import { RefreshCw, Save, Search, Settings, Shield, Zap, Users, Globe, Database, AlertCircle, Loader2 } from 'lucide-vue-next'

import Button from '@/components/ui/button/Button.vue'
import Badge from '@/components/ui/badge/Badge.vue'
import Switch from '@/components/ui/switch/Switch.vue'

import { getPluginServerConfig as getPluginConfig, savePluginServerConfig as updatePluginConfig } from '@/api/pluginServer'

const { t } = useI18n()

type ConfigCategory = 'general' | 'security' | 'performance' | 'player' | 'world' | 'misc'

// 配置项元数据
interface ConfigMeta {
  type: 'boolean' | 'number' | 'string' | 'array' | 'color' | 'select'
  label: string
  desc: string
  category: ConfigCategory
  options?: { label: string; value: any }[]
  min?: number
  max?: number
  warning?: string
}

const configMeta: Record<string, ConfigMeta> = {
  ServerPort: { type: 'number', label: t('pluginServer.cmServerPort'), desc: t('pluginServer.cmServerPortDesc'), category: 'general', min: 1, max: 65535, warning: t('pluginServer.cmServerPortWarn') },
  MaxSlots: { type: 'number', label: t('pluginServer.cmMaxSlots'), desc: t('pluginServer.cmMaxSlotsDesc'), category: 'general', min: 1, max: 255 },
  ServerPassword: { type: 'string', label: t('pluginServer.cmServerPassword'), desc: t('pluginServer.cmServerPasswordDesc'), category: 'security' },
  ServerName: { type: 'string', label: t('pluginServer.cmServerName'), desc: t('pluginServer.cmServerNameDesc'), category: 'general' },
  UseServerName: { type: 'boolean', label: t('pluginServer.cmUseServerName'), desc: t('pluginServer.cmUseServerNameDesc'), category: 'general' },
  LogClearCommand: { type: 'boolean', label: t('pluginServer.cmLogClearCommand'), desc: t('pluginServer.cmLogClearCommandDesc'), category: 'misc' },
  InvasionMultiplier: { type: 'number', label: t('pluginServer.cmInvasionMultiplier'), desc: t('pluginServer.cmInvasionMultiplierDesc'), category: 'world', min: 1, max: 50 },
  DefaultMaximumSpawns: { type: 'number', label: t('pluginServer.cmDefaultMaxSpawns'), desc: t('pluginServer.cmDefaultMaxSpawnsDesc'), category: 'world', min: 0, max: 200 },
  DefaultSpawnRate: { type: 'number', label: t('pluginServer.cmDefaultSpawnRate'), desc: t('pluginServer.cmDefaultSpawnRateDesc'), category: 'world', min: 1, max: 1000 },
  DisableBuild: { type: 'boolean', label: t('pluginServer.cmDisableBuild'), desc: t('pluginServer.cmDisableBuildDesc'), category: 'world', warning: t('pluginServer.cmDisableBuildWarn') },
  DisableHardmode: { type: 'boolean', label: t('pluginServer.cmDisableHardmode'), desc: t('pluginServer.cmDisableHardmodeDesc'), category: 'world' },
  DisableDungeonSaving: { type: 'boolean', label: t('pluginServer.cmDisableDungeonSaving'), desc: t('pluginServer.cmDisableDungeonSavingDesc'), category: 'world' },
  DisableClownInvasion: { type: 'boolean', label: t('pluginServer.cmDisableClownInvasion'), desc: t('pluginServer.cmDisableClownInvasionDesc'), category: 'world' },
  DisableSnowmanInvasion: { type: 'boolean', label: t('pluginServer.cmDisableSnowmanInvasion'), desc: t('pluginServer.cmDisableSnowmanInvasionDesc'), category: 'world' },
  DisableAlienInvasion: { type: 'boolean', label: t('pluginServer.cmDisableAlienInvasion'), desc: t('pluginServer.cmDisableAlienInvasionDesc'), category: 'world' },
  DisableTombstones: { type: 'boolean', label: t('pluginServer.cmDisableTombstones'), desc: t('pluginServer.cmDisableTombstonesDesc'), category: 'world' },
  KickOnMediumcoreDeath: { type: 'boolean', label: t('pluginServer.cmKickOnMediumcoreDeath'), desc: t('pluginServer.cmKickOnMediumcoreDeathDesc'), category: 'player' },
  KickOnHardcoreDeath: { type: 'boolean', label: t('pluginServer.cmKickOnHardcoreDeath'), desc: t('pluginServer.cmKickOnHardcoreDeathDesc'), category: 'player' },
  BanOnMediumcoreDeath: { type: 'boolean', label: t('pluginServer.cmBanOnMediumcoreDeath'), desc: t('pluginServer.cmBanOnMediumcoreDeathDesc'), category: 'player', warning: t('pluginServer.cmBanOnMediumcoreDeathWarn') },
  BanOnHardcoreDeath: { type: 'boolean', label: t('pluginServer.cmBanOnHardcoreDeath'), desc: t('pluginServer.cmBanOnHardcoreDeathDesc'), category: 'player', warning: t('pluginServer.cmBanOnHardcoreDeathWarn') },
  KickEmptyGuests: { type: 'boolean', label: t('pluginServer.cmKickEmptyGuests'), desc: t('pluginServer.cmKickEmptyGuestsDesc'), category: 'security' },
  AutoSave: { type: 'boolean', label: t('pluginServer.cmAutoSave'), desc: t('pluginServer.cmAutoSaveDesc'), category: 'performance' },
  AnnounceSave: { type: 'boolean', label: t('pluginServer.cmAnnounceSave'), desc: t('pluginServer.cmAnnounceSaveDesc'), category: 'misc' },
  DisableInvisPvP: { type: 'boolean', label: t('pluginServer.cmDisableInvisPvP'), desc: t('pluginServer.cmDisableInvisPvPDesc'), category: 'player' },
  MaxDamage: { type: 'number', label: t('pluginServer.cmMaxDamage'), desc: t('pluginServer.cmMaxDamageDesc'), category: 'security', min: 1, max: 999999 },
  MaxProjDamage: { type: 'number', label: t('pluginServer.cmMaxProjDamage'), desc: t('pluginServer.cmMaxProjDamageDesc'), category: 'security', min: 1, max: 999999 },
  SuperAdminChatRGB: { type: 'color', label: t('pluginServer.cmSuperAdminChatRGB'), desc: t('pluginServer.cmSuperAdminChatRGBDesc'), category: 'misc' },
  SuperAdminChatPrefix: { type: 'string', label: t('pluginServer.cmSuperAdminChatPrefix'), desc: t('pluginServer.cmSuperAdminChatPrefixDesc'), category: 'misc' },
  SuperAdminChatSuffix: { type: 'string', label: t('pluginServer.cmSuperAdminChatSuffix'), desc: t('pluginServer.cmSuperAdminChatSuffixDesc'), category: 'misc' },
  DisableLoginBeforeJoin: { type: 'boolean', label: t('pluginServer.cmDisableLoginBeforeJoin'), desc: t('pluginServer.cmDisableLoginBeforeJoinDesc'), category: 'security' },
  DisableItemDrop: { type: 'boolean', label: t('pluginServer.cmDisableItemDrop'), desc: t('pluginServer.cmDisableItemDropDesc'), category: 'world' },
  DisableNPCSpawn: { type: 'boolean', label: t('pluginServer.cmDisableNPCSpawn'), desc: t('pluginServer.cmDisableNPCSpawnDesc'), category: 'world' },
  AllowLoginAnyUsername: { type: 'boolean', label: t('pluginServer.cmAllowLoginAnyUsername'), desc: t('pluginServer.cmAllowLoginAnyUsernameDesc'), category: 'security' },
  AllowRegisterAnyUsername: { type: 'boolean', label: t('pluginServer.cmAllowRegisterAnyUsername'), desc: t('pluginServer.cmAllowRegisterAnyUsernameDesc'), category: 'security' },
  AlwaysLogKicks: { type: 'boolean', label: t('pluginServer.cmAlwaysLogKicks'), desc: t('pluginServer.cmAlwaysLogKicksDesc'), category: 'misc' },
  AlwaysLogBans: { type: 'boolean', label: t('pluginServer.cmAlwaysLogBans'), desc: t('pluginServer.cmAlwaysLogBansDesc'), category: 'misc' },
  ForceTime: { type: 'select', label: t('pluginServer.cmForceTime'), desc: t('pluginServer.cmForceTimeDesc'), category: 'world', options: [{ label: t('pluginServer.cmForceTimeNormal'), value: 'normal' }, { label: t('pluginServer.cmForceTimeDay'), value: 'day' }, { label: t('pluginServer.cmForceTimeNight'), value: 'night' }] },
  DisableUUIDLogin: { type: 'boolean', label: t('pluginServer.cmDisableUUIDLogin'), desc: t('pluginServer.cmDisableUUIDLoginDesc'), category: 'security' },
  KickOnDamageThreshold: { type: 'boolean', label: t('pluginServer.cmKickOnDamageThreshold'), desc: t('pluginServer.cmKickOnDamageThresholdDesc'), category: 'security' },
  BanOnDamageThreshold: { type: 'boolean', label: t('pluginServer.cmBanOnDamageThreshold'), desc: t('pluginServer.cmBanOnDamageThresholdDesc'), category: 'security' },
  TileEditBans: { type: 'boolean', label: t('pluginServer.cmTileEditBans'), desc: t('pluginServer.cmTileEditBansDesc'), category: 'security' },
  ProjectileBans: { type: 'boolean', label: t('pluginServer.cmProjectileBans'), desc: t('pluginServer.cmProjectileBansDesc'), category: 'security' },
  ItemDropBans: { type: 'boolean', label: t('pluginServer.cmItemDropBans'), desc: t('pluginServer.cmItemDropBansDesc'), category: 'security' },
  ItemRejectBans: { type: 'boolean', label: t('pluginServer.cmItemRejectBans'), desc: t('pluginServer.cmItemRejectBansDesc'), category: 'security' },
  KickProxyUsers: { type: 'boolean', label: t('pluginServer.cmKickProxyUsers'), desc: t('pluginServer.cmKickProxyUsersDesc'), category: 'security' },
  RequireLogin: { type: 'boolean', label: t('pluginServer.cmRequireLogin'), desc: t('pluginServer.cmRequireLoginDesc'), category: 'security' },
  AllowIce: { type: 'boolean', label: t('pluginServer.cmAllowIce'), desc: t('pluginServer.cmAllowIceDesc'), category: 'world' },
  AllowCrimsonCreep: { type: 'boolean', label: t('pluginServer.cmAllowCrimsonCreep'), desc: t('pluginServer.cmAllowCrimsonCreepDesc'), category: 'world' },
  AllowCorruptionCreep: { type: 'boolean', label: t('pluginServer.cmAllowCorruptionCreep'), desc: t('pluginServer.cmAllowCorruptionCreepDesc'), category: 'world' },
  AllowHallowCreep: { type: 'boolean', label: t('pluginServer.cmAllowHallowCreep'), desc: t('pluginServer.cmAllowHallowCreepDesc'), category: 'world' }
}

const loading = ref(false)
const saving = ref(false)
const configData = ref<Record<string, any>>({})
const searchQuery = ref('')
const activeCategory = ref<ConfigCategory | 'all'>('all')

const categoryOptions: { label: string; value: ConfigCategory | 'all' }[] = [
  { label: t('pluginServer.caCatAll'), value: 'all' },
  { label: t('pluginServer.caCatGeneral'), value: 'general' },
  { label: t('pluginServer.caCatSecurity'), value: 'security' },
  { label: t('pluginServer.caCatPerformance'), value: 'performance' },
  { label: t('pluginServer.caCatPlayer'), value: 'player' },
  { label: t('pluginServer.caCatWorld'), value: 'world' },
  { label: t('pluginServer.caCatMisc'), value: 'misc' }
]

const getCategoryLabel = (cat: ConfigCategory) => {
  const opt = categoryOptions.find(o => o.value === cat)
  return opt ? opt.label : cat
}

const getCategoryIcon = (cat: ConfigCategory) => {
  switch (cat) {
    case 'general': return Settings
    case 'security': return Shield
    case 'performance': return Zap
    case 'player': return Users
    case 'world': return Globe
    case 'misc': return Database
    default: return Settings
  }
}

const rgbToHex = (rgb: any) => {
  if (!Array.isArray(rgb) || rgb.length < 3) return '#ffffff'
  return '#' + rgb.slice(0, 3).map((x: any) => {
    const hex = parseInt(x).toString(16)
    return hex.length === 1 ? '0' + hex : hex
  }).join('')
}

const hexToRgb = (hex: string) => {
  const result = /^#?([a-fd]{2})([a-fd]{2})([a-fd]{2})$/i.exec(hex)
  return result ? [
    parseInt(result[1], 16),
    parseInt(result[2], 16),
    parseInt(result[3], 16)
  ] : [255, 255, 255]
}

const updateConfigValue = (key: string, value: any) => { configData.value[key] = value }

const configItems = computed(() => {
  if (!configData.value) return []
  const items = []
  for (const key of Object.keys(configData.value)) {
    const meta = configMeta[key]
    if (meta) items.push({ key, value: configData.value[key], meta })
  }
  return items.sort((a, b) => {
    if (a.meta.category !== b.meta.category) return a.meta.category.localeCompare(b.meta.category)
    return a.key.localeCompare(b.key)
  })
})

const filteredItems = computed(() => {
  let result = configItems.value
  if (activeCategory.value !== 'all') result = result.filter(item => item.meta.category === activeCategory.value)
  if (searchQuery.value) {
    const q = searchQuery.value.toLowerCase()
    result = result.filter(item => 
      item.key.toLowerCase().includes(q) || 
      item.meta.label.toLowerCase().includes(q) ||
      item.meta.desc.toLowerCase().includes(q)
    )
  }
  return result
})

const groupedFilteredItems = computed(() => {
  const groups: Record<string, typeof filteredItems.value> = {}
  filteredItems.value.forEach(item => {
    const cat = item.meta.category || 'misc'
    if (!groups[cat]) groups[cat] = []
    groups[cat].push(item)
  })
  const order: Record<ConfigCategory, number> = { 'general': 1, 'security': 2, 'performance': 3, 'player': 4, 'world': 5, 'misc': 6 }
  return Object.keys(groups).map(category => ({
    category: category as ConfigCategory,
    items: groups[category]
  })).sort((a, b) => (order[a.category] || 99) - (order[b.category] || 99))
})

const loadConfig = async () => {
  loading.value = true
  try {
    const res = await getPluginConfig('config.json')
    if (res.success && res.data) configData.value = JSON.parse(JSON.stringify(res.data.Settings || res.data))
  } catch (error: any) { message.error(error.message || t('pluginServer.caLoadFailed')) } finally { loading.value = false }
}

const handleRefresh = () => { loadConfig() }

const handleSave = async () => {
  saving.value = true
  try {
    const payload = { Settings: configData.value }
    const res = await updatePluginConfig('config.json', payload)
    if (res.success) message.success(t('pluginServer.caSaveSuccess'))
    else message.error(res.message || t('pluginServer.caSaveFailed'))
  } catch (error: any) { message.error(error.message || t('pluginServer.caSaveFailed')) } finally { saving.value = false }
}

onMounted(() => { loadConfig() })
</script>

<style scoped>
.config-advanced-section {
  min-width: 0;
}

.config-advanced-heading {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 20px;
}

.config-advanced-heading h3 {
  margin-top: 4px;
  color: hsl(var(--foreground));
  font-size: 1.125rem;
  font-weight: 700;
}

.config-advanced-heading p {
  max-width: 720px;
  margin-top: 4px;
  color: hsl(var(--muted-foreground));
  font-size: 0.8125rem;
  line-height: 1.6;
}

.section-eyebrow {
  color: hsl(var(--muted-foreground));
  font-size: 0.6875rem;
  font-weight: 700;
  letter-spacing: 0.1em;
  text-transform: uppercase;
}

.config-toolbar-actions {
  display: flex;
  flex-wrap: wrap;
  flex-shrink: 0;
  gap: 8px;
}

.filter-bar {
  align-items: stretch;
}

.config-input:focus {
  border-color: hsl(var(--primary));
  box-shadow: 0 0 0 3px hsl(var(--ring) / 0.3);
}

.config-filter-button {
  min-height: 40px;
  border: 1px solid hsl(var(--border));
  color: hsl(var(--muted-foreground));
}

.config-filter-button:hover {
  color: hsl(var(--foreground));
  background: hsl(var(--accent));
}

.config-item {
  background: hsl(var(--card));
}

.config-item:hover {
  background: hsl(var(--muted) / 0.35);
}

@media (max-width: 640px) {
  .config-advanced-heading {
    flex-direction: column;
  }

  .config-filter-button {
    flex: 1 1 auto;
    padding-inline: 0.75rem;
  }
}
</style>
