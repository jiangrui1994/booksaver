/* 书仓的离线壳：只缓存页面骨架和静态资源，绝不碰 /api。
 *
 * 为什么这么克制：接口带 Bearer token、搜索走 SSE 流式，缓存它们只会
 * 让用户看到过期数据、甚至把别人的数据串出来。离线时能打开页面、
 * 看到一本已经在书架里的书，就够用了。 */
const VERSION = 'bs-v1'
const SHELL = ['/', '/manifest.webmanifest', '/icon.svg']

self.addEventListener('install', (event) => {
  event.waitUntil(
    caches
      .open(VERSION)
      .then((c) => c.addAll(SHELL))
      .then(() => self.skipWaiting())
      .catch(() => self.skipWaiting())
  )
})

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((keys) => Promise.all(keys.filter((k) => k !== VERSION).map((k) => caches.delete(k))))
      .then(() => self.clients.claim())
  )
})

self.addEventListener('fetch', (event) => {
  const req = event.request
  if (req.method !== 'GET') return

  const url = new URL(req.url)
  if (url.origin !== self.location.origin) return
  // 接口（含 SSE、导出下载、封面代理）一律走网络
  if (url.pathname.startsWith('/api/') || url.pathname.startsWith('/healthz')) return

  // 页面导航：网络优先，断网时回退到缓存的首页
  if (req.mode === 'navigate') {
    event.respondWith(
      fetch(req)
        .then((res) => {
          const copy = res.clone()
          caches.open(VERSION).then((c) => c.put('/', copy)).catch(() => {})
          return res
        })
        .catch(() => caches.match('/').then((hit) => hit || Response.error()))
    )
    return
  }

  // 静态资源：缓存优先，回填缓存
  event.respondWith(
    caches.match(req).then((hit) => {
      if (hit) return hit
      return fetch(req).then((res) => {
        // 只缓存正常的同源静态资源，别把 404 也塞进去
        if (res.ok && /^\/assets\/|\.(js|css|svg|png|woff2?)$/.test(url.pathname)) {
          const copy = res.clone()
          caches.open(VERSION).then((c) => c.put(req, copy)).catch(() => {})
        }
        return res
      })
    })
  )
})
