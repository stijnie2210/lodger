<script setup lang="ts">
import { computed } from 'vue'
import { statusLine } from '../format'
import type { Machine } from '../types'

const props = defineProps<{ machine: Machine; now: number }>()
const tone = computed(() => {
  if (props.machine.busy) return 'busy'
  switch (props.machine.status) {
    case 'running':
      return 'ok'
    case 'failed':
    case 'unknown':
      return 'bad'
    case 'queued':
    case 'starting':
    case 'stopping':
    case 'deleting':
      return 'busy'
    default:
      return ''
  }
})
</script>

<template>
  <p class="status" :class="tone">{{ statusLine(machine, now) }}</p>
</template>

<style scoped>
.status { font-weight: 600; font-size: 15px; }
.ok { color: var(--arrived); }
.bad { color: var(--fail); }
.busy { color: var(--route-ink); }
</style>
