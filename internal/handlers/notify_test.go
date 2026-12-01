package handlers

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"household-app/internal/push"
)

// fakePushService nimmt Pushes an wie Apple/Google und zählt sie.
func fakePushService(t *testing.T, status int) (*httptest.Server, *int32) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") || r.Header.Get("Content-Encoding") != "aes128gcm" {
			t.Errorf("unerwartete Header: %v", r.Header)
		}
		atomic.AddInt32(&n, 1)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

func addSubscription(t *testing.T, h *Handlers, endpoint string) {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	rand.Read(auth)
	enc := base64.RawURLEncoding.EncodeToString
	mustExec(t, h, `INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth, device) VALUES (1, ?, ?, ?, 'iPhone')`,
		endpoint, enc(key.PublicKey().Bytes()), enc(auth))
}

func TestSendPushAndGoneCleanup(t *testing.T) {
	h := newDepotTestHandlers(t)
	ok, okCount := fakePushService(t, http.StatusCreated)
	gone, _ := fakePushService(t, http.StatusGone)
	addSubscription(t, h, ok.URL+"/a")
	addSubscription(t, h, gone.URL+"/b")

	n, err := h.sendPush(0, push.Message{Title: "Test", Body: "Hallo"})
	if err != nil || n != 1 || atomic.LoadInt32(okCount) != 1 {
		t.Fatalf("n=%d err=%v count=%d", n, err, *okCount)
	}
	var left int
	h.db.QueryRow(`SELECT COUNT(*) FROM push_subscriptions`).Scan(&left)
	if left != 1 {
		t.Errorf("%d Abos übrig, want 1 (abgelaufenes gelöscht)", left)
	}
	// VAPID-Schlüssel bleiben gleich.
	k1, _ := h.vapidKeys()
	k2, _ := h.vapidKeys()
	if k1.Public == "" || k1 != k2 {
		t.Error("VAPID-Schlüssel nicht stabil")
	}
}

func TestNotifyRespectsSwitch(t *testing.T) {
	h := newDepotTestHandlers(t)
	srv, count := fakePushService(t, http.StatusCreated)
	addSubscription(t, h, srv.URL+"/a")

	h.notifyRun("Dauerauftrag", "Daueraufträge", "/recurring", []runEvent{{Text: "Lohn: +CHF 7'400.00"}, {Failed: true, Text: "Miete: kaputt"}})
	if c := atomic.LoadInt32(count); c != 2 {
		t.Fatalf("%d Pushes, want 2 (Buchung + Fehler)", c)
	}
	h.setSetting("notify_bookings", "0")
	h.notifyRun("Dauerauftrag", "Daueraufträge", "/recurring", []runEvent{{Text: "Lohn"}})
	if c := atomic.LoadInt32(count); c != 2 {
		t.Fatalf("abgeschaltete Art wurde trotzdem geschickt (%d)", c)
	}
}

func TestMonthlySummaryOnce(t *testing.T) {
	h := newDepotTestHandlers(t)
	srv, count := fakePushService(t, http.StatusCreated)
	addSubscription(t, h, srv.URL+"/a")
	var giro, spar int64
	h.db.QueryRow(`SELECT id FROM accounts WHERE name = 'Privatkonto'`).Scan(&giro)
	h.db.QueryRow(`SELECT id FROM accounts WHERE name = 'Sparkonto'`).Scan(&spar)
	mustExec(t, h, `INSERT INTO transactions (account_id, user_id, amount, booked_at, kind, category) VALUES (?, 1, 7000, '2026-11-25', 'income', 'Lohn')`, giro)
	mustExec(t, h, `INSERT INTO transactions (account_id, user_id, amount, booked_at, kind, category) VALUES (?, 1, 3000, '2026-11-02', 'expense', 'Wohnen')`, giro)
	mustExec(t, h, `INSERT INTO transactions (account_id, user_id, amount, booked_at, kind, category) VALUES (?, 1, 500, '2026-11-05', 'expense', 'Sparplan')`, giro)
	mustExec(t, h, `INSERT INTO transactions (account_id, to_account_id, user_id, amount, booked_at, kind) VALUES (?, ?, 1, 900, '2026-11-26', 'transfer')`, giro, spar)

	inc, exp, sav, err := h.monthTotals(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || inc != 7000 || exp != 3000 || sav != 1400 {
		t.Fatalf("monthTotals = %v %v %v %v", inc, exp, sav, err)
	}

	h.checkMonthly(time.Date(2026, 12, 1, 7, 0, 0, 0, time.Local)) // vor 8 Uhr: nichts
	h.checkMonthly(time.Date(2026, 12, 1, 8, 5, 0, 0, time.Local))
	h.checkMonthly(time.Date(2026, 12, 1, 9, 5, 0, 0, time.Local)) // schon geschickt
	if c := atomic.LoadInt32(count); c != 1 {
		t.Fatalf("%d Monatsabschlüsse, want 1", c)
	}
}

func TestReminderImportWeekly(t *testing.T) {
	h := newDepotTestHandlers(t)
	srv, count := fakePushService(t, http.StatusCreated)
	addSubscription(t, h, srv.URL+"/a")
	var giro int64
	h.db.QueryRow(`SELECT id FROM accounts WHERE name = 'Privatkonto'`).Scan(&giro)
	mustExec(t, h, `INSERT INTO transactions (account_id, user_id, amount, booked_at, kind, import_hash, created_at) VALUES (?, 1, 10, '2026-10-01', 'expense', 'wir:1', '2026-10-02 10:00:00')`, giro)

	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	h.checkReminders(now)
	h.checkReminders(now.Add(24 * time.Hour)) // innerhalb der Woche: nicht nochmal
	if c := atomic.LoadInt32(count); c != 1 {
		t.Fatalf("%d Erinnerungen, want 1", c)
	}
	h.checkReminders(now.Add(8 * 24 * time.Hour))
	if c := atomic.LoadInt32(count); c != 2 {
		t.Fatalf("nach einer Woche: %d, want 2", c)
	}
}
