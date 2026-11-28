import { reactive } from 'vue'
import { api, ApiError } from './api'
import type { EngineInfo, Offer } from './types'

export const shared = reactive({
  engine: '',
  info: null as EngineInfo | null,
  offer: null as Offer | null,
  offerError: '',
})

export async function loadEngine() {
  try {
    shared.info = await api.engine()
    shared.engine = shared.info.name
  } catch {
    shared.engine = ''
    shared.info = null
  }
}

export async function refreshOffer() {
  try {
    shared.offer = await api.offer()
    shared.offerError = ''
  } catch (e) {
    shared.offerError = e instanceof ApiError ? e.message : String(e)
  }
}
