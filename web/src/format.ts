import type { Limit, Machine, Progress, Status } from './types'

export const stageLabels = ['Queued', 'Preparing disk', 'Booting', 'Running']

export function routeAhead(): Progress {
  return { stages: stageLabels.map((label) => ({ label })), current: -1, failed: false }
}

const relative = new Intl.RelativeTimeFormat('en', { numeric: 'auto' })
const clock = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', second: '2-digit' })
const day = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })

export function ago(iso: string, now = Date.now()): string {
  const seconds = Math.round((new Date(iso).getTime() - now) / 1000)
  const abs = Math.abs(seconds)
  if (abs < 10) return 'just now'
  if (abs < 60) return relative.format(seconds, 'second')
  if (abs < 3600) return relative.format(Math.round(seconds / 60), 'minute')
  if (abs < 86400) return relative.format(Math.round(seconds / 3600), 'hour')
  return relative.format(Math.round(seconds / 86400), 'day')
}

export function stampTime(iso: string): string {
  const d = new Date(iso)
  return d.toDateString() === new Date().toDateString() ? clock.format(d) : day.format(d)
}

export function memory(mb: number, scale = mb): string {
  return scale >= 1024 ? `${+(mb / 1024).toFixed(1)} GB` : `${mb} MB`
}

export function size(cpu: number, mb: number): string {
  return `${cpu} CPU, ${memory(mb)}`
}

export function limitText(l: Limit, unit: (n: number, scale: number) => string): string {
  if (l.unlimited) return `${unit(l.used, l.used)} used, no limit`
  return `${unit(l.used, l.max)} of ${unit(l.max, l.max)}`
}

export function settled(s: Status): boolean {
  return s === 'running' || s === 'stopped' || s === 'failed' || s === 'deleted'
}

export function statusLine(m: Machine, now = Date.now()): string {
  const stage = m.progress.stages[m.progress.current]
  const label = stage?.label.toLowerCase() ?? ''
  if (m.busy && m.status !== 'failed' && m.status !== 'unknown') return `${m.busy}…`
  switch (m.status) {
    case 'queued':
      return 'Queued, waiting for a host'
    case 'starting':
      return stage?.at ? `${stage.label}, started ${ago(stage.at, now)}` : stage?.label ?? 'Starting'
    case 'running':
      return 'Running'
    case 'failed':
      return `Failed while ${label === 'preparing disk' ? 'preparing its disk' : label === 'queued' ? 'waiting for a host' : label}`
    case 'stopping':
      return 'Shutting down'
    case 'deleting':
      return 'Shutting down and deleting'
    case 'stopped':
      return 'Stopped'
    case 'deleted':
      return 'Deleted'
    default:
      return 'Status unknown, the host stopped reporting'
  }
}

export function reachText(reach: string): string {
  if (reach === 'public') return 'Public, reachable from the internet'
  if (reach === 'private') return 'Private, reach it through your VPN'
  return 'No address'
}
