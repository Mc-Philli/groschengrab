package handlers

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func TestLoginGuardLocksAndEscalates(t *testing.T) {
	g := newLoginGuard()
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	g.now = func() time.Time { return now }
	keys := loginKeys("Marc", "10.42.0.7:5555")

	for i := 0; i < loginMaxFails-1; i++ {
		if locked, _ := g.fail(keys); locked {
			t.Fatalf("Sperre schon nach %d Versuchen", i+1)
		}
	}
	if locked, lock := g.fail(keys); !locked || lock != time.Minute {
		t.Fatalf("5. Fehlversuch: locked=%v lock=%v", locked, lock)
	}
	if b, wait := g.blocked(keys); !b || wait != time.Minute {
		t.Fatalf("blocked=%v wait=%v", b, wait)
	}
	// Name in anderer Schreibweise ist dieselbe Sperre.
	if b, _ := g.blocked(loginKeys("marc", "192.168.178.20:1")); !b {
		t.Error("Groß-/Kleinschreibung umgeht die Sperre")
	}
	now = now.Add(61 * time.Second)
	if b, _ := g.blocked(keys); b {
		t.Fatal("nach Ablauf noch gesperrt")
	}
	// Nächste Runde Fehlversuche: doppelt so lange.
	var lock time.Duration
	for i := 0; i < loginMaxFails; i++ {
		_, lock = g.fail(keys)
	}
	if lock != 2*time.Minute {
		t.Errorf("zweite Sperre = %v, want 2m", lock)
	}
	g.success(keys)
	if b, _ := g.blocked(keys); b {
		t.Error("nach erfolgreicher Anmeldung noch gesperrt")
	}
}

func postLogin(h *Handlers, name, password string) *httptest.ResponseRecorder {
	form := url.Values{"name": {name}, "password": {password}}
	r := httptest.NewRequest("POST", "/login", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.RemoteAddr = "192.168.178.30:40000"
	w := httptest.NewRecorder()
	h.Login(w, r)
	return w
}

func TestLoginBlockedAfterFails(t *testing.T) {
	h := newDepotTestHandlers(t)
	hash, _ := bcrypt.GenerateFromPassword([]byte("richtig123"), bcrypt.MinCost)
	mustExec(t, h, `INSERT INTO users (name, password_hash) VALUES ('Marc', ?)`, string(hash))

	for i := 0; i < loginMaxFails; i++ {
		postLogin(h, "Marc", "falsch")
	}
	w := postLogin(h, "Marc", "richtig123")
	if loc := w.Header().Get("Location"); !strings.Contains(loc, "/login") || w.Result().Cookies() != nil && len(w.Result().Cookies()) > 0 {
		t.Fatalf("trotz Sperre angemeldet: %d %s", w.Code, loc)
	}
	// Nach Ablauf der Sperre klappt es.
	h.logins.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	w = postLogin(h, "Marc", "richtig123")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Fatalf("Anmeldung nach Sperre: %d %s", w.Code, w.Header().Get("Location"))
	}
}

func TestLoginUnknownUserSameMessage(t *testing.T) {
	h := newDepotTestHandlers(t)
	w := postLogin(h, "GibtsNicht", "x")
	if !strings.Contains(w.Header().Get("Location"), url.QueryEscape("Name oder Passwort falsch.")) {
		t.Errorf("Location = %s", w.Header().Get("Location"))
	}
}
