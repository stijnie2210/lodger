<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { Download, Layers, Trash2 } from 'lucide-vue-next'
import { api, ApiError } from '../api'
import { memory } from '../format'
import { refreshOffer, shared } from '../state'
import type { Image } from '../types'

const emit = defineEmits<{ announce: [text: string] }>()

const images = computed(() => (shared.offer?.images ?? []).filter((i) => i.savedFrom || i.importedFrom))
const importKind = computed(() => shared.info?.import ?? '')
const readOnly = computed(() => !!shared.info?.readOnly)
const confirming = ref('')
const deleting = ref(false)
const error = ref('')

const defaultServer = 'https://images.linuxcontainers.org'
const form = reactive({ name: '', url: '', user: '', alias: '', server: defaultServer, kind: 'container' as 'container' | 'vm' })
const touched = reactive({ name: false, user: false })
const errors = reactive<Record<string, string>>({})
const importing = ref(false)
const general = ref('')

const knownUsers: [string, string][] = [
  ['ubuntu', 'ubuntu'],
  ['debian', 'debian'],
  ['rocky', 'rocky'],
  ['alma', 'almalinux'],
  ['fedora', 'fedora'],
  ['centos', 'cloud-user'],
  ['opensuse', 'opensuse'],
  ['arch', 'arch'],
]

function serverWord(server: string): string {
  try {
    const parts = new URL(server).hostname.split('.')
    return parts.length > 1 ? parts[parts.length - 2] ?? '' : parts[0] ?? ''
  } catch {
    return ''
  }
}

function slug(source: string): string {
  const last = (source.split('?')[0] ?? '').replace(/\/+$/, '')
  let base = importKind.value === 'url' ? last.split('/').pop() ?? '' : last
  if (importKind.value !== 'url' && /^[0-9]/.test(base)) base = `${serverWord(form.server)}-${base}`
  return base
    .replace(/\.(qcow2|img|raw)$/i, '')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 63)
}

watch(
  () => [form.url, form.alias, form.server],
  () => {
    const source = importKind.value === 'url' ? form.url : form.alias
    if (!touched.name) form.name = slug(source)
    if (!touched.user && importKind.value === 'url') {
      const hit = knownUsers.find(([hint]) => source.toLowerCase().includes(hint))
      form.user = hit ? hit[1] : ''
    }
  },
)

let timer: ReturnType<typeof setInterval> | undefined
watch(
  () => images.value.some((i) => !i.usable && i.problem?.startsWith('Still')),
  (waiting) => {
    clearInterval(timer)
    timer = waiting ? setInterval(() => refreshOffer(), 10000) : undefined
  },
  { immediate: true },
)
onBeforeUnmount(() => clearInterval(timer))

function source(img: Image): string {
  if (img.savedFrom) return `Saved from ${img.savedFrom}`
  return `Imported from ${img.importedFrom}`
}

async function ask(img: Image) {
  confirming.value = img.id
  error.value = ''
  await nextTick()
  document.getElementById(`confirm-delete-image-${img.id}`)?.focus()
}

async function keep(img: Image) {
  confirming.value = ''
  await nextTick()
  document.getElementById(`delete-image-${img.id}`)?.focus()
}

async function remove(img: Image) {
  deleting.value = true
  error.value = ''
  try {
    await api.deleteImage(img.id)
    confirming.value = ''
    emit('announce', `Deleted image ${img.name}.`)
    await refreshOffer()
  } catch (e) {
    error.value = e instanceof ApiError ? e.message : String(e)
  } finally {
    deleting.value = false
  }
}

async function submit() {
  general.value = ''
  for (const k of Object.keys(errors)) delete errors[k]
  importing.value = true
  try {
    const spec =
      importKind.value === 'url'
        ? { name: form.name, url: form.url, user: form.user }
        : { name: form.name, alias: form.alias, kind: form.kind, server: form.server === defaultServer ? '' : form.server }
    await api.importImage(spec)
    emit('announce', `Importing ${form.name}. It appears under New machine once it's downloaded.`)
    form.name = form.url = form.user = form.alias = ''
    form.server = defaultServer
    touched.name = touched.user = false
    await refreshOffer()
  } catch (e) {
    if (e instanceof ApiError && e.field) {
      errors[e.field] = e.message
      document.getElementById(`import-${e.field}`)?.focus()
    } else {
      general.value = e instanceof ApiError ? e.message : String(e)
    }
  } finally {
    importing.value = false
  }
}
</script>

<template>
  <section v-if="images.length || (importKind && !readOnly)" class="images" aria-labelledby="images-title">
    <h2 id="images-title" class="section-title">Your images</h2>
    <p class="small muted">
      Images you saved from your machines or imported yourself. They count toward your disk space until you delete them.
    </p>
    <ul v-if="images.length" class="list">
      <li v-for="img in images" :key="img.id" class="image">
        <Layers :size="20" class="icon" aria-hidden="true" />
        <div class="what">
          <p class="name">{{ img.name }}</p>
          <p class="small muted source">
            {{ source(img) }}<template v-if="img.sizeMB">, {{ memory(img.sizeMB) }}</template>
          </p>
          <p v-if="!img.usable && img.problem" class="small" :class="img.problem.startsWith('Still') ? 'waiting' : 'error'">
            {{ img.problem }}
          </p>
        </div>
        <div v-if="confirming === img.id" class="confirm" role="group" :aria-labelledby="`image-text-${img.id}`">
          <p :id="`image-text-${img.id}`" class="small">
            <strong>Delete {{ img.name }}?</strong> Machines you already made from it keep running.
          </p>
          <div class="confirm-actions">
            <button
              :id="`confirm-delete-image-${img.id}`"
              class="button danger solid small-button"
              type="button"
              :disabled="deleting"
              @click="remove(img)"
            >
              {{ deleting ? 'Deleting…' : `Delete ${img.name}` }}
            </button>
            <button class="button quiet small-button" type="button" @click="keep(img)">Keep it</button>
          </div>
        </div>
        <button
          v-else-if="img.deletable && !readOnly"
          :id="`delete-image-${img.id}`"
          class="button danger small-button"
          type="button"
          :aria-label="`Delete ${img.name}`"
          @click="ask(img)"
        >
          <Trash2 :size="16" aria-hidden="true" />Delete
        </button>
      </li>
    </ul>
    <p v-if="error" class="error" role="alert">{{ error }}</p>

    <form v-if="importKind && !readOnly" class="import" novalidate @submit.prevent="submit">
      <h3 class="import-title">Import an OS</h3>
      <p class="small muted">
        <template v-if="importKind === 'url'">
          A cloud image with cloud-init, as a qcow2 or raw file, such as Ubuntu's
          <span class="mono">noble-server-cloudimg-amd64.img</span>. Your provider downloads it from the address you
          give, so it has to be reachable from there.
        </template>
        <template v-else>
          An image from an image server, by its name there, such as <span class="mono">debian/13/cloud</span> on
          <span class="mono">images.linuxcontainers.org</span>. Pick a cloud variant, so Lodger can put your key on it.
          Your provider's Incus downloads it.
        </template>
      </p>
      <div class="fields">
        <div v-if="importKind === 'url'" class="field wide">
          <label for="import-url">Image address</label>
          <input
            id="import-url"
            v-model.trim="form.url"
            class="text mono"
            type="url"
            inputmode="url"
            autocomplete="off"
            spellcheck="false"
            :aria-invalid="errors.url ? 'true' : undefined"
            aria-describedby="import-url-help"
            @input="delete errors.url"
          />
          <p id="import-url-help" :class="errors.url ? 'error' : 'small muted'">
            {{ errors.url || 'The full address, starting with https://.' }}
          </p>
        </div>
        <div v-if="importKind !== 'url'" class="field wide">
          <label for="import-server">Image server</label>
          <input
            id="import-server"
            v-model.trim="form.server"
            class="text mono"
            type="url"
            inputmode="url"
            list="import-servers"
            autocomplete="off"
            spellcheck="false"
            :aria-invalid="errors.server ? 'true' : undefined"
            aria-describedby="import-server-help"
            @input="delete errors.server"
          />
          <datalist id="import-servers">
            <option value="https://images.linuxcontainers.org" />
          </datalist>
          <p id="import-server-help" :class="errors.server ? 'error' : 'small muted'">
            {{ errors.server || 'images.linuxcontainers.org, or another simplestreams server Incus can read, such as your own mirror.' }}
          </p>
        </div>
        <div v-if="importKind !== 'url'" class="field wide">
          <label for="import-alias">Image name on the server</label>
          <input
            id="import-alias"
            v-model.trim="form.alias"
            class="text mono"
            type="text"
            autocomplete="off"
            spellcheck="false"
            :aria-invalid="errors.alias ? 'true' : undefined"
            aria-describedby="import-alias-help"
            @input="delete errors.alias"
          />
          <p id="import-alias-help" :class="errors.alias ? 'error' : 'small muted'">
            {{ errors.alias || 'Such as debian/13/cloud or rockylinux/9/cloud.' }}
          </p>
        </div>
        <div class="field">
          <label for="import-name">Name in Lodger</label>
          <input
            id="import-name"
            v-model.trim="form.name"
            class="text mono"
            type="text"
            maxlength="63"
            autocomplete="off"
            spellcheck="false"
            :aria-invalid="errors.name ? 'true' : undefined"
            aria-describedby="import-name-help"
            @input="(touched.name = true), delete errors.name"
          />
          <p id="import-name-help" :class="errors.name ? 'error' : 'small muted'">
            {{ errors.name || 'Lowercase letters, digits and dashes.' }}
          </p>
        </div>
        <div v-if="importKind === 'url'" class="field">
          <label for="import-user">Log in as</label>
          <input
            id="import-user"
            v-model.trim="form.user"
            class="text mono"
            type="text"
            autocomplete="off"
            spellcheck="false"
            :aria-invalid="errors.user ? 'true' : undefined"
            aria-describedby="import-user-help"
            @input="(touched.user = true), delete errors.user"
          />
          <p id="import-user-help" :class="errors.user ? 'error' : 'small muted'">
            {{ errors.user || "The user the image's cloud-init creates, such as ubuntu or debian." }}
          </p>
        </div>
        <fieldset v-else class="field kind" aria-describedby="import-kind-help">
          <legend>Runs as</legend>
          <div class="choices">
            <label class="choice"><input v-model="form.kind" type="radio" value="container" /> Container</label>
            <label class="choice"><input v-model="form.kind" type="radio" value="vm" /> Virtual machine</label>
          </div>
          <p id="import-kind-help" :class="errors.kind ? 'error' : 'small muted'">{{ errors.kind || 'Containers start faster; a VM has its own kernel.' }}</p>
        </fieldset>
      </div>
      <div class="submit">
        <button class="button quiet" type="submit" :disabled="importing">
          <Download :size="18" aria-hidden="true" />{{ importing ? 'Importing…' : 'Import image' }}
        </button>
        <p v-if="general" class="error" role="alert">{{ general }}</p>
      </div>
    </form>
  </section>
</template>

<style scoped>
.images { display: grid; gap: 12px; margin-top: 48px; }
.small { font-size: 14px; }
.list { list-style: none; margin: 0; padding: 0; display: grid; background: var(--label); }
.image {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 16px;
  padding: 14px 20px;
  border-bottom: 1px solid var(--rule-soft);
}
.image:last-child { border-bottom: 0; }
.icon { color: var(--muted); flex: none; }
.what { flex: 1; min-width: 180px; }
.name { font-weight: 700; font-stretch: var(--tight); overflow-wrap: anywhere; }
.source { overflow-wrap: anywhere; }
.waiting { color: var(--route-ink); font-weight: 600; }
.small-button { min-height: 36px; padding: 0 14px; font-size: 15px; }
.confirm { display: grid; gap: 8px; flex-basis: 100%; }
.confirm-actions { display: flex; flex-wrap: wrap; gap: 8px; }
.error { color: var(--fail); font-weight: 600; font-size: 14px; }
.import { background: var(--label); padding: 24px 20px; display: grid; gap: 14px; margin-top: 4px; }
.import-title { font-size: 20px; font-weight: 700; font-stretch: var(--narrow); margin: 0; }
.fields { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px 20px; }
.field { display: grid; gap: 6px; align-content: start; }
.field.wide { grid-column: 1 / -1; }
.field label, .kind legend { font-weight: 700; font-stretch: var(--tight); }
.kind { border: 0; margin: 0; padding: 0; }
.choices { display: flex; flex-wrap: wrap; gap: 0 24px; }
.choice { display: inline-flex; align-items: center; gap: 8px; min-height: 44px; font-weight: 500; }
.choice input { width: 18px; height: 18px; accent-color: var(--ink); }
.text {
  width: 100%;
  min-height: 44px;
  padding: 0 14px;
  border: 2px solid var(--ink);
  border-radius: 0;
  background: var(--label);
  font-size: 16px;
}
.text[aria-invalid='true'] { border-color: var(--fail); }
.submit { display: grid; gap: 8px; justify-items: start; }

@media (max-width: 640px) {
  .fields { grid-template-columns: 1fr; }
  .import { padding: 20px 16px; }
}
</style>
