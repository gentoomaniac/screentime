// Turns on notifications on this device: asks for permission, subscribes to Web Push with the
// server's key and hands the subscription to the server. The settings page works without it; only
// the button that starts all this needs it, and stays hidden where the browser can't push.
(() => {
  const section = document.getElementById('push');
  const button = document.getElementById('push-enable');
  const status = document.getElementById('push-status');
  if (!section || !button || !('serviceWorker' in navigator) || !('PushManager' in window) || !('Notification' in window)) {
    if (status) {
      status.textContent = 'This browser can\'t get notifications here. On an iPhone, add the page to the home screen first.';
    }
    return;
  }
  button.hidden = false;

  // The server wants the key as bytes; it is stored as base64url.
  const keyBytes = (base64url) => {
    const padded = base64url + '='.repeat((4 - base64url.length % 4) % 4);
    return Uint8Array.from(atob(padded.replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0));
  };

  button.addEventListener('click', async () => {
    status.textContent = '';
    try {
      if (await Notification.requestPermission() !== 'granted') {
        status.textContent = 'Notifications are blocked for this page. Allow them in the browser\'s site settings.';
        return;
      }
      const registration = await navigator.serviceWorker.register('/sw.js');
      await navigator.serviceWorker.ready;
      const subscription = await registration.pushManager.subscribe({
        userVisibleOnly: true,
        applicationServerKey: keyBytes(section.dataset.vapidKey),
      });
      const keys = subscription.toJSON().keys;
      const response = await fetch('/push/subscribe', {
        method: 'POST',
        body: new URLSearchParams({
          csrf: document.querySelector('meta[name=csrf]').content,
          endpoint: subscription.endpoint,
          p256dh: keys.p256dh,
          auth: keys.auth,
        }),
      });
      if (!response.ok) {
        status.textContent = (await response.text()).trim();
        return;
      }
      location.reload();
    } catch (err) {
      status.textContent = 'Could not turn on notifications: ' + err.message;
    }
  });
})();
