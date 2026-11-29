<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { AlertTriangle, ArrowLeft, Ban, Globe, KeyRound, Lock, RefreshCw } from 'lucide-vue-next'
import { api, ApiError } from '../api'
import { memory, routeAhead, size as sizeText } from '../format'
import RouteLine from '../components/RouteLine.vue'
import { refreshOffer, shared } from '../state'
import type { Network, Size, Spec } from '../types'

const router = useRouter()
const namePattern = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/

const form = reactive<Spec>({ name: '', imageId: '', sizeId: '', networkId: '', keyId: '' })
const errors = reactive<Record<string, string>>({})
const general = ref('')
const busy = ref(false)
const nameTouched = ref(false)

api
  .machines(true)
  .then((list) => {
    if (form.name) return
    const taken = new Set(list.map((m) => m.name))
    let n = 1
    while (taken.has(`machine-${n}`)) n++
    form.name = `machine-${n}`
  })
  .catch(() => {})

const offer = computed(() => shared.offer)
const keys = computed(() => offer.value?.keys ?? [])

watch(
  offer,
  (o) => {
    if (!o) return
    if (!form.imageId) form.imageId = o.images.find((i) => i.usable)?.id ?? ''
    if (!form.sizeId || !o.sizes.find((s) => s.id === form.sizeId)?.fits) {
      form.sizeId = (o.sizes.find((s) => s.id === 's' && s.fits) ?? o.sizes.find((s) => s.fits))?.id ?? ''
    }
    if (!form.networkId) {
      form.networkId = (o.networks.find((n) => n.usable && n.reach === 'public') ?? o.networks.find((n) => n.usable))?.id ?? ''
    }
    if (!form.keyId && o.keys?.[0]) form.keyId = o.keys[0].id
  },
  { immediate: true },
)

const image = computed(() => offer.value?.images.find((i) => i.id === form.imageId))
const size = computed(() => offer.value?.sizes.find((s) => s.id === form.sizeId))
const network = computed(() => offer.value?.networks.find((n) => n.id === form.networkId))
const key = computed(() => keys.value.find((k) => k.id === form.keyId))

function sizeReason(s: Size): string {
  const q = offer.value?.quota
  if (!q) return ''
  const parts: string[] = []
  if (!q.cpu.unlimited && q.cpu.used + s.cpu > q.cpu.max) parts.push(`${q.cpu.max - q.cpu.used} CPU left`)
  if (!q.memoryMB.unlimited && q.memoryMB.used + s.memoryMB > q.memoryMB.max) parts.push(`${memory(q.memoryMB.max - q.memoryMB.used)} left`)
  if (!q.vms.unlimited && q.vms.used + 1 > q.vms.max) parts.push('no machines left in your quota')
  return parts.length ? `Doesn't fit: ${parts.join(', ')}` : "Doesn't fit in your quota"
}

function reachLine(n: Network): string {
  if (n.reach === 'public') return 'Public address, reachable from the internet'
  if (n.reach === 'private') return 'Private address, reach it through your VPN'
  return 'No IP addresses'
}

function kindText(kind: string): string {
  return kind === 'container' ? 'Container' : 'Virtual machine'
}

function freeLine(n: Network): string {
  if (n.freeIPs < 0) return 'addresses handed out by DHCP'

  return n.freeIPs === 1 ? '1 address free' : `${n.freeIPs} addresses free`
}

const nameHint = computed(() => {
  return 'Lowercase letters, digits and dashes. It also becomes the hostname.'
})

watch(
  () => form.name,
  () => {
    if (errors.name && namePattern.test(form.name)) delete errors.name
  },
)

function checkName() {
  nameTouched.value = true
  if (form.name && !namePattern.test(form.name)) {
    errors.name = 'Use lowercase letters, digits and dashes, up to 63 characters, not starting or ending with a dash.'
  }
}

const usage = computed(() => {
  const q = offer.value?.quota
  const s = size.value
  if (!q || !s) return ''
  const cpu = q.cpu.unlimited ? `${s.cpu} CPU` : `${s.cpu} of ${q.cpu.max - q.cpu.used} CPU`
  const mem = q.memoryMB.unlimited ? memory(s.memoryMB) : `${memory(s.memoryMB)} of ${memory(q.memoryMB.max - q.memoryMB.used)}`
  return `Uses ${cpu} and ${mem} left in your quota.`
})

const ready = computed(() => Boolean(form.name && form.imageId && form.sizeId && form.networkId && form.keyId))

const missing = computed(() => {
  const gaps: string[] = []
  if (!form.name) gaps.push('a name')
  if (!form.imageId) gaps.push('an image')
  if (!form.sizeId) gaps.push('a size')
  if (!form.networkId) gaps.push('a network')
  if (!form.keyId) gaps.push('an SSH key')
  return gaps.length ? `Still needs ${gaps.join(', ')}.` : ''
})

async function focusField(field: string) {
  await nextTick()
  const el = document.querySelector<HTMLElement>(`[data-field="${field}"]`)
  el?.focus()
}

async function submit() {
  general.value = ''
  for (const k of Object.keys(errors)) delete errors[k]
  if (!namePattern.test(form.name)) {
    errors.name = form.name ? 'Use lowercase letters, digits and dashes, up to 63 characters, not starting or ending with a dash.' : 'Give the machine a name.'
    focusField('name')
    return
  }
  busy.value = true
  try {
    const m = await api.create({ ...form })
    refreshOffer()
    router.push({ name: 'machine', params: { id: m.id } })
  } catch (e) {
    if (e instanceof ApiError && e.field) {
      errors[e.field] = e.message
      focusField(e.field)
    } else {
      general.value = e instanceof ApiError ? e.message : String(e)
    }
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="page">
    <RouterLink to="/" class="back"><ArrowLeft :size="18" aria-hidden="true" />Machines</RouterLink>
    <h1 class="title">New machine</h1>

    <div v-if="!offer && shared.offerError" class="notice" role="alert">
      <AlertTriangle :size="20" aria-hidden="true" />
      <p><strong>Lodger can't load what you can choose from.</strong> {{ shared.offerError }}</p>
      <button class="button quiet" type="button" @click="refreshOffer()"><RefreshCw :size="18" aria-hidden="true" />Try again</button>
    </div>
    <p v-else-if="!offer" class="muted" role="status">Loading images, sizes and networks…</p>

    <form v-else class="layout" novalidate @submit.prevent="submit">
      <div class="fields">
        <div v-if="general" class="notice" role="alert">
          <AlertTriangle :size="20" aria-hidden="true" />
          <p><strong>The machine wasn't created.</strong> {{ general }}</p>
        </div>

        <div class="field">
          <label for="name" class="section-title">Name</label>
          <input
            id="name"
            v-model.trim="form.name"
            data-field="name"
            class="text mono"
            type="text"
            name="name"
            autocomplete="off"
            spellcheck="false"
            autocapitalize="off"
            maxlength="63"
            :aria-invalid="errors.name ? 'true' : undefined"
            aria-describedby="name-help"
            @blur="checkName"
          />
          <p id="name-help" :class="errors.name ? 'error' : 'muted help'">{{ errors.name || nameHint }}</p>
        </div>

        <fieldset class="field">
          <legend class="section-title">Image</legend>
          <p v-if="errors.imageId" class="error">{{ errors.imageId }}</p>
          <div class="options images">
            <label
              v-for="(i, n) in offer.images"
              :key="i.id"
              class="option"
              :class="{ chosen: form.imageId === i.id, struck: !i.usable }"
            >
              <input
                v-model="form.imageId"
                type="radio"
                name="image"
                :value="i.id"
                :disabled="!i.usable"
                :data-field="n === 0 ? 'imageId' : undefined"
                :aria-describedby="i.usable ? undefined : `image-${i.id}-why`"
              />
              <span class="option-text">
                <span class="option-name">{{ i.name }}</span>
                <span class="small">{{ kindText(i.kind) }}</span>
                <span class="muted small">{{ i.description || 'No description' }}</span>
                <span v-if="i.usable" class="muted small">Log in as <span class="mono">{{ i.user || 'root' }}</span></span>
                <span v-else :id="`image-${i.id}-why`" class="why small">{{ i.problem }}</span>
              </span>
            </label>
          </div>
          <p v-if="!offer.images.length" class="muted">
            You can't see any images. Ask your provider to add one to your project or share one with your group.
          </p>
        </fieldset>

        <fieldset class="field">
          <legend class="section-title">Size</legend>
          <p v-if="errors.sizeId" class="error">{{ errors.sizeId }}</p>
          <div class="options sizes">
            <label
              v-for="(s, n) in offer.sizes"
              :key="s.id"
              class="option"
              :class="{ chosen: form.sizeId === s.id, struck: !s.fits }"
            >
              <input
                v-model="form.sizeId"
                type="radio"
                name="size"
                :value="s.id"
                :disabled="!s.fits"
                :data-field="n === 0 ? 'sizeId' : undefined"
                :aria-describedby="s.fits ? undefined : `size-${s.id}-why`"
              />
              <span class="option-text">
                <span class="option-name">{{ s.name }}</span>
                <span class="spec">{{ sizeText(s.cpu, s.memoryMB) }}</span>
                <span v-if="!s.fits" :id="`size-${s.id}-why`" class="why small">{{ sizeReason(s) }}</span>
              </span>
            </label>
          </div>
        </fieldset>

        <fieldset class="field">
          <legend class="section-title">Network</legend>
          <p v-if="errors.networkId" class="error">{{ errors.networkId }}</p>
          <p v-if="!offer.networks.length" class="muted">You can't see any networks. Ask your provider to share one with your group.</p>
          <div class="options">
            <label
              v-for="(n, idx) in offer.networks"
              :key="n.id"
              class="option wide"
              :class="{ chosen: form.networkId === n.id, struck: !n.usable }"
            >
              <input
                v-model="form.networkId"
                type="radio"
                name="network"
                :value="n.id"
                :disabled="!n.usable"
                :data-field="idx === 0 ? 'networkId' : undefined"
                :aria-describedby="n.usable ? undefined : `net-${n.id}-why`"
              />
              <span class="reach-icon" :class="n.reach" aria-hidden="true">
                <Globe v-if="n.reach === 'public'" :size="20" />
                <Lock v-else-if="n.reach === 'private'" :size="20" />
                <Ban v-else :size="20" />
              </span>
              <span class="option-text">
                <span class="option-name">{{ n.name }}</span>
                <span class="small">{{ reachLine(n) }}<template v-if="n.usable">, {{ freeLine(n) }}</template></span>
                <span v-if="!n.usable" :id="`net-${n.id}-why`" class="why small">{{ n.problem }}</span>
              </span>
            </label>
          </div>
        </fieldset>

        <fieldset class="field">
          <legend class="section-title">SSH key</legend>
          <p v-if="errors.keyId" class="error">{{ errors.keyId }}</p>
          <div v-if="!keys.length" class="notice">
            <KeyRound :size="20" aria-hidden="true" />
            <p>No public keys found. Put one in <span class="mono">~/.ssh/</span> or in your profile at your provider, then reload this page.</p>
          </div>
          <div class="options">
            <label v-for="(k, n) in keys" :key="k.id" class="option wide" :class="{ chosen: form.keyId === k.id }">
              <input v-model="form.keyId" type="radio" name="key" :value="k.id" :data-field="n === 0 ? 'keyId' : undefined" />
              <span class="reach-icon" aria-hidden="true"><KeyRound :size="20" /></span>
              <span class="option-text">
                <span class="option-name">{{ k.label }}</span>
                <span class="muted small">From {{ k.source }}, <span class="mono">{{ k.public.split(' ')[0] }} …{{ k.public.split(' ')[1]?.slice(-12) }}</span></span>
              </span>
            </label>
          </div>
        </fieldset>
      </div>

      <aside class="label-wrap" aria-labelledby="label-title">
        <div class="label">
          <h2 id="label-title" class="visually-hidden">Summary</h2>
          <div class="label-head">
            <p class="label-name" :class="{ empty: !form.name }">{{ form.name || 'No name yet' }}</p>
            <p class="muted small">{{ image?.name ?? 'No image chosen' }}</p>
          </div>
          <div class="label-route">
            <RouteLine :progress="routeAhead()" status="queued" label="Route after you create it" />
            <p class="muted small">Starts queued once you create it.</p>
          </div>
          <dl class="facts">
            <div>
              <dt>Image</dt>
              <dd>
                {{ image?.name ?? 'Not chosen' }}
                <span v-if="image" class="dd-note">{{ kindText(image.kind) }}</span>
              </dd>
            </div>
            <div><dt>Size</dt><dd>{{ size ? sizeText(size.cpu, size.memoryMB) : 'Not chosen' }}</dd></div>
            <div>
              <dt>Network</dt>
              <dd>
                {{ network?.name ?? 'Not chosen' }}
                <span v-if="network" class="dd-note">{{ network.reach === 'public' ? 'Public address' : 'Private address' }}</span>
              </dd>
            </div>
            <div><dt>Key</dt><dd>{{ key?.label ?? 'Not chosen' }}</dd></div>
            <div><dt>Log in as</dt><dd class="mono">{{ image?.user || 'root' }}</dd></div>
          </dl>
          <button class="button create" type="submit" :disabled="!ready || busy" :aria-describedby="missing ? 'create-missing' : undefined">
            {{ busy ? 'Creating machine…' : 'Create machine' }}
          </button>
          <p v-if="missing" id="create-missing" class="small missing">{{ missing }}</p>
          <p class="muted small usage">{{ usage }}</p>
        </div>
      </aside>
    </form>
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
.title { margin-bottom: 36px; }

.layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 360px;
  gap: 40px;
  align-items: start;
}

.fields { display: grid; gap: 44px; min-width: 0; }

.field { border: 0; margin: 0; padding: 0; min-width: 0; display: grid; gap: 12px; }
legend { padding: 0; margin-bottom: 12px; }

.text {
  width: 100%;
  max-width: 420px;
  min-height: 52px;
  padding: 0 16px;
  border: 2px solid var(--ink);
  border-radius: 0;
  background: var(--label);
  font-size: 18px;
}
.text::placeholder { color: #5F6F82; }
.text[aria-invalid='true'] { border-color: var(--fail); }
.help { font-size: 14px; }
.error { color: var(--fail); font-weight: 600; font-size: 15px; }

.options { display: grid; gap: 8px; }
.images { grid-template-columns: repeat(auto-fill, minmax(220px, 1fr)); }
.sizes { grid-template-columns: repeat(auto-fill, minmax(180px, 1fr)); }

.option {
  display: flex;
  gap: 12px;
  align-items: flex-start;
  padding: 16px;
  background: var(--label);
  border: 2px solid transparent;
  cursor: pointer;
}
.option:hover { border-color: var(--rule); }
.option.chosen { border-color: var(--ink); }
.option:has(input:focus-visible) { outline: 3px solid var(--route-ink); outline-offset: 2px; }
.option input { margin: 3px 0 0; width: 18px; height: 18px; accent-color: var(--ink); flex: none; }
.option input:focus-visible { outline: none; }

.option-text { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
.option-name { font-weight: 700; font-size: 18px; font-stretch: var(--tight); overflow-wrap: anywhere; }
.spec { font-variant-numeric: tabular-nums; }
.small { font-size: 14px; }

.struck { cursor: not-allowed; background: transparent; border: 2px dashed var(--rule); }
.struck:hover { border-color: var(--rule); }
.struck .option-name, .struck .spec {
  text-decoration: line-through;
  text-decoration-thickness: 1px;
  color: var(--muted);
}
.why { color: var(--fail); font-weight: 600; }

.reach-icon { color: var(--ink); margin-top: 1px; flex: none; }
.reach-icon.private { color: var(--muted); }
.struck .reach-icon { color: var(--rule); }

.label-wrap { position: sticky; top: 24px; }
.label {
  background: var(--label);
  padding: 28px;
  border-top: 8px solid var(--ink);
  display: grid;
  gap: 16px;
}
.label-head { display: grid; gap: 2px; }
.label-name {
  font-size: 24px;
  font-weight: 700;
  font-stretch: var(--narrow);
  line-height: 1.15;
  overflow-wrap: anywhere;
}
.label-route { display: grid; gap: 8px; padding-bottom: 4px; }
.label-name.empty { color: var(--muted); }
.dd-note { display: block; color: var(--muted); font-weight: 500; font-size: 14px; }
.facts { margin: 0; display: grid; border-top: 1px solid var(--rule-soft); }
.facts div {
  display: grid;
  grid-template-columns: 96px 1fr;
  gap: 12px;
  padding: 10px 0;
  border-bottom: 1px solid var(--rule-soft);
}
.facts dt { color: var(--muted); font-size: 14px; padding-top: 1px; }
.facts dd { margin: 0; font-weight: 600; overflow-wrap: anywhere; }
.create { width: 100%; justify-content: center; min-height: 52px; font-size: 17px; }
.usage { margin-top: -6px; }
.missing { color: var(--route-ink); font-weight: 600; margin-top: -6px; }

@media (max-width: 960px) {
  .layout { grid-template-columns: 1fr; }
  .label-wrap { position: static; }
}
@media (max-width: 560px) {
  .page { padding-top: 24px; }
  .title { margin-bottom: 24px; }
  .label { padding: 20px 16px; }
  .notice { flex-wrap: wrap; }
}
</style>
