<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { HardDrive, Plus, Trash2 } from 'lucide-vue-next'
import { api, ApiError } from '../api'
import { memory } from '../format'
import { refreshOffer, shared } from '../state'
import type { Machine } from '../types'

const props = defineProps<{ machine: Machine }>()
const emit = defineEmits<{ changed: []; announce: [text: string] }>()

const sizeGB = ref<number | ''>(10)
const adding = ref(false)
const addError = ref('')
const confirming = ref('')
const removing = ref(false)
const removeError = ref('')

const canChange = computed(
  () => !props.machine.busy && (props.machine.status === 'running' || props.machine.status === 'stopped'),
)

const diskLeft = computed(() => {
  const q = shared.offer?.quota.diskMB
  if (!q || q.unlimited) return ''
  return `${memory(Math.max(0, q.max - q.used))} of disk space left in your quota.`
})

async function add() {
  addError.value = ''
  const n = Number(sizeGB.value)
  if (!Number.isInteger(n) || n < 1) {
    addError.value = 'Choose a whole number of GB, at least 1.'
    document.getElementById('disk-size')?.focus()
    return
  }
  adding.value = true
  try {
    await api.addDisk(props.machine.id, n)
    emit('announce', `Adding a ${n} GB disk to ${props.machine.name}.`)
    emit('changed')
    refreshOffer()
  } catch (e) {
    addError.value = e instanceof ApiError ? e.message : String(e)
  } finally {
    adding.value = false
  }
}

async function askRemove(id: string) {
  confirming.value = id
  removeError.value = ''
  await nextTick()
  document.getElementById(`confirm-remove-${id}`)?.focus()
}

async function keep(id: string) {
  confirming.value = ''
  await nextTick()
  document.getElementById(`remove-${id}`)?.focus()
}

async function remove(id: string, name: string) {
  removing.value = true
  removeError.value = ''
  try {
    await api.removeDisk(props.machine.id, id)
    confirming.value = ''
    emit('announce', `Removing ${name}.`)
    emit('changed')
    refreshOffer()
  } catch (e) {
    removeError.value = e instanceof ApiError ? e.message : String(e)
  } finally {
    removing.value = false
  }
}
</script>

<template>
  <section class="disks" aria-labelledby="disks-title">
    <div class="disks-head">
      <h2 id="disks-title" class="section-title">Disks</h2>
      <p v-if="machine.busy === 'Changing a disk'" class="busy" role="status">{{ machine.busy }}…</p>
    </div>
    <ul class="list">
      <li v-for="d in machine.disks" :key="d.id" class="disk">
        <HardDrive :size="20" class="icon" aria-hidden="true" />
        <div class="what">
          <p class="name">{{ d.name }}</p>
          <p class="small muted">
            {{ d.sizeMB ? memory(d.sizeMB) : 'Default size' }}<template v-if="d.device">, <span class="mono">{{ d.device }}</span></template>
          </p>
          <p v-if="d.note" class="small muted">{{ d.note }}</p>
        </div>
        <template v-if="d.removable && !shared.info?.readOnly">
          <div v-if="confirming === d.id" class="confirm" role="group" :aria-labelledby="`confirm-text-${d.id}`">
            <p :id="`confirm-text-${d.id}`" class="small"><strong>Remove {{ d.name }}?</strong> Everything on it is deleted.</p>
            <div class="confirm-actions">
              <button
                :id="`confirm-remove-${d.id}`"
                class="button danger solid small-button"
                type="button"
                :disabled="removing || !canChange"
                @click="remove(d.id, d.name)"
              >
                {{ removing ? 'Removing…' : `Remove ${d.name}` }}
              </button>
              <button class="button quiet small-button" type="button" @click="keep(d.id)">Keep it</button>
            </div>
          </div>
          <button
            v-else
            :id="`remove-${d.id}`"
            class="button danger small-button"
            type="button"
            :disabled="!canChange"
            @click="askRemove(d.id)"
          >
            <Trash2 :size="16" aria-hidden="true" />Remove
          </button>
        </template>
      </li>
    </ul>
    <p v-if="removeError" class="error" role="alert">{{ removeError }}</p>

    <form v-if="!shared.info?.readOnly" class="add" novalidate @submit.prevent="add">
      <label for="disk-size" class="add-label">Add an empty disk, in GB</label>
      <div class="add-row">
        <input
          id="disk-size"
          v-model.number="sizeGB"
          class="text mono"
          type="number"
          inputmode="numeric"
          min="1"
          step="1"
          :disabled="!canChange"
          :aria-invalid="addError ? 'true' : undefined"
          aria-describedby="disk-size-help"
          @input="addError = ''"
        />
        <button class="button quiet" type="submit" :disabled="!canChange || adding">
          <Plus :size="18" aria-hidden="true" />{{ adding ? 'Adding…' : 'Add disk' }}
        </button>
      </div>
      <p v-if="addError" id="disk-size-help" class="error">{{ addError }}</p>
      <p v-else-if="canChange" id="disk-size-help" class="small muted">
        The disk is empty. On Linux, format it before use, for example with <span class="mono">mkfs.ext4</span>.
        {{ diskLeft }}
      </p>
      <p v-else id="disk-size-help" class="small muted">Disks can be added or removed while the machine is running or stopped.</p>
    </form>
  </section>
</template>

<style scoped>
.disks { background: var(--label); padding: 28px 32px; display: grid; gap: 16px; margin-top: 16px; }
.disks-head { display: flex; flex-wrap: wrap; align-items: baseline; gap: 8px 20px; }
.busy { color: var(--route-ink); font-weight: 600; }
.list { list-style: none; margin: 0; padding: 0; display: grid; }
.disk {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 16px;
  padding: 14px 0;
  border-bottom: 1px solid var(--rule-soft);
}
.disk:first-child { border-top: 1px solid var(--rule-soft); }
.icon { color: var(--muted); flex: none; }
.what { flex: 1; min-width: 200px; }
.name { font-weight: 700; font-stretch: var(--tight); }
.small { font-size: 14px; }
.mono { overflow-wrap: anywhere; }
.small-button { min-height: 36px; padding: 0 14px; font-size: 15px; }
.confirm { display: grid; gap: 8px; }
.confirm-actions { display: flex; flex-wrap: wrap; gap: 8px; }
.error { color: var(--fail); font-weight: 600; font-size: 15px; }
.add { display: grid; gap: 8px; max-width: 560px; }
.add-label { font-weight: 700; font-stretch: var(--tight); }
.add-row { display: flex; gap: 12px; }
.text {
  width: 140px;
  min-height: 44px;
  padding: 0 14px;
  border: 2px solid var(--ink);
  border-radius: 0;
  background: var(--label);
  font-size: 17px;
}
.text:disabled { background: var(--hall); border-color: var(--rule); color: var(--muted); }
.text[aria-invalid='true'] { border-color: var(--fail); }

@media (max-width: 560px) {
  .disks { padding: 20px 16px; }
  .add-row { flex-wrap: wrap; }
}
</style>
