<template>
  <Dialog
    :model-value="confirmState.open"
    :title="confirmState.title || t('common.confirm')"
    class="max-w-md"
    layer="confirm"
    @update:model-value="onModelChange"
  >
    <div class="flex items-start gap-3">
      <div
        class="mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border"
        :class="confirmState.variant === 'destructive'
          ? 'border-destructive/30 bg-destructive/10 text-destructive'
          : 'border-primary/40 bg-primary/15 text-foreground'"
      >
        <AlertTriangle v-if="confirmState.variant === 'destructive'" class="h-4 w-4" />
        <HelpCircle v-else class="h-4 w-4" />
      </div>
      <p class="whitespace-pre-line text-sm leading-relaxed text-foreground/90">
        {{ confirmState.description }}
      </p>
    </div>

    <template #footer>
      <Button variant="outline" size="sm" @click="resolveConfirm(false)">
        {{ confirmState.cancelText || t('common.cancel') }}
      </Button>
      <Button
        :variant="confirmState.variant === 'destructive' ? 'destructive' : 'default'"
        size="sm"
        @click="resolveConfirm(true)"
      >
        {{ confirmState.confirmText || t('common.confirm') }}
      </Button>
    </template>
  </Dialog>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { AlertTriangle, HelpCircle } from 'lucide-vue-next'
import Dialog from '@/components/ui/dialog/Dialog.vue'
import Button from '@/components/ui/button/Button.vue'
import { confirmState, resolveConfirm } from './index'

const { t } = useI18n()

const onModelChange = (val: boolean) => {
  if (!val) {
    resolveConfirm(false)
  }
}
</script>
