# Installation

Diese Seite führt dich vom leeren Ordner zum laufenden Server mit einem Admin-Konto. Dafür brauchst du zwei Dateien und einen Befehl.

## Voraussetzungen

- Ein Linux-Rechner mit Docker und Docker Compose.
- Ein 64-Bit-Prozessor: amd64 oder arm64. Ein Raspberry Pi 5 funktioniert.
- Ein Ordner mit deiner Musik.
- Platz für die Datenbank und einen Zwischenspeicher (umgewandelte Songs belegen standardmäßig bis zu 2 GB).

## Die zwei Dateien anlegen

Lege einen Ordner an, zum Beispiel `fjolka`, und darin diese zwei Dateien.

`compose.yaml`:

```yaml
services:
  fjolka:
    image: ghcr.io/jeansy91/fjolka:0.4
    restart: unless-stopped
    depends_on:
      postgres:
        condition: service_healthy
    environment:
      FJOLKA_DATABASE_URL: postgres://fjolka:${POSTGRES_PASSWORD}@postgres:5432/fjolka
      FJOLKA_SECRET_KEY: ${FJOLKA_SECRET_KEY:-}
    ports:
      - "8090:8090"
    volumes:
      - /srv/music:/music:ro   # dein Musikordner
      - cache:/cache

  postgres:
    image: pgvector/pgvector:pg17
    restart: unless-stopped
    environment:
      POSTGRES_USER: fjolka
      POSTGRES_PASSWORD: ${POSTGRES_PASSWORD:?set POSTGRES_PASSWORD in .env}
      POSTGRES_DB: fjolka
    volumes:
      - postgres:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U fjolka -d fjolka"]
      interval: 5s
      timeout: 3s
      retries: 20

volumes:
  postgres:
  cache:
```

`.env`:

```sh
# openssl rand -hex 24
POSTGRES_PASSWORD=durch-ein-langes-zufaelliges-passwort-ersetzen
# openssl rand -base64 32
FJOLKA_SECRET_KEY=durch-die-ausgabe-ersetzen
```

Erzeuge beide Werte mit den Befehlen aus den Kommentaren. Das Datenbankpasswort ist Teil einer URL, nimm deshalb nur Buchstaben und Ziffern. Ein `/` oder `@` darin verhindert, dass der Server startet. Darum steht im Befehl `-hex`.

`FJOLKA_SECRET_KEY` verschlüsselt gespeicherte Passwörter für Handy-Apps und Download-Clients. Er ist freiwillig: Ohne ihn erzeugt Fjolka selbst einen Schlüssel und legt ihn in der Datenbank ab. Mit eigenem Schlüssel ist es sicherer. Bewahre ihn bei deinen Sicherungen auf.

> **Hinweis:** Eine Variable aus `.env` kommt nur bei Fjolka an, wenn die `compose.yaml` sie unter `environment` weitergibt. Siehe [Konfiguration](configuration.md#wie-einstellungen-beim-server-ankommen).

## Starten und das Admin-Konto anlegen

1. Starte die Dienste:

   ```sh
   docker compose up -d
   ```

2. Lies das Einrichtungs-Token aus dem Log:

   ```sh
   docker compose logs fjolka
   ```

   Suche nach `SETUP NOT FINISHED` und dem Wert `setup_token=`.

3. Öffne `http://dein-server:8090`. Gib **Einrichtungs-Token**, **Benutzername** und ein **Passwort** mit mindestens 8 Zeichen ein und drücke **Konto anlegen**.

![Ersteinrichtung mit Einrichtungs-Token](../../screenshots/setup-de.png)

Das erste Einlesen des Musikordners beginnt schon beim Start des Servers. Weiter geht es mit [Erste Schritte](first-steps.md).

Das Token beweist, dass du das Server-Log lesen kannst. So kann niemand Fremdes, der die Seite findet, deinen Server übernehmen. Solange es kein Konto gibt, entsteht bei jedem Neustart ein neues Token. Du kannst auch:

- mit `FJOLKA_SETUP_TOKEN` ein eigenes Token setzen (mindestens 16 Zeichen, Bindestriche und Leerzeichen zählen nicht), oder
- mit `FJOLKA_ADMIN_USER` und `FJOLKA_ADMIN_PASSWORD` den Admin beim Start anlegen.

Trage diese Zeilen unter `environment` des Dienstes `fjolka` ein.

## Image-Tags

Die Images liegen unter `ghcr.io/jeansy91/fjolka`.

| Tag | Was du bekommst |
|-----|-----------------|
| `0.4.0` | Genau diese Version |
| `0.4` | Fehlerkorrekturen innerhalb von 0.4 |
| `latest` | Die neueste veröffentlichte Version |
| `edge` | Den aktuellen Entwicklungsstand |

Nimm `0.4`. Die Version liegt unter 1.0, eine neue Nebenversion kann deshalb inkompatible Änderungen bringen. Siehe [Sicherung und Updates](backup-and-updates.md#auf-eine-neue-nebenversion-wechseln).

## Musikordner: nur lesen oder beschreibbar

Ersetze `/srv/music` durch deinen Ordner.

- **Nur lesen** (`:ro`): reicht zum Hören, Suchen, für Mixe und Playlists. Fjolka kann deine Dateien nicht ändern. Das ist der sichere Anfang.
- **Beschreibbar** (`:ro` entfernen): nötig, um Downloads einzusortieren, um die [Bibliothek aufzuräumen](cleanup.md) und um [Künstlerdateien](metadata.md) zu schreiben. Sichere vorher deine Musik.

Für Downloads bindest du zusätzlich den Ordner deines Download-Clients ein, standardmäßig als `/downloads`. Siehe [Downloads](downloads.md).

## Ordnerrechte

Der Container läuft als Benutzer `fjolka` mit der Benutzer-ID 1000, nicht als root. Eine Einstellung `PUID` oder `PGID` gibt es nicht.

- Zum Hören muss Benutzer 1000 den Musikordner lesen können.
- Zum Schreiben muss Benutzer 1000 darin schreiben dürfen. Zum Beispiel:

  ```sh
  sudo chown -R 1000:1000 /srv/music
  ```

Prüfe vorher die Besitzrechte, wenn andere Programme dieselben Dateien nutzen. Eine Zugriffsliste ist eine Alternative, die den Besitzer nicht ändert: `sudo setfacl -R -m u:1000:rwX -m d:u:1000:rwX /srv/music`.

Um die benannten Volumes `cache` und `postgres` musst du dich nicht kümmern.

## Aus dem Quellcode bauen

```sh
git clone https://github.com/Jeansy91/fjolka.git
cd fjolka
cp .env.example .env
```

Setze in `.env` die Variable `MUSIC_DIR` auf deinen Musikordner und `POSTGRES_PASSWORD` (wieder nur Buchstaben und Ziffern). Dann:

```sh
docker compose up -d --build
```

Diese `compose.yaml` baut das Image selbst. Sie gibt mehr Variablen weiter als das Beispiel oben und enthält den optionalen [Retusche-Dienst](cover-check.md). Ein selbst gebautes Image enthält die [Android-App](playback.md#android-app) nicht.

## Bevor du den Server nach außen öffnest

Fjolka hat kein eigenes TLS. Leite Port 8090 nicht in deinem Router weiter. Nutze einen [Reverse-Proxy mit HTTPS](reverse-proxy.md) oder ein VPN, und veröffentliche nie den Datenbankport.
