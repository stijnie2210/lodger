import { reactive } from 'vue'
import { api, ApiError } from './api'
import type { Offer } from './types'

export const shared = reactive({
  engine: '',
  offer: null as Offer | null,
  offerError: '',
})

export async function loadEngine() {
  try {
    shared.engine = (await api.engine()).name
  } catch {
    shared.engine = ''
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
