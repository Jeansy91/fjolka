# Metadaten, Cover und Songtexte

Diese Seite zeigt, woher Fjolka Cover, Künstlerinfos, ähnliche Musik und Songtexte holt, was dabei nach außen geht und wie du das Ergebnis korrigierst. Die meisten Einstellungen stehen unter **Verwaltung › Bibliothek**.

## Was wo abgefragt wird

| Was | Quelle | Was gesendet wird |
|---|---|---|
| MusicBrainz-IDs | MusicBrainz | Albumtitel und Künstlernamen |
| Cover | Cover Art Archive, fanart.tv | MusicBrainz-IDs |
| Cover in der Auswahl | zusätzlich Apple Music | Künstler und Albumtitel |
| Biografie | Wikipedia, gefunden über MusicBrainz und Wikidata | IDs und Artikeltitel |
| Künstlerfoto | fanart.tv, sonst Wikipedia | IDs und Artikeltitel |
| Ähnliche Künstler und Titel | ListenBrainz (MusicBrainz-IDs), Last.fm (Künstler- und Titelnamen) | siehe links |
| Songtexte | LRCLIB | Titel, Künstler, Album, Länge |

`FJOLKA_METADATA_ONLINE=false` schaltet die Online-Abfragen ab. Songtexte haben einen eigenen Schalter, `FJOLKA_LYRICS_ONLINE`. `FJOLKA_APPLE_MUSIC=false` entfernt Apple Music. Siehe [Konfiguration](configuration.md).

## Abgleich mit MusicBrainz

Musik ohne MusicBrainz-IDs in den Tags wird nach jedem Scan zugeordnet. Übernommen werden nur sichere Treffer. IDs aus deinen Tags werden nie überschrieben. MusicBrainz erlaubt eine Anfrage pro Sekunde, eine große Bibliothek braucht beim ersten Mal also Stunden.

Die Karte **Metadaten** zeigt, wie viele Alben und Künstler zugeordnet sind. **Mit MusicBrainz abgleichen** startet einen Durchlauf, **Erfolglose erneut versuchen** schaut die Fehlschläge wieder an (sonst nach 30 Tagen).

## Schlüssel

- **fanart.tv** (zusätzliche Cover und Künstlerbilder): Setze `FJOLKA_FANARTTV_KEY` in `.env` und starte neu. Deine `compose.yaml` muss die Variable an den Dienst fjolka weitergeben.
- **Last.fm** (mehr ähnliche Musik): Leg unter `last.fm/api/account/create` einen kostenlosen Key an und füge ihn auf der Karte **Entdecken** bei **Last.fm-API-Key** ein. Auch `FJOLKA_LASTFM_KEY` geht. Der gespeicherte Key hat Vorrang.
- **ListenBrainz** braucht keinen Key.

## Cover

Unter **Cover** wählst du **Welche Cover verwendet werden**:

- **Ohne Logo bevorzugen** (Standard): Ein Online-Cover, das sicher kein Parental-Advisory-Logo hat, gewinnt. Sonst bleibt dein eigenes Cover. Ein Album ohne Cover bekommt das beste Online-Cover.
- **Lücken füllen:** deine Cover, Online-Cover nur, wo keines ist.
- **Nur Musikordner:** Es wird nichts heruntergeladen.

„Sicher ohne Logo“ stammt aus den Textangaben der Quelle, nicht aus dem Bild selbst. Sagt die Quelle nichts, ist es unbekannt. Wie du Logos in Bildern findest und entfernst, steht unter [Cover-Prüfung und Retusche](cover-check.md).

**Maximale Cover-Größe** begrenzt heruntergeladene Cover. **Vorhandene Cover verkleinern** wendet das auf frühere Downloads an. Cover in deinem Musikordner bleiben unverändert.

### Cover wählen oder hochladen

Öffne die Albumseite und nimm den Knopf auf dem Cover, **Cover ändern**. Du siehst Cover aus dem Musikordner, vom Cover Art Archive, von fanart.tv und Apple Music, soweit bekannt mit **Ohne Logo** oder **Mit Parental Advisory** markiert.

- Wähle ein Cover oder **Bild hochladen** (JPEG, PNG oder WebP, bis 20 MB).
- Ein gewähltes oder hochgeladenes Cover bleibt, bis du **Automatisch** wählst.

### Cover quadratisch machen

Ist ein Cover nicht quadratisch, nimm **Quadratisch machen** am selben Knopf. Wähle **Zuschneiden** (den Ausschnitt ziehen und zoomen) oder **Strecken**. Die Dateien im Musikordner bleiben unverändert. Die Funktion gibt es auch in der Cover-Prüfung und in der Import-Historie.

## Songtexte

Für jeden Song nimmt Fjolka das erste Vorhandene:

1. eine `.lrc`-Datei neben dem Song,
2. den Songtext in den Tags,
3. LRCLIB. Die Antwort wird gemerkt; „nichts gefunden“ wird nach 30 Tagen erneut gefragt.

Importierte Downloads bekommen außerdem eine `.lrc`-Datei, damit der Text bei deiner Musik bleibt.

## Künstlerinfos und Künstlerdateien

Biografien (Deutsch und Englisch) und Fotos werden nach dem Abgleich geholt.

Fjolka liest auch `artist.nfo` und Bilder wie `folder.jpg` in deinen Künstlerordnern, wie Jellyfin und Kodi. Deine Dateien haben Vorrang vor Daten aus dem Internet. Auf der Karte **Künstlerdateien** schaltest du **Fehlende Dateien anlegen** ein und wählst die **Sprache der Biografie**. Dafür muss der Musikordner beschreibbar sein; vorhandene Dateien werden nie geändert. **Jetzt abgleichen** startet sofort. Details: [Künstlerdateien](../../artist-files.md) (englisch).

## Umbenannte Künstler

Manche Künstler ändern ihren Namen, etwa Eskimo Callboy, heute Electric Callboy. Fjolka zeigt sie als einen Künstler, in der Web-App, in Android Auto und in Subsonic-Apps, und findet sie unter beiden Namen. Erkannt werden sie an ihrer MusicBrainz-ID und an den Namen, die MusicBrainz für sie kennt.

Das passiert von selbst nach einem Scan und sobald die Künstlerinfos geholt sind. Deine Dateien und ihre Tags werden nicht geändert. Dafür sind die Online-Abfragen nötig; mit `FJOLKA_METADATA_ONLINE=false` werden keine Namen von MusicBrainz geholt.

## Ähnliche Musik

Die Karte **Entdecken** baut aus ListenBrainz, Last.fm und dem, was auf deinem Server gehört wird, ein Netz ähnlicher Künstler und Titel. Es aktualisiert sich alle paar Stunden von selbst; **Jetzt abgleichen** startet sofort. Radios und Mixe nutzen es. Ohne Online-Abfragen zählt nur euer Hörverlauf.
