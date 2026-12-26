# Erste Schritte

Das Admin-Konto steht. Diese Seite ist ein kurzer Rundgang durch die Einstellungen, die in der ersten Stunde zählen.

## Das erste Einlesen beobachten

Öffne **Verwaltung › Bibliothek**. Dort siehst du die Zahl der Künstler, Alben und Songs und den Fortschritt. Neue und geänderte Dateien werden jede Stunde erneut erfasst. **Bibliothek scannen** startet das Einlesen sofort.

Bei einer großen Sammlung dauert das erste Mal. Erscheint nichts, hilft die [Fehlerbehebung](troubleshooting.md#die-bibliothek-bleibt-leer). Wie das Einlesen funktioniert, steht unter [Musikbibliothek und Einlesen](library.md).

## Fjolka deine Musik zuordnen lassen

In der Karte **Metadaten** ordnet Fjolka Alben und Künstler bei MusicBrainz zu. Daraus kommen Cover, Künstlerinfos und ähnliche Künstler. Das startet nach dem Einlesen von selbst; **Mit MusicBrainz abgleichen** startet es von Hand. MusicBrainz erlaubt eine Anfrage pro Sekunde, bei Tausenden Alben dauert das Stunden. Du kannst Fjolka währenddessen nutzen.

Willst du keine Online-Abfragen, setze `FJOLKA_METADATA_ONLINE=false`, siehe [Konfiguration](configuration.md#online-dienste).

## Cover wählen

Lege in der Karte **Cover** fest, welche Cover verwendet werden:

- **Nur Musikordner**: Es wird nichts heruntergeladen.
- **Lücken füllen**: Online-Cover nur für Alben ohne Cover.
- **Ohne Logo bevorzugen**: Cover, die sicher kein Parental-Advisory-Logo haben, gewinnen.

Mehr unter [Metadaten, Cover und Songtexte](metadata.md).

## Entdecken verbessern (freiwillig)

Radios und Mixe entstehen aus dem, was ihr hört. Mit einem kostenlosen Last.fm-Schlüssel findet Fjolka ähnliche Künstler auch dort. Trage ihn in der Karte **Entdecken** im Feld **Last.fm-API-Key** ein.

## Über Künstlerdateien entscheiden (freiwillig)

Unter **Künstlerdateien** schreibt der Schalter **Fehlende Dateien anlegen** `artist.nfo` und Künstlerbilder in deinen Musikordner, damit Jellyfin und Kodi sie mitnutzen. Dafür muss der Musikordner beschreibbar sein. Siehe [artist-files.md](../../artist-files.md).

## Die anderen hinzufügen

Öffne **Verwaltung › Personen** und drücke für jede Person im Haus **Person hinzufügen**. Alle bekommen eigene Likes, Verläufe und Mixe. Siehe [Personen und Rechte](users.md).

## Neue Musik einrichten (freiwillig)

1. Lege unter **Verwaltung › Wünsche** fest, wer was anfragen darf, siehe [Anfragen und Neuerscheinungen](requests.md).
2. Verbinde unter **Verwaltung › Downloads** Prowlarr und einen Download-Client, siehe [Downloads](downloads.md). Dafür brauchst du einen beschreibbaren Musikordner und einen eingebundenen Download-Ordner.

## Bevor du die Adresse weitergibst

- Stelle HTTPS vor den Server, wenn er von außen erreichbar ist: [Reverse-Proxy und HTTPS](reverse-proxy.md).
- Mache die erste [Sicherung](backup-and-updates.md).
- Für Handy-Apps erstellt jede Person unter **Einstellungen › Apps** ein eigenes App-Passwort, siehe [Apps fürs Handy](../user/apps.md).
