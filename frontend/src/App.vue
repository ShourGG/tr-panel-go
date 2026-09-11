<template>
  <router-view />
  <Toaster />
</template>

<script setup lang="ts">
import { useTheme } from '@/shared/composables/useTheme'
import Toaster from '@/components/ui/toast/Toaster.vue'

// Initialize theme on app load
const { theme } = useTheme()
</script>

<style>
</style>