#!/usr/bin/env bash
# Richtet HTTPS für die Haushalts-App ein – nur im Heimnetz/VPN erreichbar,
# es wird kein Port nach außen geöffnet.
#
#   ./deploy/setup-https.sh <duckdns-name> <duckdns-token>
#
# z. B. ./deploy/setup-https.sh haushalt-abc12 xxxxxxxx-xxxx-...
#
# Ablauf: Der DuckDNS-Name zeigt auf die interne Adresse des Pi. Das
# Zertifikat holt acme.sh bei Let's Encrypt über einen DNS-Eintrag (keine
# offene Firewall nötig) und erneuert es automatisch. Die App liest das
# erneuerte Zertifikat selbst neu ein.
set -euo pipefail

SUB="${1:-}"
TOKEN="${2:-}"
if [ -z "$SUB" ] || [ -z "$TOKEN" ]; then
    echo "Aufruf: $0 <duckdns-name ohne .duckdns.org> <duckdns-token>" >&2
    exit 1
fi
SUB="${SUB%.duckdns.org}"
HOST="$SUB.duckdns.org"
APP_DIR=/opt/household-app
TLS_DIR="$APP_DIR/tls"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

IP="$(hostname -I | awk '{print $1}')"
echo "== DuckDNS: $HOST → $IP (interne Adresse des Pi) =="
RESULT="$(curl -fsS "https://www.duckdns.org/update?domains=$SUB&token=$TOKEN&ip=$IP")"
if [ "$RESULT" != "OK" ]; then
    echo "DuckDNS hat \"$RESULT\" geantwortet – Name oder Token prüfen." >&2
    exit 1
fi

echo "== acme.sh installieren (falls nötig) =="
ACME="$HOME/.acme.sh/acme.sh"
if [ ! -x "$ACME" ]; then
    curl -fsSL https://get.acme.sh | sh
fi
"$ACME" --set-default-ca --server letsencrypt

echo "== Zertifikat holen (dauert gut eine Minute) =="
export DuckDNS_Token="$TOKEN"
# Exit-Code 2 heißt: Zertifikat ist noch gültig, nichts zu tun.
"$ACME" --issue --dns dns_duckdns -d "$HOST" --dnssleep 90 || [ $? -eq 2 ]

mkdir -p "$TLS_DIR"
chmod 700 "$TLS_DIR"
"$ACME" --install-cert -d "$HOST" \
    --key-file "$TLS_DIR/key.pem" \
    --fullchain-file "$TLS_DIR/cert.pem"

# Port 443: Läuft k3s mit Traefik, gehört 443 dem Traefik (er fängt den
# Verkehr per Firewall-Regel ab). Dann lauscht die App intern auf 8443 und
# Traefik reicht Anfragen für unseren Namen verschlüsselt durch.
TLS_PORT=443
PUBLIC="$HOST"
if command -v k3s >/dev/null && sudo k3s kubectl get svc -n kube-system traefik >/dev/null 2>&1; then
    echo "== k3s-Traefik belegt Port 443: Weiterleitung für $HOST einrichten =="
    TLS_PORT=8443
    sed -e "s/__HOST__/$HOST/g" -e "s/__IP__/$IP/g" "$SCRIPT_DIR/k3s-traefik-passthrough.yaml" \
        | sudo k3s kubectl apply -f -
elif sudo ss -tlnH 'sport = :443' | grep -q .; then
    echo "!! Port 443 ist schon belegt (siehe 'sudo ss -tlnp | grep :443')."
    echo "   Die App nutzt deshalb Port 8443: https://$HOST:8443"
    TLS_PORT=8443
    PUBLIC="$HOST:8443"
fi

echo "== App-Einstellungen schreiben =="
cat > "$APP_DIR/app.env" <<CONF
APP_TLS_CERT=$TLS_DIR/cert.pem
APP_TLS_KEY=$TLS_DIR/key.pem
APP_TLS_ADDR=:$TLS_PORT
APP_PUBLIC_HOST=$PUBLIC
CONF

echo "== Dienst aktualisieren und neu starten =="
sudo cp "$SCRIPT_DIR/household-app.service" /etc/systemd/system/household-app.service
sudo sed -i "s/^User=.*/User=$(whoami)/" /etc/systemd/system/household-app.service
sudo systemctl daemon-reload
sudo systemctl restart household-app
sleep 2
curl -fsS http://localhost:8080/healthz >/dev/null && echo "App läuft."

cat <<DONE

Fertig. Prüfen (sollte 200 ausgeben, sobald Schritt 1 erledigt ist):
   curl -s https://$PUBLIC/healthz -o /dev/null -w "%{http_code}\\n"

Noch zwei Schritte:

1. Fritzbox: Heimnetz → Netzwerk → Netzwerkeinstellungen → DNS-Rebind-Schutz
   → „$HOST" als Ausnahme eintragen. Sonst blockiert die Fritzbox den Namen,
   weil er auf eine interne Adresse zeigt.
   Am besten gibst du dem Pi dort auch eine feste IP (Heimnetz → Netzwerk →
   Pi → „Diesem Netzwerkgerät immer die gleiche IPv4-Adresse zuweisen").

2. iPhone: https://$PUBLIC in Safari öffnen, die alte App vom Home-Bildschirm
   löschen und neu hinzufügen (Teilen → „Zum Home-Bildschirm").
DONE
