# Coretube

Selbst gehostete Mediensammlung: Profilen auf YouTube, TikTok und Instagram folgen, neue Beiträge automatisch laden und in einem eigenen Feed ansehen. Für das Smartphone gebaut, als Web-App installierbar.

- **Abos** mit eigenem Intervall, Bereichen (Videos, Shorts, Reels, Stories …), Qualität und Titelfilter
- **Eigene Fotos und Videos** vom Gerät zu einem Abo hinzufügen
- **Einzelne Links** laden: Video, ohne Ton oder nur Ton; Fotostrecken samt Musik
- **Feed** nach Profil, Plattform und Art filtern, sortieren, durchsuchen; Vollbildansicht zum Wischen
- **Einzelbild-Modus**: Videos Bild für Bild ansehen, vergrößern, aufhellen, schärfen, entrauschen und Snapshots speichern, die mit ihrem Video verknüpft bleiben
- **KI-Schärfung für Standbilder und Snapshots**: bis zu 4× größer, in drei Stufen von „Schnell“ (Sekunden) bis „Kräftig“ (ein bis drei Minuten), Gesichter mit GFPGAN. Läuft nur auf dem eigenen Server, ohne Grafikkarte. Das Original bleibt erhalten. Braucht etwa 1 GB freien Arbeitsspeicher und lädt einmalig bis zu 475 MB nach `/data/ai`
- **Alben und Favoriten**, auch für mehrere Medien auf einmal
- **Speicher** auf dem Server oder in S3 (z. B. Hetzner), mit Verbindungstest und Umzug in beide Richtungen
- **Anmeldung** mit Passwort, 2FA (TOTP) und Passkeys; mehrere Benutzer mit getrennten Sammlungen

## Installation mit Coolify

1. Neue Ressource → dieses Repository → Build Pack **Docker Compose**.
2. Domain für den Dienst `coretube` festlegen (Port 8080, HTTPS). Passkeys funktionieren nur mit HTTPS und gelten für genau diese Domain.
3. Deployen und mit `admin` anmelden. Das Passwort steht unter *Environment Variables* als `SERVICE_PASSWORD_ADMIN`.
4. In der App das Passwort ändern und 2FA oder einen Passkey einrichten.

Alle Daten liegen im Volume `coretube-data` (`/data`). Es gehört ins Backup: Dort liegen auch die Datenbank und der Schlüssel `secret.key`, ohne den gespeicherte Zugangsdaten nicht mehr lesbar sind.

## Lokal mit Docker

```bash
docker compose -f docker-compose.yml -f docker-compose.local.yml up --build
```

Ohne `SERVICE_PASSWORD_ADMIN` in der Umgebung zeigt das Log einen Setup-Code, mit dem unter http://localhost:8080 das Admin-Konto angelegt wird.

## Wenn eine Plattform nicht mehr funktioniert

Alles davon geht in der App unter *Einstellungen*, ohne neues Deployment:

1. **Engines**: yt-dlp und gallery-dl aktualisieren, auf Nightly wechseln oder zu einer älteren Version zurückkehren. Standardmäßig läuft das täglich automatisch.
2. **Plattformen**: Cookies erneuern, Proxy setzen, zusätzliche Argumente angeben, Reihenfolge der Engines ändern und das Ergebnis testen.

Instagram verlangt Cookies eines angemeldeten Kontos. YouTube blockiert Adressen von Rechenzentren häufig („not a bot“); dann helfen Cookies oder ein Proxy.

## Umgebungsvariablen

| Variable | Bedeutung |
| --- | --- |
| `ADMIN_USERNAME`, `ADMIN_PASSWORD` | Erstes Konto; wirkt nur, solange es keine Benutzer gibt |
| `PUBLIC_URL` | Öffentliche Adresse, falls der Proxy den Host-Header ändert |
| `CORETUBE_SECRET` | Schlüssel für gespeicherte Zugangsdaten statt `/data/secret.key`; danach nicht mehr ändern |
| `DATA_DIR`, `ENGINES_DIR`, `PORT` | Im Image gesetzt: `/data`, `/opt/engines`, `8080` |

## Entwicklung

Go-Backend mit SQLite, eingebettete Svelte-App. Die Engines laufen als eigene Prozesse.

```
internal/platform   Linkerkennung, Auflisten, Laden je Plattform  ← hier bei API-Änderungen ansetzen
internal/engine     Engines installieren, wechseln, ausführen
internal/worker     Warteschlange, Zeitplan, Speicherumzug
internal/storage    Lokal und S3
internal/server     HTTP-API und Anmeldung
internal/store      Datenbank, Migrationen, Verschlüsselung
web                 Oberfläche
```

Benötigt Go, Node, Python 3, ffmpeg und Deno oder Node als JavaScript-Laufzeit für yt-dlp:

```bash
pip install --target engines/yt-dlp "yt-dlp[default,curl-cffi]" && pip install --target engines/gallery-dl gallery-dl
```

```bash
(cd web && npm ci && npm run build) && ENGINES_DIR=$PWD/engines go run .
```

Für die Oberfläche mit Live-Reload zusätzlich `npm run dev` in `web`. Prüfen mit `go test ./...` und `npm run check`.

## Mitgelieferte Netze

`internal/ai/files/upscale.onnx` ist [Real-ESRGAN](https://github.com/xinntao/Real-ESRGAN) (realesr-general-x4v3, BSD-3-Clause, © Xintao Wang), `faces.onnx` ist [YuNet](https://github.com/opencv/opencv_zoo/tree/main/models/face_detection_yunet) (MIT). Bei Bedarf geladen und auf ihre Prüfsumme geprüft werden:

- [GFPGAN](https://github.com/TencentARC/GFPGAN) 1.4 für Gesichter, Lizenz siehe dort
- [Real-ESRGAN](https://github.com/xinntao/Real-ESRGAN) x4plus für „Natürlich“ (BSD-3-Clause)
- [4x-UltraSharp](https://huggingface.co/Kim2091/UltraSharp) von Kim2091 für „Natürlich“ und „Kräftig“ (CC BY-NC-SA 4.0, nur nicht-kommerziell)
