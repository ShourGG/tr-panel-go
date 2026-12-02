<template>
  <router-view />
  <Toaster />
  <ConfirmDialog />
</template>

<script setup lang="ts">
import { useTheme } from '@/shared/composables/useTheme'
import Toaster from '@/components/ui/toast/Toaster.vue'
import ConfirmDialog from '@/components/ui/confirm/ConfirmDialog.vue'

// Initialize theme on app load
const { theme } = useTheme()
</script>

<style>
</style>