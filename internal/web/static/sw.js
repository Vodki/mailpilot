// Service worker: caches only the static shell (styles, script, icons).
// Pages and mail content are never cached: they always come from the server.
const CACHE = 'mailpilot-static-v7';
const ASSETS = ['/static/app.css', '/static/app.js', '/static/icons.svg', '/static/icon.svg', '/static/icon-192.png'];

self.addEventListener('install', (e) => {
  e.waitUntil(caches.open(CACHE).then((c) => c.addAll(ASSETS)).then(() => self.skipWaiting()));
});

self.addEventListener('activate', (e) => {
  e.waitUntil(caches.keys().then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k))))
    .then(() => self.clients.claim()));
});

self.addEventListener('fetch', (e) => {
  const url = new URL(e.request.url);
  if (e.request.method !== 'GET' || url.origin !== self.location.origin || !url.pathname.startsWith('/static/')) {
    return; // network only
  }
  e.respondWith(caches.match(e.request).then((hit) => hit || fetch(e.request)));
});

// Web Push: mailpilot sends a notification for each important mail. The
// payload (title, text, path of the mail) is shown as plain text; iOS
// requires a visible notification for every push.
self.addEventListener('push', (e) => {
  let n = {};
  try { n = e.data ? e.data.json() : {}; } catch { n = { body: e.data ? e.data.text() : '' }; }
  const title = n.title || 'mailpilot';
  e.waitUntil(self.registration.showNotification(title, {
    body: n.body || '',
    tag: n.tag || undefined,
    data: { url: n.url || '/v/inbox' },
    icon: '/static/icon-192.png',
    badge: '/static/icon-192.png',
    lang: 'fr',
  }));
});

// A tap opens the mail: in an open mailpilot window if there is one.
self.addEventListener('notificationclick', (e) => {
  e.notification.close();
  let path = '/v/inbox';
  try {
    const u = new URL((e.notification.data && e.notification.data.url) || '/v/inbox', self.location.origin);
    if (u.origin === self.location.origin) path = u.pathname + u.search;
  } catch { /* keep the inbox */ }
  e.waitUntil(self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then(async (wins) => {
    for (const w of wins) {
      if (new URL(w.url).origin !== self.location.origin) continue;
      await w.focus();
      if ('navigate' in w) return w.navigate(path).catch(() => self.clients.openWindow(path));
      return undefined;
    }
    return self.clients.openWindow(path);
  }));
});
