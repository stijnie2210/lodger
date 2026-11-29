<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { X } from 'lucide-vue-next'
import { stampTime } from '../format'
import type { Progress, Status } from '../types'

const props = withDefaults(
  defineProps<{ progress: Progress; status: Status; full?: boolean; label?: string; notes?: string[] }>(),
  { full: false, label: 'Progress', notes: () => [] },
)

const active = computed(() => props.status === 'queued' || props.status === 'starting')

type StopState = 'done' | 'now' | 'failed' | 'ahead' | 'off'

const off = computed(() => props.status === 'stopped' || props.status === 'stopping')

function state(i: number): StopState {
  const p = props.progress
  if (off.value && i === p.stages.length - 1) return 'off'
  if (i < p.current) return 'done'
  if (i > p.current) return 'ahead'
  if (p.failed) return 'failed'
  return active.value ? 'now' : 'done'
}

const describe: Record<StopState, string> = { done: 'done', now: 'in progress', failed: 'failed', ahead: 'not yet', off: 'now' }

function stopLabel(i: number, text: string): string {
  if (state(i) !== 'off') return text
  return props.status === 'stopping' ? 'Stopping' : 'Stopped'
}

function legBroken(i: number): boolean {
  return state(i + 1) === 'off'
}

const fresh = ref(new Set<number>())
let timer: number | undefined

watch(
  () => props.progress.stages.map((_, i) => state(i)),
  (now, before) => {
    if (!before) return
    const reached = new Set<number>()
    now.forEach((s, i) => {
      if ((s === 'done' || s === 'now' || s === 'failed') && before[i] === 'ahead') reached.add(i)
      if (s === 'done' && before[i] === 'now') reached.add(i)
    })
    if (!reached.size) return
    fresh.value = reached
    window.clearTimeout(timer)
    timer = window.setTimeout(() => (fresh.value = new Set()), 900)
  },
)

onBeforeUnmount(() => window.clearTimeout(timer))
</script>

<template>
  <ol class="route" :class="{ full }" :aria-label="label">
    <li
      v-for="(s, i) in progress.stages"
      :key="s.label"
      :class="[state(i), { fresh: fresh.has(i), 'leg-off': legBroken(i) }]"
      :aria-current="state(i) === 'now' ? 'step' : undefined"
    >
      <span class="stop" aria-hidden="true">
        <X v-if="state(i) === 'failed'" :size="full ? 14 : 10" :stroke-width="3" />
      </span>
      <span :class="full ? 'text' : 'visually-hidden'">
        <span class="label">{{ stopLabel(i, s.label) }}</span>
        <span class="visually-hidden">, {{ describe[state(i)] }}</span>
        <time v-if="s.at && full" class="mono" :datetime="s.at">{{ stampTime(s.at) }}</time>
        <span v-if="full && notes[i]" class="note">{{ notes[i] }}</span>
      </span>
    </li>
  </ol>
</template>

<style scoped>
.route {
  --stop: 16px;
  --line: 3px;
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  grid-template-columns: repeat(3, 1fr) var(--stop);
  align-items: start;
}
.full { --stop: 24px; --line: 4px; grid-template-columns: repeat(3, 1fr) minmax(var(--stop), 0.6fr); }

li { position: relative; min-width: 0; }

li:not(:last-child)::after {
  content: '';
  position: absolute;
  left: var(--stop);
  right: 0;
  top: calc(var(--stop) / 2 - var(--line) / 2);
  height: var(--line);
  background: var(--ink);
}
li.now::after, li.failed::after, li.ahead::after, li.leg-off::after {
  background: repeating-linear-gradient(90deg, var(--ahead) 0 6px, transparent 6px 12px);
}

.stop {
  position: relative;
  z-index: 1;
  display: grid;
  place-items: center;
  width: var(--stop);
  height: var(--stop);
  border-radius: 50%;
  border: 2px solid var(--ink);
  background: var(--label);
  color: #fff;
}
.done .stop { background: var(--ink); }
.now .stop { border: 3px solid var(--route); box-shadow: 0 0 0 5px var(--halo); }
.failed .stop { background: var(--fail); border-color: var(--fail); }
.ahead .stop { border-color: var(--ahead); }
.off .stop { border-color: var(--ink); }

.text { display: flex; flex-direction: column; margin-top: 10px; padding-right: 12px; }
.label { font-weight: 600; font-stretch: var(--tight); line-height: 1.25; }
.ahead .label { color: var(--muted); font-weight: 500; }
.off time { display: none; }
.failed .label { color: var(--fail); }
.now .label { color: var(--route-ink); }
time { font-size: 14px; color: var(--muted); margin-top: 2px; }
.note { font-size: 14px; color: var(--muted); margin-top: 4px; max-width: 24ch; line-height: 1.4; }

.fresh .stop { animation: stamp 520ms cubic-bezier(0.16, 1, 0.3, 1); }
.fresh time { animation: ink 700ms cubic-bezier(0.16, 1, 0.3, 1); }

@keyframes stamp {
  0% { transform: scale(1.6); box-shadow: 0 0 0 10px var(--halo); }
  100% { transform: scale(1); }
}
@keyframes ink {
  0% { opacity: 0; transform: translateY(-4px); }
  100% { opacity: 1; transform: none; }
}

@media (max-width: 560px) {
  .full { grid-template-columns: 1fr; gap: 0; }
  .full li { display: grid; grid-template-columns: var(--stop) 1fr; column-gap: 14px; min-height: 64px; }
  .full li:not(:last-child)::after {
    left: calc(var(--stop) / 2 - var(--line) / 2);
    right: auto;
    top: var(--stop);
    bottom: 0;
    width: var(--line);
    height: auto;
  }
  .full li.now::after, .full li.failed::after, .full li.ahead::after, .full li.leg-off::after {
    background: repeating-linear-gradient(180deg, var(--ahead) 0 6px, transparent 6px 12px);
  }
  .full .text { margin-top: 0; }
}
</style>
