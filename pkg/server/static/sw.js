// The service worker only shows push notifications and opens the page they point to. It caches
// nothing and has no fetch handler: the pages hold live data, so the browser always asks the server.

self.addEventListener('push', (event) => {
  let message = {};
  try {
    message = event.data ? event.data.json() : {};
  } catch (err) {
    // A push that is not JSON still has to show something: browsers require a notification per push.
  }
  event.waitUntil(self.registration.showNotification(message.title || 'Screen Time', {
    body: message.body || '',
    tag: message.tag, // a repeated push of the same request replaces its notification
    icon: '/static/icon-192.png',
    data: { url: message.url || '/' },
  }));
});

self.addEventListener('notificationclick', (event) => {
  event.notification.close();
  const target = new URL(event.notification.data.url, self.location.origin);
  if (target.origin !== self.location.origin) {
    return;
  }
  event.waitUntil((async () => {
    const windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
    for (const client of windows) {
      if (client.url.startsWith(self.location.origin)) {
        await client.navigate(target.href);
        return client.focus();
      }
    }
    return self.clients.openWindow(target.href);
  })());
});
