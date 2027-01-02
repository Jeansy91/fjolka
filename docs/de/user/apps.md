# Apps fürs Handy

Fjolka läuft im Browser deines Handys. Damit die Musik bei ausgeschaltetem Bildschirm weiterläuft, auch ohne Netz und im Auto, gibt es die Android-App. Auf anderen Handys, oder wenn du lieber einen anderen Player nutzt, nimmst du eine Subsonic-App.

## Android-App

Die App ist noch ein **Prototyp**. Sie zeigt dieselben Seiten wie der Browser und spielt mit einem eigenen Player. Die Musik läuft deshalb bei ausgeschaltetem Bildschirm und nach dem Wegwischen der App weiter. Es gibt Bedienelemente auf dem Sperrbildschirm und am Headset. Sie braucht Android 8 oder neuer.

### Die App holen

1. Öffne deinen Server auf dem Android-Handy im Browser und melde dich an.
2. Tippe im Hinweis **Fjolka als App** auf **Herunterladen**, oder geh zu **Einstellungen › Apps** und tippe unter **Fjolka für Android** auf **Herunterladen**. **Anleitung** zeigt die Schritte.
3. Öffne die geladene Datei. Android fragt einmal, ob dein Browser Apps installieren darf. Erlaube es und tippe auf „Installieren“.
4. Öffne Fjolka, gib deine Serveradresse ein, zum Beispiel `https://music.example.com`, und tippe auf **Verbinden**.
5. Melde dich wie gewohnt an.

Kein Download angeboten? Vielleicht bringt dein Server die App nicht mit. Frag deinen Admin, siehe [Wiedergabe und Geräte](../admin/playback.md). An den Versionen auf [GitHub](https://github.com/Jeansy91/fjolka/releases) hängt die APK ebenfalls.

Willst du später den Server wechseln, halte das App-Symbol lange gedrückt und wähle **Server wechseln**.

### Updates

Neue Versionen kommen von deinem Server. Gibt es eine, zeigt die App einen Hinweis; sie steht auch unter **Einstellungen › Apps**, zusammen mit **Nach Update suchen**.

Tippe auf **Jetzt installieren** und bestätige die Frage von Android. Während die App aktualisiert wird, stoppt die Wiedergabe. Beim ersten Mal öffnet die App stattdessen eine Android-Einstellung: Erlaube dort, dass Fjolka Apps installiert, geh zurück und tippe noch einmal auf **Jetzt installieren**. Beim Laden einer neuen Version zeigt ein Balken, wie viel schon da ist.

Ohne dein Tippen installiert die App nichts. Zeigt sie noch **Automatisch aktualisieren**, ist sie eine ältere, die die nächste Version von selbst installiert. Google Play Protect warnt dabei vielleicht ein letztes Mal; nach diesem Update gelten die Schritte oben.

### Offline hören

In der App haben Alben, Playlists, Lieblingssongs, Mixe und Themen einen Download-Pfeil. Ein Tipp darauf behält die Musik auf dem Handy.

**Einstellungen › Downloads** in der App zeigt, was gespeichert ist und wie viel Platz es braucht. Dort stellst du ein:

- **Download-Qualität** (Standard **Maximal**).
- **Nur im WLAN** (standardmäßig an).
- **Offline-Modus**: nur abspielen, was auf dem Handy ist.
- **Jetzt nach neuen Songs suchen** und **Alle Downloads entfernen**.

Downloads folgen dem Original: Neue Songs werden geladen, entfernte gelöscht. Unter 500 MB freiem Speicher pausieren die Downloads.

Außerdem hat die App einen **Zwischenspeicher** für Songs, die du gehört hast oder bald hören könntest, 2 GB, wenn du nichts änderst. Er räumt selbst auf.

Ohne Verbindung siehst du **Bibliothek** und **Playlists** mit deinen Downloads. Dein Verlauf wird später übertragen. Songtexte, Radios und neue Likes brauchen den Server.

### Android Auto

Android Auto versteckt Apps, die nicht aus dem Play Store kommen, bis du sie erlaubst. In der App gibt es unter **Einstellungen › Wiedergabe** den Knopf **So richtest du Android Auto ein**. Die Schritte:

1. Such in den Einstellungen deines Handys nach „Android Auto“ und öffne es.
2. Tippe ganz unten mehrmals (etwa zehnmal) auf „Version“ und bestätige die Entwicklereinstellungen.
3. Öffne über die drei Punkte die „Entwicklereinstellungen“ und schalte „Unbekannte Quellen“ ein.
4. Verbinde das Auto. Fehlt Fjolka, sieh in den Android-Auto-Einstellungen unter „Launcher anpassen“ nach.

Im Auto gibt es vier Seiten, dazu Suche und Sprachbefehle:

- **Start:** weiterhören, wo du aufgehört hast, der Entdeckermix, Lieblingssongs zufällig, ein Radio zum aktuellen Song, deine Tagesmixe und zuletzt Gehörtes.
- **Entdecken:** Themen und Künstler-Radios.
- **Playlists:** zuletzt gehörte, deine eigenen und geteilte.
- **Alben:** zuletzt gehörte, neue in der Bibliothek, nach Künstler und welche zum Wiederentdecken.

Es gibt Knöpfe für Gefällt mir, Zufall, Radio und Gefällt mir nicht.

Unter dem Titel des laufenden Songs zeigt Android Auto Künstler, Album und bei verlustfreier Musik „Lossless“. In manchen Autos mit eingebautem Android kannst du stattdessen den Künstler oder das Album antippen, um die Seite dazu zu öffnen, und verlustfreie Musik trägt ein Zeichen.

Mit **Automatisch abspielen** (unter **Einstellungen › Wiedergabe**, **Im Auto**) spielt Fjolka beim Verbinden dort weiter, wo du aufgehört hast. Damit du unterwegs deinen Server erreichst, brauchst du eine `https://`-Adresse oder ein VPN. Frag deinen Admin, oder lade Musik vorher herunter.

Mehr Details: [Android app](../../android.md) (englisch).

## Home Assistant

Home Assistant kann dir zeigen, was auf deinem Chromecast oder Lautsprecher läuft und was als Nächstes kommt. Öffne **Einstellungen › Apps** und wähle auf der Karte **Home Assistant** den Knopf **Einrichten**. Die Anleitung hat drei Schritte:

1. Wähle das Gerät und erstelle den Schlüssel.
2. Füge den Block in deine `configuration.yaml` ein und starte Home Assistant neu.
3. Füge die Karte zu deinem Dashboard hinzu.

Mit dem Schlüssel kann man nur lesen, nichts steuern. Du siehst nur Musik, die du über Fjolkas Geräteliste gestartet hast, nicht über **Anderes Gerät**. Änderst du dein Passwort, wird der Schlüssel gelöscht. Mehr Details: [Casting](../../casting.md#home-assistant) (englisch).

## Subsonic-Apps

Fjolka spricht das Subsonic-Protokoll, deshalb funktionieren Apps wie Symfonium, DSub, Substreamer oder Feishin. Sie brauchen ein eigenes **App-Passwort**. Dein Anmeldepasswort funktioniert dort nicht.

### Einrichten am Beispiel Symfonium

1. Öffne in der Web-App **Einstellungen › Apps**.
2. Gib bei **Name der App oder des Geräts** zum Beispiel „Symfonium auf meinem Handy“ ein und wähle **App-Passwort erstellen**.
3. Kopiere das Passwort jetzt. Es wird nur einmal angezeigt.
4. Lege in Symfonium eine neue Medienquelle vom Typ Subsonic an.
5. Trage **Serveradresse** und **Benutzername** von der Fjolka-Seite ein und das App-Passwort als Passwort.
6. Lass die App deine Bibliothek synchronisieren.

Andere Apps funktionieren genauso. Manche nehmen das App-Passwort als „API-Key“ und brauchen keinen Benutzernamen.

Gut zu wissen:

- Ein Stern in der App ist ein Herz in Fjolka. „Gefällt mir nicht“ gibt es nur in Fjolkas eigenen Apps.
- Deine Tagesmixe und der Entdeckungs-Mix erscheinen als schreibgeschützte Playlists.
- Ein Knopf für „Instant Mix“ oder „Radio“ nutzt Fjolkas Radio.
- Nimm pro App ein eigenes App-Passwort. **Widerrufen** meldet die App ab. Änderst du dein Kontopasswort, werden alle widerrufen.

Mehr Details: [Subsonic API](../../subsonic.md) (englisch).
