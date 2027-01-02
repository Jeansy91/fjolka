# Dein Konto

Hier änderst du Name, Bild und Passwort, schützt deine Anmeldung und verwaltest, was mit deinem Profil verbunden ist. Klicke oben rechts auf dein Profilbild und wähle **Einstellungen**.

## Profil

Unter **Einstellungen › Profil**:

- **Bild hochladen** fügt ein Profilbild hinzu. Zieh es zurecht, zoome und speichere. **Bild ändern** und **Entfernen** gehen später.
- **Anzeigename** ist der Name, den die App zeigt. Wähle **Speichern**.
- Der Benutzername lässt sich nicht ändern.

Die Seite zeigt auch, ob du **Mitglied** oder **Admin** bist.

## Passwort

1. Öffne **Einstellungen › Sicherheit**.
2. Gib **Aktuelles Passwort** und **Neues Passwort** ein (mindestens 8 Zeichen).
3. Wähle **Speichern**.

Nach der Änderung werden deine anderen Geräte abgemeldet und alle App-Passwörter widerrufen. Leg für deine Apps neue an. Passkeys und Zwei-Faktor-Anmeldung bleiben.

Passwort vergessen? Bitte deinen Admin, ein neues zu setzen, siehe [Personen und Rechte](../admin/users.md).

## Zwei-Faktor-Anmeldung

Mit der Zwei-Faktor-Anmeldung reicht dein Passwort allein nicht mehr. Du gibst zusätzlich einen sechsstelligen Code aus einer Authenticator-App auf deinem Handy ein, zum Beispiel Aegis, 2FAS oder Google Authenticator. Das ist freiwillig.

1. Öffne **Einstellungen › Sicherheit** und wähle unter **Zwei-Faktor-Anmeldung** **Einrichten**.
2. Gib dein Passwort ein.
3. Scanne das Bild mit deiner Authenticator-App. Geht das nicht, tippe den Schlüssel darunter in die App ein.
4. Gib den Code ein, den die App anzeigt.
5. Speichere die zehn Wiederherstellungscodes, zum Beispiel in einem Passwort-Manager. Sie werden nur einmal angezeigt.

Ab dann fragt Fjolka nach deinem Passwort auch nach einem Code. Hast du dein Handy nicht da, wähle **Wiederherstellungscode verwenden**. Jeder gilt einmal. **Neue Wiederherstellungscodes** ersetzt alle, **Ausschalten** beendet die Zwei-Faktor-Anmeldung. Für beides brauchst du Passwort und Code.

Geräte, die schon angemeldet sind, bleiben angemeldet. Apps mit App-Passwort laufen weiter und fragen nie nach einem Code.

Ein Code wird immer abgelehnt? Dann geht wahrscheinlich die Uhr deines Handys oder des Servers falsch. Schalte die automatische Uhrzeit ein.

## Passkeys

Mit einem Passkey meldest du dich per Fingerabdruck, Gesicht oder Displaysperre an, ohne Passwort und Code.

1. Öffne **Einstellungen › Sicherheit** und wähle **Passkey hinzufügen**.
2. Gib ihm einen Namen und gib dein Passwort ein, bei eingeschalteter Zwei-Faktor-Anmeldung auch einen Code.
3. Bestätige im Fenster deines Browsers oder Passwort-Managers.

Auf der Anmeldeseite gibt es dann **Mit Passkey anmelden**. Höchstens 20 Passkeys sind möglich. Du kannst sie umbenennen und entfernen.

- Passkeys brauchen eine Adresse mit Domainnamen und HTTPS. Über eine IP-Adresse oder einfaches HTTP erlauben Browser sie nicht. Hilfe für deinen Admin steht unter [Reverse-Proxy und HTTPS](../admin/reverse-proxy.md#passkeys).
- Ein Passkey gehört zu der Adresse, unter der du ihn hinzugefügt hast. Bekommt dein Server einen neuen Namen oder Port, leg einen neuen an.
- Dein Passwort bleibt gültig. Damit ein gestohlenes Passwort nicht reicht, schalte zusätzlich die Zwei-Faktor-Anmeldung ein.
- Die Android-App kann keine Passkeys. Melde dich dort mit Passwort und Code an.

Gerät und Wiederherstellungscodes verloren? Bitte deinen Admin, beides zurückzusetzen, siehe [Personen und Rechte](../admin/users.md#zwei-faktor-anmeldung-und-passkeys).

## App-Passwörter

Apps wie Symfonium verbinden sich mit App-Passwörtern, eines pro App oder Gerät. Unter **Einstellungen › Apps** kannst du sie erstellen, kopieren und **Widerrufen**. Du siehst, wann jedes zuletzt benutzt wurde. Höchstens 20 sind möglich. Admins sehen deine App-Passwörter nicht. Einrichtung einer App: [Subsonic-Apps](apps.md#subsonic-apps).

## Weitere Einstellungen

| Wo | Was |
| --- | --- |
| **Einstellungen › Darstellung** | Farbschema, Helligkeit, Sprache, Lossless-Schilder. Siehe [Erste Schritte](getting-started.md#sprache-und-aussehen). |
| **Einstellungen › Wiedergabe** | [Klangqualität](playback.md#klangqualität), Chromecast, Vorschläge in Playlists, abgelehnte Songs, automatisches Laden neuer Musik. |
| **Einstellungen › Apps** | Android-App und App-Passwörter. |
| **Einstellungen › Spotify** | Spotify für [Übernahmen](playlists.md#von-spotify-übernehmen) verbinden. |

Manche Einstellungen gelten nur für das Gerät, das du benutzt, etwa die **Streaming-Qualität** und der Google-Cast-Schalter.

## Abmelden

Klicke auf dein Profilbild und wähle **Abmelden**. Tu das auf gemeinsam genutzten Computern. In der Android-App bleiben deine Downloads auf dem Handy, nach der Anmeldung siehst nur du sie wieder.

## Was andere sehen

Andere sehen deine geteilten Playlists mit deinem Namen. Verlauf, Likes und Einstellungen gehören dir. Spielst du auf einem Chromecast, sehen andere das Gerät als **Wird benutzt**.

## Konto löschen

Nur ein Admin kann ein Konto entfernen. Dabei werden deine Plays und Likes gelöscht. Frag deinen Admin.
