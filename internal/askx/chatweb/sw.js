'use strict';
// Keeps the files of the page, by name, so that it opens without a connection. It answers for nothing
// else: a request to /chat/api/, or one that is not a GET, never passes through here.
const CACHE = 'askx-shell-ASKX_SHELL_VERSION';
const FILES = ['/chat/', '/chat/app.css', '/chat/app.js', '/chat/schedule.js', '/chat/manifest.webmanifest', '/chat/icon-192.png', '/chat/icon-512.png', 'ASKX_SHELL_LOGOS'];

self.addEventListener('install', e => e.waitUntil(caches.open(CACHE)
  .then(c => c.addAll(FILES.map(f => new Request(f, {cache: 'reload'})))).then(() => self.skipWaiting())));

self.addEventListener('activate', e => e.waitUntil(caches.keys()
  .then(ks => Promise.all(ks.filter(k => k.startsWith('askx-shell-') && k !== CACHE).map(k => caches.delete(k)))).then(() => self.clients.claim())));

self.addEventListener('fetch', e => {
  const u = new URL(e.request.url);
  if (e.request.method !== 'GET' || u.origin !== location.origin || !FILES.includes(u.pathname)) return;
  // the server first, so the page is always the one that fits the askx that runs
  e.respondWith(fetch(e.request).catch(() => caches.open(CACHE).then(c => c.match(u.pathname)).then(r => r || Response.error())));
});
