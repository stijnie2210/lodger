<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, ApiError } from '../api'
import { memory } from '../format'
import { refreshOffer, shared } from '../state'
import type { Machine } from '../types'

const props = defineProps<{ machine: Machine }>()
const emit = defineEmits<{ changed: []; announce: [text: string] }>()

const name = ref('')
const saving = ref(false)
const error = ref('')

const stopped = computed(() => props.machine.status === 'stopped')
const canSave = computed(() => stopped.value && !props.machine.busy)
const rootMB = computed(() => props.machine.disks?.find((d) => d.root)?.sizeMB ?? 0)
const savedHere = computed(() => (shared.offer?.images ?? []).filter((i) => i.savedFrom === props.machine.name))

const cost = computed(() => {
  if (!rootMB.value) return ''
  const q = shared.offer?.quota.diskMB
  const left = q && !q.unlimited ? ` ${memory(Math.max(0, q.max - q.used))} is left.` : ''
  return `It counts ${memory(rootMB.value)} toward your disk space.${left}`
})

watch(
  () => props.machine.busy,
  (now, before) => {
    if (before === 'Saving an image' && now !== before) refreshOffer()
  },
)

async function save() {
  error.value = ''
  saving.value = true
  try {
    await api.saveImage(props.machine.id, name.value.trim())
    emit('announce', `Saving ${props.machine.name} as an image.`)
    name.value = ''
    emit('changed')
    refreshOffer()
  } catch (e) {
    error.value = e instanceof ApiError ? e.message : String(e)
    if (e instanceof ApiError && e.field === 'name') document.getElementById('image-name')?.focus()
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <section class="save-image" aria-labelledby="save-image-title">
    <div class="head">
      <h2 id="save-image-title" class="section-title">Save as image</h2>
      <p v-if="machine.busy === 'Saving an image'" class="busy" role="status">Saving…</p>
    </div>
    <p class="small muted">
      A copy of the root disk becomes an image you can pick under New machine, to make more machines like this one.
      {{ cost }}
    </p>
    <ul v-if="savedHere.length" class="saved">
      <li v-for="img in savedHere" :key="img.id">
        <span class="name">{{ img.name }}</span>
        <span class="small muted">{{ img.usable ? 'Ready' : img.problem }}</span>
      </li>
    </ul>
    <form v-if="stopped" class="add" novalidate @submit.prevent="save">
      <label for="image-name" class="add-label">Name, optional</label>
      <div class="add-row">
        <input
          id="image-name"
          v-model="name"
          class="text mono"
          type="text"
          maxlength="63"
          autocomplete="off"
          spellcheck="false"
          :disabled="!canSave"
          :aria-invalid="error ? 'true' : undefined"
          aria-describedby="image-name-help"
          @input="error = ''"
        />
        <button class="button quiet" type="submit" :disabled="!canSave || saving">
          {{ saving ? 'Saving…' : 'Save as image' }}
        </button>
      </div>
      <p v-if="error" id="image-name-help" class="error">{{ error }}</p>
      <p v-else id="image-name-help" class="small muted">
        Lowercase letters, digits and dashes. Left empty, it's named after the machine and the time.
      </p>
    </form>
    <p v-else class="small">Stop the machine first, so its disk is copied in a consistent state.</p>
  </section>
</template>

<style scoped>
.save-image { background: var(--label); padding: 28px 32px; display: grid; gap: 14px; margin-top: 16px; }
.head { display: flex; flex-wrap: wrap; align-items: baseline; gap: 8px 20px; }
.busy { color: var(--route-ink); font-weight: 600; }
.small { font-size: 14px; }
.saved { list-style: none; margin: 0; padding: 0; display: grid; }
.saved li {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: 4px 12px;
  padding: 10px 0;
  border-bottom: 1px solid var(--rule-soft);
}
.saved li:first-child { border-top: 1px solid var(--rule-soft); }
.name { font-weight: 700; font-stretch: var(--tight); overflow-wrap: anywhere; }
.add { display: grid; gap: 8px; }
.add-label { font-weight: 700; font-stretch: var(--tight); }
.add-row { display: flex; flex-wrap: wrap; gap: 12px; }
.text {
  flex: 1;
  min-width: 160px;
  min-height: 44px;
  padding: 0 14px;
  border: 2px solid var(--ink);
  border-radius: 0;
  background: var(--label);
  font-size: 17px;
}
.text:disabled { background: var(--hall); border-color: var(--rule); color: var(--muted); }
.text[aria-invalid='true'] { border-color: var(--fail); }
.error { color: var(--fail); font-weight: 600; font-size: 15px; }

@media (max-width: 560px) {
  .save-image { padding: 20px 16px; }
}
</style>
