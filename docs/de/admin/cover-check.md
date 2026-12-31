# Cover-Prüfung und Retusche

Diese Seite hilft dir, schlechte Cover zu finden, zu reparieren und das Parental-Advisory-Logo zu entfernen. Ohne deinen Klick wird dabei kein Cover geändert.

![Cover-Prüfung mit Funden](../../screenshots/admin-covers-de.png)

## Cover-Prüfung

Öffne **Verwaltung › Cover-Prüfung**. Die Prüfung läuft nach Scans und Cover-Downloads oder wenn du **Jetzt prüfen** drückst. Sie schaut sich das Cover an, das jedes Album gerade zeigt.

Sie findet unter anderem:

| Befund | Bedeutung |
|---|---|
| **Zu klein** | kürzere Seite unter der **Mindestauflösung** (Standard 500 px) |
| **Hochskaliert** | ein kleines Bild, das vergrößert wurde |
| **JPEG-Artefakte**, **Blockartefakte** | starke Kompression |
| **Nicht quadratisch** | Breite und Höhe weichen um mehr als 2 % ab |
| **Rand**, **Schief** | Rand eines abfotografierten oder gescannten Covers |
| **Parental-Advisory-Logo** | braucht den Retusche-Dienst |

Rahmen und einfarbige Hintergründe, die zur Gestaltung gehören, werden nicht gemeldet.

Zuerst kommen **Probleme**, dann **Hinweise**. Die Schwellen sind vorsichtig, manches schlechte Cover rutscht durch. Details: [Cover-Prüfung](../../covercheck.md) (englisch).

## Ein Cover reparieren

Jeder Eintrag bietet:

- **Besseres Cover suchen:** öffnet die Cover-Auswahl, siehe [Cover wählen oder hochladen](metadata.md#cover-wählen-oder-hochladen).
- **Quadratisch machen** bei Formatbefunden.
- **Retuschieren** bei einem Logo.
- **Ignorieren:** Das Album bleibt ausgeblendet, bis sich sein Cover ändert. Du findest es im Tab **Ignoriert**.
- **Neu prüfen**.

Cover, die sich nicht lesen ließen, stehen im Tab **Fehler**.

## Import-Historie

![Import-Historie](../../screenshots/admin-import-history-de.png)

**Verwaltung › Import-Historie** zeigt neue Alben mit ihren Covern, das neueste zuerst: Downloads, Upgrades und Importe aus dem Download-Ordner. Sie ist unabhängig von den Befunden oben.

- Filtere nach **Offen**, **Geprüft** oder **Alle** und nach Zeitraum.
- **Durchgehen** zeigt ein Cover nach dem anderen in groß. Drücke **Passt** oder **Cover austauschen**.
- **Auch Alben, die nicht über Fjolka kamen** nimmt dazu, was der Scanner gefunden hat.

Ein Cover ist wieder offen, wenn es sich ändert oder das Album erneut importiert wird.

## Retusche (optional)

Fjolka sucht zuerst ein Cover ohne Logo. Retuschieren ist der Ausweg: Ein eigener Dienst findet das Logo, auch das ältere „Parental Guidance“, und übermalt es. Das Original bleibt immer erhalten.

### Einrichten

1. Setze in `.env` `FJOLKA_RETOUCH_URL=http://retouch:8091`.
2. Starte mit der `compose.yaml` des Repositorys `docker compose --profile retouch up -d`. Hast du eine eigene Datei, füge den Dienst aus der [Retusche-Referenz](../../retouch.md#enable) (englisch) hinzu.
3. Beim ersten Start wird ein Modell von etwa 200 MB geladen. Der Dienst braucht rund 1 GB Arbeitsspeicher.
4. Warte unter **Verwaltung › Bibliothek** auf der Karte **Parental-Advisory-Logos** auf **Retusche-Dienst: bereit**.

> **Hinweis:** Der Dienst hat keine Anmeldung. Veröffentliche seinen Port nicht.

### Benutzen

1. Drücke **Bibliothek prüfen**. Das erzeugt nur Vorschläge.
2. Vergleiche unter **Zu prüfen** vorher und nachher. Dann **Übernehmen**, **Verwerfen** oder den Rahmen **Anpassen**.
3. Für ein einzelnes Album nimm **Logo entfernen** am Cover-Knopf der Albumseite. Wird kein Logo gefunden, zeichne den Rahmen selbst.

**Original wiederherstellen** am selben Knopf holt das alte Cover zurück. Die Dateien in deinem Musikordner werden nicht geändert.
