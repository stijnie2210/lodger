<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { History, Plus, RotateCcw, Trash2 } from 'lucide-vue-next'
import { api, ApiError } from '../api'
import { memory, stampTime } from '../format'
import { refreshOffer, shared } from '../state'
import type { Machine, RestorePoint } from '../types'

const props = defineProps<{ machine: Machine }>()
const emit = defineEmits<{ changed: []; announce: [text: string] }>()

const name = ref('')
const saving = ref(false)
const saveError = ref('')
const confirming = ref<{ id: string; kind: 'restore' | 'delete' } | null>(null)
const working = ref(false)
const actionError = ref('')

const points = computed(() => props.machine.restorePoints ?? [])
const readOnly = computed(() => !!shared.info?.readOnly)
const idle = computed(() => !props.machine.busy)
const ownTask = computed(() =>
  ['Saving a restore point', 'Restoring', 'Deleting a restore point'].includes(props.machine.busy ?? ''),
)
const canSave = computed(
  () => idle.value && (props.machine.status === 'running' || props.machine.status === 'stopped'),
)
const canRestore = computed(() => idle.value && props.machine.status === 'stopped')

const cost = computed(() => {
  const mb = props.machine.restorePointMB
  if (!mb) return ''
  const q = shared.offer?.quota.diskMB
  const left = q && !q.unlimited ? ` ${memory(Math.max(0, q.max - q.used))} is left.` : ''
  return `Each one counts ${memory(mb)} toward your disk space.${left}`
})

async function save() {
  saveError.value = ''
  saving.value = true
  try {
    await api.saveRestorePoint(props.machine.id, name.value.trim())
    emit('announce', `Saving a restore point of ${props.machine.name}.`)
    name.value = ''
    emit('changed')
    refreshOffer()
  } catch (e) {
    saveError.value = e instanceof ApiError ? e.message : String(e)
    if (e instanceof ApiError && e.field === 'name') document.getElementById('point-name')?.focus()
  } finally {
    saving.value = false
  }
}

async function ask(p: RestorePoint, kind: 'restore' | 'delete') {
  confirming.value = { id: p.id, kind }
  actionError.value = ''
  await nextTick()
  document.getElementById(`confirm-${kind}-${p.id}`)?.focus()
}

async function keep() {
  const c = confirming.value
  confirming.value = null
  await nextTick()
  if (c) document.getElementById(`${c.kind}-${c.id}`)?.focus()
}

async function act(p: RestorePoint, kind: 'restore' | 'delete') {
  working.value = true
  actionError.value = ''
  try {
    if (kind === 'restore') {
      await api.restore(props.machine.id, p.id)
      emit('announce', `Restoring ${props.machine.name} to ${p.name}.`)
    } else {
      await api.deleteRestorePoint(props.machine.id, p.id)
      emit('announce', `Deleting restore point ${p.name}.`)
      refreshOffer()
    }
    confirming.value = null
    emit('changed')
  } catch (e) {
    actionError.value = e instanceof ApiError ? e.message : String(e)
  } finally {
    working.value = false
  }
}

function isConfirming(p: RestorePoint, kind: 'restore' | 'delete') {
  return confirming.value?.id === p.id && confirming.value.kind === kind
}
</script>

<template>
  <section class="points" aria-labelledby="points-title">
    <div class="points-head">
      <h2 id="points-title" class="section-title">Restore points</h2>
      <p v-if="ownTask" class="busy" role="status">{{ machine.busy }}…</p>
    </div>
    <p class="small muted intro">
      <template v-if="machine.restorePointsAllDisks">
        A restore point saves all of this machine's disks as they are at that moment, so you can go back to it later.
      </template>
      <template v-else>
        A restore point saves the root disk as it is at that moment, so you can go back to it later. Extra disks aren't
        included.
      </template>
      {{ cost }}
    </p>

    <ul v-if="points.length" class="list">
      <li v-for="p in points" :key="p.id" class="point">
        <History :size="20" class="icon" aria-hidden="true" />
        <div class="what">
          <p class="name">{{ p.name }}</p>
          <p class="small muted"><time class="mono" :datetime="p.created">{{ stampTime(p.created) }}</time></p>
        </div>

        <div v-if="isConfirming(p, 'restore')" class="confirm" role="group" :aria-labelledby="`restore-text-${p.id}`">
          <p :id="`restore-text-${p.id}`" class="small">
            <strong>Restore {{ machine.name }} to {{ p.name }}?</strong> Everything written to
            {{ machine.restorePointsAllDisks ? 'its disks' : 'the root disk' }} after {{ stampTime(p.created) }} is lost.
          </p>
          <div class="confirm-actions">
            <button
              :id="`confirm-restore-${p.id}`"
              class="button danger solid small-button"
              type="button"
              :disabled="working || !canRestore"
              @click="act(p, 'restore')"
            >
              {{ working ? 'Restoring…' : `Restore ${p.name}` }}
            </button>
            <button class="button quiet small-button" type="button" @click="keep">Don't restore</button>
          </div>
        </div>
        <div v-else-if="isConfirming(p, 'delete')" class="confirm" role="group" :aria-labelledby="`delete-text-${p.id}`">
          <p :id="`delete-text-${p.id}`" class="small">
            <strong>Delete {{ p.name }}?</strong> The machine stays as it is; you just can't go back to this point.
          </p>
          <div class="confirm-actions">
            <button
              :id="`confirm-delete-${p.id}`"
              class="button danger solid small-button"
              type="button"
              :disabled="working || !canSave"
              @click="act(p, 'delete')"
            >
              {{ working ? 'Deleting…' : `Delete ${p.name}` }}
            </button>
            <button class="button quiet small-button" type="button" @click="keep">Keep it</button>
          </div>
        </div>
        <div v-else-if="!readOnly" class="actions">
          <button
            :id="`restore-${p.id}`"
            class="button quiet small-button"
            type="button"
            :disabled="!canRestore"
            :aria-describedby="machine.status !== 'stopped' ? 'restore-needs-stop' : undefined"
            @click="ask(p, 'restore')"
          >
            <RotateCcw :size="16" aria-hidden="true" />Restore
          </button>
          <button
            :id="`delete-${p.id}`"
            class="button danger small-button"
            type="button"
            :disabled="!canSave"
            :aria-label="`Delete ${p.name}`"
            @click="ask(p, 'delete')"
          >
            <Trash2 :size="16" aria-hidden="true" />Delete
          </button>
        </div>
      </li>
    </ul>
    <p v-else-if="!machine.restorePointsOff" class="muted empty">No restore points yet.</p>
    <p v-if="machine.restorePointsOff" class="off">{{ machine.restorePointsOff }}</p>
    <p v-if="actionError" class="error" role="alert">{{ actionError }}</p>
    <p v-if="points.length && !readOnly && machine.status !== 'stopped'" id="restore-needs-stop" class="small muted">
      To restore, stop the machine first.
    </p>

    <form v-if="!readOnly && !machine.restorePointsOff" class="add" novalidate @submit.prevent="save">
      <label for="point-name" class="add-label">Save a restore point</label>
      <div class="add-row">
        <input
          id="point-name"
          v-model="name"
          class="text mono"
          type="text"
          maxlength="40"
          autocomplete="off"
          spellcheck="false"
          :disabled="!canSave"
          :aria-invalid="saveError ? 'true' : undefined"
          aria-describedby="point-name-help"
          @input="saveError = ''"
        />
        <button class="button quiet" type="submit" :disabled="!canSave || saving">
          <Plus :size="18" aria-hidden="true" />{{ saving ? 'Saving…' : 'Save restore point' }}
        </button>
      </div>
      <p v-if="saveError" id="point-name-help" class="error">{{ saveError }}</p>
      <p v-else-if="canSave" id="point-name-help" class="small muted">
        Optional name: letters, digits, dots, dashes or underscores. Left empty, it's named after the date and time.
      </p>
      <p v-else id="point-name-help" class="small muted">Restore points can be saved while the machine is running or stopped.</p>
    </form>
  </section>
</template>

<style scoped>
.points { background: var(--label); padding: 28px 32px; display: grid; gap: 16px; margin-top: 16px; }
.points-head { display: flex; flex-wrap: wrap; align-items: baseline; gap: 8px 20px; }
.busy { color: var(--route-ink); font-weight: 600; }
.intro { max-width: 68ch; }
.list { list-style: none; margin: 0; padding: 0; display: grid; }
.point {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 16px;
  padding: 14px 0;
  border-bottom: 1px solid var(--rule-soft);
}
.point:first-child { border-top: 1px solid var(--rule-soft); }
.icon { color: var(--muted); flex: none; }
.what { flex: 1; min-width: 160px; }
.name { font-weight: 700; font-stretch: var(--tight); overflow-wrap: anywhere; }
.small { font-size: 14px; }
.empty { padding: 14px 0; border-top: 1px solid var(--rule-soft); border-bottom: 1px solid var(--rule-soft); }
.off { padding: 14px 0; border-top: 1px solid var(--rule-soft); border-bottom: 1px solid var(--rule-soft); font-weight: 600; }
.actions { display: flex; flex-wrap: wrap; gap: 8px; }
.small-button { min-height: 36px; padding: 0 14px; font-size: 15px; }
.confirm { display: grid; gap: 8px; flex-basis: 100%; }
.confirm-actions { display: flex; flex-wrap: wrap; gap: 8px; }
.error { color: var(--fail); font-weight: 600; font-size: 15px; }
.add { display: grid; gap: 8px; max-width: 560px; }
.add-label { font-weight: 700; font-stretch: var(--tight); }
.add-row { display: flex; gap: 12px; }
.text {
  flex: 1;
  min-width: 0;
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
  .points { padding: 20px 16px; }
  .add-row { flex-wrap: wrap; }
  .text { flex-basis: 100%; }
}
</style>
