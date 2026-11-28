import { onBeforeUnmount, onMounted, ref } from 'vue'

export function useNow(every = 5000) {
  const now = ref(Date.now())
  let timer: number | undefined
  onMounted(() => {
    timer = window.setInterval(() => (now.value = Date.now()), every)
  })
  onBeforeUnmount(() => window.clearInterval(timer))
  return now
}
