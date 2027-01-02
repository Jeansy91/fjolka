# Lautsprecher und andere Geräte

Du kannst auf einem anderen deiner Handys oder Computer, auf einem Chromecast oder auf einem AirPlay-Lautsprecher abspielen. Diese Seite zeigt wie.

## Deine Geräte

Öffne **Geräte** in der Wiedergabeleiste. Auf Handy und Tablet steht es im Menü **⋯**. Das Feld zeigt **Dieses Gerät** und **Deine anderen Geräte** mit dem, was sie spielen.

Ein Gerät erscheint, wenn Fjolka dort geöffnet und mit deinem Profil angemeldet ist. Dann kannst du:

- **Hier weiterhören**: seine Warteschlange auf dem Gerät in deiner Hand übernehmen.
- **Dorthin schicken**: was du gerade hörst auf das andere Gerät legen.
- Bei einem verbundenen Gerät **Zurück**, **Abspielen/Pause** und **Weiter** nutzen.
- Es mit dem Stift umbenennen, zum Beispiel „Küchentablet“.
- Ein Gerät, das offline ist, mit dem Papierkorb vergessen.

Nichts hört auf zu spielen, ohne dass du es willst. Spielt ein anderes deiner Geräte und dieses ist still, steht in der Leiste **Spielt auf** und der Gerätename.

Verweigert ein Browser das automatische Starten, tippe dort einmal auf Wiedergabe.

Die Android-App erscheint nur als Gerät, solange ihre Seite geöffnet ist. Sie heißt dort wie das Modell deines Handys.

## Chromecast

Chromecasts, die der Server in seinem Netzwerk findet, stehen im Feld **Geräte** unter **Chromecast**.

1. Starte einen Song.
2. Öffne **Geräte** und wähle den Chromecast.

Der Server steuert ihn dann selbst, die Musik läuft also auch bei geschlossenem Browser. Abspielen, Pause, Überspringen, Spulen, Lautstärke und Warteschlange gehen von jedem Browser aus. Während er spielt, steht der Lautstärkeregler des Chromecasts auch im Feld **Geräte** unter dem Gerät, so kannst du ihn auf Handys und Tablets einstellen; ein Tipp auf **Wird auf ... abgespielt** öffnet das Feld. Manche Geräte regeln ihre Lautstärke nur selbst, das steht dann dort. **Beenden** stoppt. **Wird benutzt** heißt, dort spielt gerade jemand anderes. Wählst du das Gerät trotzdem, übernimmst du es.

Das erreicht nur Geräte in deinem Heimnetz. Ein Radio wird auf dem Chromecast nicht nachgefüllt, er spielt die Songs, die er schon hat. Ein Neustart des Servers beendet die Wiedergabe.

Kein Gerät in der Liste? Wähle **Neu suchen**. Bleibt sie leer, frag deinen Admin. Admins können ein Gerät per IP-Adresse hinzufügen, siehe [Wiedergabe und Geräte](../admin/playback.md).

### Anderes Gerät

Für einen Chromecast, der nicht in deinem Heimnetz ist, gibt es **Anderes Gerät**. Das geht in Chrome oder Edge, nur mit einer `https://`-Adresse, und nutzt Googles eigene Geräteliste.

- Die Seite muss offen bleiben, während du streamst.
- Dafür muss unter **Einstellungen › Wiedergabe** der Schalter **Google Cast im Browser** an sein. Dann lädt dieser Browser ein Skript von Google. Willst du das nicht, schalte ihn aus.
- Öffne Fjolka über die Adresse des Servers, nicht über `localhost`.

## Music Assistant

Hat dein Admin Fjolka mit Music Assistant verbunden, stehen dessen Player im Feld **Geräte** unter **Music Assistant**. Du wählst sie wie einen Chromecast. Fjolka übergibt die ganze Warteschlange, und Music Assistant spielt sie ab. Home Assistant zeigt dann, was läuft und was als Nächstes kommt, und kann es steuern.

- Die Wiedergabeleiste in Fjolka zieht mit, auch wenn jemand in Music Assistant oder Home Assistant weiterspringt oder die Warteschlange ändert.
- Ein Chromecast, den auch Music Assistant kennt, steht nur einmal in der Liste, unter **Music Assistant**.
- Startet jemand auf dem Player außerhalb von Fjolka etwas anderes, gibt Fjolka ihn frei.
- Die Songs zählen wie immer zu deinem Hörverlauf.

Die Einrichtung steht unter [Wiedergabe und Geräte](../admin/playback.md#music-assistant-und-home-assistant).

## AirPlay

In Safari auf iPhone, iPad und Mac erscheint in der Leiste ein AirPlay-Symbol, sobald ein Gerät in der Nähe ist. Auf Handy und Tablet steht es im Menü **⋯**. Du musst nichts einrichten.

## Bluetooth und Auto

In der Android-App zeigt **Geräte** die Bluetooth-Lautsprecher und Kopfhörer, mit denen dein Handy verbunden ist. Zum Wechseln tippst du auf **Bluetooth-Gerät wählen**, dann öffnet sich die Auswahl von Android. Im Browser wechselst du in den Einstellungen deines Handys oder Computers, weil Webseiten Bluetooth-Geräte nicht sehen können. Fürs Auto siehe [Android Auto](apps.md#android-auto).

Mehr Details: [Casting](../../casting.md) (englisch).
