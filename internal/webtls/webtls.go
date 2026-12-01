// Package webtls lädt das HTTPS-Zertifikat aus Dateien (von acme.sh
// erneuert, siehe deploy/setup-https.sh) und liest es neu ein, sobald sich
// die Dateien ändern – ohne Neustart der App.
package webtls

import (
	"crypto/tls"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Loader liefert das jeweils aktuelle Zertifikat.
type Loader struct {
	certFile, keyFile string

	mu      sync.Mutex
	cert    *tls.Certificate
	modTime time.Time
	checked time.Time
}

// NewLoader lädt das Zertifikat einmal sofort, damit Fehler beim Start
// auffallen.
func NewLoader(certFile, keyFile string) (*Loader, error) {
	l := &Loader{certFile: certFile, keyFile: keyFile}
	if _, err := l.load(); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *Loader) load() (*tls.Certificate, error) {
	info, err := os.Stat(l.certFile)
	if err != nil {
		return nil, err
	}
	if l.cert != nil && !info.ModTime().After(l.modTime) {
		return l.cert, nil
	}
	c, err := tls.LoadX509KeyPair(l.certFile, l.keyFile)
	if err != nil {
		return nil, err
	}
	l.cert, l.modTime = &c, info.ModTime()
	return l.cert, nil
}

// GetCertificate ist für tls.Config; prüft höchstens einmal pro Minute, ob
// ein erneuertes Zertifikat vorliegt. Klappt das Neuladen nicht (z. B.
// Datei gerade halb geschrieben), bleibt das bisherige in Gebrauch.
func (l *Loader) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if time.Since(l.checked) > time.Minute {
		l.checked = time.Now()
		if c, err := l.load(); err == nil {
			return c, nil
		}
	}
	return l.cert, nil
}

// TLSConfig ist eine Konfiguration mit diesem Zertifikat.
func (l *Loader) TLSConfig() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: l.GetCertificate}
}

// RedirectToHTTPS leitet Aufrufe über HTTP auf https://host um. Aufrufe vom
// Pi selbst (Health-Check des Deploys, Backups) laufen unverändert weiter.
func RedirectToHTTPS(host string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isLoopback(r.RemoteAddr) || host == "" {
			next.ServeHTTP(w, r)
			return
		}
		target := "https://" + host + r.URL.RequestURI()
		http.Redirect(w, r, target, http.StatusMovedPermanently)
	})
}

func isLoopback(remoteAddr string) bool {
	h, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		h = remoteAddr
	}
	ip := net.ParseIP(strings.Trim(h, "[]"))
	return ip != nil && ip.IsLoopback()
}
