# Haushalts-App

Eine selbst gehostete Haushalts-App (Konten, Ausgaben/Einnahmen, Aktien/ETFs,
sonstige Assets, Kassenzettel-Scan) für den Betrieb auf einem Raspberry Pi.
Geschrieben in Go, Datenbank SQLite, Oberfläche über serverseitig gerenderte
HTML-Templates mit htmx.

## Wichtiger Architektur-Hinweis: Auto-Deploy ohne offene Ports

Du wolltest volle Automatisierung: Push → Build → läuft auf dem Pi. Das
Problem dabei: GitHub Actions läuft normalerweise in der Cloud und kann einen
Pi hinter deinem Heimrouter nicht direkt erreichen, ohne dass du einen Port
nach außen öffnest (Sicherheitsrisiko).

**Lösung:** Wir installieren einen sogenannten *selbst-gehosteten Runner*
direkt auf dem Pi. Der Runner baut eine ausgehende Verbindung zu GitHub auf
(wie ein normaler Browser-Tab) und fragt dort nach Arbeit. Es muss also
**kein Port** an deinem Router geöffnet werden. Der Build läuft dann direkt
auf dem Pi (kein Cross-Compiling nötig), und im letzten Schritt startet der
Runner den Dienst neu.

## Schritt 1: Pi vorbereiten

```bash
git clone <dein-repo-url>
cd household-app
chmod +x deploy/setup-pi.sh
./deploy/setup-pi.sh
```

Das Skript installiert Go, Tesseract-OCR (inkl. deutschem Sprachpaket), legt
`/opt/household-app` an und richtet den systemd-Dienst ein (noch gestoppt,
da das Binary erst beim ersten Deploy erscheint).

## Schritt 2: GitHub-Actions-Runner auf dem Pi registrieren

1. Im GitHub-Repo: **Settings → Actions → Runners → New self-hosted runner**
2. Betriebssystem **Linux**, Architektur **ARM64** (Pi 4/5 mit 64-Bit-OS)
   oder **ARM** (32-Bit) auswählen
3. Die dort angezeigten Befehle direkt auf dem Pi ausführen (Download,
   `./config.sh` mit dem angezeigten Token, Label z. B. `raspberrypi`)
4. Als Dienst installieren, damit er beim Neustart automatisch läuft:
   ```bash
   sudo ./svc.sh install
   sudo ./svc.sh start
   ```

Danach siehst du den Runner in GitHub als "Idle" markiert.

## Schritt 3: Erster Push

Sobald du auf `main` pushst, läuft automatisch `.github/workflows/deploy.yml`:
Tests → Build → Dienst stoppen → neues Binary einspielen → Dienst starten →
Health-Check. Die App ist danach unter `http://<pi-ip>:8080` erreichbar.

## HTTPS (für Push-Nachrichten aufs iPhone)

Push-Nachrichten verlangt iOS nur von Web-Apps mit HTTPS. Die App bleibt
dabei nur im Heimnetz/VPN erreichbar, es wird kein Port geöffnet:

1. Auf [duckdns.org](https://www.duckdns.org) anmelden, einen Namen anlegen
   (z. B. `haushalt-abc12`) und den Token kopieren.
2. Auf dem Pi im Repo-Ordner:
   ```bash
   ./deploy/setup-https.sh haushalt-abc12 <token>
   ```
   Das Skript lässt den Namen auf die interne Adresse des Pi zeigen, holt per
   [acme.sh](https://github.com/acmesh-official/acme.sh) ein Zertifikat von
   Let's Encrypt (über einen DNS-Eintrag, erneuert sich automatisch) und
   startet die App neu. Sie läuft dann auf `https://haushalt-abc12.duckdns.org`;
   `http://<pi-ip>:8080` leitet dorthin um.
   Läuft auf dem Pi k3s, gehört Port 443 dem eingebauten Traefik. Das Skript
   erkennt das: Die App lauscht dann intern auf 8443, und Traefik reicht
   Anfragen für den DuckDNS-Namen verschlüsselt an sie durch
   (`deploy/k3s-traefik-passthrough.yaml`). Andere Seiten im Traefik bleiben
   unberührt. Ist 443 anders belegt, läuft die App auf `:8443` in der Adresse.
3. Fritzbox: Heimnetz → Netzwerk → Netzwerkeinstellungen → DNS-Rebind-Schutz →
   den Namen als Ausnahme eintragen, und dem Pi eine feste IP geben.
4. iPhone: die neue Adresse in Safari öffnen und die App neu zum
   Home-Bildschirm hinzufügen.

Eine eigene Domain geht genauso, wenn ihr DNS-Anbieter von acme.sh
unterstützt wird; dann im Skript `dns_duckdns` ersetzen.

## Backups

Die Datenbank wird **jede Nacht um ca. 3 Uhr** gesichert und zusätzlich
**vor jedem Deploy** (bevor neue Migrationen laufen). Die Backups liegen
gzip-komprimiert unter `/opt/household-app/backups/` und werden nach 30 Tagen
gelöscht. Jede Kopie wird vor dem Speichern auf Integrität geprüft.

**Einmalig einrichten** (auf einem Pi, der schon läuft; bei einer
Neuinstallation erledigt das `setup-pi.sh`). Wichtig: **bevor** der erste
Deploy mit Backup-Schritt läuft, sonst bricht der Deploy mit
„sqlite3 fehlt" ab. Das Skript liegt im Arbeitsordner des Runners
(z. B. `~/actions-runner/_work/<repo>/<repo>/`) oder in einem eigenen Klon:

```bash
cd <ordner-mit-dem-repo> && git pull
./deploy/setup-backup.sh
```

Danach den fehlgeschlagenen Deploy in GitHub Actions über „Re-run jobs"
erneut starten.

**Nützliche Befehle:**

```bash
/opt/household-app/backup.sh                      # Backup sofort von Hand
ls -lh /opt/household-app/backups                 # vorhandene Backups
systemctl list-timers household-app-backup.timer  # wann läuft das nächste?
journalctl -u household-app-backup -n 20          # Log der letzten Läufe
```

**Wiederherstellen:**

```bash
/opt/household-app/restore-backup.sh                                   # Backups auflisten
/opt/household-app/restore-backup.sh /opt/household-app/backups/app-2026-11-13_030512.db.gz
```

Das Skript prüft das Backup, fragt nach, sichert die aktuelle Datenbank als
`app.db.vor-restore-<Zeit>`, stoppt die App, spielt das Backup ein und startet
sie wieder.

**Wichtig:** Die Backups liegen auf derselben SD-Karte wie die Datenbank. Sie
schützen vor Bedienfehlern, missglückten Updates und einer beschädigten
Datenbank, **nicht** vor einem Ausfall der SD-Karte. Dafür kann `backup.sh`
jedes Backup zusätzlich auf einen USB-Stick und/oder in die Cloud kopieren.
Ob das klappt, zeigt die App unter **Einstellungen → Backups**.

Die Einstellungen stehen in `/opt/household-app/backup.conf` (wird bei
Deploys nicht überschrieben; Vorlage: `deploy/backup.conf.example`):

```bash
cp deploy/backup.conf.example /opt/household-app/backup.conf   # falls noch nicht da
nano /opt/household-app/backup.conf
```

**USB-Stick** (einmalig):

```bash
lsblk -f                                  # Stick finden, z. B. sda1, UUID notieren
sudo mkdir -p /mnt/haushalt-backup
# Beim Start automatisch einhängen; "nofail", damit der Pi auch ohne Stick startet:
echo 'UUID=<uuid> /mnt/haushalt-backup auto nofail,uid=pi,gid=pi 0 0' | sudo tee -a /etc/fstab
sudo mount -a
touch /mnt/haushalt-backup/.haushalt-backup   # Markierung: hier darf gesichert werden
```

Bei `uid`/`gid` deinen Benutzernamen einsetzen (bei ext4-formatierten Sticks
die beiden Optionen weglassen und stattdessen
`sudo chown pi: /mnt/haushalt-backup`). Dann in `backup.conf`
`BACKUP_COPY_DIR=/mnt/haushalt-backup` setzen. Die Markierungsdatei sorgt
dafür, dass bei abgezogenem Stick nicht still auf die SD-Karte darunter
geschrieben wird.

**Cloud** (optional, über [rclone](https://rclone.org)):

```bash
sudo apt-get install -y rclone
rclone config    # Ziel einrichten (z. B. Google Drive, OneDrive, pCloud),
                 # darauf ein "crypt"-Ziel, damit die Daten verschlüsselt hochgehen
```

Dann in `backup.conf` z. B. `BACKUP_RCLONE_REMOTE=haushalt-crypt:` setzen.
Das Passwort des crypt-Ziels unbedingt zusätzlich woanders notieren, ohne
lassen sich die Backups nicht wiederherstellen.

**Testen:** `/opt/household-app/backup.sh` von Hand starten. Die letzte Zeile
nennt das Ergebnis der Kopien, die Einstellungen der App zeigen es ebenfalls.
Zum Wiederherstellen eine Kopie vom Stick/aus der Cloud nach
`/opt/household-app/backups/` legen und `restore-backup.sh` wie oben nutzen.

## Als App aufs iPhone

Safari öffnen, die Adresse des Pi aufrufen (unterwegs über das
Fritzbox-VPN), dann Teilen-Knopf → „Zum Home-Bildschirm". Die App heißt
dort „Haushalt", startet ohne Adressleiste und bleibt 30 Tage angemeldet.
Die Anmeldung gilt getrennt von Safari, du meldest dich also in der App
einmal neu an.

## Lokale Entwicklung (auf deinem PC)

```bash
make tidy    # Abhängigkeiten laden (einmalig, braucht Internet)
make run     # Server lokal starten auf :8080
make test    # Tests und Codeprüfung
```

## Projektstruktur

```
cmd/server/       Einstiegspunkt (main.go)
internal/db/      Datenbankverbindung + Migrationen
internal/models/  Datenstrukturen
internal/handlers/HTTP-Handler (Seiten-Logik)
migrations/       SQL-Migrationen, werden beim Start automatisch ausgeführt
web/templates/    HTML-Seiten
web/static/       CSS
deploy/           systemd-Units, Einrichtungs- und Backup-Skripte für den Pi
.github/workflows/deploy.yml   CI/CD-Pipeline
```

## Aktueller Stand & nächste Schritte

Fertig:

- Login/Mehrbenutzer (bcrypt + Sessions); nach 5 falschen Passwörtern wird
  die Anmeldung für den Namen bzw. das Gerät gesperrt (1 Min., dann doppelt
  so lange, max. 1 Std.), optional mit Push-Nachricht
- Konten, Buchungen, Umbuchungen, Kategorien und Kategorie-Regeln
- CSV-Export/-Import
- Aktien/ETF-Depot mit Kursabfrage (Yahoo Finance): mehrere Depots (z. B. Saxo,
  WillBe), Umrechnung in CHF, ISIN-Suche, Abgleich mit der Broker-Anzahl
- Kurse: werden beim Seitenaufruf geholt und 15 Minuten gemerkt; „Kurse
  aktualisieren" holt sofort neu, jede Position zeigt, von wann ihr Kurs ist
- Tagesveränderung je Position und fürs ganze Depot (seit Vortagesschluss);
  die 1T-Kurve startet beim Vortagesschluss (gestrichelte Linie)
- Rendite je Zeitraum über der Depot-Kurve (1T bis Max), Käufe/Sparpläne im
  Zeitraum werden als Einzahlung herausgerechnet
- Depot-Aufteilung als Ring-Diagramm nach ETF, Region und Handelswährung;
  die Region wird aus dem ETF-Namen vorgeschlagen und ist je Position änderbar
- Sparpläne: monatlicher CHF-Betrag, aufgeteilt auf ETFs, werden automatisch
  gebucht (auch verpasste Termine), optional mit Kontobelastung
- Sonstige Assets (Immobilie, Fahrzeug, Säule 3a, Bargeld, Schulden, …)
  mit Wertverlauf
- Total Vermögen und Vermögensentwicklung = Konten + Depots + sonstige Assets
- Diagramme: Vermögens- und Depotverlauf
- Analyse-Seite pro Monat: senkrechtes Sankey (Einnahmen → Kategorien und
  Sparen, mit Anteil in %), Karten für Ausgaben, Sparen (mit Sparquote) und
  Einnahmen mit Verlauf der letzten 6 Monate; Kategorien als Kacheln, die
  aufgeklappt die Buchungen zeigen. Grafiken als SVG direkt vom Server
- Nächtliches Datenbank-Backup auf dem Pi inkl. Wiederherstellung, optional
  mit Kopie auf USB-Stick/Cloud; Status in den Einstellungen
- Handytaugliches Layout mit Dunkelmodus
- Chart.js und htmx liegen in fester Version in `web/static/vendor/` (kein
  CDN, Updates bewusst per Austausch der Datei)
- Buchungen bearbeiten (Salden werden automatisch korrigiert), Konten
  umbenennen und Saldo mit der Bank abgleichen
- Daueraufträge (monatlich, vierteljährlich, halbjährlich, jährlich), werden
  automatisch am Termin gebucht (Termine vor dem Anlegen werden nicht nachgebucht)
- Dauerauftrag-Vorschläge: erkennt in den Buchungen der letzten 13 Monate
  monatliche/vierteljährliche Zahlungen mit festem Betrag (Miete, Lohn, Abos),
  übernimmt sie per Knopfdruck und meldet geänderte Beträge (auch bei
  bestehenden Daueraufträgen)
- Daueraufträge und Sparpläne: Termine an Wochenenden und Schweizer
  Bankfeiertagen werden erst am nächsten Werktag gebucht
- Konto samt Buchungen löschen; „Neu anfangen" löscht alle Finanzdaten
  (Logins bleiben) und legt vorher eine Sicherheitskopie neben die Datenbank
- Als App auf dem Homescreen installierbar (Icon, Vollbild)
- Bereiche auf Start- und Depot-Seite einklappbar (Zustand pro Gerät gemerkt);
  der +-Knopf auf dem Handy öffnet ein Menü: Ausgabe, Einnahme, Umbuchung,
  Quittung, Dauerauftrag, Depot-Kauf, Sparplan, Asset, Kontoauszug
- ISIN-Suche mit Rückfall über OpenFIGI (für ISINs, die Yahoo nicht kennt)
- Sparpläne bearbeiten; Sparpläne kaufen erst ab dem Tag des Anlegens
- WIR-Kontoauszug (PDF „Kontobewegungen") importieren: Vorschau mit
  Kategorie per Regel, Umbuchung auf ein anderes Konto wählbar, Saldo-Kontrolle
  gegen den Auszug; schon importierte (Auftragsnummer) und vermutlich schon von
  Hand erfasste Buchungen werden erkannt
- Import-Vorschau: „Regel merken" legt aus einer Kategorie direkt eine
  Kategorie-Regel an (Stichwort wird vorgeschlagen)
- Quittung scannen (Neue Buchung oder +-Menü): Foto → Tesseract auf dem Pi →
  Betrag, Datum, Händler und Kategorie (per Regel) werden ins Formular
  eingetragen; du prüfst und buchst. Das Foto wird nicht gespeichert. Braucht
  `tesseract-ocr` und `tesseract-ocr-deu` (installiert `setup-pi.sh`)

- HTTPS über DuckDNS + Let's Encrypt (nur im Heimnetz/VPN), siehe Abschnitt „HTTPS"
- Push-Nachrichten aufs iPhone (Einstellungen → Benachrichtigungen, je Art
  abschaltbar): Fehler bei Daueraufträgen/Sparplänen, automatische Buchungen,
  Backup-Probleme, Monatsabschluss am 1., Erinnerungen (Kontoauszug-Import,
  Asset-Werte). Braucht HTTPS und die App vom Home-Bildschirm (iOS 16.4+)

Offen:

- Budgets pro Kategorie
