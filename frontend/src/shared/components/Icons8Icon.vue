<template>
  <img 
    :src="iconUrl" 
    :alt="alt" 
    :style="{ width: size + 'px', height: size + 'px', display: 'inline-block', verticalAlign: 'middle' }"
    class="icons8-icon"
  />
</template>
<script setup lang="ts">
import { computed } from 'vue'
interface Props {
  iconId: string
  size?: number
  alt?: string
}
const props = withDefaults(defineProps<Props>(), {
  size: 20,
  alt: 'icon'
})
const iconUrl = computed(() => {
  return `https://img.icons8.com/?id=${props.iconId}&format=png&size=${props.size}`
})
</script>
<style scoped>
.icons8-icon {
  margin-right: 4px;
}
</style>