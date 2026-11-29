<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { AlertTriangle, Check, Copy, Plus, RefreshCw } from 'lucide-vue-next'
import { api, ApiError } from '../api'
import { ago, memory, reachText, routeAhead, settled, size, statusLine } from '../format'
import { refreshOffer, shared } from '../state'
import type { Address, Machine } from '../types'
import RouteLine from '../components/RouteLine.vue'
import SavedImages from '../components/SavedImages.vue'
import StatusLine from '../components/StatusLine.vue'
import { useNow } from '../useNow'
import { usePoll } from '../usePoll'
import { copyText } from '../clipboard'

const router = useRouter()
const route = useRoute()
const owners = computed(() => shared.info?.owners ?? true)
const showGroup = computed(() => owners.value && (route.query.scope === 'group' || route.query.scope === 'all'))
const machines = ref<Machine[] | null>(null)
const error = ref('')
const now = useNow()
const announcement = ref('')
const copiedId = ref('')
let seen = new Map<string, string>()

function announceChanges(list: Machine[]) {
  const first = seen.size === 0
  const next = new Map(list.map((m) => [m.id, `${m.status}:${m.progress.current}`]))
  if (!first) {
    const changed = list.filter((m) => seen.has(m.id) && seen.get(m.id) !== next.get(m.id))
    if (changed.length) announcement.value = changed.map((m) => `${m.name}: ${statusLine(m)}`).join('. ')
  }
  seen = next
}

async function copyCommand(m: Machine) {
  if (!m.access.command) return
  if (await copyText(m.access.command)) {
    copiedId.value = m.id
    announcement.value = `SSH command for ${m.name} copied.`
    window.setTimeout(() => {
      if (copiedId.value === m.id) copiedId.value = ''
    }, 2000)
  } else {
    announcement.value = 'Copying failed. Open the machine and copy the command there.'
  }
}

const poll = usePoll(async () => {
  try {
    const list = await api.machines(showGroup.value)
    const wasBusy = machines.value?.some((m) => !settled(m.status)) ?? false
    machines.value = list.filter((m) => m.status !== 'deleted')
    announceChanges(machines.value)
    error.value = ''
    const busy = machines.value.some((m) => !settled(m.status))
    if (wasBusy && !busy) refreshOffer()
    return busy ? 2000 : 15000
  } catch (e) {
    error.value = e instanceof ApiError ? e.message : String(e)
    return 10000
  }
})

watch(showGroup, () => {
  machines.value = null
  seen = new Map()
  poll.now()
})

function setScope(group: boolean) {
  if (group === showGroup.value) return
  router.replace({ query: group ? { scope: 'group' } : {} })
}

const count = computed(() => {
  const n = machines.value?.length ?? 0
  return n === 1 ? '1 machine' : `${n} machines`
})

const room = computed(() => {
  const q = shared.offer?.quota
  if (!q) return ''
  if (q.cpu.unlimited && q.memoryMB.unlimited) return 'Your quota has no CPU or memory limit.'
  const cpu = q.cpu.unlimited ? 'unlimited CPU' : `${q.cpu.max - q.cpu.used} CPU`
  const mem = q.memoryMB.unlimited ? 'unlimited memory' : memory(q.memoryMB.max - q.memoryMB.used)
  return `Your quota leaves room for ${cpu} and ${mem}.`
})

function primary(m: Machine): Address | undefined {
  const list = m.addresses ?? []
  return list.find((a) => a.reach === 'public' && a.version === 4) ?? list.find((a) => a.version === 4) ?? list[0]
}

function open(m: Machine, event: MouseEvent) {
  const target = event.target as HTMLElement
  if (target.closest('a, button') || window.getSelection()?.toString()) return
  router.push({ name: 'machine', params: { id: m.id } })
}

</script>

<template>
  <div class="page">
    <p class="visually-hidden" aria-live="polite">{{ announcement }}</p>
    <div class="head">
      <h1 class="title">Machines</h1>
      <p v-if="machines?.length" class="muted count">{{ count }}</p>
      <div v-if="owners" class="scope" role="group" aria-label="Show">
        <button type="button" :aria-pressed="!showGroup" @click="setScope(false)">Mine</button>
        <button type="button" :aria-pressed="showGroup" @click="setScope(true)">Group</button>
      </div>
    </div>

    <div v-if="error" class="notice" role="alert">
      <AlertTriangle :size="20" aria-hidden="true" />
      <div class="notice-body">
        <p><strong>Lodger can't load your machines.</strong> {{ error }}</p>
        <p class="muted">It tries again every 10 seconds.</p>
      </div>
      <button class="button quiet retry" type="button" @click="poll.now()">
        <RefreshCw :size="18" aria-hidden="true" />Try again
      </button>
    </div>

    <p v-if="machines === null && !error" class="loading muted" role="status">Loading your machines…</p>

    <section v-else-if="machines && machines.length === 0 && showGroup" class="empty" aria-labelledby="empty-title">
      <h2 id="empty-title" class="section-title">No machines in your group</h2>
      <p class="muted">Nobody in your group has a machine yet, you included.</p>
      <RouterLink v-if="!shared.info?.readOnly" to="/new" class="button"><Plus :size="20" aria-hidden="true" />New machine</RouterLink>
    </section>

    <section v-else-if="machines && machines.length === 0" class="empty" aria-labelledby="empty-title">
      <h2 id="empty-title" class="section-title">No machines yet</h2>
      <p class="muted">{{ room }} Pick an image, a size and a network, and Lodger hands you the SSH command.</p>
      <div class="empty-route">
        <RouteLine
          :progress="routeAhead()"
          status="queued"
          full
          label="The route every new machine takes"
          :notes="[
            'Waits for a host with room.',
            'Its image is copied to a disk.',
            'It starts and gets your SSH key.',
            'The SSH command works.',
          ]"
        />
      </div>
      <p v-if="owners" class="muted">Machines made by others in your group are under <button type="button" class="link" @click="setScope(true)">Group</button>.</p>
      <RouterLink v-if="!shared.info?.readOnly" to="/new" class="button"><Plus :size="20" aria-hidden="true" />New machine</RouterLink>
    </section>

    <template v-else-if="machines">
      <div class="columns" aria-hidden="true">
        <span>Machine</span><span>Progress</span><span>Address</span><span>Size</span><span>Created</span>
      </div>
      <ul class="machines">
        <li v-for="m in machines" :key="m.id" class="row" @click="open(m, $event)">
          <div class="who">
            <RouterLink :to="{ name: 'machine', params: { id: m.id } }" class="name">{{ m.name }}</RouterLink>
            <p class="muted small">{{ m.image || 'Unknown image' }}</p>
            <p v-if="!m.mine" class="owner small">Owned by {{ m.owner || 'someone else' }}</p>
          </div>
          <div class="progress">
            <RouteLine :progress="m.progress" :status="m.status" />
            <StatusLine :machine="m" :now="now" />
            <div v-if="m.status === 'running' && m.access.command" class="door">
              <code class="mono">{{ m.access.command }}</code>
              <button
                type="button"
                class="copy"
                :aria-label="`Copy SSH command for ${m.name}`"
                @click="copyCommand(m)"
              >
                <Check v-if="copiedId === m.id" :size="16" aria-hidden="true" />
                <Copy v-else :size="16" aria-hidden="true" />
              </button>
            </div>
          </div>
          <div class="where">
            <template v-if="primary(m)">
              <p class="mono addr"><span class="visually-hidden">Address </span>{{ primary(m)!.ip }}</p>
              <p class="muted small">{{ reachText(primary(m)!.reach) }}</p>
            </template>
            <p v-else class="muted small">No address yet</p>
          </div>
          <p class="size"><span class="visually-hidden">Size </span>{{ size(m.cpu, m.memoryMB) }}</p>
          <p class="when muted small"><span class="visually-hidden">Created </span>{{ ago(m.created, now) }}</p>
        </li>
      </ul>
    </template>
    <SavedImages @announce="(t: string) => (announcement = t)" />
  </div>
</template>

<style scoped>
.head { display: flex; flex-wrap: wrap; align-items: baseline; gap: 12px 20px; margin-bottom: 32px; }

.scope { display: flex; margin-left: auto; align-self: center; border: 2px solid var(--ink); }
.scope button {
  min-height: 40px;
  padding: 0 16px;
  border: 0;
  background: var(--label);
  font-weight: 600;
  cursor: pointer;
}
.scope button + button { border-left: 2px solid var(--ink); }
.scope button:hover { background: var(--hall); }
.scope button[aria-pressed='true'] { background: var(--ink); color: #fff; }

.link {
  padding: 0;
  border: 0;
  background: none;
  color: var(--ink);
  font-weight: 600;
  text-decoration: underline;
  text-underline-offset: 0.2em;
  cursor: pointer;
}
.owner { color: var(--ink-soft); font-weight: 600; }
.count { font-size: 18px; }

.notice { margin-bottom: 24px; align-items: center; }
.notice-body { flex: 1; }
.retry { flex: none; }

.loading { padding: 24px 0; }

.empty {
  background: var(--label);
  padding: 40px;
  display: grid;
  gap: 16px;
  justify-items: start;
  max-width: 880px;
}
.empty-route { width: 100%; margin: 12px 0 8px; }

.columns, .row {
  display: grid;
  grid-template-columns: minmax(160px, 1.1fr) minmax(260px, 2fr) minmax(170px, 1.2fr) minmax(110px, 0.8fr) minmax(100px, 0.7fr);
  column-gap: 28px;
}
.columns {
  padding: 0 28px 10px;
  font-size: 14px;
  color: var(--muted);
}

.machines { list-style: none; margin: 0; padding: 0; display: grid; gap: 10px; }

.row {
  align-items: center;
  padding: 22px 28px;
  background: var(--label);
  cursor: pointer;
  transition: background-color 160ms ease-out;
}
.row:hover { background: #F7F9FA; }

.name {
  font-size: 24px;
  font-weight: 700;
  font-stretch: var(--narrow);
  line-height: 1.15;
  text-decoration: none;
  overflow-wrap: anywhere;
}
.name:hover { text-decoration: underline; }
.small { font-size: 14px; margin-top: 2px; }

.progress { display: grid; gap: 10px; max-width: 420px; }

.addr { font-size: 18px; font-weight: 600; overflow-wrap: anywhere; }

.door { display: flex; align-items: stretch; max-width: 100%; border: 1px solid var(--ink); justify-self: start; }
.door code { padding: 6px 10px; font-size: 14px; overflow-wrap: anywhere; min-width: 0; }
.copy {
  display: grid;
  place-items: center;
  width: 40px;
  min-height: 36px;
  border: 0;
  border-left: 1px solid var(--ink);
  background: var(--label);
  cursor: pointer;
}
.copy:hover { background: var(--hall); }

@media (max-width: 1080px) {
  .columns { display: none; }
  .row {
    grid-template-columns: 1fr 1fr;
    grid-template-areas: 'who where' 'progress progress' 'size when';
    row-gap: 18px;
  }
  .who { grid-area: who; }
  .where { grid-area: where; }
  .progress { grid-area: progress; max-width: none; }
  .size { grid-area: size; }
  .when { grid-area: when; }
}

@media (max-width: 560px) {
  .row {
    padding: 18px 16px;
    grid-template-columns: 1fr;
    grid-template-areas: 'who' 'progress' 'where' 'size' 'when';
    row-gap: 12px;
  }
  .page { padding-top: 28px; }
  .scope { margin-left: 0; width: 100%; }
  .scope button { flex: 1; }
  .notice { flex-wrap: wrap; }
  .empty { padding: 24px 16px; }
}
</style>
