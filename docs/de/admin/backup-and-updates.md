# Sicherung und Updates

Diese Seite zeigt, was du sichern solltest, wie du es wiederherstellst und wie du eine neue Version einspielst. Führe alle Befehle im Ordner mit deiner `compose.yaml` aus.

## Was du sichern solltest

| Was | Wo | Warum |
|-----|----|-------|
| Datenbank | Volume `postgres` | Konten, Likes, Verlauf, Playlists, Einstellungen, Profilbilder |
| Cover | `/cache/artwork` im Volume `cache` | Hochgeladene und retuschierte Cover lassen sich nicht neu erzeugen |
| `.env` und `compose.yaml` | dein Ordner | Passwörter und `FJOLKA_SECRET_KEY` |
| Musik | dein Musikordner | Fjolka ist keine Sicherung deiner Dateien |

Der Rest im Zwischenspeicher (umgewandelte Songs, Vorschaubilder, Künstlerfotos) entsteht bei Bedarf neu. Die Modelle des Retusche-Dienstes werden erneut heruntergeladen.

Ist `FJOLKA_SECRET_KEY` gesetzt, bewahre ihn getrennt vom Datenbankabzug auf. Ist er nicht gesetzt, steckt der Schlüssel in der Datenbank und damit im Abzug: Schütze den Abzug.

## Sichern

```sh
docker compose exec -T postgres pg_dump -U fjolka fjolka > fjolka.sql
docker compose run --rm -T --no-deps --entrypoint tar fjolka -C /cache -czf - artwork > fjolka-artwork.tgz
```

Der Server darf dabei weiterlaufen. Der zweite Befehl scheitert mit „No such file or directory“, wenn noch kein Cover gespeichert wurde; dann gibt es nichts zu sichern.

## Wiederherstellen

> **Hinweis:** Dabei wird die aktuelle Datenbank ersetzt.

```sh
docker compose stop fjolka
docker compose up -d --wait postgres
docker compose exec -T postgres dropdb -U fjolka fjolka
docker compose exec -T postgres createdb -U fjolka fjolka
docker compose exec -T postgres psql -U fjolka -d fjolka -v ON_ERROR_STOP=1 < fjolka.sql
docker compose run --rm -T --no-deps --entrypoint tar fjolka -C /cache -xzf - < fjolka-artwork.tgz
docker compose up -d
```

Auf einem neuen Rechner legst du `compose.yaml`, `.env` und die beiden Sicherungsdateien in einen Ordner und führst dieselben Befehle aus. Nimm dieselbe Image-Version wie vorher oder eine neuere.

Ohne den ursprünglichen `FJOLKA_SECRET_KEY` musst du die gespeicherten Zugangsdaten für Download-Clients, Prowlarr und Spotify neu eintragen. App-Passwörter funktionieren weiter bei Anmeldung mit Klartext-Passwort oder API-Key, aber nicht mit Token; erstelle neue. Bei der Zwei-Faktor-Anmeldung werden Codes aus der Authenticator-App abgelehnt, Wiederherstellungscodes gelten weiter: Schalte sie mit einem davon aus und richte sie neu ein.

## Aktualisieren

1. Lies die Upgrade-Hinweise im [Changelog](https://github.com/Jeansy91/fjolka/blob/main/CHANGELOG.md) (auf Englisch).
2. Mache eine Sicherung.
3. Führe aus:

   ```sh
   docker compose pull
   docker compose up -d
   ```

4. Prüfe das Log mit `docker compose logs fjolka`.

Mit dem Tag `0.5` kommen so nur Fehlerkorrekturen. Baust du selbst aus dem Quellcode, führe `git pull` und dann `docker compose up -d --build` aus.

## Änderungen an der Datenbank gehen nur vorwärts

Eine neue Version passt die Datenbank beim Start an. Im Log steht `applied migration`. Automatisch zurück geht es nicht. Willst du zu einer älteren Version, stelle die Sicherung von vor dem Update wieder her und setze den alten Image-Tag.

## Auf eine neue Nebenversion wechseln

1. Lies die Upgrade-Hinweise aller Versionen zwischen deiner und der neuen.
2. Mache eine Sicherung.
3. Ändere den Tag in der `compose.yaml`, also von `0.5` auf die nächste Nebenversion.
4. Vergleiche deine `compose.yaml` mit dem aktuellen Beispiel. Neue Einstellungen wirken nur, wenn ihre Zeilen vorhanden sind.
5. Führe `docker compose pull` und `docker compose up -d` aus.

Bleib beim PostgreSQL-Image bei seiner Hauptversion (`pg17`). Eine neue Hauptversion von PostgreSQL kann die alten Datendateien nicht lesen. Zum Wechseln: Datenbank exportieren, mit leerem Volume starten und wieder einspielen.
