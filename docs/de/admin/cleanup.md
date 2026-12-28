# Bibliothek aufräumen

Diese Seite zeigt, wie du ältere Dateien in dieselbe Form bringst wie importierte: Namen, Tags, Songtexte, Cover, Duplikate, Singles und EPs. Du findest das unter **Verwaltung › Aufräumen**.

![Aufräumen: alte und neue Dateinamen](../../screenshots/admin-cleanup-de.png)

## Bevor du anfängst

- Der Musikordner muss für Benutzer 1000 beschreibbar sein (kein `:ro` beim Volume).
- Sichere deine Musik. Rückgängig deckt das meiste ab, aber nicht alles.
- Die Regeln kommen aus den Import-Einstellungen unter **Verwaltung › Downloads** (Dateinamen, zu entfernende Tags, Cover-Modus). Stell sie zuerst ein, siehe [Downloads](downloads.md#6-import-einstellen).

## Prüfen, ansehen, anwenden

1. Drücke **Bibliothek prüfen**. Die Prüfung liest nur und erstellt einen Plan. Du kannst sie **Pausieren** und **Fortsetzen**. Hake **Auch Cover prüfen** an, wenn du Cover-Befunde willst.
2. Öffne eine Kategorie und vergleiche **Vorher** und **Nachher**.
3. **Ignorieren** lässt du weg, was du nicht willst. Ignoriertes steht unter **Ignoriert**.
4. Drücke **Alle anwenden** oder wähle Einträge aus und wende sie an. Bestätige.

Dateien ändern sich erst, wenn du bestätigst. Eine Ausnahme: Singles und EPs können nach einem Import automatisch entfernt werden, siehe [Singles und EPs](#singles-und-eps). Bei Singles ist das standardmäßig an, bei EPs erst, wenn du es einschaltest.

Ein Befund zeigt den Stand beim Prüfen. Prüfe neu, wenn du Einstellungen änderst.

## Was geprüft wird

| Kategorie | Findet | Rückgängig |
|---|---|---|
| **Dateinamen** | Dateien oder Ordner, die von der Vorlage abweichen | ja |
| **Singles** | Singles, deren Songs alle auf einem Album sind | ja |
| **EPs** | EPs, deren Songs alle auf Alben sind | ja |
| **Tags ergänzen** | fehlendes Originaldatum und -jahr, unübliche Schreibweisen | ja |
| **Tags entfernen** | Tags aus deiner Entfernen-Liste | ja |
| **Doppelte Tags** | mehrere Tag-Blöcke oder doppelte Werte in einer Datei | nein |
| **Songtexte** | Text nur im Tag, wird als `.lrc` gespeichert | ja |
| **Cover** | fehlende Cover laut deiner Cover-Einstellung | nein |
| **Verwaiste Dateien** | Songtext-Dateien ohne Song | ja |
| **Leere Ordner** | Ordner ohne Inhalt | ja |

Likes, Wiedergaben und Playlists bleiben beim Umbenennen erhalten. MP3-Dateien, die nur ID3v2.3 und ID3v1 haben, bleiben unberührt.

## Duplikate

Bei **Dateinamen** listet der Filter **Doppelt** Dateien, die nicht umbenannt werden, weil es den Titel am Ziel schon gibt, eventuell in einem anderen Format. Beide Dateien werden mit Format, Länge und Größe gezeigt.

- **Diese behalten** behält eine Datei. Die andere kommt in den Papierkorb. Likes, Wiedergaben, Playlists und Bewertungen gehen auf die behaltene über.
- **Bei allen die empfohlene behalten** behält von jedem Paar die bessere Datei: verlustfrei vor verlustbehaftet, dann die höhere Qualität.
- Dateien mit unterschiedlicher Länge sind vermutlich andere Aufnahmen. Entscheide sie einzeln.

**Alle anwenden** rührt Duplikate nie an.

## Singles und EPs

Eine Single oder EP wird nur entfernt, wenn jeder Song auf einem Album desselben Album-Künstlers ist; die Songs dürfen auf mehreren Alben liegen. Eine B-Seite, ein Remix, eine Liveversion oder eine Fassung anderer Länge behält die ganze Veröffentlichung. Eine EP zählt nie als Album. Ein verlustfreier Song wird nie durch einen verlustbehafteten ersetzt, ein Explicit-Song nie durch eine Clean-Version. MusicBrainz muss die Veröffentlichung als Single oder EP führen.

Jeder Befund zeigt Titel, Künstler, Ordner und das Album (oder die Alben), auf denen die Songs sind.

Beide Kategorien haben einen eigenen Schalter **Nach jedem Import automatisch entfernen**, der das bei neuen Importen ohne Rückfrage erledigt. Bei Singles ist er standardmäßig an; schalte ihn aus, wenn du selbst entscheiden willst. Bei EPs ist er aus, bis du ihn einschaltest. Gewünschte EPs bleiben. Entferntes steht unter **Automatisch entfernt**; **Zurückholen** stellt es wieder her.

Fjolka kann solche EPs auch gleich beim Laden neuer Musik auslassen, siehe [Anfragen und Neuerscheinungen](requests.md#neuerscheinungen-und-upgrades).

## Ein Album löschen

1. Öffne das Album, dann das Menü **⋯**, und wähle **Album löschen**. Der Dialog zeigt, wie viele Playlists und Likes betroffen sind.
2. Bestätige. Die Dateien kommen in den Papierkorb.

Bis der Papierkorb geleert wird, holst du das Album auf dieser Seite unter **Gelöschte Alben** mit **Wiederherstellen** zurück, samt Likes, Bewertungen, Playlist-Einträgen und Wiedergaben. Das geht nicht, wenn inzwischen wieder eine Datei mit demselben Namen in der Bibliothek liegt.

Ein gelöschtes Album lädt Fjolka nicht von selbst wieder herunter, sofern es MusicBrainz zugeordnet war. Jede Person kann es trotzdem anfragen, das hebt die Sperre auf. Löschen können nur Admins.

## Papierkorb und Rückgängig

- **Rückgängig machen** nimmt den letzten Lauf zurück. Änderungen an Covern und doppelten Tag-Blöcken lassen sich nicht zurücknehmen.
- Entfernte Dateien kommen nach `.fjolka-trash` im Musikordner. Gelöscht wird erst, wenn du **Papierkorb leeren** drückst. Danach holen auch Rückgängig und **Wiederherstellen** sie nicht zurück.

## Netzwerkordner

- Das Aufräumen einer Bibliothek auf einer NAS-Freigabe geht, dauert aber. Die Prüfung lässt sich pausieren.
- Zum Ändern von Tags kopiert Fjolka jede Datei in den Temp-Ordner des Servers (`/tmp` oder `TMPDIR`). Er braucht Platz für ein paar Songs.
- Auf Freigaben, die Groß- und Kleinschreibung ignorieren (Windows), kann eine geöffnete Datei, etwa beim Abspielen, das Umbenennen ihres Ordners blockieren. Versuch es später noch einmal.
- Ist die Freigabe nur lesend eingebunden, meldet die Seite, dass der Ordner nicht beschreibbar ist.

Alle Regeln: [Library cleanup](../../library-cleanup.md) (englisch).
