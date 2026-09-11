<template>
  <Dialog v-model="visible" :title="t('pluginServer.quickSetup')" class="max-w-2xl">
    <div class="space-y-6 py-2">
      <!-- 第一组：服务器基础配置 -->
      <div>
        <h3 class="text-sm font-semibold text-foreground mb-4 flex items-center">
          <Server class="w-4 h-4 mr-2 text-primary" />
          {{ t('pluginServer.serverBasicConfig') }}
        </h3>
        <div class="grid gap-4">
          <div class="grid gap-2">
            <label class="text-sm font-medium">{{ t('pluginServer.serverName') }} <span class="text-red-500">*</span></label>
            <input 
              v-model="formState.serverName" 
              :placeholder="t('pluginServer.serverNamePlaceholder')" 
              class="flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-sm transition-colors focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
            />
          </div>
          
          <div class="grid grid-cols-2 gap-4">
            <div class="grid gap-2">
              <label class="text-sm font-medium">{{ t('pluginServer.portLabel') }} <span class="text-red-500">*</span></label>
              <input 
                type="number"
                v-model.number="formState.port" 
                min="1024" max="65535"
                :placeholder="t('pluginServer.portPlaceholder')" 
                class="flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-sm transition-colors focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
              />
            </div>
            <div class="grid gap-2">
              <label class="text-sm font-medium">{{ t('pluginServer.maxPlayersLabel') }} <span class="text-red-500">*</span></label>
              <input 
                type="number"
                v-model.number="formState.maxPlayers" 
                min="1" max="255"
                placeholder="最大玩家数" 
                class="flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-sm transition-colors focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
              />
            </div>
          </div>
          
          <div class="grid gap-2">
            <label class="text-sm font-medium">{{ t('pluginServer.serverPassword') }}</label>
            <input 
              type="password"
              v-model="formState.password" 
              :placeholder="t('pluginServer.serverPasswordPlaceholder')" 
              class="flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-sm transition-colors focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
            />
          </div>
        </div>
      </div>

      <div class="h-px bg-border"></div>

      <!-- 第二组：世界创建配置 -->
      <div>
        <h3 class="text-sm font-semibold text-foreground mb-4 flex items-center">
          <Globe class="w-4 h-4 mr-2 text-emerald-500" />
          {{ t('pluginServer.worldConfig') }}
        </h3>
        <div class="grid gap-4">
          <div class="grid gap-2">
            <label class="text-sm font-medium">{{ t('pluginServer.worldName') }} <span class="text-red-500">*</span></label>
            <input 
              v-model="formState.worldName" 
              :placeholder="t('pluginServer.worldNamePlaceholder')" 
              class="flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-sm transition-colors focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
            />
          </div>
          
          <div class="grid grid-cols-2 gap-4">
            <div class="grid gap-2">
              <label class="text-sm font-medium">{{ t('pluginServer.worldSize') }} <span class="text-red-500">*</span></label>
              <select 
                v-model.number="formState.worldSize" 
                class="flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-sm transition-colors focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
              >
                <option :value="1">{{ t('pluginServer.sizeSmall') }}</option>
                <option :value="2">{{ t('pluginServer.sizeMedium') }}</option>
                <option :value="3">{{ t('pluginServer.sizeLarge') }}</option>
              </select>
            </div>
            <div class="grid gap-2">
              <label class="text-sm font-medium">{{ t('pluginServer.difficulty') }} <span class="text-red-500">*</span></label>
              <select 
                v-model.number="formState.difficulty" 
                class="flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-sm transition-colors focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
              >
                <option :value="0">{{ t('pluginServer.diffClassic') }}</option>
                <option :value="1">{{ t('pluginServer.diffExpert') }}</option>
                <option :value="2">{{ t('pluginServer.diffMaster') }}</option>
                <option :value="3">{{ t('pluginServer.diffJourney') }}</option>
              </select>
            </div>
          </div>
          
          <div class="grid gap-2">
            <label class="text-sm font-medium">{{ t('pluginServer.worldEvil') }} <span class="text-red-500">*</span></label>
            <select 
              v-model="formState.worldEvil" 
              class="flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-sm transition-colors focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
            >
              <option value="random">{{ t('pluginServer.evilRandom') }}</option>
              <option value="corrupt">{{ t('pluginServer.evilCorruption') }}</option>
              <option value="crimson">{{ t('pluginServer.evilCrimson') }}</option>
            </select>
          </div>
          
          <div class="grid gap-2">
            <label class="text-sm font-medium">{{ t('pluginServer.worldSeed') }}</label>
            <input 
              v-model="formState.seed" 
              :placeholder="t('pluginServer.seedPlaceholder')" 
              class="flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-sm transition-colors focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
            />
            <p class="text-xs text-muted-foreground mt-1">{{ t('pluginServer.seedHint') }}</p>
          </div>
        </div>
      </div>
    </div>
    
    <template #footer>
      <div class="flex justify-end gap-2 mt-6">
        <Button variant="outline" @click="handleCancel" :disabled="saving">{{ t('pluginServer.cancel') }}</Button>
        <Button variant="default" @click="handleOk" :loading="saving">{{ t('pluginServer.saveConfig') }}</Button>
      </div>
    </template>
  </Dialog>
</template>

<script setup lang="ts">
import { message } from '@/components/ui/toast'
import { ref, watch, reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import { Server, Globe } from 'lucide-vue-next'
import { updatePluginServerConfig, type PluginServer } from '@/api/pluginServer'

import Dialog from '@/components/ui/dialog/Dialog.vue'
import Button from '@/components/ui/button/Button.vue'

interface Props {
  open: boolean
  pluginServer: PluginServer | null
}
const props = defineProps<Props>()
const emit = defineEmits<{
  'update:open': [value: boolean]
  success: []
}>()

const { t } = useI18n()

const visible = ref(props.open)
const saving = ref(false)

const formState = reactive({
  serverName: 'TShock Plugin Server',
  port: 7777,
  maxPlayers: 8,
  password: '',
  worldName: 'Plugin Test World',
  worldSize: 2,
  difficulty: 0,
  seed: '',
  worldEvil: 'random'
})

watch(() => props.open, (newVal) => {
  visible.value = newVal
  if (newVal && props.pluginServer) {
    formState.serverName = props.pluginServer.serverName || 'TShock Plugin Server'
    formState.port = props.pluginServer.port
    formState.maxPlayers = props.pluginServer.maxPlayers
    formState.password = props.pluginServer.password || ''
    formState.worldName = props.pluginServer.worldName || 'Plugin Test World'
    formState.worldSize = props.pluginServer.worldSize || 2
    formState.difficulty = props.pluginServer.difficulty || 0
    formState.seed = props.pluginServer.seed || ''
    formState.worldEvil = props.pluginServer.worldEvil || 'random'
  }
})

watch(visible, (newVal) => {
  emit('update:open', newVal)
})

const validate = () => {
  if (!formState.serverName) return t('pluginServer.serverNameRequired')
  if (!formState.port || formState.port < 1024 || formState.port > 65535) return t('pluginServer.portRange')
  if (!formState.maxPlayers || formState.maxPlayers < 1 || formState.maxPlayers > 255) return t('pluginServer.maxPlayersRange')
  if (!formState.worldName) return t('pluginServer.worldNameRequired')
  return null
}

const handleOk = async () => {
  const err = validate()
  if (err) {
    message.warning(err)
    return
  }

  saving.value = true
  try {
    const res = await updatePluginServerConfig({
      serverName: formState.serverName,
      port: formState.port,
      maxPlayers: formState.maxPlayers,
      password: formState.password || undefined,
      worldName: formState.worldName,
      worldSize: formState.worldSize,
      difficulty: formState.difficulty,
      seed: formState.seed || undefined,
      worldEvil: formState.worldEvil
    })
    
    if (res.success) {
      message.success(t('pluginServer.configUpdateSuccess'))
      visible.value = false
      emit('success')
    } else {
      message.error(res.error || t('pluginServer.updateFailed'))
    }
  } catch (error: any) {
    message.error(error.message || t('pluginServer.updateFailed'))
  } finally {
    saving.value = false
  }
}

const handleCancel = () => {
  visible.value = false
}
</script>
