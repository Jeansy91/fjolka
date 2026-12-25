# Musikbibliothek und Einlesen

Diese Seite erklärt, wie Fjolka deinen Musikordner liest, was es aus den Dateien übernimmt und was du prüfst, wenn Musik fehlt.

![Verwaltung, Bibliothek](../../screenshots/admin-library-de.png)

## Der Musikordner

Fjolka liest einen Ordner: `FJOLKA_MUSIC_DIR`, in Docker `/music`. Dort bindest du deine Musik ein:

```yaml
services:
  fjolka:
    volumes:
      - /srv/music:/music:ro
```

Nur lesen reicht zum Hören. Entferne `:ro`, wenn Fjolka Downloads importieren, Dateien aufräumen oder Künstlerdateien schreiben soll. Dann braucht Benutzer 1000 Schreibrechte.

Jede Ordnerstruktur geht. `Artist/Album (Jahr)/01 Titel.flac` ist eine gute, und so legen auch die Importe ab.

## Einlesen

Ein Scan startet beim Serverstart, danach jede Stunde und wenn du unter **Verwaltung › Bibliothek** auf **Bibliothek scannen** drückst. Gelesen werden nur neue oder geänderte Dateien, spätere Scans sind also schnell. Den Takt änderst du mit `FJOLKA_SCAN_INTERVAL` (`0` schaltet den regelmäßigen Scan ab), siehe [Konfiguration](configuration.md).

Die Karte zeigt die Zahl der Künstler, Alben und Songs und was der letzte Scan neu, geändert und entfernt hat.

Gelesene Formate: MP3, FLAC, M4A, MP4, AAC, OGG, OGA, Opus, WAV, AIF, AIFF, WV, APE, WMA, MPC und DSF. Versteckte Dateien und Ordner (Name beginnt mit einem Punkt) werden übersprungen.

Nach einem Scan macht Fjolka von selbst weiter: Es gleicht Musik mit MusicBrainz ab, sucht Cover und Künstlerinfos (siehe [Metadaten](metadata.md)), liest Künstlerdateien und startet die [Cover-Prüfung](cover-check.md).

## Was Fjolka aus den Dateien liest

Es zählen die Tags, nicht die Dateinamen. Fjolka liest Titel, Künstler, Album-Künstler, Album, CD- und Titelnummer, Jahr, Genre, Compilation-Kennzeichen und MusicBrainz-IDs.

- Alben werden nach der MusicBrainz-Album-ID gruppiert. Ohne sie nach Album-Künstler und Titel.
- Eine Datei ohne Titel-Tag heißt wie die Datei. Fehlende Namen erscheinen als „Unknown Artist“ oder „Unknown Album“. Compilations ohne Album-Künstler laufen unter „Various Artists“.
- Cover kommen aus Bildern neben den Songs (`cover`, `folder`, `front` und ähnliche) oder aus den Bildern in den Dateien. Details: [Ordnerbilder](../../covercheck.md#folder-images) (englisch).
- Songtexte können als `.lrc`-Datei neben einem Song liegen.

Gut getaggte Dateien bringen das beste Ergebnis. Ein Tagger wie MusicBrainz Picard hilft vor dem ersten Scan.

## Dateien verschieben und löschen

Fjolka erkennt einen Song an seinem Pfad. Benennst oder verschiebst du eine Datei selbst, sieht Fjolka einen alten Song verschwinden und einen neuen erscheinen. Likes, Wiedergaben und Playlist-Einträge des alten gehen verloren. Nur eine andere Groß- und Kleinschreibung bleibt erhalten. Ohne Verlust benennst du mit [Bibliothek aufräumen](cleanup.md) um.

Fehlt der Musikordner, etwa weil eine Netzwerkfreigabe nicht eingebunden ist, bricht der Scan ab und entfernt nichts.

## Wenn Musik fehlt

1. Drücke **Bibliothek scannen** und lies das Ergebnis auf der Karte.
2. Prüfe das Dateiformat und ob die Datei versteckt ist.
3. Prüfe, ob Benutzer 1000 den Ordner lesen darf.
4. Schau in `docker compose logs fjolka`. Unlesbare Dateien stehen dort.

Siehe [Fehlerbehebung](troubleshooting.md).
