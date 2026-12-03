package handlers

import (
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"household-app/internal/push"
)

// Schutz gegen Passwort-Raten: Nach loginMaxFails falschen Versuchen innerhalb
// von loginWindow wird für diesen Namen bzw. diese Adresse gesperrt, zuerst
// für eine Minute, bei weiteren Fehlversuchen jeweils doppelt so lange (höchstens
// loginMaxLock). Eine erfolgreiche Anmeldung setzt alles zurück.
const (
	loginMaxFails  = 5
	loginWindow    = 15 * time.Minute
	loginFirstLock = time.Minute
	loginMaxLock   = time.Hour
)

type loginRecord struct {
	fails       int
	first       time.Time
	lockedUntil time.Time
	lock        time.Duration // Dauer der letzten Sperre
}

type loginGuard struct {
	mu      sync.Mutex
	records map[string]*loginRecord
	now     func() time.Time
}

func newLoginGuard() *loginGuard {
	return &loginGuard{records: map[string]*loginRecord{}, now: time.Now}
}

// keys sind Name und Absender-Adresse; beide werden getrennt gezählt.
func loginKeys(name, remoteAddr string) []string {
	ip, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		ip = remoteAddr
	}
	return []string{"name:" + strings.ToLower(name), "ip:" + ip}
}

// blocked meldet, ob einer der Schlüssel gerade gesperrt ist, und wie lange noch.
func (g *loginGuard) blocked(keys []string) (bool, time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	var wait time.Duration
	for _, k := range keys {
		if r := g.records[k]; r != nil && now.Before(r.lockedUntil) {
			if d := r.lockedUntil.Sub(now); d > wait {
				wait = d
			}
		}
	}
	return wait > 0, wait
}

// fail zählt einen Fehlversuch; locked ist true, wenn dadurch eine Sperre
// beginnt.
func (g *loginGuard) fail(keys []string) (locked bool, lock time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	for _, k := range keys {
		r := g.records[k]
		if r == nil || (now.Sub(r.first) > loginWindow && now.After(r.lockedUntil.Add(loginWindow))) {
			r = &loginRecord{first: now}
			g.records[k] = r
		}
		r.fails++
		if r.fails >= loginMaxFails {
			next := loginFirstLock
			if r.lock > 0 {
				next = min(r.lock*2, loginMaxLock)
			}
			r.lock, r.lockedUntil = next, now.Add(next)
			r.fails, r.first = 0, now
			if next > lock {
				locked, lock = true, next
			}
		}
	}
	// Alte Einträge aufräumen, damit die Liste nicht wächst.
	for k, r := range g.records {
		if now.Sub(r.first) > 24*time.Hour && now.After(r.lockedUntil) {
			delete(g.records, k)
		}
	}
	return locked, lock
}

func (g *loginGuard) success(keys []string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, k := range keys {
		delete(g.records, k)
	}
}

// dummyHash wird geprüft, wenn es den Namen gar nicht gibt: So dauert eine
// falsche Anmeldung immer gleich lange und verrät nicht, welche Namen existieren.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("kein-echtes-passwort"), bcrypt.DefaultCost)

func waitText(d time.Duration) string {
	if d < time.Minute {
		return "einer Minute"
	}
	m := int((d + time.Minute - 1) / time.Minute)
	if m == 1 {
		return "einer Minute"
	}
	return fmt.Sprintf("%d Minuten", m)
}

func (h *Handlers) notifyLoginLock(name string, lock time.Duration) {
	go h.notify("security", push.Message{
		Title: "🔒 Anmeldung gesperrt",
		Body:  fmt.Sprintf("Mehrere falsche Passwörter für „%s“. Anmeldung für %s gesperrt.", name, waitText(lock)),
		URL:   "/settings",
		Tag:   "login-lock",
	})
}
