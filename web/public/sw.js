// Keeps the app shell available offline and shows push notifications.
// API responses are never cached: they are private and must be current.
const CACHE = 'shell-v1'

self.addEventListener('install', () => self.skipWaiting())
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()))

self.addEventListener('fetch', (e) => {
  const url = new URL(e.request.url)
  if (e.request.method !== 'GET' || url.origin !== location.origin || url.pathname.startsWith('/api/')) return
  if (e.request.mode === 'navigate') {
    e.respondWith(
      fetch(e.request)
        .then((res) => {
          if (res.ok) {
            const copy = res.clone()
            e.waitUntil(caches.open(CACHE).then((c) => c.put('/', copy)))
          }
          return res
        })
        .catch(async () => (await caches.match('/')) ?? Response.error()),
    )
  } else if (url.pathname.startsWith('/assets/')) {
    e.respondWith(
      caches.match(e.request).then(
        (hit) =>
          hit ??
          fetch(e.request).then((res) => {
            if (res.ok) {
              const copy = res.clone()
              e.waitUntil(caches.open(CACHE).then((c) => c.put(e.request, copy)))
            }
            return res
          }),
      ),
    )
  }
})

self.addEventListener('push', (e) => {
  const msg = e.data?.json() ?? {}
  e.waitUntil(
    self.registration.showNotification(msg.title ?? 'MoneyTrack', {
      body: msg.body,
      tag: msg.tag,
      icon: '/icon-192.png',
      data: { url: msg.url ?? '/' },
    }),
  )
})

self.addEventListener('notificationclick', (e) => {
  e.notification.close()
  const url = new URL(e.notification.data.url, location.origin).href
  e.waitUntil(
    self.clients.matchAll({ type: 'window' }).then(async (tabs) => {
      if (!tabs.length) return self.clients.openWindow(url)
      const tab = await tabs[0].focus()
      return tab.navigate(url)
    }),
  )
})
