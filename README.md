# MoneyTrack

Haushaltsbuch für die ganze Familie: ein einziges Programm mit eingebauter SQLite-Datenbank und Weboberfläche, das sich selbst aktualisiert.

- **Monate:** Eingänge und Ausgänge erfassen, nach Kategorien ordnen, sortieren und filtern. Jeder Monat hat sein eigenes Sankey-Diagramm.
- **Verträge:** werden automatisch gebucht. Die Übersicht zeigt, welcher Anteil der festen Kosten auf welche Kategorie entfällt. Aus Laufzeit und Frist berechnet MoneyTrack, bis wann du kündigen musst. Preisänderungen gelten ab einem Tag deiner Wahl, und ein Preis lässt sich in Posten aufteilen (Kaltmiete, Nebenkosten). Ein vorhandener Ausgang lässt sich als Vertrag markieren.
- **Töpfe:** Sparziele mit Betrag und Termin, zum Beispiel eine Klassenfahrt. MoneyTrack zeigt, was noch fehlt und wie viel du dafür im Monat zurücklegen solltest.
- **Aufgaben:** mit Fälligkeit, Erinnerung und Zuständigkeit, zum Beispiel „Strom kündigen“.
- **Familie:** mehrere Konten mit den Rollen Verwaltung, Mitglied und Nur ansehen. Einträge können privat sein.
- **Anmeldung:** mit Benutzername und Passwort, in der App auf SSO (OpenID Connect) umstellbar.
- **Handy:** als App installierbar (PWA), mit Push-Benachrichtigungen.
- **Backup:** nach Zeitplan, lokal und auf S3, Wiederherstellung in der App.

## Installation mit Coolify

1. Neue Ressource → *Public Repository* (oder über deine GitHub-App) → dieses Repository, Branch `main`.
2. Als Build Pack **Docker Compose** wählen und eine Domain mit `https://` eintragen. HTTPS ist Pflicht für die App-Installation und Push.
3. Unter *Environment Variables* `ADMIN_USERNAME` und `ADMIN_PASSWORD` (mindestens 10 Zeichen) setzen. Ohne diese Angaben legt der erste Besucher das Verwaltungskonto an.
4. Deploy.

Alle Daten liegen im Volume `moneytrack-data` unter `/data`. Mit dem Build Pack *Dockerfile* musst du selbst einen dauerhaften Speicher für `/data` anlegen, sonst sind die Daten beim nächsten Deploy weg. Betreibe immer nur eine Instanz pro Volume.

## Ohne Docker

```sh
make build      # braucht Go 1.27 und Node 22
./moneytrack    # http://localhost:8080, Daten in ./data
```

Fertige Programme für Linux und macOS gibt es unter *Releases*.

## Updates

*Mehr → App und Updates* sucht nach neuen GitHub-Releases und installiert sie, auf Wunsch jede Nacht automatisch. Ablauf: Backup, Download, Prüfsumme, Probelauf, Neustart.

Das Update liegt in `/data/bin` und übersteht damit auch das Neuerstellen des Containers. Es läuft immer die neuere Version aus Image und `/data/bin`. Startet ein Update dreimal nicht, läuft wieder die Version aus dem Image.

Neue Version veröffentlichen: Nummer in `VERSION` erhöhen und auf `main` pushen. GitHub Actions testet, baut und veröffentlicht das Release.

## Auf SSO umstellen

1. *Mehr → Anmeldung und SSO*: SSO einschalten, die angezeigte Weiterleitungs-URL beim Anbieter eintragen, Zugangsdaten speichern.
2. *Mehr → Konto*: eigenes Konto mit SSO verbinden. Die anderen machen das genauso, oder du lässt Konten per Benutzername zuordnen.
3. „Nur noch SSO erlauben“ einschalten.

Falls der Anbieter ausfällt, schaltet dieser Befehl im Container den Passwort-Login wieder ein:

```sh
moneytrack reset-password anna
```

## Backup

Backups enthalten die komplette Datenbank, also auch private Einträge sowie die Zugangsdaten für S3 und SSO. Der Bucket darf nicht öffentlich sein. Private Einträge sind in der App für andere unsichtbar, aber nicht verschlüsselt: Wer Zugriff auf den Server oder die Backups hat, kann sie lesen.

Wiederherstellen geht in der App oder im Container (danach neu starten):

```sh
moneytrack restore /data/backups/moneytrack-20260101-030000.db.gz
```

## Umgebungsvariablen

| Variable | Standard | Bedeutung |
| --- | --- | --- |
| `DATA_DIR` | `data` (Docker: `/data`) | Ordner für Datenbank, Backups und Updates |
| `PORT` / `LISTEN_ADDR` | `8080` / `:8080` | Port oder vollständige Adresse |
| `APP_URL` | aus der Anfrage | Öffentliche Adresse, falls sie falsch erkannt wird |
| `TRUST_PROXY` | `false` (Docker: `true`) | `X-Forwarded-*` auswerten. Nur hinter einem Reverse Proxy einschalten |
| `TZ` | Docker: `Europe/Berlin` | Zeitzone für Buchungen und Erinnerungen |
| `ADMIN_USERNAME`, `ADMIN_PASSWORD` | leer | Erstes Konto beim allerersten Start |
| `UPDATE_REPO`, `UPDATE_TOKEN` | `eggtron/moneytrack`, leer | Quelle für Updates, Token nur für private Repositories |

## Entwicklung

`make dev` startet das Backend, `npm run dev` in `web/` das Frontend mit Live-Reload, `make test` die Tests.
