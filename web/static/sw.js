// Service Worker der Haushalts-App: zeigt Push-Nachrichten an und öffnet
// beim Antippen die passende Seite. Er speichert nichts zwischen (kein
// Offline-Cache), damit immer die aktuelle Version vom Pi kommt.
self.addEventListener('install', function () { self.skipWaiting(); });
self.addEventListener('activate', function (e) { e.waitUntil(self.clients.claim()); });

self.addEventListener('push', function (e) {
    var msg = {};
    try { msg = e.data ? e.data.json() : {}; } catch (err) { msg = { body: e.data && e.data.text() }; }
    e.waitUntil(self.registration.showNotification(msg.title || 'Haushalt', {
        body: msg.body || '',
        icon: '/static/icon-192.png',
        badge: '/static/icon-192.png',
        tag: msg.tag || undefined,
        data: { url: msg.url || '/' }
    }));
});

self.addEventListener('notificationclick', function (e) {
    e.notification.close();
    var url = new URL((e.notification.data && e.notification.data.url) || '/', self.location.origin).href;
    e.waitUntil(self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then(function (list) {
        for (var i = 0; i < list.length; i++) {
            if ('navigate' in list[i]) {
                return list[i].navigate(url).then(function (c) { return c && c.focus(); });
            }
        }
        return self.clients.openWindow(url);
    }));
});
