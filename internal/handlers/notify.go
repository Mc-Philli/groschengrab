package handlers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"household-app/internal/models"
	"household-app/internal/push"
)

// Benachrichtigungen per Web-Push. Die Geräte melden sich in den
// Einstellungen an (Service Worker web/static/sw.js); der stündliche
// Scheduler schickt Nachrichten zu Buchungen, Fehlern, Backups, Erinnerungen
// und am Monatsersten den Monatsabschluss.

// notifyType ist eine Art von Benachrichtigung, einzeln abschaltbar.
type notifyType struct {
	Key, Label, Hint string
	Enabled          bool
}

var notifyTypes = []notifyType{
	{Key: "errors", Label: "Fehler", Hint: "Dauerauftrag oder Sparplan konnte nicht gebucht werden"},
	{Key: "bookings", Label: "Automatische Buchungen", Hint: "Daueraufträge gebucht, Sparpläne ausgeführt"},
	{Key: "backup", Label: "Backup", Hint: "Backup älter als 36 Stunden oder Kopie fehlgeschlagen"},
	{Key: "monthly", Label: "Monatsabschluss", Hint: "Am 1. um 8 Uhr: Einnahmen, Ausgaben und Sparquote des Vormonats"},
	{Key: "pricealert", Label: "Kursalarm", Hint: "Depot oder eine Position bewegt sich an einem Tag stärker als die Schwelle, höchstens eine Nachricht pro Tag und Richtung"},
	{Key: "security", Label: "Sicherheit", Hint: "Anmeldung nach mehreren falschen Passwörtern gesperrt"},
	{Key: "reminders", Label: "Erinnerungen", Hint: "Kontoauszug importieren (nach 30 Tagen), Asset-Werte aktualisieren (nach einem Jahr)"},
}

// runEvent ist eine Buchung oder ein Fehler aus dem automatischen Lauf.
type runEvent struct {
	Failed bool
	Text   string
}

func (h *Handlers) getSetting(key string) (string, bool) {
	var v string
	err := h.db.QueryRow(`SELECT value FROM app_settings WHERE key = ?`, key).Scan(&v)
	return v, err == nil
}

func (h *Handlers) setSetting(key, value string) error {
	_, err := h.db.Exec(`INSERT INTO app_settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// vapidKeys lädt das Schlüsselpaar oder legt es beim ersten Mal an.
func (h *Handlers) vapidKeys() (push.Keys, error) {
	pub, ok1 := h.getSetting("vapid_public")
	priv, ok2 := h.getSetting("vapid_private")
	if ok1 && ok2 {
		return push.Keys{Public: pub, Private: priv}, nil
	}
	keys, err := push.NewKeys()
	if err != nil {
		return keys, err
	}
	if err := h.setSetting("vapid_public", keys.Public); err != nil {
		return keys, err
	}
	return keys, h.setSetting("vapid_private", keys.Private)
}

func (h *Handlers) notifyEnabled(kind string) bool {
	v, ok := h.getSetting("notify_" + kind)
	return !ok || v == "1" // alles ist eingeschaltet, bis man es abschaltet
}

// pushContact ist die Absenderadresse für den Push-Dienst.
func pushContact() string {
	if host := os.Getenv("APP_PUBLIC_HOST"); host != "" {
		return "https://" + host
	}
	return "https://localhost"
}

// sendPush schickt msg an alle angemeldeten Geräte (oder nur an die eines
// Nutzers, userID > 0) und gibt zurück, wie viele es erreicht hat. Geräte,
// die das Abo beendet haben, werden gelöscht.
func (h *Handlers) sendPush(userID int64, msg push.Message) (sent int, err error) {
	keys, err := h.vapidKeys()
	if err != nil {
		return 0, err
	}
	q := `SELECT id, endpoint, p256dh, auth FROM push_subscriptions`
	var args []any
	if userID > 0 {
		q += ` WHERE user_id = ?`
		args = append(args, userID)
	}
	rows, err := h.db.Query(q, args...)
	if err != nil {
		return 0, err
	}
	type target struct {
		id  int64
		sub push.Subscription
	}
	var targets []target
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.id, &t.sub.Endpoint, &t.sub.Keys.P256dh, &t.sub.Keys.Auth); err != nil {
			rows.Close()
			return 0, err
		}
		targets = append(targets, t)
	}
	rows.Close()
	var lastErr error
	for _, t := range targets {
		switch err := push.Send(t.sub, msg, keys, pushContact()); {
		case err == nil:
			sent++
		case errors.Is(err, push.ErrGone):
			_, _ = h.db.Exec(`DELETE FROM push_subscriptions WHERE id = ?`, t.id)
		default:
			log.Printf("Push an Gerät %d: %v", t.id, err)
			lastErr = err
		}
	}
	if sent == 0 && lastErr != nil {
		return 0, lastErr
	}
	return sent, nil
}

// notify verschickt eine Nachricht der Art kind, falls eingeschaltet.
func (h *Handlers) notify(kind string, msg push.Message) {
	if !h.notifyEnabled(kind) {
		return
	}
	if _, err := h.sendPush(0, msg); err != nil {
		log.Printf("Push (%s): %v", kind, err)
	}
}

// notifyRun fasst die Ereignisse eines Laufs zu höchstens zwei Nachrichten
// zusammen: eine für Buchungen, eine für Fehler.
func (h *Handlers) notifyRun(one, many, link string, events []runEvent) {
	var ok, failed []string
	for _, e := range events {
		if e.Failed {
			failed = append(failed, e.Text)
		} else {
			ok = append(ok, e.Text)
		}
	}
	if len(ok) > 0 {
		title := one + " gebucht"
		if one == "Sparplan" {
			title = "Sparplan ausgeführt"
		}
		if len(ok) > 1 {
			title = fmt.Sprintf("%d %s gebucht", len(ok), many)
		}
		h.notify("bookings", push.Message{Title: title, Body: joinLines(ok, 4), URL: link, Tag: "run-" + one})
	}
	if len(failed) > 0 {
		h.notify("errors", push.Message{Title: "⚠️ " + one + " fehlgeschlagen", Body: joinLines(failed, 3), URL: link, Tag: "error-" + one})
	}
}

func joinLines(lines []string, max int) string {
	if len(lines) > max {
		return strings.Join(lines[:max], "\n") + fmt.Sprintf("\n… und %d weitere", len(lines)-max)
	}
	return strings.Join(lines, "\n")
}

func recurringEventText(x models.RecurringTransaction, bookOn string) string {
	amount := FormatCHF(x.Amount)
	switch x.Kind {
	case "income":
		amount = "+" + amount
	case "expense":
		amount = "−" + amount
	}
	return fmt.Sprintf("%s: %s (%s)", recurringTitle(x), amount, germanDate(bookOn))
}

// runNotificationChecks läuft stündlich: Backup, Monatsabschluss,
// Erinnerungen. Was schon gemeldet wurde, steht in app_settings, damit nichts
// doppelt kommt.
func (h *Handlers) runNotificationChecks(now time.Time) {
	h.checkBackup(now)
	h.checkMonthly(now)
	h.checkReminders(now)
}

// onceSince meldet true, wenn key noch nie oder vor mehr als every gesetzt
// wurde, und setzt ihn dann auf now.
func (h *Handlers) onceSince(key string, every time.Duration, now time.Time) bool {
	if v, ok := h.getSetting(key); ok {
		if t, err := time.Parse(time.RFC3339, v); err == nil && now.Sub(t) < every {
			return false
		}
	}
	_ = h.setSetting(key, now.Format(time.RFC3339))
	return true
}

func (h *Handlers) checkBackup(now time.Time) {
	st := readBackupStatus(backupDir(), now)
	if !st.Found || !h.notifyEnabled("backup") {
		return
	}
	var problem string
	switch {
	case st.Stale:
		problem = "Das letzte Backup ist vom " + st.When + " – das nächtliche Backup scheint nicht zu laufen."
	case st.Copy != "" && !st.CopyOK:
		problem = "Die Kopie weg von der SD-Karte hat nicht geklappt: " + st.Copy
	default:
		return
	}
	if h.onceSince("notified_backup", 24*time.Hour, now) {
		h.notify("backup", push.Message{Title: "⚠️ Backup", Body: problem, URL: "/settings#backups", Tag: "backup"})
	}
}

// checkMonthly schickt am Monatsersten ab 8 Uhr den Abschluss des Vormonats.
func (h *Handlers) checkMonthly(now time.Time) {
	if now.Day() != 1 || now.Hour() < 8 || !h.notifyEnabled("monthly") {
		return
	}
	prev := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -1, 0)
	key := prev.Format("2006-01")
	if v, _ := h.getSetting("notified_monthly"); v == key {
		return
	}
	_ = h.setSetting("notified_monthly", key)
	income, expense, savings, err := h.monthTotals(prev)
	if err != nil {
		log.Printf("Monatsabschluss: %v", err)
		return
	}
	if income == 0 && expense == 0 {
		return
	}
	body := fmt.Sprintf("Einnahmen %s\nAusgaben %s\nGespart %s", FormatCHF(income), FormatCHF(expense), FormatCHF(savings))
	if income > 0 {
		body += fmt.Sprintf(" (%.0f %%)", math.Round(savings/income*100))
	}
	h.notify("monthly", push.Message{
		Title: "📊 " + monthLong[prev.Month()-1] + " im Überblick",
		Body:  body,
		URL:   "/report?month=" + key,
		Tag:   "monthly",
	})
}

// monthTotals rechnet Einnahmen, Ausgaben und Sparen eines Monats wie die
// Analyse-Seite.
func (h *Handlers) monthTotals(month time.Time) (income, expense, savings float64, err error) {
	key := month.Format("2006-01")
	rows, err := h.db.Query(`SELECT kind, COALESCE(TRIM(category), ''), SUM(amount) FROM transactions
		WHERE kind IN ('income', 'expense') AND strftime('%Y-%m', booked_at) = ? GROUP BY 1, 2`, key)
	if err != nil {
		return
	}
	for rows.Next() {
		var kind, cat string
		var sum float64
		if err = rows.Scan(&kind, &cat, &sum); err != nil {
			rows.Close()
			return
		}
		switch {
		case kind == "income":
			income += sum
		case savingsCategories[strings.ToLower(cat)]:
			savings += sum
		default:
			expense += sum
		}
	}
	rows.Close()
	rows, err = h.db.Query(`SELECT a.type, b.type, SUM(t.amount) FROM transactions t
		JOIN accounts a ON a.id = t.account_id JOIN accounts b ON b.id = t.to_account_id
		WHERE t.kind = 'transfer' AND strftime('%Y-%m', t.booked_at) = ? GROUP BY 1, 2`, key)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var from, to string
		var sum float64
		if err = rows.Scan(&from, &to, &sum); err != nil {
			return
		}
		switch {
		case isSpendingAccount(from) && !isSpendingAccount(to):
			savings += sum
		case !isSpendingAccount(from) && isSpendingAccount(to):
			savings -= sum
		}
	}
	err = rows.Err()
	return
}

// checkReminders erinnert höchstens einmal pro Woche an den Kontoauszug-
// Import und an veraltete Asset-Werte.
func (h *Handlers) checkReminders(now time.Time) {
	if !h.notifyEnabled("reminders") || now.Hour() < 9 || now.Hour() >= 21 {
		return
	}
	var lines []string
	var last sql.NullString
	h.db.QueryRow(`SELECT MAX(created_at) FROM transactions WHERE import_hash LIKE 'wir:%'`).Scan(&last)
	if last.Valid && len(last.String) >= 10 {
		if t, err := time.Parse("2006-01-02", last.String[:10]); err == nil {
			if days := int(now.Sub(t).Hours() / 24); days >= 30 {
				lines = append(lines, fmt.Sprintf("Letzter WIR-Import vor %d Tagen – Kontoauszug hochladen?", days))
			}
		}
	}
	var stale int
	h.db.QueryRow(`SELECT COUNT(*) FROM other_assets a
		WHERE COALESCE((SELECT MAX(valued_at) FROM asset_valuations v WHERE v.asset_id = a.id), a.updated_at, '') < ?`,
		now.AddDate(-1, 0, 0).Format("2006-01-02")).Scan(&stale)
	if stale > 0 {
		lines = append(lines, fmt.Sprintf("%d Asset-Wert(e) seit über einem Jahr nicht aktualisiert.", stale))
	}
	if len(lines) == 0 || !h.onceSince("notified_reminders", 7*24*time.Hour, now) {
		return
	}
	link := "/import"
	if !strings.HasPrefix(lines[0], "Letzter WIR") {
		link = "/assets"
	}
	h.notify("reminders", push.Message{Title: "🔔 Erinnerung", Body: strings.Join(lines, "\n"), URL: link, Tag: "reminders"})
}

// ----- Endpunkte -----

// PushKey liefert den öffentlichen VAPID-Schlüssel für PushManager.subscribe.
func (h *Handlers) PushKey(w http.ResponseWriter, r *http.Request) {
	keys, err := h.vapidKeys()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	respondJSON(w, map[string]string{"publicKey": keys.Public})
}

// PushSubscribe speichert ein Gerät (JSON aus subscription.toJSON()).
func (h *Handlers) PushSubscribe(w http.ResponseWriter, r *http.Request) {
	var body struct {
		push.Subscription
		Device string `json:"device"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil ||
		!strings.HasPrefix(body.Endpoint, "https://") || body.Keys.P256dh == "" || body.Keys.Auth == "" {
		http.Error(w, "Ungültiges Abo", http.StatusBadRequest)
		return
	}
	_, err := h.db.Exec(`INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth, device) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(endpoint) DO UPDATE SET user_id = excluded.user_id, p256dh = excluded.p256dh, auth = excluded.auth, device = excluded.device`,
		currentUser(r).ID, body.Endpoint, body.Keys.P256dh, body.Keys.Auth, deviceName(body.Device))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deviceName macht aus dem User-Agent eine kurze Bezeichnung.
func deviceName(ua string) string {
	switch {
	case strings.Contains(ua, "iPhone"):
		return "iPhone"
	case strings.Contains(ua, "iPad"):
		return "iPad"
	case strings.Contains(ua, "Android"):
		return "Android"
	case strings.Contains(ua, "Mac"):
		return "Mac"
	case strings.Contains(ua, "Windows"):
		return "Windows-PC"
	}
	return "Gerät"
}

// PushUnsubscribe meldet ein Gerät ab.
func (h *Handlers) PushUnsubscribe(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Endpoint string `json:"endpoint"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil {
		http.Error(w, "Ungültige Anfrage", http.StatusBadRequest)
		return
	}
	_, _ = h.db.Exec(`DELETE FROM push_subscriptions WHERE endpoint = ?`, body.Endpoint)
	w.WriteHeader(http.StatusNoContent)
}

func settingsRedirect(w http.ResponseWriter, r *http.Request, param, msg string) {
	http.Redirect(w, r, "/settings?"+param+"="+url.QueryEscape(msg)+"#push", http.StatusSeeOther)
}

// PushTest schickt eine Test-Nachricht an die Geräte des angemeldeten Nutzers.
func (h *Handlers) PushTest(w http.ResponseWriter, r *http.Request) {
	n, err := h.sendPush(currentUser(r).ID, push.Message{
		Title: "👋 Test", Body: "Benachrichtigungen funktionieren.", URL: "/settings#push", Tag: "test",
	})
	switch {
	case err != nil:
		settingsRedirect(w, r, "error", "Test-Nachricht fehlgeschlagen: "+err.Error())
	case n == 0:
		settingsRedirect(w, r, "error", "Kein Gerät angemeldet. Zuerst auf dem iPhone „Benachrichtigungen aktivieren“ tippen.")
	default:
		settingsRedirect(w, r, "success", fmt.Sprintf("Test-Nachricht an %d Gerät(e) geschickt.", n))
	}
}

// PushSettings speichert die Schalter.
func (h *Handlers) PushSettings(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		settingsRedirect(w, r, "error", "Ungültige Eingabe.")
		return
	}
	if v := r.FormValue("pricealert_threshold"); v != "" {
		f, ok := parseThreshold(v)
		if !ok {
			settingsRedirect(w, r, "error", "Schwelle für den Kursalarm: bitte eine Zahl zwischen 0.5 und 50 (Prozent).")
			return
		}
		if err := h.setSetting("pricealert_threshold", formatThreshold(f)); err != nil {
			settingsRedirect(w, r, "error", err.Error())
			return
		}
	}
	for _, t := range notifyTypes {
		v := "0"
		if r.FormValue("notify_"+t.Key) == "1" {
			v = "1"
		}
		if err := h.setSetting("notify_"+t.Key, v); err != nil {
			settingsRedirect(w, r, "error", err.Error())
			return
		}
	}
	settingsRedirect(w, r, "success", "Benachrichtigungen gespeichert.")
}

// pushSettingsView sind die Daten für die Karte in den Einstellungen.
type pushSettingsView struct {
	Types          []notifyType
	Devices        []string
	PriceThreshold string // Kursalarm ab ± so vielen Prozent
}

func (h *Handlers) pushSettingsView() pushSettingsView {
	v := pushSettingsView{PriceThreshold: formatThreshold(h.priceAlertThreshold())}
	for _, t := range notifyTypes {
		t.Enabled = h.notifyEnabled(t.Key)
		v.Types = append(v.Types, t)
	}
	rows, err := h.db.Query(`SELECT COALESCE(device, 'Gerät'), created_at FROM push_subscriptions ORDER BY id`)
	if err != nil {
		return v
	}
	defer rows.Close()
	for rows.Next() {
		var d, at string
		if rows.Scan(&d, &at) == nil {
			v.Devices = append(v.Devices, d+" (seit "+germanDate(at[:min(10, len(at))])+")")
		}
	}
	return v
}

// ServiceWorker liefert sw.js von der Wurzel aus, damit er für die ganze
// App zuständig ist.
func ServiceWorker(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, "web/static/sw.js")
}
