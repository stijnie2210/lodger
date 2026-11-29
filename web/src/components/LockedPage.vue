<script setup lang="ts">
import { ref } from 'vue'
import { KeyRound } from 'lucide-vue-next'
import { saveToken } from '../token'

const pasted = ref('')
const error = ref('')

function open() {
  const value = pasted.value.trim().replace(/^.*#token=/, '')
  if (!/^[A-Za-z0-9_-]{32,}$/.test(value)) {
    error.value = 'Paste the whole link Lodger printed, or the part after #token=.'
    document.getElementById('token')?.focus()
    return
  }
  saveToken(value)
  location.reload()
}
</script>

<template>
  <section class="locked" aria-labelledby="locked-title">
    <KeyRound :size="28" class="icon" aria-hidden="true" />
    <h1 id="locked-title" class="title">Open Lodger with its link</h1>
    <p>
      When Lodger starts, it prints a link that ends in <span class="mono">#token=…</span>. Open that link once and
      this browser stays let in. Lodger asks for it so that other programs on this computer can't use your cloud login.
    </p>
    <form class="paste" novalidate @submit.prevent="open">
      <label for="token">Or paste the link or the token</label>
      <div class="row">
        <input
          id="token"
          v-model="pasted"
          class="text mono"
          type="password"
          autocomplete="off"
          spellcheck="false"
          :aria-invalid="error ? 'true' : undefined"
          aria-describedby="token-help"
          @input="error = ''"
        />
        <button class="button" type="submit">Open Lodger</button>
      </div>
      <p v-if="error" id="token-help" class="error">{{ error }}</p>
      <p v-else id="token-help" class="small muted">
        Lost it? Restart Lodger to see the link again; the token itself is in <span class="mono">lodger/token</span> in
        your user config folder.
      </p>
    </form>
  </section>
</template>

<style scoped>
.locked { max-width: 640px; margin: 64px auto; padding: 0 var(--gutter); display: grid; gap: 16px; }
.icon { color: var(--route-ink); }
.paste { display: grid; gap: 8px; margin-top: 8px; }
.paste label { font-weight: 700; font-stretch: var(--tight); }
.row { display: flex; flex-wrap: wrap; gap: 12px; }
.text {
  flex: 1;
  min-width: 220px;
  min-height: 44px;
  padding: 0 14px;
  border: 2px solid var(--ink);
  border-radius: 0;
  background: var(--label);
  font-size: 16px;
}
.text[aria-invalid='true'] { border-color: var(--fail); }
.error { color: var(--fail); font-weight: 600; font-size: 15px; }
.small { font-size: 14px; }
</style>
