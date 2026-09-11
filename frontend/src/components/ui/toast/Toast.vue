<template>
  <div 
    class="pointer-events-auto flex items-start gap-3 w-full max-w-sm rounded-xl border border-border bg-background/80 backdrop-blur-md p-4 shadow-lg transition-all dark:bg-zinc-900/90 dark:border-zinc-800"
  >
    <div class="mt-0.5 flex-shrink-0">
      <CheckCircle2 v-if="type === 'success'" class="h-5 w-5 text-green-500" />
      <XCircle v-else-if="type === 'error'" class="h-5 w-5 text-red-500" />
      <AlertTriangle v-else-if="type === 'warning'" class="h-5 w-5 text-amber-500" />
      <Info v-else class="h-5 w-5 text-blue-500" />
    </div>
    
    <div class="flex-1 w-0">
      <p class="text-sm font-medium text-foreground">
        {{ message }}
      </p>
      <p v-if="description" class="mt-1 text-sm text-muted-foreground">
        {{ description }}
      </p>
    </div>
    
    <button 
      @click="$emit('close')" 
      class="flex-shrink-0 rounded-md p-1 text-muted-foreground hover:bg-muted hover:text-foreground transition-colors"
    >
      <X class="h-4 w-4" />
    </button>
  </div>
</template>

<script setup lang="ts">
import { defineProps, defineEmits } from 'vue'
import { CheckCircle2, XCircle, Info, AlertTriangle, X } from 'lucide-vue-next'

import type { ToastType } from './index'

defineProps<{
  type: ToastType
  message: string
  description?: string
}>()

defineEmits(['close'])
</script>