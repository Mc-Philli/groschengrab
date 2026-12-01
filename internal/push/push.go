// Package push verschickt Web-Push-Nachrichten (RFC 8030/8291) an die
// Geräte, die Benachrichtigungen erlaubt haben. Der Inhalt ist Ende-zu-Ende
// verschlüsselt; der Push-Dienst (bei iPhones Apple) sieht ihn nicht.
package push

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
)

// Keys ist das VAPID-Schlüsselpaar, mit dem sich der Pi beim Push-Dienst
// ausweist. Es wird einmal erzeugt und in der Datenbank gespeichert.
type Keys struct {
	Public, Private string
}

// NewKeys erzeugt ein neues Schlüsselpaar.
func NewKeys() (Keys, error) {
	priv, pub, err := webpush.GenerateVAPIDKeys()
	return Keys{Public: pub, Private: priv}, err
}

// Subscription ist ein Gerät (aus PushManager.subscribe im Browser).
type Subscription struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

// Message ist, was der Service Worker anzeigt.
type Message struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url,omitempty"` // wird beim Antippen geöffnet
	Tag   string `json:"tag,omitempty"` // gleiche Tags ersetzen sich
}

// ErrGone heißt: Das Gerät hat das Abo beendet (App gelöscht, Erlaubnis
// entzogen); es sollte gelöscht werden.
var ErrGone = fmt.Errorf("Abo existiert nicht mehr")

var client = &http.Client{Timeout: 15 * time.Second}

// Send schickt eine Nachricht an ein Gerät. contact ist die Adresse, unter
// der der Absender erreichbar ist (VAPID „sub", z. B. https://haushalt…).
func Send(sub Subscription, msg Message, keys Keys, contact string) error {
	payload, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	ws := &webpush.Subscription{Endpoint: sub.Endpoint}
	ws.Keys.P256dh, ws.Keys.Auth = sub.Keys.P256dh, sub.Keys.Auth
	resp, err := webpush.SendNotification(payload, ws, &webpush.Options{
		HTTPClient:      client,
		Subscriber:      contact,
		VAPIDPublicKey:  keys.Public,
		VAPIDPrivateKey: keys.Private,
		TTL:             24 * 60 * 60,
		Urgency:         webpush.UrgencyNormal,
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return ErrGone
	case resp.StatusCode >= 300:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("Push-Dienst antwortet %d: %s", resp.StatusCode, body)
	}
	return nil
}
