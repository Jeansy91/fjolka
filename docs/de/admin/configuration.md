# Konfiguration

Fjolka liest seine Einstellungen aus Umgebungsvariablen. Vieles andere stellst du in der Web-App ein. Diese Seite zeigt beides.

## Wie Einstellungen beim Server ankommen

Bei Docker Compose gibt es zwei Dateien. `.env` liefert nur Werte für die `compose.yaml`. Eine Variable erreicht Fjolka nur, wenn sie beim Dienst `fjolka` unter `environment` steht:

```yaml
    environment:
      FJOLKA_METADATA_ONLINE: ${FJOLKA_METADATA_ONLINE:-}
```

Dann trägst du `FJOLKA_METADATA_ONLINE=false` in `.env` ein und führst `docker compose up -d` aus. Ein leerer Wert bedeutet: Standard. Ausnahme sind Variablen mit einem Text als Standard wie `FJOLKA_APPLE_MUSIC_COUNTRY`: Schreibe den Standard in die Zeile (`${FJOLKA_APPLE_MUSIC_COUNTRY:-us,de,gb,fr}`), sonst startet der Server nicht.

In den Tabellen sagt **Weitergegeben**, ob die [compose.yaml aus dem Repository](https://github.com/Jeansy91/fjolka/blob/main/compose.yaml) die Zeile schon enthält. Das Beispiel unter [Installation](installation.md) hat nur `FJOLKA_DATABASE_URL` und `FJOLKA_SECRET_KEY`. Alle anderen Zeilen fügst du selbst hinzu.

Kann Fjolka einen Wert nicht lesen, startet der Server nicht. Im Log stehen `fatal` und der Name der Variable.

## Konten und Datenbank

| Variable | Standard | Weitergegeben | Bedeutung |
|----------|----------|---------------|-----------|
| `FJOLKA_DATABASE_URL` | lokale Datenbank | ja | Verbindung zu PostgreSQL |
| `FJOLKA_ADMIN_USER`, `FJOLKA_ADMIN_PASSWORD` | leer | ja | Legt diesen Admin beim Start an, wenn es noch kein Konto gibt |
| `FJOLKA_SETUP_TOKEN` | zufällig | ja | Token für die Einrichtung im Browser, mindestens 16 Zeichen |
| `FJOLKA_SECRET_KEY` | erzeugt, in der Datenbank | ja | 32 Zufallsbytes in Base64 (`openssl rand -base64 32`); verschlüsselt App-Passwörter und gespeicherte Zugangsdaten |

## Bibliothek und Einlesen

| Variable | Standard | Weitergegeben | Bedeutung |
|----------|----------|---------------|-----------|
| `FJOLKA_MUSIC_DIR` | `/music` | nein | Musikordner im Container |
| `FJOLKA_DOWNLOADS_DIR` | `/downloads` | nein | Wo fertige Downloads gelesen werden; mehrere Ordner durch `:` getrennt; leer schaltet den Import ab |
| `FJOLKA_SCAN_ON_START` | `true` | nein | Beim Start einlesen |
| `FJOLKA_SCAN_INTERVAL` | `1h` | ja | Regelmäßig einlesen, zum Beispiel `30m`; `0` schaltet ab |
| `FJOLKA_SCAN_WORKERS` | Anzahl CPU-Kerne, höchstens 8 | nein | Gleichzeitig gelesene Dateien |

## Netzwerk und Proxy

| Variable | Standard | Weitergegeben | Bedeutung |
|----------|----------|---------------|-----------|
| `FJOLKA_LISTEN` | `:8090` | nein | Adresse, auf der der Server lauscht |
| `FJOLKA_TRUSTED_PROXIES` | Loopback und private Bereiche | ja | Wessen weitergeleitete Header geglaubt werden; `none` für niemanden |
| `FJOLKA_SECURE_COOKIES` | `auto` | ja | `auto`, `true` oder `false` |
| `FJOLKA_CAST_URL` | Adresse der Anfrage | ja | Adresse, von der die vom Server gesteuerten Chromecasts laden |

Siehe [Reverse-Proxy und HTTPS](reverse-proxy.md).

## Wiedergabe und Zwischenspeicher

| Variable | Standard | Weitergegeben | Bedeutung |
|----------|----------|---------------|-----------|
| `FJOLKA_CACHE_DIR` | `/cache` in Docker | nein | Umgewandelte Songs, Vorschaubilder und Cover |
| `FJOLKA_TRANSCODE_CACHE_SIZE` | `2G` | ja | Grenze für umgewandelte Songs (`K`, `M`, `G`, `T`) |
| `FJOLKA_TRANSCODE_WORKERS` | halbe Anzahl CPU-Kerne | nein | Gleichzeitige Umwandlungen |

## Online-Dienste

| Variable | Standard | Weitergegeben | Bedeutung |
|----------|----------|---------------|-----------|
| `FJOLKA_METADATA_ONLINE` | `true` | ja | Abgleich mit MusicBrainz und alles, was darauf aufbaut, etwa Online-Cover, Künstlerinfos, ListenBrainz und Deezer-Suche |
| `FJOLKA_LYRICS_ONLINE` | `true` | ja | Fehlende Songtexte bei LRCLIB suchen |
| `FJOLKA_DEEZER_SEARCH` | `true` | ja | Deezer als zweite Quelle bei der Suche nach Musik außerhalb der Bibliothek |
| `FJOLKA_APPLE_MUSIC` | `true` | ja | Apple Music in der Cover-Auswahl von Hand |
| `FJOLKA_APPLE_MUSIC_COUNTRY` | `us,de,gb,fr` | ja | Stores, die der Reihe nach durchsucht werden |
| `FJOLKA_FANARTTV_KEY` | leer | ja | fanart.tv-Schlüssel für mehr Cover und Künstlerbilder |
| `FJOLKA_LASTFM_KEY` | leer | ja | Last.fm-Schlüssel; ein in der Web-App gespeicherter hat Vorrang |
| `FJOLKA_LISTENBRAINZ_TOKEN` | leer | ja | Optionales Benutzer-Token von ListenBrainz |
| `FJOLKA_MUSICBRAINZ_URL` | `https://musicbrainz.org` | nein | Eigener MusicBrainz-Spiegel |
| `FJOLKA_MUSICBRAINZ_RATE` | `1` | nein | Anfragen pro Sekunde dorthin; `0` heißt ohne Grenze (nur Spiegel) |
| `FJOLKA_LRCLIB_URL` | `https://lrclib.net` | nein | Eigene LRCLIB-Instanz |

## Playlist-Import und Cover-Retusche

| Variable | Standard | Weitergegeben | Bedeutung |
|----------|----------|---------------|-----------|
| `FJOLKA_IMPORT_MAX_UPLOAD` | `200M` | nein | Größter Export, den eine Person hochladen darf, mindestens `1M` |
| `FJOLKA_RETOUCH_URL` | leer | ja | Adresse des Retusche-Dienstes, zum Beispiel `http://retouch:8091` |

## Variablen, die nur compose.yaml nutzt

| Variable | Bedeutung |
|----------|-----------|
| `POSTGRES_PASSWORD` | Datenbankpasswort, Pflicht |
| `MUSIC_DIR` | Musikordner auf dem Rechner (`compose.yaml` aus dem Repository) |
| `FJOLKA_PORT` | Port auf dem Rechner, Standard `8090` |
| `FJOLKA_RETOUCH_TAG` | Image-Tag des Retusche-Dienstes, Standard `latest` |
| `FJOLKA_RETOUCH_THREADS` | Threads des Retusche-Dienstes, `0` heißt automatisch |

Variablen für Entwicklung und Tests, etwa Dienstadressen für Spiegel, stehen in [development.md](../../development.md#configuration) (auf Englisch).

## In der Web-App eingestellt

Dafür brauchst du weder Variable noch Neustart.

| Wo | Was |
|----|-----|
| **Verwaltung › Bibliothek** | Einlesen, Abgleich, Cover-Quelle und -Größe, Künstlerdateien, Last.fm-Schlüssel, Retusche |
| **Verwaltung › Cover-Prüfung** | Cover-Prüfung und ihre Mindestauflösung |
| **Verwaltung › Aufräumen** | [Bibliothek aufräumen](cleanup.md) |
| **Verwaltung › Wünsche** | Freigabe und Wochenlimit für [Anfragen](requests.md) |
| **Verwaltung › Downloads** | Prowlarr, Download-Clients, Qualitätsprofile, Import und Neuerscheinungen |
| **Verwaltung › Chromecast** | Eigene Empfänger-ID |
| **Verwaltung › Personen** | [Konten und Rollen](users.md) |
| **Einstellungen** | Profil, Darstellung, Wiedergabe, Passwort, Apps und Spotify, je Person |
