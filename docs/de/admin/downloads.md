# Downloads

Diese Seite führt dich von null bis zum ersten importierten Album. Fjolka sucht Alben über Prowlarr, schickt sie an qBittorrent (Torrents) oder SABnzbd (Usenet) und sortiert den fertigen Download in deine Bibliothek ein.

![Verwaltung, Downloads: Prowlarr und Download-Clients](../../screenshots/admin-downloads-de.png)

Du brauchst ein laufendes Fjolka (siehe [Installation](installation.md)), Prowlarr mit mindestens einem Indexer sowie qBittorrent, SABnzbd oder beides. Alle Einstellungen findest du unter **Verwaltung › Downloads**. Das sehen nur Admins.

## 1. Ordner einbinden

Fjolka muss in den Musikordner schreiben und den Download-Ordner lesen können. Im Container läuft es als Benutzer 1000.

In diesem Beispiel sehen alle drei Container dieselben Dateien unter verschiedenen Pfaden:

| Ordner auf dem Host | qBittorrent sieht | SABnzbd sieht | Fjolka sieht |
|---|---|---|---|
| `/srv/downloads/torrents` | `/data` | nicht eingebunden | `/downloads/torrents` |
| `/srv/downloads/usenet` | nicht eingebunden | `/sab` | `/downloads/usenet` |
| `/srv/music` | nicht eingebunden | nicht eingebunden | `/music` |

Gezeigt sind nur die Volume-Zeilen. Den Rest deiner Dienste lässt du, wie er ist.

```yaml
services:
  fjolka:
    volumes:
      - /srv/music:/music            # ohne ":ro", der Import schreibt hier
      - /srv/downloads:/downloads
      - cache:/cache
  qbittorrent:
    volumes:
      - /srv/downloads/torrents:/data
  sabnzbd:
    volumes:
      - /srv/downloads/usenet:/sab   # Fertig-Ordner: /sab/complete
```

Danach:

1. Gib Benutzer 1000 Schreibrechte auf den Musikordner. Für die Downloads braucht er Leserechte, bei **Verschieben** (Standard für Usenet) auch Schreibrechte.
2. Starte mit `docker compose up -d` neu.

Fjolka liest Downloads nur unterhalb von `FJOLKA_DOWNLOADS_DIR` (Standard `/downloads`). Liegen deine Ordner woanders, setze die Variable bei `environment` des Dienstes fjolka. Mehrere Ordner trennst du mit `:`, zum Beispiel `/downloads/torrents:/downloads/usenet`.

## 2. Prowlarr verbinden

1. Kopiere in Prowlarr den API-Schlüssel. Du findest ihn unter **Settings › General › Security**.
2. Trag in Fjolka die **Adresse** ein, zum Beispiel `http://prowlarr:9696`, und den **API-Schlüssel**.
3. Lass **Über Prowlarr suchen** eingeschaltet.
4. Drücke **Verbindung testen**. Eine gute Antwort nennt die Zahl der Indexer und wie viele aktiv sind.
5. Drücke **Speichern**.

Fjolka sucht in der Audio-Kategorie (3000), höchstens eine Anfrage pro Sekunde.

## 3. Download-Clients hinzufügen

Drücke **Client hinzufügen** und wähle die **Art**.

| Feld | qBittorrent | SABnzbd |
|---|---|---|
| **Adresse** | `http://qbittorrent:8080` | `http://sabnzbd:8080` |
| Anmeldung | **Benutzername** und **Passwort** der Web-Oberfläche | **API- oder NZB-Schlüssel** |
| **Kategorie** | `fjolka` | `fjolka` |
| **Pfad im Download-Client** | `/data` | `/sab` |
| **Pfad in Fjolka** | `/downloads/torrents` | `/downloads/usenet` |

- **SABnzbd-Schlüssel:** Beide Schlüssel stehen in SABnzbd unter **Config › General**. Nimm den **API Key**. Mit dem NZB-Schlüssel kann Fjolka nur Downloads senden: Es zeigt dann keinen Fortschritt und löscht nichts in SABnzbd. Dann trag auch den **Fertig-Ordner** ein, so wie Fjolka ihn sieht, samt Kategorie-Ordner, zum Beispiel `/downloads/usenet/complete/fjolka`. Das Feld erscheint, nachdem **Verbindung testen** den NZB-Schlüssel erkannt hat.
- **Kategorie:** Lege in SABnzbd die Kategorie `fjolka` an. **Verbindung testen** warnt, wenn sie fehlt. Die Kategorie in qBittorrent prüft der Test nicht.
- **Download-Ordner (optional)** (nur qBittorrent): wohin neue Torrents gehen, aus Sicht von qBittorrent. Leer nimmt dessen Standard. Der muss im zugeordneten Ordner liegen.
- Bei mehreren Clients derselben Art kommt die kleinste **Priorität** zuerst.

Drücke **Verbindung testen**, dann **Speichern**.

## 4. Pfadzuordnung verstehen

Ein Client meldet in seiner eigenen Sicht, wo er gespeichert hat. qBittorrent sagt `/data/Artist - Album`. Fjolka hat kein `/data`. Die Zuordnung ersetzt den Teil des Clients:

```text
/data/Artist - Album      meldet qBittorrent
/data  ->  /downloads/torrents
/downloads/torrents/Artist - Album      liest Fjolka
```

- Trag beide Pfade ein oder keinen.
- Der Pfad in Fjolka muss in `FJOLKA_DOWNLOADS_DIR` liegen.
- Sehen Client und Fjolka denselben Pfad, brauchst du keine Zuordnung.
- **Verbindung testen** sagt dir, wenn Fjolka seine Seite nicht findet oder nicht lesen kann.

## 5. Qualitätsprofile prüfen

Ein Profil listet die erlaubten Formate, bestes zuerst. Zwei gibt es von Anfang an: „Verlustfrei bevorzugt“ (Standard, verlustfrei und gutes MP3) und „Nur verlustfrei“. Unter **Qualitätsprofile** änderst du sie oder legst eigene an:

- **Gut genug ab:** Formate darüber zählen nicht höher.
- **Mindestens Seeder**, **Bevorzugte Wörter**, **Ignorierte Wörter**.
- **Höchstgröße** (standardmäßig üblich): wie groß ein Release sein darf. Ein Regler zeigt die Größe in GB, bis hin zu keiner Obergrenze, und das Formular nennt für jedes erlaubte Format, wie viel das pro Album ist. Ohne Obergrenze kann ein Download auch mehr als das Album enthalten.
- **Explicit-Versionen bevorzugen** (standardmäßig an): Releases, die als Clean, Edited oder Censored gekennzeichnet sind, werden nur genommen, wenn es nichts anderes gibt.
- **Upgrades suchen** (standardmäßig aus): Alben unter der Grenze werden erneut gesucht und ersetzt.

Siehe [Qualitätsprofile](../../acquisition.md#quality-profiles) und [Bewertung](../../acquisition.md#scoring) (englisch).

## 6. Import einstellen

Prüfe unter **Import**, dass die Bibliothek als beschreibbar und der Download-Ordner als lesbar gemeldet wird.

| Modus | Was passiert | Standard für |
|---|---|---|
| **Kopieren** | Der Download bleibt. Torrents seeden weiter. | Torrents |
| **Verschieben** | Dateien werden kopiert und dann aus dem Download-Ordner entfernt. Ein Torrent verliert seine Dateien. | Usenet |
| **Hardlink** | Kein zusätzlicher Platz. Klappt nur, wenn die Tags schon stimmen und beide Ordner auf demselben Mount liegen. Sonst kopiert Fjolka. | |

> **Hinweis:** Zwei getrennte Docker-Volumes wie im Beispiel oben sind zwei Mounts, dort gibt es keine Hardlinks. Für Hardlinks bindest du einen gemeinsamen Oberordner ein, zum Beispiel `/srv/data:/data`, und setzt `FJOLKA_MUSIC_DIR=/data/music` und `FJOLKA_DOWNLOADS_DIR=/data/downloads`. Entscheide das vor dem ersten Scan: Mit einem neuen Bibliothekspfad hält Fjolka alle Songs für neu.

Weitere Einstellungen auf derselben Karte:

- **Dateinamen:** die Vorlage. Der Standard ergibt `Artist/Album (1997)/01 Title.flac`, bei mehreren CDs `2-03 Title.flac`. Die Vorschau zeigt das Ergebnis beim Tippen. **Ersatzzeichen für Dateinamen** regelt `?`, `:` und Ähnliches.
- **Cover speichern:** **In den Dateien** (Standard), **Im Albumordner** (`cover.jpg`) oder beides.
- **Diese Tags entfernen:** Download-Reste, die beim Import verschwinden.
- **Nach dem Import aus dem Client entfernen** (standardmäßig aus): für Usenet-Downloads und verschobene Torrents, samt Dateien. Kopierte Torrents bleiben immer.
- **Nach dem Import aus dem SABnzbd-Verlauf löschen** (standardmäßig aus): löscht den Verlaufseintrag endgültig. Braucht den API-Schlüssel.
- **Unvollständige Downloads automatisch löschen** (standardmäßig an): siehe [Was auf deine Prüfung wartet](#was-auf-deine-prüfung-wartet).

Verwirft Fjolka einen fertigen Usenet-Download (unvollständig, von dir verworfen, mit Dateien abgebrochen und Ähnliches), löscht es den Job-Ordner selbst, weil SABnzbd das nicht tut. Dafür muss der Download-Ordner für Fjolka beschreibbar sein.

## 7. Das erste Album holen

1. Öffne **Wünsche**, such ein Album und drücke **Wünschen** oder **Anfragen** (siehe [Anfragen](requests.md)).
2. **Wird gesucht** im Tab **Alben** zeigt die Suche. Willst du selbst ein Release wählen, drücke im **⋯**-Menü **Manuell suchen**, dann **Laden**. **Trotzdem laden** nimmt ein abgelehntes.
3. **Unterwegs** zeigt den Fortschritt.
4. Ist der Download fertig, importiert Fjolka ihn. Solange etwas läuft, schaut es alle 30 Sekunden nach.
5. Der Status wird **In der Bibliothek**.

## Was auf deine Prüfung wartet

Ein Import läuft nur dann von selbst, wenn jeder Titel eine Datei hat, jede Datei einen Titel, die Zahl der CDs passt und die Übereinstimmung mindestens 80 % ist. Auch ein Album, das schon in der Bibliothek ist, eine schon vorhandene oder eine unlesbare Datei hält ihn an. Fjolka überschreibt nie eine Datei.

Hat Fjolka das Release selbst gewählt und es fehlen eindeutig Songs des Albums, löscht es den Download mit seinen Dateien, sperrt das Release für dieses Album und probiert das nächste. Gibt es nur unvollständige, steht beim Album **Nur unvollständige gefunden** und Fjolka sucht einmal am Tag erneut. Willst du selbst entscheiden, schalte unter **Import** die Option **Unvollständige Downloads automatisch löschen** aus.

Passt ein von Fjolka gewähltes Release aus einem anderen Grund nicht, wird es zurückgelegt und das nächste probiert, bis zu fünf. Von dir gewählte Releases warten immer auf dich. Alles, was dich braucht, erscheint unter **Wünsche**, **Wartet auf dich**. **Prüfen** zeigt die Gründe und einen Vergleich Titel für Titel:

- **Mit diesem Release importieren:** übernimmt, was passt.
- **Anderes Release suchen:** mit einer anderen MusicBrainz-Veröffentlichung vergleichen.
- **Erneut prüfen:** zum Beispiel, nachdem du die Pfadzuordnung korrigiert hast.
- **Verwerfen:** sperrt das Release, löscht es samt Dateien und sucht neu.

Schlägt ein Download fehl, wird das Release gesperrt und das nächste probiert. Nach drei Fehlschlägen gilt das Album als fehlgeschlagen, bis du **Erneut suchen** drückst.

Ein Usenet-Release, das SABnzbd nicht fertigstellen kann, gilt als kaputt: Es bleibt gesperrt, auch von anderen Indexern und nach **Erneut suchen**. Diese zählen nicht zu den drei Fehlschlägen; stattdessen pausiert die Suche nach je fünf davon eine Weile. Passiert dir das oft, prüfe deinen Newsserver.

Fehlgeschlagene, abgebrochene und verworfene Downloads werden immer endgültig aus SABnzbd gelöscht. **Nach dem Import aus dem Client entfernen** löscht auch importierte Downloads endgültig, aus Verlauf und Archiv. **Nach dem Import aus dem SABnzbd-Verlauf löschen** löscht nur den Eintrag, die Dateien bleiben. Verarbeitet SABnzbd einen Job noch oder antwortet nicht, versucht Fjolka es später erneut. Schaltest du eine der beiden Einstellungen ein, werden auch frühere Importe aufgeräumt. Archiviert SABnzbd fertige Jobs selbst, findet Fjolka sie dort trotzdem. Pausiert SABnzbd einen Download von Fjolka als Duplikat, setzt Fjolka ihn fort.

## Importe nachsehen

- **Wünsche**, Tab **Verlauf**, **Downloads:** die Downloads der letzten 7 Tage mit Dateien, bereinigten Tags, Cover und Songtexten jedes Imports.
- **Verwaltung › Import-Historie:** die Cover aller Neuzugänge zum Abhaken oder Austauschen. Siehe [Cover-Prüfung und Retusche](cover-check.md#import-historie).

## Wenn etwas nicht klappt

| Problem | Prüfe |
|---|---|
| Test meldet, Schlüssel oder Passwort wurden abgelehnt | Neu kopieren. Nach einer geänderten Adresse musst du das Geheimnis neu eingeben. |
| „Fjolka findet den Download-Ordner nicht“ | Pfadzuordnung und Volumes. |
| Bibliothek nicht beschreibbar | `:ro` entfernen, Benutzer 1000 Schreibrechte geben. |
| Nichts wird gefunden | Indexer in Prowlarr, Qualitätsprofil, mit **Manuell suchen** sehen, warum Releases abgelehnt werden. „Zu groß“ änderst du mit der **Höchstgröße** des Profils. |

Mehr unter [Fehlerbehebung](troubleshooting.md) und in der [Download-Referenz](../../acquisition.md#downloads) (englisch). Für Musik, die schon im Download-Ordner liegt, siehe [Alte Musik im Download-Ordner](leftovers.md).
