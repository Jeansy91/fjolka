# Wiedergabe und Geräte

Hier geht es um das, was du als Admin fürs Hören einrichtest: Umwandeln von Songs, Zwischenspeicher, Streamen auf andere Geräte, Handy-Apps und die Android-App. Wie man sie benutzt, steht unter [Lautsprecher und andere Geräte](../user/devices.md) und [Apps fürs Handy](../user/apps.md).

## Songs umwandeln

Wenn möglich, schickt Fjolka die Originaldatei. Es wandelt mit ffmpeg um, wenn der Browser ein Format nicht abspielt oder jemand eine niedrigere Qualität gewählt hat. ffmpeg steckt im Image. Der umgewandelte Stream beginnt, während ffmpeg noch arbeitet.

Jede Person wählt die Qualität je Gerät unter **Einstellungen › Wiedergabe**, **Streaming-Qualität**:

| Einstellung | Bitrate |
|-------------|---------|
| **Original** | die Datei, wie sie ist; umgewandelt nur, wenn der Browser sie nicht abspielt |
| **Maximal** | 320 kbit/s |
| **Hoch** | etwa 192 kbit/s |
| **Normal** | etwa 128 kbit/s |
| **Datensparer** | etwa 64 kbit/s |

Auf einem kleinen Server begrenzt `FJOLKA_TRANSCODE_WORKERS`, wie viele Umwandlungen gleichzeitig laufen. Standard ist die halbe Zahl der CPU-Kerne.

## Zwischenspeicher

Umgewandelte Songs bleiben im Cache-Volume (`/cache`), höchstens `FJOLKA_TRANSCODE_CACHE_SIZE`, standardmäßig `2G`. Du kannst einen anderen Wert setzen, zum Beispiel `10G`.

Im Volume liegen auch Vorschaubilder und Cover. Manche dieser Cover lassen sich nicht neu holen, lösche also nicht das ganze Volume. Siehe [Sicherung und Updates](backup-and-updates.md#was-du-sichern-solltest).

## Chromecast und AirPlay

**AirPlay** braucht keine Einrichtung. Safari zeigt ein Symbol, sobald ein Gerät in der Nähe ist.

**Chromecast** gibt es auf zwei Wegen. Die Geräte wählt man in der Wiedergabeleiste unter **Geräte**.

1. **Geräte, die der Server findet.** Der Server steuert sie, die Musik läuft also auch bei geschlossenem Browser weiter. Der Server muss sie sehen können.
2. **Anderes Gerät** (Chrome und Edge). Der Browser steuert das Gerät. Das braucht HTTPS, siehe [Reverse-Proxy und HTTPS](reverse-proxy.md). Dabei wird ein Skript von Google geladen; jede Person kann das unter **Einstellungen › Wiedergabe** abschalten.

Ein Container im Standardnetz von Docker empfängt keinen Multicast, der Server findet also nichts. Du hast zwei Möglichkeiten:

- Jedes Gerät von Hand eintragen: **Geräte** öffnen und **Gerät per IP-Adresse hinzufügen** wählen (nur Admins). Gib dem Gerät im Router eine feste Adresse. Erlaubt sind nur private Netzwerkadressen.
- Fjolka mit Host-Netzwerk betreiben. Die Datenbank muss dann auf `127.0.0.1` veröffentlicht werden, siehe [casting.md](../../casting.md#docker).

Die Geräte laden die Songs von der Adresse, mit der die Wiedergabe gestartet wurde. Erreichen sie die nicht, setze `FJOLKA_CAST_URL`.

Ein Gerät zeigt standardmäßig „Default Media Receiver“. Für einen eigenen Namen kannst du bei Google einen Empfänger registrieren (einmalige Gebühr) und seine ID unter **Verwaltung › Chromecast** bei **Eigener Empfänger-Name (Application-ID)** eintragen. Die Schaltfläche **So zeigt dein Gerät „Fjolka“** erklärt die Schritte.

## Subsonic-Apps

Apps wie Symfonium, DSub, Substreamer und Feishin verbinden sich mit der Serveradresse; die API liegt unter `/rest`. Einschalten musst du nichts. Jede Person erstellt unter **Einstellungen › Apps** ein App-Passwort.

Setze `FJOLKA_SECRET_KEY`, damit der Schlüssel für diese Passwörter nicht neben ihnen in der Datenbank liegt. Welche Funktionen es gibt, steht in [subsonic.md](../../subsonic.md).

## Android-App

Fjolka hat eine eigene Android-App mit Wiedergabe im Hintergrund, Downloads und Android Auto. Sie ist ein Prototyp.

- Der Server verteilt sie. Das veröffentlichte Image enthält die App, die zur Serverversion passt. Ein selbst gebautes Image hat keine.
- Installiert wird vom eigenen Server: Fjolka am Handy im Browser öffnen und unter **Einstellungen › Apps** auf **Herunterladen** tippen. Android fragt einmal, ob die Installation erlaubt ist.
- Beim Öffnen sucht die App nach einer neuen Version und bietet den Download an; installiert wird über den Browser. Nach einem Update des Servers ziehen die Apps also nach, sobald das jemand tut.
- Unterwegs braucht das Handy HTTPS oder ein VPN, um den Server zu erreichen.

Einzelheiten stehen in [android.md](../../android.md).
