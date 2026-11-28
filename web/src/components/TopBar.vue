<script setup lang="ts">
import { computed } from 'vue'
import { Plus } from 'lucide-vue-next'
import { shared } from '../state'
import { limitText, memory } from '../format'
import type { Limit } from '../types'

const meters = computed(() => {
  const q = shared.offer?.quota
  if (!q) return []
  return [
    { label: 'CPU', limit: q.cpu, text: limitText(q.cpu, (n) => String(n)) },
    { label: 'Memory', limit: q.memoryMB, text: limitText(q.memoryMB, memory) },
  ]
})

function fill(l: Limit): number {
  if (l.unlimited || l.max <= 0) return 0
  return Math.min(100, Math.round((l.used / l.max) * 100))
}
</script>

<template>
  <header class="bar">
    <div class="inner">
      <RouterLink to="/" class="mark">Lodger</RouterLink>
      <p v-if="shared.engine" class="engine">
        <span class="visually-hidden">Connected to </span>{{ shared.engine }}
      </p>
      <dl v-if="meters.length" class="quota" aria-label="Quota">
        <div v-for="m in meters" :key="m.label" class="meter">
          <dt>{{ m.label }}</dt>
          <dd>
            {{ m.text }}
            <span v-if="!m.limit.unlimited" class="track" aria-hidden="true">
              <span class="fill" :class="{ high: fill(m.limit) >= 85 }" :style="{ width: fill(m.limit) + '%' }" />
            </span>
          </dd>
        </div>
      </dl>
      <RouterLink to="/new" class="button new">
        <Plus :size="20" aria-hidden="true" />New machine
      </RouterLink>
    </div>
  </header>
</template>

<style scoped>
.bar { background: var(--ink); color: #fff; }
.inner {
  max-width: 1344px;
  margin: 0 auto;
  padding: 0 var(--gutter);
  min-height: 72px;
  display: flex;
  align-items: center;
  gap: 16px 32px;
  flex-wrap: wrap;
}
.mark {
  font-size: 28px;
  font-weight: 800;
  font-stretch: 125%;
  letter-spacing: -0.01em;
  text-decoration: none;
}
.engine { color: #C3CFDB; font-size: 14px; }
.quota { display: flex; gap: 28px; margin: 0 0 0 auto; font-size: 14px; }
.meter dt { color: #C3CFDB; }
.meter dd { margin: 0; color: #fff; }
.track { display: block; width: 128px; height: 6px; background: var(--ink-soft); margin-top: 6px; }
.fill { display: block; height: 100%; background: #fff; }
.fill.high { background: #F4A483; }
.bar :focus-visible { outline-color: #fff; }
.new { margin-left: 4px; }
.engine + .new, .mark + .new { margin-left: auto; }

@media (max-width: 760px) {
  .inner { padding-top: 12px; padding-bottom: 12px; gap: 12px 20px; }
  .quota { order: 3; width: 100%; margin: 0; }
  .track { width: 100%; }
  .meter { flex: 1; }
  .new { margin-left: auto; }
}
</style>
