import { onBeforeUnmount, onMounted } from 'vue'

export function usePoll(run: () => Promise<number>) {
  let timer: number | undefined
  let stopped = false

  async function tick() {
    window.clearTimeout(timer)
    if (stopped) return
    if (document.hidden) {
      timer = window.setTimeout(tick, 2000)
      return
    }
    const next = await run()
    if (!stopped) timer = window.setTimeout(tick, next)
  }

  function onVisible() {
    if (!document.hidden) tick()
  }

  onMounted(() => {
    document.addEventListener('visibilitychange', onVisible)
    tick()
  })
  onBeforeUnmount(() => {
    stopped = true
    window.clearTimeout(timer)
    document.removeEventListener('visibilitychange', onVisible)
  })

  return { now: tick }
}
