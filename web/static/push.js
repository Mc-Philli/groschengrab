// Benachrichtigungen auf diesem Gerät ein-/ausschalten (Einstellungen).
(function () {
    var box = document.getElementById('push-device');
    if (!box) return;
    var status = document.getElementById('push-status');
    var onBtn = document.getElementById('push-on');
    var offBtn = document.getElementById('push-off');

    function show(text, on) {
        status.textContent = text;
        onBtn.hidden = on !== false;
        offBtn.hidden = on !== true;
    }

    if (!window.isSecureContext) {
        show('Push-Nachrichten brauchen HTTPS. Siehe README, Abschnitt „HTTPS“.');
        return;
    }
    var standalone = window.navigator.standalone || window.matchMedia('(display-mode: standalone)').matches;
    if (!('serviceWorker' in navigator) || !('PushManager' in window)) {
        show(/iPhone|iPad/.test(navigator.userAgent) && !standalone
            ? 'Auf dem iPhone gehen Push-Nachrichten nur in der App vom Home-Bildschirm (Teilen → „Zum Home-Bildschirm“), nicht in Safari.'
            : 'Dieser Browser unterstützt keine Push-Nachrichten.');
        return;
    }

    function b64ToBytes(s) {
        var pad = '='.repeat((4 - s.length % 4) % 4);
        var raw = atob((s + pad).replace(/-/g, '+').replace(/_/g, '/'));
        var out = new Uint8Array(raw.length);
        for (var i = 0; i < raw.length; i++) out[i] = raw.charCodeAt(i);
        return out;
    }
    function post(url, body) {
        return fetch(url, { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
            .then(function (r) { if (!r.ok) throw new Error('Server antwortet ' + r.status); });
    }

    var reg = navigator.serviceWorker.register('/sw.js', { scope: '/' });
    reg.then(function (r) { return r.pushManager.getSubscription(); }).then(function (sub) {
        if (sub) {
            post('/push/subscribe', Object.assign(sub.toJSON(), { device: navigator.userAgent })).catch(function () {});
            show('✓ Dieses Gerät bekommt Benachrichtigungen.', true);
        } else if (Notification.permission === 'denied') {
            show(/iPhone|iPad/.test(navigator.userAgent)
                ? 'Benachrichtigungen sind für diese App blockiert. Freischalten unter iPhone-Einstellungen → Mitteilungen → Haushalt.'
                : 'Benachrichtigungen sind in diesem Browser für die Seite blockiert (Website-Einstellungen).');
        } else {
            show('Dieses Gerät bekommt noch keine Benachrichtigungen.', false);
        }
    }).catch(function (e) { show('Fehler: ' + e.message); });

    onBtn.addEventListener('click', function () {
        onBtn.disabled = true;
        // requestPermission muss direkt aus dem Tippen heraus kommen (iOS).
        Notification.requestPermission().then(function (perm) {
            if (perm !== 'granted') throw new Error('Benachrichtigungen wurden nicht erlaubt.');
            return Promise.all([reg, fetch('/push/key', { credentials: 'same-origin' }).then(function (r) { return r.json(); })]);
        }).then(function (res) {
            return res[0].pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: b64ToBytes(res[1].publicKey) });
        }).then(function (sub) {
            return post('/push/subscribe', Object.assign(sub.toJSON(), { device: navigator.userAgent }));
        }).then(function () {
            location.reload();
        }).catch(function (e) {
            show('⚠️ ' + e.message, false);
        }).finally(function () { onBtn.disabled = false; });
    });

    offBtn.addEventListener('click', function () {
        reg.then(function (r) { return r.pushManager.getSubscription(); }).then(function (sub) {
            if (!sub) return;
            return post('/push/unsubscribe', { endpoint: sub.endpoint }).then(function () { return sub.unsubscribe(); });
        }).then(function () { location.reload(); });
    });
})();
