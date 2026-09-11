<template>
  <div :class="cn('rounded-lg border bg-card text-card-foreground shadow-sm transition-colors duration-150', $attrs.class ?? '')">
    <slot />
  </div>
</template>

<script setup lang="ts">
import { cn } from '@/utils/cn'
</script>
