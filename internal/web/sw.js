const CACHE = 'harbor-shell-__STOPPED_PAGE_VERSION__';
const STOPPED = '/stopped.html';

self.addEventListener('install', event => {
  event.waitUntil((async () => {
    const cache = await caches.open(CACHE);
    await cache.add(new Request(STOPPED, { cache: 'reload' }));
    await self.skipWaiting();
  })());
});

self.addEventListener('activate', event => {
  event.waitUntil((async () => {
    const keys = await caches.keys();
    await Promise.all(keys.filter(key => key !== CACHE &&
      (key.startsWith('harbor-shell-') || /^harbor-v\d+$/.test(key))).map(key => caches.delete(key)));
    await self.clients.claim();
  })());
});

self.addEventListener('fetch', event => {
  const request = event.request;
  if (request.method !== 'GET' || request.mode !== 'navigate' || request.destination !== 'document') return;
  const url = new URL(request.url);
  if (url.origin !== self.location.origin) return;
  // The raw and download routes must never return the stopped HTML.
  if (url.pathname !== '/' && url.pathname !== '/about' && !/^\/page\/[^/]+$/.test(url.pathname)) return;

  event.respondWith(fetch(request, { cache: 'no-store' }).catch(async () => {
    const cache = await caches.open(CACHE);
    return (await cache.match(STOPPED)) || Response.error();
  }));
});
