<script setup lang="ts">
import { onMounted } from 'vue'
import TopBar from './components/TopBar.vue'
import { loadEngine, refreshOffer } from './state'

onMounted(() => {
  loadEngine()
  refreshOffer()
})
</script>

<template>
  <a class="skip" href="#main">Skip to content</a>
  <TopBar />
  <main id="main" tabindex="-1">
    <RouterView />
  </main>
</template>

<style scoped>
.skip {
  position: absolute;
  left: 16px;
  top: -60px;
  z-index: 10;
  padding: 10px 16px;
  background: var(--label);
  color: var(--ink);
  font-weight: 700;
}
.skip:focus { top: 12px; }
main:focus { outline: none; }
</style>
