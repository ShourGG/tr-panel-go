<template>
  <div class="auth-page not-found-page">
    <main class="not-found-shell">
      <div class="not-found-code">404</div>
      <div class="not-found-divider" />
      <div>
        <p class="not-found-eyebrow">Terraria Panel</p>
        <h1>{{ t('notFound.title') }}</h1>
        <p class="not-found-description">{{ t('notFound.description') }}</p>
      </div>
      <Button variant="default" size="lg" class="not-found-action" @click="goHome">
        <Home class="mr-2 h-4 w-4" />
        {{ t('notFound.backHome') }}
      </Button>
    </main>
  </div>
</template>
<script setup lang="ts">
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Home } from 'lucide-vue-next'
import Button from '@/components/ui/button/Button.vue'

const { t } = useI18n()
const router = useRouter()
const goHome = () => {
  router.push('/')
}
</script>

<style scoped>
.not-found-page {
  display: grid;
  min-height: 100vh;
  place-items: center;
  padding: 24px;
}

.not-found-shell {
  display: grid;
  width: min(100%, 520px);
  grid-template-columns: auto 1px minmax(0, 1fr);
  align-items: center;
  gap: 24px;
  border: 1px solid hsl(var(--border));
  border-radius: var(--radius);
  background: hsl(var(--card) / 0.95);
  padding: 32px;
  box-shadow: 0 8px 28px hsl(var(--foreground) / 0.08);
}

.not-found-code {
  color: hsl(var(--primary));
  font-size: 4.5rem;
  font-weight: 800;
  letter-spacing: 0;
  line-height: 1;
}

.not-found-divider {
  align-self: stretch;
  background: hsl(var(--border));
}

.not-found-eyebrow {
  color: hsl(var(--muted-foreground));
  font-size: 0.6875rem;
  font-weight: 700;
  letter-spacing: 0.1em;
  text-transform: uppercase;
}

.not-found-shell h1 {
  margin-top: 6px;
  color: hsl(var(--foreground));
  font-size: 1.25rem;
  font-weight: 700;
}

.not-found-description {
  margin-top: 6px;
  color: hsl(var(--muted-foreground));
  font-size: 0.875rem;
}

.not-found-action {
  grid-column: 1 / -1;
  width: 100%;
}

@media (max-width: 560px) {
  .not-found-shell {
    grid-template-columns: 1fr;
    gap: 16px;
    padding: 24px;
    text-align: center;
  }

  .not-found-code {
    font-size: 3.5rem;
  }

  .not-found-divider {
    width: 100%;
    height: 1px;
  }
}
</style>
