package webtls

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeCert legt ein selbstsigniertes Zertifikat für name an.
func writeCert(t *testing.T, dir, name string) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: name},
		DNSNames:     []string{name},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalECPrivateKey(key)
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600)
	return certFile, keyFile
}

func leafName(t *testing.T, l *Loader) string {
	t.Helper()
	c, err := l.GetCertificate(nil)
	if err != nil {
		t.Fatal(err)
	}
	x, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return x.Subject.CommonName
}

func TestLoaderReloadsRenewedCert(t *testing.T) {
	dir := t.TempDir()
	certFile, keyFile := writeCert(t, dir, "alt.example")
	l, err := NewLoader(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	if n := leafName(t, l); n != "alt.example" {
		t.Fatalf("got %s", n)
	}
	// Erneuerung: neue Dateien mit späterer Änderungszeit.
	writeCert(t, dir, "neu.example")
	future := time.Now().Add(time.Minute)
	os.Chtimes(certFile, future, future)
	l.checked = time.Time{} // Prüfintervall überspringen
	if n := leafName(t, l); n != "neu.example" {
		t.Fatalf("nach Erneuerung: %s", n)
	}
	// Kaputte Datei: das bisherige Zertifikat bleibt.
	os.WriteFile(certFile, []byte("kaputt"), 0o600)
	later := future.Add(time.Minute)
	os.Chtimes(certFile, later, later)
	l.checked = time.Time{}
	if n := leafName(t, l); n != "neu.example" {
		t.Fatalf("bei kaputter Datei: %s", n)
	}
}

func TestNewLoaderMissingFile(t *testing.T) {
	if _, err := NewLoader("/gibt/es/nicht.pem", "/auch/nicht.pem"); err == nil {
		t.Fatal("Fehler erwartet")
	}
}

func TestRedirectToHTTPS(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	h := RedirectToHTTPS("haushalt.example", ok)

	r := httptest.NewRequest("GET", "/report?month=2026-11", nil)
	r.RemoteAddr = "192.168.178.40:51234"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != "https://haushalt.example/report?month=2026-11" {
		t.Errorf("iPhone: %d %s", w.Code, w.Header().Get("Location"))
	}

	for _, addr := range []string{"127.0.0.1:40000", "[::1]:40000"} {
		r = httptest.NewRequest("GET", "/healthz", nil)
		r.RemoteAddr = addr
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 204 {
			t.Errorf("%s (Health-Check) wurde umgeleitet: %d", addr, w.Code)
		}
	}
}
