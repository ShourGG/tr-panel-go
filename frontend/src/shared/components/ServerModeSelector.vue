<template>
  <Dialog
    v-model="visible"
    :title="t('serverMode.title')"
    :closeOnOutside="false"
    class="max-w-[600px]"
  >
    <div class="mode-selector">
      <p class="description">{{ t('serverMode.description') }}</p>
      <div class="mode-options">
        <!-- 房间模式 -->
        <div 
          class="mode-card" 
          :class="{ selected: selectedMode === 'rooms' }"
          @click="selectedMode = 'rooms'"
        >
          <div class="mode-icon">
            <Home class="w-8 h-8 mx-auto" />
          </div>
          <h3 class="mode-title">{{ t('serverMode.roomMode') }}</h3>
          <p class="mode-desc">{{ t('serverMode.roomModeDesc') }}</p>
          <ul class="mode-features">
            <li>{{ t('serverMode.roomFeature1') }}</li>
            <li>{{ t('serverMode.roomFeature2') }}</li>
            <li>{{ t('serverMode.roomFeature3') }}</li>
          </ul>
        </div>
        <!-- 插件服模式 -->
        <div 
          class="mode-card" 
          :class="{ selected: selectedMode === 'plugin-server' }"
          @click="selectedMode = 'plugin-server'"
        >
          <div class="mode-icon">
            <Cpu class="w-8 h-8 mx-auto" />
          </div>
          <h3 class="mode-title">{{ t('serverMode.pluginMode') }}</h3>
          <p class="mode-desc">{{ t('serverMode.pluginModeDesc') }}</p>
          <ul class="mode-features">
            <li>{{ t('serverMode.pluginFeature1') }}</li>
            <li>{{ t('serverMode.pluginFeature2') }}</li>
            <li>{{ t('serverMode.pluginFeature3') }}</li>
          </ul>
        </div>
      </div>
      <div class="actions mt-6">
        <Button 
          variant="default" 
          size="lg" 
          class="w-full"
          :loading="loading"
          :disabled="!selectedMode"
          @click="handleConfirm"
        >
          {{ t('serverMode.confirm') }}
        </Button>
      </div>
    </div>
    
    <template #footer>
      <div class="hidden"></div>
    </template>
  </Dialog>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Home, Cpu } from 'lucide-vue-next'
import { useServerMode } from '@/shared/composables/useServerMode'

import Dialog from '@/components/ui/dialog/Dialog.vue'
import Button from '@/components/ui/button/Button.vue'

const props = defineProps<{
  modelValue: boolean
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
  (e: 'confirm', mode: 'rooms' | 'plugin-server'): void
}>()

const { t } = useI18n()
const { switchMode, loading } = useServerMode()
const visible = ref(props.modelValue)
const selectedMode = ref<'rooms' | 'plugin-server'>('rooms')

watch(() => props.modelValue, (newVal) => {
  visible.value = newVal
})

watch(visible, (newVal) => {
  emit('update:modelValue', newVal)
})

const handleConfirm = async () => {
  if (!selectedMode.value) return
  const success = await switchMode(selectedMode.value)
  if (success) {
    emit('confirm', selectedMode.value)
    emit('update:modelValue', false)
  }
}
</script>

<style scoped>
.mode-selector {
  padding: 10px 0;
}
.description {
  text-align: center;
  @apply text-muted-foreground;
  margin-bottom: 24px;
  font-size: 14px;
}
.mode-options {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 20px;
  margin-bottom: 24px;
}
.mode-card {
  @apply border-2 border-border bg-card;
  border-radius: 8px;
  padding: 24px;
  cursor: pointer;
  transition: all 0.3s;
  text-align: center;
}
.mode-card:hover {
  @apply border-primary;
  box-shadow: 0 2px 8px rgba(24, 144, 255, 0.2);
}
.mode-card.selected {
  @apply border-primary bg-primary/5 dark:bg-primary/10;
}
.mode-icon {
  @apply text-primary;
  margin-bottom: 16px;
}
.mode-title {
  font-size: 18px;
  font-weight: 600;
  margin-bottom: 8px;
  @apply text-foreground;
}
.mode-desc {
  @apply text-muted-foreground;
  font-size: 13px;
  margin-bottom: 16px;
}
.mode-features {
  list-style: none;
  padding: 0;
  margin: 0;
}
.mode-features li {
  @apply text-muted-foreground;
  font-size: 13px;
  padding: 4px 0;
  text-align: left;
}
.mode-features li:before {
  content: "• ";
  @apply text-primary;
  font-weight: bold;
  margin-right: 8px;
}
@media (max-width: 640px) {
  .mode-options {
    grid-template-columns: 1fr;
  }
}
</style>
