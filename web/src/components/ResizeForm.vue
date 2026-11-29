<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { api, ApiError } from '../api'
import { size as sizeText } from '../format'
import { refreshOffer, shared } from '../state'
import type { Machine } from '../types'

const props = defineProps<{ machine: Machine }>()
const emit = defineEmits<{ changed: []; announce: [text: string] }>()

const form = reactive({ cpu: props.machine.cpu, memoryGB: props.machine.memoryMB / 1024 })
const errors = reactive<Record<string, string>>({})
const general = ref('')
const sending = ref(false)

const image = computed(() => shared.offer?.images.find((i) => i.id === props.machine.imageId))
const isContainer = computed(() => image.value?.kind === 'container')
const running = computed(() => props.machine.status === 'running')
const canResize = computed(
  () => !props.machine.busy && (props.machine.status === 'running' || props.machine.status === 'stopped'),
)

watch(
  () => [props.machine.cpu, props.machine.memoryMB] as const,
  ([cpu, mem]) => {
    form.cpu = cpu
    form.memoryGB = mem / 1024
  },
)

const bounds = computed(() => {
  const l = image.value?.limits
  const q = shared.offer?.quota
  const cpuRoom = !q || q.cpu.unlimited ? Infinity : props.machine.cpu + q.cpu.max - q.cpu.used
  const memRoomMB = !q || q.memoryMB.unlimited ? Infinity : props.machine.memoryMB + q.memoryMB.max - q.memoryMB.used
  const cpuImageMax = l?.maxCPU ? l.maxCPU : Infinity
  const memImageMax = l?.maxMemoryMB ? l.maxMemoryMB : Infinity
  return {
    cpuMin: Math.max(1, l?.minCPU ?? 1),
    cpuMax: Math.min(cpuImageMax, cpuRoom),
    memMinGB: Math.max(512, l?.minMemoryMB ?? 512) / 1024,
    memMaxGB: Math.floor((Math.min(memImageMax, memRoomMB) / 1024) * 2) / 2,
    cpuByQuota: cpuRoom < cpuImageMax,
    memByQuota: memRoomMB < memImageMax,
  }
})

function rangeText(min: number, max: number, unit: string, quota: boolean): string {
  if (max === Infinity) return `At least ${min} ${unit}.`
  return `${min} to ${max} ${unit}${quota ? ', limited by your quota' : ''}.`
}

const newSize = computed(() => ({
  cpu: Number(form.cpu) || 0,
  memoryMB: Math.round((Number(form.memoryGB) || 0) * 2) * 512,
}))
const unchanged = computed(
  () => newSize.value.cpu === props.machine.cpu && newSize.value.memoryMB === props.machine.memoryMB,
)

const effect = computed(() => {
  if (!running.value) return 'The machine stays stopped; the new size applies when you start it.'
  if (isContainer.value) return 'The new size applies right away, without a restart.'
  return "Lodger stops the machine, changes its size and starts it again. It can't be reached for a minute or two."
})
const buttonLabel = computed(() => (running.value && !isContainer.value ? 'Restart with this size' : 'Change size'))

function check(): boolean {
  for (const k of Object.keys(errors)) delete errors[k]
  const b = bounds.value
  const cpu = Number(form.cpu)
  if (!Number.isInteger(cpu) || cpu < b.cpuMin || cpu > b.cpuMax) {
    errors.cpu = `Choose a whole number of CPU. ${rangeText(b.cpuMin, b.cpuMax, 'CPU', b.cpuByQuota)}`
  }
  const gbValue = Number(form.memoryGB)
  if (!gbValue || Math.round(gbValue * 2) !== gbValue * 2 || gbValue < b.memMinGB || gbValue > b.memMaxGB) {
    errors.memory = `Choose memory in steps of 0.5 GB. ${rangeText(b.memMinGB, b.memMaxGB, 'GB', b.memByQuota)}`
  }
  const first = ['cpu', 'memory'].find((f) => errors[f])
  if (first) document.getElementById(`resize-${first}`)?.focus()
  return !first
}

async function submit() {
  general.value = ''
  if (!check()) return
  sending.value = true
  try {
    await api.resize(props.machine.id, newSize.value.cpu, newSize.value.memoryMB)
    emit('announce', `Resizing ${props.machine.name} to ${sizeText(newSize.value.cpu, newSize.value.memoryMB)}.`)
    emit('changed')
    refreshOffer()
  } catch (e) {
    if (e instanceof ApiError && (e.field === 'cpu' || e.field === 'memory')) {
      errors[e.field] = e.message
      document.getElementById(`resize-${e.field}`)?.focus()
    } else {
      general.value = e instanceof ApiError ? e.message : String(e)
    }
  } finally {
    sending.value = false
  }
}
</script>

<template>
  <section class="resize" aria-labelledby="resize-title">
    <div class="resize-head">
      <h2 id="resize-title" class="section-title">Change size</h2>
      <p v-if="machine.busy === 'Resizing'" class="busy" role="status">Resizing…</p>
    </div>
    <form class="fields" novalidate @submit.prevent="submit">
      <div class="field">
        <label for="resize-cpu">CPU</label>
        <input
          id="resize-cpu"
          v-model.number="form.cpu"
          class="text mono"
          type="number"
          inputmode="numeric"
          step="1"
          :min="bounds.cpuMin"
          :max="bounds.cpuMax === Infinity ? undefined : bounds.cpuMax"
          :disabled="!canResize"
          :aria-invalid="errors.cpu ? 'true' : undefined"
          aria-describedby="resize-cpu-help"
          @input="delete errors.cpu"
        />
        <p id="resize-cpu-help" :class="errors.cpu ? 'error' : 'muted help'">
          {{ errors.cpu || rangeText(bounds.cpuMin, bounds.cpuMax, 'CPU', bounds.cpuByQuota) }}
        </p>
      </div>
      <div class="field">
        <label for="resize-memory">Memory, in GB</label>
        <input
          id="resize-memory"
          v-model.number="form.memoryGB"
          class="text mono"
          type="number"
          inputmode="decimal"
          step="0.5"
          :min="bounds.memMinGB"
          :max="bounds.memMaxGB === Infinity ? undefined : bounds.memMaxGB"
          :disabled="!canResize"
          :aria-invalid="errors.memory ? 'true' : undefined"
          aria-describedby="resize-memory-help"
          @input="delete errors.memory"
        />
        <p id="resize-memory-help" :class="errors.memory ? 'error' : 'muted help'">
          {{ errors.memory || `Steps of 0.5 GB. ${rangeText(bounds.memMinGB, bounds.memMaxGB, 'GB', bounds.memByQuota)}` }}
        </p>
      </div>
      <div class="submit">
        <button class="button quiet" type="submit" :disabled="!canResize || unchanged || sending">
          {{ sending ? 'Resizing…' : buttonLabel }}
        </button>
        <p v-if="general" class="error" role="alert">{{ general }}</p>
        <p v-else-if="canResize" class="small muted">{{ effect }}</p>
        <p v-else-if="!machine.busy" class="small muted">A machine can be resized while it's running or stopped.</p>
      </div>
    </form>
  </section>
</template>

<style scoped>
.resize { background: var(--label); padding: 28px 32px; display: grid; gap: 16px; margin-top: 16px; }
.resize-head { display: flex; flex-wrap: wrap; align-items: baseline; gap: 8px 20px; }
.busy { color: var(--route-ink); font-weight: 600; }
.fields { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; }
.field { display: grid; gap: 6px; align-content: start; }
.field label { font-weight: 700; font-stretch: var(--tight); }
.text {
  width: 100%;
  min-height: 44px;
  padding: 0 14px;
  border: 2px solid var(--ink);
  border-radius: 0;
  background: var(--label);
  font-size: 17px;
}
.text:disabled { background: var(--hall); border-color: var(--rule); color: var(--muted); }
.text[aria-invalid='true'] { border-color: var(--fail); }
.help { font-size: 14px; }
.error { color: var(--fail); font-weight: 600; font-size: 14px; }
.submit { grid-column: 1 / -1; display: grid; gap: 8px; justify-items: start; }
.small { font-size: 14px; }

@media (max-width: 560px) {
  .resize { padding: 20px 16px; }
}
</style>
