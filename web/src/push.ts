import { useCallback, useEffect, useState } from 'react'
import { api } from './api'

export type PushState = 'loading' | 'unsupported' | 'needs-install' | 'denied' | 'off' | 'on'

const isIOS = () => /iPhone|iPad/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1)
export const isInstalled = () => matchMedia('(display-mode: standalone)').matches || (navigator as { standalone?: boolean }).standalone === true
export const needsManualInstall = () => isIOS() && !isInstalled()

const supported = () => 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window

const sameKey = (sub: PushSubscription, key: Uint8Array) => {
  const have = sub.options.applicationServerKey
  return !!have && new Uint8Array(have).every((b, i) => b === key[i])
}

export function usePush(vapidKey: string) {
  const [state, setState] = useState<PushState>('loading')
  const key = useCallback(() => {
    const raw = atob(vapidKey.replace(/-/g, '+').replace(/_/g, '/'))
    return Uint8Array.from(raw, (c) => c.charCodeAt(0))
  }, [vapidKey])

  useEffect(() => {
    if (!supported()) return setState(needsManualInstall() ? 'needs-install' : 'unsupported')
    if (Notification.permission === 'denied') return setState('denied')
    navigator.serviceWorker.ready
      .then((reg) => reg.pushManager.getSubscription())
      .then(async (sub) => {
        if (!sub) return setState('off')
        // The key changes when a fresh database is used: the old subscription is useless then.
        if (!sameKey(sub, key())) {
          await sub.unsubscribe()
          return setState('off')
        }
        await api('POST', '/push/subscribe', sub)
        setState('on')
      })
      .catch(() => setState('off'))
  }, [key])

  const enable = async () => {
    if ((await Notification.requestPermission()) !== 'granted') {
      setState(Notification.permission === 'denied' ? 'denied' : 'off')
      throw new Error('Benachrichtigungen wurden nicht erlaubt')
    }
    const reg = await navigator.serviceWorker.ready
    const sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key() })
    await api('POST', '/push/subscribe', sub)
    setState('on')
  }
  const disable = async () => {
    await dropSubscription()
    setState('off')
  }
  return { state, enable, disable }
}

/** Also used on sign-out, so that a shared device stops getting messages. */
export async function dropSubscription() {
  if (!supported()) return
  const reg = await navigator.serviceWorker.getRegistration()
  const sub = await reg?.pushManager.getSubscription()
  if (!sub) return
  await api('POST', '/push/unsubscribe', { endpoint: sub.endpoint })
  await sub.unsubscribe()
}

// ---- install prompt (Chromium) ----

interface InstallEvent extends Event { prompt: () => Promise<void> }
let installEvent: InstallEvent | null = null
const listeners = new Set<() => void>()
window.addEventListener('beforeinstallprompt', (e) => {
  e.preventDefault()
  installEvent = e as InstallEvent
  listeners.forEach((l) => l())
})
window.addEventListener('appinstalled', () => {
  installEvent = null
  listeners.forEach((l) => l())
})
export const installStore = {
  subscribe: (l: () => void) => {
    listeners.add(l)
    return () => listeners.delete(l)
  },
  get: () => installEvent,
}
