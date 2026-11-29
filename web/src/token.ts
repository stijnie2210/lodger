import { reactive } from 'vue'

const key = 'lodger.token'

export const auth = reactive({ locked: false })

export function readToken(): string {
  try {
    return localStorage.getItem(key) ?? ''
  } catch {
    return ''
  }
}

export function saveToken(token: string) {
  try {
    localStorage.setItem(key, token)
  } catch {
    sessionToken = token
  }
  sessionToken = token
}

let sessionToken = ''

export function currentToken(): string {
  return sessionToken || readToken()
}

export function takeTokenFromLink(): boolean {
  const match = /(?:^#|&)token=([A-Za-z0-9_-]+)/.exec(location.hash)
  if (!match?.[1]) return false
  saveToken(match[1])
  history.replaceState(history.state, '', location.pathname + location.search)
  return true
}
