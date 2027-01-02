# Playlists

Eine Playlist ist deine eigene Songliste. Du kannst sie teilen, Fjolka Entdeckungen einstreuen lassen und Listen von anderen Diensten mitbringen.

![Eine Playlist](../../screenshots/playlist-de.png)

## Anlegen und füllen

1. Öffne **Playlists** und wähle **Neue Playlist**.
2. Gib einen Namen ein und wähle **Anlegen**.
3. Wähle im Menü **⋯** eines Songs oder Albums **Zur Playlist hinzufügen** und die Liste. **Neue Playlist …** legt gleich eine an.

Ist ein Song schon drin, auch von einem anderen Album, fragt Fjolka nach. Du kannst **Nicht hinzufügen**, **Trotzdem hinzufügen** oder bei mehreren Songs **Nur neue hinzufügen** wählen.

Zum Entfernen öffnest du das Menü des Songs und wählst **Aus Playlist entfernen**.

Im Menü deiner Playlist stehen **Umbenennen**, **Duplikate finden** und **Playlist löschen**. **Duplikate finden** listet Songs, die mehrfach in der Liste sind. Angehakte Einträge werden entfernt. Live-Versionen und Remixe zählen als eigene Songs. Beim Löschen der Playlist bleiben die Songs in der Bibliothek.

## Teilen

Schalte bei deiner Playlist **Für andere freigeben** ein. Alle Profile auf diesem Server können sie dann sehen und abspielen, aber nicht ändern. Geteilte Listen anderer stehen unter **Von anderen geteilt**. Mit **Als eigene Playlist speichern** bekommst du eine eigene Kopie.

## Entdeckungen einstreuen

Schalte bei einer Playlist **Entdeckungen einstreuen** ein. Dann erscheinen passende Songs, die nicht in der Liste sind, zwischen ihren Songs, markiert als **Vorschlag**. Du kannst einen Vorschlag übernehmen oder verwerfen. Intros, Interludes, Skits und Outros werden nicht vorgeschlagen, es sei denn, dir gefällt der Song (Herz).

Die Vorschläge passen zur Playlist als Ganzes. Fjolka vergleicht die Genres eines Künstlers mit denen aller Künstler in der Liste. Eine Rap-Playlist bekommt keine Rockband, nur weil sie berühmt ist. Eine Liste mit Rap und Rock bekommt beides. Je weiter außen dein [Entdeckungsradius](discover.md#den-entdeckungsradius-einstellen) steht, desto mehr andere Genres kommen hinein. Ein Künstler mit ungenauen Genres kann herausfallen.

Wie oft das passiert, stellst du unter **Einstellungen › Wiedergabe** bei **Vorschläge in Playlists** ein: **Aus**, **Wenig** (nach je 5 Songs), **Mittel** (je 3) oder **Viel** (je 2).

## Themen- und Genre-Playlists

Auf [Entdecken](discover.md#genres-und-themen) kannst du Playlists zu einem Thema oder Genre anlegen. Fjolka mischt sie neu. Willst du die aktuellen Songs behalten, wähle **Als Playlist speichern**.

## Eine Playlist übernehmen

Wähle **Playlists › Playlist übernehmen**. Songs, die schon in der Bibliothek sind, stehen sofort in deiner neuen Playlist. Die anderen werden gesucht und als fehlend angezeigt. Sie rücken an ihren ursprünglichen Platz, sobald sie da sind.

Zwei Wege:

- **Link oder Datei**: Füge den Link zu einer Playlist von Spotify, Deezer, YouTube Music oder YouTube ein. Die Playlist muss öffentlich sein. Du kannst auch **CSV-Datei hochladen** (zum Beispiel von Exportify oder TuneMyMusic).
- **Meine Playlists**: Wähle aus deinen eigenen Listen und Favoriten bei einem Dienst, wie unten beschrieben.

Vor dem Bestätigen kannst du den **Name der Playlist** festlegen und diese Schalter setzen:

- **Fehlende Alben automatisch laden**: Fjolka lädt die fehlenden Alben. Nur sichtbar, wenn du keine Wunsch-Limits hast und Downloads eingerichtet sind. Sonst kannst du dir die [Alben danach wünschen](requests.md).
- **Mit dem Original abgleichen**: Neue Songs des Originals kommen täglich dazu. Bei Dateien nicht möglich.

Ohne verbundenes Konto zeigt Spotify bei langen Listen oft nur die ersten Songs (etwa 100). Fjolka sagt es, wenn die Liste abgeschnitten wurde.

### Von Spotify übernehmen

Für private und lange Playlists und deine Lieblingssongs verbindest du dein eigenes Konto. Du brauchst **Spotify Premium** und etwa 3 Minuten. Fjolka liest nur und ändert bei Spotify nichts.

1. Öffne **Einstellungen › Spotify** und wähle **Mit Spotify verbinden**. Eine Anleitung mit 6 Schritten öffnet sich.
2. Wähle **Spotify-Dashboard öffnen**, melde dich an und wähle „Create app“.
3. Schreib bei „App name“ und „App description“ zum Beispiel „Fjolka“.
4. Trage bei „Redirect URIs“ genau die Adresse aus der Anleitung ein (mit **Kopieren**) und klicke auf „Add“. Fragt Spotify nach der Schnittstelle, wähle „Web API“. Akzeptiere die Bedingungen und klicke auf „Save“.
5. Kopiere in deiner neuen App unter „Basic Information“ die **Client-ID** und füge sie in Fjolka ein. Ein Secret brauchst du nicht.
6. Wähle **Bei Spotify anmelden** und erlaube den Zugriff.
7. Wie es weitergeht, hängt von der Serveradresse ab:
   - Mit einer `https://`-Adresse landest du meist wieder in Fjolka und bist verbunden.
   - Sonst zeigt der Browser eine Seite, die sich nicht laden lässt (`127.0.0.1`). Das ist richtig so. Kopiere die ganze Adresse aus der Adresszeile, füge sie in Fjolka ein und wähle **Verbinden**.

Danach wählst du **Playlists auswählen** (oder **Playlist übernehmen › Meine Playlists › Spotify**), hakst deine Listen an und bestätigst. **Trennen** hebt die Verbindung auf. Verbinde das Konto in einem Browser am Computer, nicht in der Android-App.

Playlists anderer gibt Spotify nicht komplett heraus. Tipp: Kopiere in Spotify alle Songs so einer Liste in eine eigene neue Playlist. Die lässt sich vollständig übernehmen.

### Von Deezer übernehmen

Du meldest dich nicht an. Dein Deezer-Profil muss öffentlich sein.

1. Wähle **Playlist übernehmen › Meine Playlists › Deezer**. **Anleitung** führt dich durch.
2. Öffne deezer.com, melde dich an, klicke auf dein Profilbild und wähle „Mein Profil“. In der Deezer-App: Profil, dann Teilen, dann Link kopieren.
3. Ist dein Profil privat, schalte in den Datenschutz-Einstellungen von Deezer „Privates Profil“ aus. Nach dem Übernehmen kannst du es wieder einschalten.
4. Füge den Link bei **Link zu deinem Deezer-Profil** ein und wähle **Profil verbinden**.
5. Hake Favoriten und Playlists an und bestätige.

### Von YouTube Music übernehmen

YouTube Music hat keine offene Schnittstelle, deshalb lädst du einen Export von Google hoch.

1. Öffne takeout.google.com mit dem Google-Konto, das du bei YouTube Music nutzt.
2. Klicke auf „Auswahl aufheben“ und hake nur „YouTube und YouTube Music“ an.
3. Klicke auf „Alle YouTube-Daten ausgewählt“ und lass nur die Musik-Mediathek („music“) und „Playlists“ angehakt. Bestätige mit „OK“.
4. Wähle „Nächster Schritt“, „Einmal exportieren“ und „.zip“, dann „Export erstellen“. Google schickt dir per E-Mail einen Link. Das dauert Minuten bis Stunden.
5. Lade die ZIP-Datei herunter. Nicht entpacken.
6. Wähle in Fjolka **Playlist übernehmen › Meine Playlists › YouTube Music** und dann **Export hochladen**.
7. Hake Listen an. Enthält eine deine Lieblingssongs, hake **Das sind meine Lieblingssongs** an.

Fjolka liest nur die Songlisten. Ein Export lässt sich nicht abgleichen. Lädst du später einen neuen hoch, kommen nur neue Songs dazu.

### Favoriten werden zu Likes

Übernimmst du Favoriten, gibt **Als Lieblingssongs in Fjolka markieren** jedem Song ein Herz. Fjolka nimmt nie eines weg. **Zusätzlich als Playlist anlegen** erstellt auch eine Liste.

### Fehlende Songs und Abgleich

Die Playlist zeigt fehlende Songs ausgegraut mit ihrem Stand, etwa **Fehlt**, **Lädt** oder **Nicht gefunden**. **Album wünschen** fragt es an. Mit dem Suchknopf (**Manuell suchen**) wählst du selbst den richtigen Song oder das richtige Album.

**Playlists › Übernahmen** listet alle Übernahmen, auch Favoriten ohne Playlist. Oben in der Playlist schaltest du **Täglich mit dem Original abgleichen** ein oder aus, ohne Wunsch-Limits auch **Fehlende Alben automatisch laden**. Im Menü der Playlist stehen **Fehlende Songs erneut suchen**, **Jetzt abgleichen** und **Verknüpfung lösen**. Songs, die du selbst entfernt hast, kommen nicht wieder.

Mehr Details: [Playlist import](../../playlist-import.md) (englisch).
