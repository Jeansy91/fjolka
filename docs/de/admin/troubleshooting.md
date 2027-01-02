# Fehlerbehebung

Hier stehen häufige Probleme mit Ursache und Lösung. Schau zuerst ins Log: `docker compose logs fjolka`.

## Der Server startet nicht

**Ursache und Lösung**, je nachdem, was im Log steht:

- `fatal` mit einem Variablennamen, etwa `FJOLKA_SCAN_INTERVAL`: Der Wert ist nicht lesbar. Korrigiere ihn, siehe [Konfiguration](configuration.md).
- `waiting for database`, dann `fatal`: PostgreSQL ist nicht erreichbar oder lehnt die Anmeldung ab. Prüfe `docker compose logs postgres`.
- `parse database url` oder `invalid port`: Das Datenbankpasswort enthält ein Zeichen wie `/` oder `@`. Nimm Buchstaben und Ziffern.

## Das Datenbankpasswort wurde geändert

**Ursache:** `POSTGRES_PASSWORD` zählt nur beim Anlegen des Datenbank-Volumes. Änderst du `.env` später, scheitert die Anmeldung mit `password authentication failed`.

**Lösung:** Setze das neue Passwort auch in der Datenbank und starte neu:

```sh
docker compose exec postgres psql -U fjolka -d fjolka -c "\password fjolka"
docker compose up -d
```

Tippe dasselbe Passwort ein wie in `.env`.

## Das Einrichtungs-Token fehlt oder wird abgelehnt

**Ursache:** Das Token liegt nur im Arbeitsspeicher. Jeder Neustart erzeugt ein neues.

**Lösung:** `docker compose restart fjolka`, dann das Log erneut lesen und das neueste `setup_token` verwenden. Ein Token aus `FJOLKA_SETUP_TOKEN` wird nicht ausgegeben; es braucht mindestens 16 Zeichen. Gibt es schon ein Konto oder ist `FJOLKA_ADMIN_USER` gesetzt, entsteht kein Token.

## Der zweite Faktor ist verloren

**Ursache:** Das Handy mit der Authenticator-App und die Wiederherstellungscodes sind weg.

**Lösung:** Ein anderer Admin wählt **2FA und Passkeys zurücksetzen** unter **Verwaltung › Personen**. Bist du der einzige Admin, führe das auf dem Server aus und ersetze `anna` durch deinen Benutzernamen:

```sh
docker compose exec fjolka fjolka reset-login-security anna
```

Der Befehl entfernt den zweiten Faktor, die Wiederherstellungscodes und die Passkeys des Kontos und beendet seine Sitzungen innerhalb einer Minute. Melde dich danach mit deinem Passwort an.

## Das Admin-Passwort ist vergessen

Gibt es einen anderen Admin, nutzt er **Passwort setzen** unter **Verwaltung › Personen**.

`FJOLKA_ADMIN_USER` hilft nicht: Es wirkt nur, solange es kein Konto gibt. Einen Befehl zum Zurücksetzen gibt es auch nicht. Du kannst einen Passwort-Hash mit einer Wegwerf-Datenbank erzeugen und übertragen. Mache vorher eine [Sicherung](backup-and-updates.md). Ersetze `anna` durch deinen Benutzernamen und `neues-passwort` durch ein Passwort mit mindestens 8 Zeichen.

```sh
docker compose exec -T postgres createdb -U fjolka fjolka_reset
URL=$(docker compose exec -T fjolka printenv FJOLKA_DATABASE_URL)
docker compose run -d --name fjolka-reset \
  -e FJOLKA_DATABASE_URL="${URL%/*}/fjolka_reset" \
  -e FJOLKA_ADMIN_USER=tmp -e FJOLKA_ADMIN_PASSWORD=neues-passwort \
  -e FJOLKA_CACHE_DIR=/tmp/cache -e FJOLKA_SCAN_ON_START=false \
  -e FJOLKA_SCAN_INTERVAL=0 -e FJOLKA_METADATA_ONLINE=false fjolka
docker logs -f fjolka-reset
```

Warte auf `created admin account`, drücke Strg+C, dann:

```sh
docker rm -f fjolka-reset
HASH=$(docker compose exec -T postgres psql -U fjolka -d fjolka_reset -tAc "SELECT password_hash FROM users")
printf "UPDATE users SET password_hash = :'h' WHERE username_key = 'anna';\n" |
  docker compose exec -T postgres psql -U fjolka -d fjolka -v h="$HASH"
docker compose exec -T postgres dropdb -U fjolka fjolka_reset
docker compose restart fjolka
```

In der Ausgabe muss `UPDATE 1` stehen. Schreibe den Benutzernamen bei `username_key` klein. Melde dich an und ändere das Passwort noch einmal unter **Einstellungen › Sicherheit**, das beendet auch alte Sitzungen.

## „Zu viele Versuche“ bei der Anmeldung

**Ursache:** zu viele Fehlversuche. Hinter einem Proxy, dem Fjolka nicht vertraut, teilen sich alle dessen Adresse, die Grenze ist schnell erreicht.

**Lösung:** 15 Minuten warten oder Fjolka neu starten. Setze `FJOLKA_TRUSTED_PROXIES`, siehe [Reverse-Proxy und HTTPS](reverse-proxy.md#vertrauenswürdige-proxys-und-sichere-cookies).

## Die Anmeldung bleibt hinter dem Proxy nicht bestehen oder wird abgelehnt

- Du landest über `http://` wieder auf der Anmeldeseite: `FJOLKA_SECURE_COOKIES=true` erlaubt nur HTTPS. Nutze HTTPS oder setze `auto`.
- Die Anmeldung scheitert mit einem Cross-Origin-Fehler: Der Proxy ändert den `Host`-Header. Gib ihn unverändert weiter.

## Die Bibliothek bleibt leer

- Im Log steht `music folder ... is not available`: Der Ordner ist nicht eingebunden. Prüfe den Pfad links von `:/music`.
- `permission denied` oder `cannot access path`: Benutzer 1000 darf den Ordner nicht lesen, siehe [Installation](installation.md#ordnerrechte).
- Der Pfad stimmt, aber es erscheint nichts: Dateien und Ordner, deren Name mit einem Punkt beginnt, werden übersprungen, unbekannte Formate auch. Fjolka liest MP3, FLAC, M4A/MP4, AAC, OGG, OGA, Opus, WAV, AIFF, WavPack, APE, WMA, Musepack und DSF.

Nach der Korrektur drücke **Bibliothek scannen** unter **Verwaltung › Bibliothek**.

## Das erste Einlesen ist langsam

**Ursache:** Jede Datei wird einmal gelesen. Auf einem Netzlaufwerk oder Raspberry Pi dauert das. Der anschließende Abgleich mit MusicBrainz schafft eine Anfrage pro Sekunde und kann Stunden dauern.

**Lösung:** warten. Den Fortschritt siehst du unter **Verwaltung › Bibliothek**. Spätere Läufe lesen nur neue und geänderte Dateien.

## Import oder Aufräumen melden, die Bibliothek sei nicht beschreibbar

**Ursache:** Der Musikordner ist mit `:ro` eingebunden, oder Benutzer 1000 hat kein Schreibrecht.

**Lösung:** `:ro` entfernen, Benutzer 1000 Schreibrechte geben und `docker compose up -d` ausführen. Wartende Downloads werden importiert, sobald es geht.

## Ein fertiger Download wird nicht gefunden

**Ursache:** Der Download-Client sieht den Ordner unter einem anderen Pfad als Fjolka, oder der Ordner liegt außerhalb von `FJOLKA_DOWNLOADS_DIR`.

**Lösung:** Binde den Download-Ordner in Fjolka ein, trage dann beim Client unter **Verwaltung › Downloads** die **Pfadzuordnung (optional)** ein und drücke **Verbindung testen**. Siehe [Downloads](downloads.md) und [acquisition.md](../../acquisition.md#folders-containers-and-permissions).

## Die Wünsche fehlen im Menü

**Ursache:** Fjolka blendet Wünsche, Release-Radar und die Suche außerhalb der Bibliothek aus, bis Downloads eingerichtet sind. Gelöscht wird nichts.

**Lösung:** Richte unter **Verwaltung › Downloads** Prowlarr und mindestens einen Download-Client ein und schalte beide an, siehe [Downloads](downloads.md).

## Chromecasts werden nicht gefunden

**Ursache:** Ein Container im Standardnetz von Docker empfängt keinen Multicast. Oder du bist nicht im Heimnetz.

**Lösung:** Trage das Gerät per IP-Adresse ein oder nutze das Host-Netzwerk, siehe [Wiedergabe und Geräte](playback.md#chromecast-und-airplay). Ist das Gerät in der Liste, spielt aber nicht, erreicht es vielleicht die Adresse nicht: setze `FJOLKA_CAST_URL`.

## Die Retusche ist nicht bereit

Die Karte zeigt **Retusche-Dienst: nicht erreichbar oder lädt noch das Modell**.

- Beim ersten Start wird das Modell geladen (etwa 200 MB). Warte einige Minuten.
- Prüfe, ob der Dienst läuft: `docker compose logs retouch`. Mit der `compose.yaml` aus dem Repository startest du ihn mit `docker compose --profile retouch up -d`.
- `FJOLKA_RETOUCH_URL` muss an Fjolka weitergegeben werden, meist `http://retouch:8091`.

Siehe [Cover-Prüfung und Retusche](cover-check.md).

## MusicBrainz ist überlastet

**Ursache:** Der öffentliche Server ist überlastet oder bremst Anfragen.

**Lösung:** Im Hintergrund ist nichts zu tun, Fjolka versucht es erneut. Eine Suche wiederholst du nach einem Moment. Erhöhe `FJOLKA_MUSICBRAINZ_RATE` nicht für den öffentlichen Server.

## Eine Einstellung in .env wirkt nicht

**Ursache:** Die `compose.yaml` gibt die Variable nicht weiter. **Lösung:** siehe [Konfiguration](configuration.md#wie-einstellungen-beim-server-ankommen). Prüfen kannst du mit `docker compose exec fjolka printenv`.

## Gespeicherte Passwörter lassen sich nicht mehr lesen

Im Log steht `cannot decrypt a stored secret` oder ein Hinweis auf einen Schlüssel, den der Server nicht hat.

**Ursache:** `FJOLKA_SECRET_KEY` wurde geändert oder entfernt. **Lösung:** Setze den alten Schlüssel wieder ein. Sonst trägst du die Zugangsdaten für Clients und Prowlarr neu ein, verbindest Spotify erneut und erstellst neue App-Passwörter.
