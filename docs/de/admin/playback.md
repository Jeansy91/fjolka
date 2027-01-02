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

Beim Abspielen zeigen die Geräte „Fjolka“. Einrichten musst du dafür nichts.

## Music Assistant und Home Assistant

Home Assistant kann die Warteschlange eines Chromecasts nicht auslesen. Music Assistant kann eine anzeigen, aber nur eine, die es selbst abspielt. Deshalb kann Fjolka seine Warteschlange übergeben: Music Assistant spielt sie auf dem gewählten Lautsprecher, und Home Assistant zeigt und steuert sie über die Integration **Music Assistant**.

Du brauchst Music Assistant 2.11 oder neuer. Es muss Fjolka erreichen können und Fjolka umgekehrt auch.

1. Öffne in Fjolka **Verwaltung › Geräte** und wähle bei **Music Assistant** **Einrichten**.
2. Gib die Adresse von Music Assistant ein, zum Beispiel `http://192.168.1.20:8095`.
3. Öffne in Music Assistant als Admin **Einstellungen › Profil › Sicherheit**. Wähle unter **Langlebige Zugangstokens** **Neuen Token erstellen** und füge den Token in Fjolka ein. Er gilt ein Jahr.
4. Prüfe die Adresse, unter der Music Assistant Fjolka erreicht. `localhost` geht nicht.
5. Wähle **Verbinden**. Fjolka trägt sich in Music Assistant als OpenSubsonic-Quelle ein.

Die Player stehen danach für alle im Feld **Geräte**. Füge in Home Assistant die Integration **Music Assistant** hinzu, falls du sie noch nicht hast.

Der Player in Home Assistant zeigt den laufenden Song. Die ganze Warteschlange siehst du in Music Assistant selbst. Für die nächsten Songs auf einem Dashboard trägst du das in `configuration.yaml` ein, mit dem Namen deines Players statt `media_player.soundbar`, und startest Home Assistant neu:

```yaml
template:
  - triggers:
      - trigger: state
        entity_id: media_player.soundbar
      - trigger: time_pattern
        minutes: "/1"
    actions:
      - action: music_assistant.get_queue
        target:
          entity_id: media_player.soundbar
        data:
          limit: 500
        response_variable: answer
    sensor:
      - name: "Soundbar queue"
        unique_id: soundbar_queue
        icon: mdi:playlist-music
        state: "{{ (answer.values() | first)['items'] }}"
        attributes:
          next: >
            {% set q = answer.values() | first %}
            {% set ns = namespace(list=[]) %}
            {% for i in (q.queue_items | default([]))[((q.current_index or 0) + 1):][:10] %}
              {% set ns.list = ns.list + [i.name] %}
            {% endfor %}
            {{ ns.list }}
```

Lege dann eine **Markdown**-Karte an, die die nächsten zehn Songs auflistet:

```yaml
type: markdown
title: Als Nächstes
content: |
  {% for s in state_attr('sensor.soundbar_queue', 'next') or [] %}
  {{ loop.index }}. {{ s }}
  {% endfor %}
```

Gut zu wissen:

- Music Assistant liest deine Bibliothek einmal ein, bei einer großen dauert das eine Weile. Abspielen geht sofort.
- Die Quelle nutzt ein App-Passwort des Admins, der sie eingerichtet hat. Music Assistant zeigt deshalb auch dessen Playlists und Favoriten. Ändert diese Person ihr Passwort, wird es widerrufen. Wähle dann unter **Verwaltung › Geräte** **Neu verbinden**.
- Fjolka schaltet bei der Warteschlange, die es in Music Assistant übernimmt, Wiederholen und Autoplay aus.
- Der Lautsprecher zeigt den Namen, den Music Assistant ihm gibt, nicht „Fjolka“.
- Adresse und Token liegen in der Datenbank, der Token verschlüsselt.

## Subsonic-Apps

Apps wie Symfonium, DSub, Substreamer und Feishin verbinden sich mit der Serveradresse; die API liegt unter `/rest`. Einschalten musst du nichts. Jede Person erstellt unter **Einstellungen › Apps** ein App-Passwort.

Setze `FJOLKA_SECRET_KEY`, damit der Schlüssel für diese Passwörter nicht neben ihnen in der Datenbank liegt. Welche Funktionen es gibt, steht in [subsonic.md](../../subsonic.md).

## Android-App

Fjolka hat eine eigene Android-App mit Wiedergabe im Hintergrund, Downloads und Android Auto. Sie ist ein Prototyp.

- Der Server verteilt sie. Das veröffentlichte Image enthält die App, die zur Serverversion passt. Ein selbst gebautes Image hat keine.
- Installiert wird vom eigenen Server: Fjolka am Handy im Browser öffnen und unter **Einstellungen › Apps** auf **Herunterladen** tippen. Android fragt einmal, ob die Installation erlaubt ist.
- Beim Öffnen sucht die App nach einer neuen Version und bietet an, sie mit einem Tipp zu installieren. Nach einem Update des Servers ziehen die Apps also nach, sobald das jemand tut.
- Unterwegs braucht das Handy HTTPS oder ein VPN, um den Server zu erreichen.

Einzelheiten stehen in [android.md](../../android.md).
