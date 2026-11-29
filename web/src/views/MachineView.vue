<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { AlertTriangle, ArrowLeft, Check, Copy, Play, Square, Trash2 } from 'lucide-vue-next'
import { api, ApiError } from '../api'
import { ago, memory, reachText, settled, size, stampTime, statusLine } from '../format'
import { refreshOffer, shared } from '../state'
import type { Machine } from '../types'
import RouteLine from '../components/RouteLine.vue'
import StatusLine from '../components/StatusLine.vue'
import DiskList from '../components/DiskList.vue'
import RestorePointList from '../components/RestorePointList.vue'
import ResizeForm from '../components/ResizeForm.vue'
import SaveImageForm from '../components/SaveImageForm.vue'
import { useNow } from '../useNow'
import { copyText } from '../clipboard'
import { usePoll } from '../usePoll'

const props = defineProps<{ id: string }>()
const router = useRouter()
const now = useNow(1000)

const machine = ref<Machine | null>(null)
const missing = ref(false)
const error = ref('')
const announcement = ref('')
const arrivedAt = ref<string | null>(null)
const justArrived = ref(false)
const deleting = ref(false)
const confirming = ref(false)
const deleteError = ref('')
const copied = ref(false)
const powering = ref(false)
const powerError = ref('')

const powerAction = computed(() => {
  const s = machine.value?.status
  if (s === 'running') return { kind: 'stop' as const, label: 'Stop machine', busy: 'Stopping…' }
  if (s === 'stopped') return { kind: 'start' as const, label: 'Start machine', busy: 'Starting…' }
  if (s === 'stopping') return { kind: 'stop' as const, label: 'Stopping…', busy: 'Stopping…', disabled: true }
  if (s === 'starting' && powering.value) return { kind: 'start' as const, label: 'Starting…', busy: 'Starting…', disabled: true }
  return null
})

async function power() {
  const m = machine.value
  const action = powerAction.value
  if (!m || !action || action.disabled) return
  powering.value = true
  powerError.value = ''
  try {
    await (action.kind === 'stop' ? api.stop(m.id) : api.start(m.id))
    announcement.value = action.kind === 'stop' ? `Stopping ${m.name}.` : `Starting ${m.name}.`
    poll.now()
  } catch (e) {
    powerError.value = e instanceof ApiError ? e.message : String(e)
  } finally {
    window.setTimeout(() => (powering.value = false), 3000)
  }
}

function gone() {
  if (deleting.value || machine.value?.status === 'deleting') {
    refreshOffer()
    router.replace({ name: 'machines' })
    return 60000
  }
  missing.value = true
  return 60000
}

const poll = usePoll(async () => {
  try {
    const m = await api.machine(props.id)
    if (m.status === 'deleted') return gone()
    machine.value = m
    error.value = ''
    return settled(m.status) && !m.busy ? 15000 : 1500
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) return gone()
    error.value = e instanceof ApiError ? e.message : String(e)
    return 10000
  }
})

watch(
  () => machine.value && `${machine.value.status}:${machine.value.progress.current}`,
  (next, prev) => {
    if (!prev || !next || !machine.value) return
    announcement.value = `${machine.value.name}: ${statusLine(machine.value)}`
    if (machine.value.status === 'running' && !prev.startsWith('running')) {
      announcement.value = `${machine.value.name} is running. You can connect now.`
    }
  },
)

watch(
  () => machine.value?.status,
  (next, prev) => {
    if (next !== 'running' || !prev || prev === 'running') return
    arrivedAt.value = new Date().toISOString()
    justArrived.value = true
    window.setTimeout(() => (justArrived.value = false), 1200)
  },
)

const arrival = computed(() => machine.value?.progress.stages[3]?.at ?? arrivedAt.value)

watch(
  () => machine.value?.name,
  (name) => {
    if (name) document.title = `${name} | Lodger`
  },
)

const access = computed(() => machine.value?.access)

const losses = computed(() => {
  const gone = (machine.value?.disks ?? []).filter((d) => !d.kept)
  const parts: string[] = []
  if (gone.length === 1) parts.push('its disk')
  if (gone.length > 1) {
    const total = gone.reduce((sum, d) => sum + (d.sizeMB || 0), 0)
    parts.push(total ? `its ${gone.length} disks (${memory(total)})` : `its ${gone.length} disks`)
  }
  const n = machine.value?.restorePoints?.length ?? 0
  if (n) parts.push(n === 1 ? 'its restore point' : `its ${n} restore points`)
  return parts
})

const lossSummary = computed(() => losses.value.join(' and '))

const lossIsPlural = computed(
  () => losses.value.length > 1 || (machine.value?.disks ?? []).filter((d) => !d.kept).length > 1,
)

const keptText = computed(() => {
  const kept = (machine.value?.disks ?? []).filter((d) => d.kept).map((d) => d.name)
  if (!kept.length) return ''
  if (kept.length === 1) return ` ${kept[0]} is kept.`
  return ` ${kept.slice(0, -1).join(', ')} and ${kept[kept.length - 1]} are kept.`
})

async function copy() {
  const cmd = access.value?.command
  if (!cmd) return
  if (!(await copyText(cmd))) {
    announcement.value = 'Copying failed. Select the command and copy it yourself.'
    return
  }
  announcement.value = 'SSH command copied.'
  copied.value = true
  window.setTimeout(() => (copied.value = false), 2000)
}

async function askDelete() {
  confirming.value = true
  await nextTick()
  document.getElementById('confirm-delete')?.focus()
}

async function cancelDelete() {
  confirming.value = false
  await nextTick()
  document.getElementById('start-delete')?.focus()
}

async function remove() {
  if (!machine.value) return
  deleting.value = true
  deleteError.value = ''
  try {
    await api.remove(machine.value.id)
    announcement.value = `Deleting ${machine.value.name}.`
    confirming.value = false
    poll.now()
  } catch (e) {
    deleting.value = false
    deleteError.value = e instanceof ApiError ? e.message : String(e)
  }
}
</script>

<template>
  <div class="page">
    <RouterLink to="/" class="back"><ArrowLeft :size="18" aria-hidden="true" />Machines</RouterLink>
    <p class="visually-hidden" aria-live="polite">{{ announcement }}</p>

    <section v-if="missing" class="gone">
      <h1 class="title">Machine not found</h1>
      <p class="muted">It may have been deleted, or it belongs to someone you can't see.</p>
      <RouterLink to="/" class="button quiet">Back to machines</RouterLink>
    </section>

    <div v-else-if="error && !machine" class="notice" role="alert">
      <AlertTriangle :size="20" aria-hidden="true" />
      <p><strong>Lodger can't load this machine.</strong> {{ error }}</p>
    </div>

    <p v-else-if="!machine" class="muted" role="status">Loading…</p>

    <template v-else>
      <div class="head">
        <h1 class="title name">{{ machine.name }}</h1>
        <StatusLine :machine="machine" :now="now" class="status" />
        <div v-if="powerAction && !shared.info?.readOnly" class="power">
          <button
            type="button"
            class="button"
            :class="{ quiet: powerAction.kind === 'stop' }"
            :disabled="powerAction.disabled || powering || !!machine.busy"
            @click="power"
          >
            <Square v-if="powerAction.kind === 'stop'" :size="16" aria-hidden="true" />
            <Play v-else :size="18" aria-hidden="true" />
            {{ powering ? powerAction.busy : powerAction.label }}
          </button>
        </div>
        <p v-if="powerError" class="error power-error" role="alert">{{ powerError }}</p>
      </div>

      <div v-if="machine.problem && machine.status !== 'failed'" class="notice caution stale">
        <AlertTriangle :size="20" aria-hidden="true" />
        <p>{{ machine.problem }}</p>
      </div>

      <div v-if="error" class="notice stale" role="alert">
        <AlertTriangle :size="20" aria-hidden="true" />
        <p><strong>This page may be out of date.</strong> {{ error }}</p>
      </div>

      <section class="route-card" aria-labelledby="route-title">
        <h2 id="route-title" class="visually-hidden">Progress</h2>
        <RouteLine :progress="machine.progress" :status="machine.status" full />
      </section>

      <div class="grid">
        <section class="connect" :class="{ waiting: !access?.ready }" aria-labelledby="connect-title">
          <div class="connect-head">
            <h2 id="connect-title" class="section-title">Connect</h2>
            <p v-if="machine.status === 'running' && !machine.problem" class="arrived" :class="{ fresh: justArrived }">
              <Check :size="18" :stroke-width="3" aria-hidden="true" />Arrived<time
                v-if="arrival"
                class="mono"
                :datetime="arrival"
              >{{ stampTime(arrival) }}</time>
            </p>
          </div>

          <template v-if="machine.status === 'failed'">
            <p class="failed-text">
              {{ machine.problem || `${statusLine(machine)}.` }} Lodger can't repair this: delete the machine and create
              it again, or ask your provider to look at it.
            </p>
          </template>

          <template v-if="access?.command && machine.status !== 'failed'">
            <div class="command" :class="{ dim: !access.ready }">
              <code id="ssh-command" class="mono">{{ access.command }}</code>
              <button
                class="button copy"
                :class="{ quiet: !access.ready }"
                type="button"
                :aria-label="copied ? 'Copied' : 'Copy SSH command'"
                @click="copy"
              >
                <Check v-if="copied" :size="18" aria-hidden="true" />
                <Copy v-else :size="18" aria-hidden="true" />
                <span aria-hidden="true">{{ copied ? 'Copied' : 'Copy' }}</span>
              </button>
            </div>
            <p class="hint">{{ access.hint }}</p>
          </template>
          <template v-else-if="machine.status !== 'failed'">
            <p class="hint">{{ access?.hint }}</p>
            <p v-if="machine.status === 'stopped' || machine.status === 'stopping'" class="hint muted">
              A stopped machine still counts toward your quota.
            </p>
          </template>
        </section>

        <div class="side">
          <section class="plate" aria-labelledby="plate-title">
            <h2 id="plate-title" class="visually-hidden">Details</h2>
            <dl>
              <div><dt>Image</dt><dd>{{ machine.image || 'Unknown' }}</dd></div>
              <div><dt>Size</dt><dd>{{ size(machine.cpu, machine.memoryMB) }}</dd></div>
              <div>
                <dt>Addresses</dt>
                <dd>
                  <template v-if="machine.addresses?.length">
                    <span v-for="a in machine.addresses" :key="a.ip" class="addr">
                      <span class="mono">{{ a.ip }}</span>
                      <span class="muted small">{{ reachText(a.reach) }}, on {{ a.network }}</span>
                    </span>
                  </template>
                  <span v-else class="muted">None yet</span>
                </dd>
              </div>
              <div><dt>Log in as</dt><dd class="mono">{{ machine.user || 'root' }}</dd></div>
              <div v-if="shared.info?.owners !== false"><dt>Owner</dt><dd>{{ machine.mine ? 'You' : machine.owner || 'Someone else' }}</dd></div>
              <div>
                <dt>Created</dt>
                <dd><time :datetime="machine.created" :title="stampTime(machine.created)">{{ ago(machine.created, now) }}</time></dd>
              </div>
              <div>
                <dt>Reported by {{ shared.engine || 'the cloud' }}</dt>
                <dd class="mono small">{{ machine.engineInfo || 'Nothing' }}</dd>
              </div>
            </dl>
          </section>
          <ResizeForm
            v-if="!shared.info?.readOnly"
            :machine="machine"
            @changed="poll.now()"
            @announce="(t: string) => (announcement = t)"
          />
          <SaveImageForm
            v-if="!shared.info?.readOnly"
            :machine="machine"
            @changed="poll.now()"
            @announce="(t: string) => (announcement = t)"
          />
        </div>

        <div class="disks-slot">
          <DiskList :machine="machine" @changed="poll.now()" @announce="(t: string) => (announcement = t)" />
          <RestorePointList :machine="machine" @changed="poll.now()" @announce="(t: string) => (announcement = t)" />
        </div>
      </div>

      <section v-if="!shared.info?.readOnly" class="delete-zone" aria-labelledby="danger-title">
        <h2 id="danger-title" class="section-title">Delete this machine</h2>
        <p class="muted">
          Deleting removes the machine<template v-if="losses.length">{{ losses.length > 1 ? ',' : ' and' }} {{ lossSummary }}</template>.{{ keptText }} It can't be undone.
        </p>
        <p v-if="deleteError" class="error" role="alert">{{ deleteError }}</p>
        <div v-if="machine.status === 'deleting'" class="muted" role="status">Deleting. You'll go back to your machines once it's gone.</div>
        <div v-else-if="!confirming">
          <button id="start-delete" class="button danger" type="button" @click="askDelete">
            <Trash2 :size="18" aria-hidden="true" />Delete machine
          </button>
        </div>
        <div v-else class="confirm" role="group" aria-labelledby="confirm-text">
          <p id="confirm-text">
            <strong>Delete {{ machine.name }}?</strong>
            <template v-if="!machine.mine"> It belongs to {{ machine.owner || 'someone else' }}, not to you.</template>
            <template v-if="lossSummary">{{ ' ' }}{{ lossSummary.charAt(0).toUpperCase() + lossSummary.slice(1) }} {{ lossIsPlural ? 'go' : 'goes' }} with it.</template>{{ keptText }}
          </p>
          <div class="confirm-actions">
            <button id="confirm-delete" class="button danger solid" type="button" :disabled="deleting" @click="remove">
              {{ deleting ? 'Deleting…' : `Delete ${machine.name}` }}
            </button>
            <button class="button quiet" type="button" @click="cancelDelete">Keep it</button>
          </div>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
.back {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  margin-bottom: 16px;
  color: var(--muted);
  font-weight: 600;
  text-decoration: none;
}
.back:hover { color: var(--ink); text-decoration: underline; }

.head { display: flex; flex-wrap: wrap; align-items: baseline; gap: 8px 24px; margin-bottom: 28px; }
.power { margin-left: auto; align-self: center; }
.power-error { flex-basis: 100%; }
.name { overflow-wrap: anywhere; }
.status { font-size: 18px; }

.stale { margin-bottom: 20px; }

.route-card { background: var(--label); padding: 28px 32px 24px; margin-bottom: 16px; }

.grid {
  display: grid;
  grid-template-columns: minmax(0, 1.5fr) minmax(280px, 1fr);
  grid-template-rows: auto 1fr;
  grid-template-areas: 'connect plate' 'disks plate';
  gap: 16px;
  align-items: start;
}
.connect { grid-area: connect; }
.side { grid-area: plate; min-width: 0; }
.disks-slot { grid-area: disks; min-width: 0; }
.disks-slot :deep(.disks) { margin-top: 0; }

.connect { background: var(--label); padding: 28px 32px; display: grid; gap: 16px; }

.connect-head { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 12px; }
.arrived {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 12px;
  border: 2px solid var(--arrived);
  color: var(--arrived);
  font-weight: 700;
  font-stretch: var(--tight);
  transform: rotate(-2deg);
}
.arrived time { font-weight: 600; font-size: 14px; margin-left: 4px; }
.arrived.fresh { animation: arrive 520ms cubic-bezier(0.16, 1, 0.3, 1); }
@keyframes arrive {
  0% { transform: scale(1.5) rotate(-8deg); opacity: 0; }
  100% { transform: rotate(-2deg); opacity: 1; }
}

.command {
  display: flex;
  align-items: stretch;
  border: 2px solid var(--ink);
  background: var(--hall);
}
.command code {
  flex: 1;
  min-width: 0;
  padding: 14px 18px;
  font-size: clamp(16px, 2vw, 22px);
  font-weight: 600;
  overflow-wrap: anywhere;
  user-select: all;
}
.command.dim { border-color: var(--rule); }
.command.dim code { color: var(--muted); }
.copy { min-height: auto; border-width: 0 0 0 2px; border-color: var(--ink); }
.dim .copy { border-color: var(--rule); }
.hint { max-width: 62ch; }
.failed-text { max-width: 62ch; color: var(--fail); font-weight: 600; }

.plate { background: var(--label); padding: 12px 28px; }
.plate dl { margin: 0; }
.plate dl > div {
  display: grid;
  grid-template-columns: 120px 1fr;
  gap: 12px;
  padding: 14px 0;
  border-bottom: 1px solid var(--rule-soft);
}
.plate dl > div:last-child { border-bottom: 0; }
.plate dt { color: var(--muted); font-size: 14px; padding-top: 2px; }
.plate dd { margin: 0; font-weight: 600; overflow-wrap: anywhere; }
.addr { display: flex; flex-direction: column; }
.addr + .addr { margin-top: 8px; }
.small { font-size: 14px; font-weight: 500; }

.delete-zone {
  margin-top: 72px;
  padding-top: 28px;
  border-top: 1px solid var(--rule);
  display: grid;
  gap: 12px;
  justify-items: start;
  max-width: 640px;
}
.error { color: var(--fail); font-weight: 600; }
.confirm { display: grid; gap: 12px; }
.confirm-actions { display: flex; flex-wrap: wrap; gap: 12px; }

.gone { display: grid; gap: 16px; justify-items: start; }

@media (max-width: 960px) {
  .grid {
    grid-template-columns: 1fr;
    grid-template-rows: none;
    grid-template-areas: 'connect' 'plate' 'disks';
  }
}
@media (max-width: 560px) {
  .power { margin-left: 0; }
  .page { padding-top: 24px; }
  .route-card, .connect { padding: 20px 16px; }
  .plate { padding: 4px 16px; }
  .plate dl > div { grid-template-columns: 1fr; gap: 2px; }
  .connect-head { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 12px; }
.arrived {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 12px;
  border: 2px solid var(--arrived);
  color: var(--arrived);
  font-weight: 700;
  font-stretch: var(--tight);
  transform: rotate(-2deg);
}
.arrived time { font-weight: 600; font-size: 14px; margin-left: 4px; }
.arrived.fresh { animation: arrive 520ms cubic-bezier(0.16, 1, 0.3, 1); }
@keyframes arrive {
  0% { transform: scale(1.5) rotate(-8deg); opacity: 0; }
  100% { transform: rotate(-2deg); opacity: 1; }
}

.command { flex-direction: column; }
  .copy { border-width: 2px 0 0; justify-content: center; min-height: 44px; }
}
</style>
