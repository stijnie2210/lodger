import type { EngineInfo, Machine, Offer, Spec } from './types'

export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
    readonly field: string = '',
  ) {
    super(message)
  }
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response
  try {
    res = await fetch(path, {
      method,
      headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch {
    throw new ApiError('Lodger itself is not answering. Is the lodger command still running?', 0)
  }
  if (res.status === 202 || res.status === 204) {
    return undefined as T
  }
  const data = await res.json().catch(() => ({}))
  if (!res.ok) {
    throw new ApiError(data.error ?? `Request failed with status ${res.status}.`, res.status, data.field ?? '')
  }
  return data as T
}

export const api = {
  engine: () => request<EngineInfo>('GET', '/api/engine'),
  offer: () => request<Offer>('GET', '/api/offer'),
  machines: (group = false) => request<Machine[]>('GET', group ? '/api/machines?scope=group' : '/api/machines'),
  machine: (id: string) => request<Machine>('GET', `/api/machines/${encodeURIComponent(id)}`),
  create: (spec: Spec) => request<Machine>('POST', '/api/machines', spec),
  remove: (id: string) => request<void>('DELETE', `/api/machines/${encodeURIComponent(id)}`),
  stop: (id: string) => request<void>('POST', `/api/machines/${encodeURIComponent(id)}/stop`),
  addDisk: (id: string, sizeGB: number) =>
    request<void>('POST', `/api/machines/${encodeURIComponent(id)}/disks`, { sizeGB }),
  removeDisk: (id: string, disk: string) =>
    request<void>('DELETE', `/api/machines/${encodeURIComponent(id)}/disks/${encodeURIComponent(disk)}`),
  saveImage: (id: string, name: string) =>
    request<void>('POST', `/api/machines/${encodeURIComponent(id)}/image`, { name }),
  importImage: (spec: { name: string; url?: string; user?: string; alias?: string; kind?: string; server?: string }) =>
    request<void>('POST', '/api/images', spec),
  deleteImage: (image: string) => request<void>('DELETE', `/api/images/${encodeURIComponent(image)}`),
  resize: (id: string, cpu: number, memoryMB: number) =>
    request<void>('POST', `/api/machines/${encodeURIComponent(id)}/resize`, { cpu, memoryMB }),
  saveRestorePoint: (id: string, name: string) =>
    request<void>('POST', `/api/machines/${encodeURIComponent(id)}/restore-points`, { name }),
  restore: (id: string, point: string) =>
    request<void>('POST', `/api/machines/${encodeURIComponent(id)}/restore-points/${encodeURIComponent(point)}/restore`),
  deleteRestorePoint: (id: string, point: string) =>
    request<void>('DELETE', `/api/machines/${encodeURIComponent(id)}/restore-points/${encodeURIComponent(point)}`),
  start: (id: string) => request<void>('POST', `/api/machines/${encodeURIComponent(id)}/start`),
}
