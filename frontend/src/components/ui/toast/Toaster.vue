<template>
  <div class="fixed top-4 left-1/2 -translate-x-1/2 z-[10001] flex max-h-screen w-full flex-col-reverse p-4 sm:top-auto sm:bottom-4 sm:right-4 sm:left-auto sm:translate-x-0 sm:flex-col md:max-w-[420px] pointer-events-none gap-2">
    <!-- z-[10001] keeps toasts above every Dialog layer (page dialogs z-[9999], the
         confirm dialog z-[10000]) and their blurred overlays. -->
    <TransitionGroup 
      name="toast" 
      tag="div" 
      class="flex flex-col gap-2 w-full items-center sm:items-end"
    >
      <Toast
        v-for="t in toasts"
        :key="t.id"
        :type="t.type"
        :message="t.message"
        :description="t.description"
        @close="removeToast(t.id)"
      />
    </TransitionGroup>
  </div>
</template>

<script setup lang="ts">
import { toasts, removeToast } from './index'
import Toast from './Toast.vue'
</script>

<style>
/* 
  Animations for Toast 
  Desktop: Slide in from right. 
  Mobile: Slide down from top.
*/
.toast-enter-active,
.toast-leave-active {
  transition: all 0.3s cubic-bezier(0.2, 0.8, 0.2, 1);
}

.toast-enter-from {
  opacity: 0;
  transform: translateY(-20px);
}

.toast-leave-to {
  opacity: 0;
  transform: scale(0.95);
}

@media (min-width: 640px) {
  .toast-enter-from {
    transform: translateX(100%);
  }
  .toast-leave-to {
    transform: translateX(100%);
  }
}
</style>