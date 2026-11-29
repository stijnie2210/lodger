<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { Layers, Trash2 } from 'lucide-vue-next'
import { api, ApiError } from '../api'
import { memory } from '../format'
import { refreshOffer, shared } from '../state'
import type { Image } from '../types'

const emit = defineEmits<{ announce: [text: string] }>()

const saved = computed(() => (shared.offer?.images ?? []).filter((i) => i.deletable))
const confirming = ref('')
const deleting = ref(false)
const error = ref('')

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
</script>

<template>
  <section v-if="saved.length" class="images" aria-labelledby="images-title">
    <h2 id="images-title" class="section-title">Saved images</h2>
    <p class="small muted">Images you saved from your machines. They count toward your disk space until you delete them.</p>
    <ul class="list">
      <li v-for="img in saved" :key="img.id" class="image">
        <Layers :size="20" class="icon" aria-hidden="true" />
        <div class="what">
          <p class="name">{{ img.name }}</p>
          <p class="small muted">
            Saved from {{ img.savedFrom }}<template v-if="img.sizeMB">, {{ memory(img.sizeMB) }}</template
            ><template v-if="!img.usable">. {{ img.problem }}</template>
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
          v-else-if="!shared.info?.readOnly"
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
.small-button { min-height: 36px; padding: 0 14px; font-size: 15px; }
.confirm { display: grid; gap: 8px; flex-basis: 100%; }
.confirm-actions { display: flex; flex-wrap: wrap; gap: 8px; }
.error { color: var(--fail); font-weight: 600; font-size: 15px; }
</style>
