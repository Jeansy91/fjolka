# Alte Musik im Download-Ordner

In Download-Ordnern liegen oft Alben, die nie in deiner Bibliothek gelandet sind. Fjolka findet sie, gleicht sie mit MusicBrainz ab und lässt dich sie einsortieren oder löschen. Du findest das unter **Verwaltung › Download-Ordner**.

![Gefundene Musik im Download-Ordner](../../screenshots/admin-leftovers-de.png)

## Bevor du anfängst

- Der Download-Ordner ist eingebunden und steht in `FJOLKA_DOWNLOADS_DIR` (Standard `/downloads`), siehe [Downloads](downloads.md#1-ordner-einbinden).
- Einsortieren und Löschen brauchen für Benutzer 1000 Schreibrechte auf Download-Ordner und Musikordner. Suchen geht auch nur lesend.
- Online-Abfragen müssen eingeschaltet sein.

## Den Ordner durchsuchen

Drücke **Ordner durchsuchen**. Das ändert nichts. Das Zuordnen dauert ein paar Sekunden pro Album, du kannst die Seite dabei verlassen. **Anhalten** und **Fortsetzen** steuern die Suche. Ist MusicBrainz überlastet, versucht Fjolka es weiter.

Ordner, die sich noch ändern (unfertige Downloads), bleiben außen vor. **Neu durchsuchen** findet neue Dateien.

## Die Ansichten

| Ansicht | Bedeutung |
|---|---|
| **Einsortieren** | fehlt in der Bibliothek und wurde eindeutig erkannt |
| **Bessere Qualität** | hast du schon, diese Kopie ist besser |
| **Schon vorhanden** | mindestens genauso gut in der Bibliothek |
| **Unklar** | schau selbst: Titel fehlen oder sind zu viel, schwacher Treffer |
| **Nicht erkannt** | such die Veröffentlichung selbst |
| **Hörbücher** | Hörbücher und Hörspiele werden nicht einsortiert |
| **In Benutzung** | gehört zu einem Fjolka-Download oder einem Torrent in qBittorrent; bleibt liegen |
| **Ignoriert**, **In Arbeit**, **Erledigt**, **Papierkorb** | wie der Name sagt |

## Einträge bearbeiten

- **Einsortieren** oder **Ersetzen:** verschiebt das Album in die Bibliothek wie einen fertigen Download, mit Tags und Namen nach deinen Import-Einstellungen. Für viele auf einmal wählst du sie aus oder nutzt **Alle einsortieren**.
- **Prüfen** oder **Zuordnen:** Eintrag öffnen, Dateien ansehen, bei **Künstler und Album, oder ein Link von MusicBrainz** suchen, **Vergleichen** und **So einsortieren**.
- **Löschen:** verschiebt die Musik nach `.fjolka-trash` im Download-Ordner. **Wiederherstellen** holt sie zurück. **Papierkorb leeren** löscht endgültig.
- **Ignorieren:** blendet den Eintrag aus, bis sich die Dateien ändern.

Cover, `.nfo`, `.cue` und Ähnliches eines einsortierten Albums kommen in den Papierkorb. Andere Dateien bleiben, wo sie sind.

## Sicherheit

Ohne deinen Klick wird nichts verschoben. Vorher müssen die Dateien so sein, wie die Suche sie gesehen hat, und dürfen nicht benutzt werden. Ist ein Torrent-Client nicht erreichbar, wird nichts verschoben. Beim Löschen von Duplikaten wird die Bibliothek vorher noch einmal geprüft.

Mehr dazu: [Referenz](../../acquisition.md#old-music-in-the-downloads-folder) (englisch).
