# Admin-Handbuch

Dieses Handbuch ist für die Person, die den Fjolka-Server betreibt. Es zeigt, wie du ihn installierst, für deinen Haushalt einrichtest und am Laufen hältst. Wie man die App benutzt, steht im [Benutzerhandbuch](../user/index.md).

Fjolka ist ein einzelnes Serverprogramm mit einer PostgreSQL-Datenbank. Es liest deinen Musikordner und liefert die Web-App, die Subsonic-API für Handy-Apps und die Audiostreams. Images gibt es für amd64 und arm64, auch für den Raspberry Pi 5.

## Einrichten

1. [Installation](installation.md): Docker Compose, Einrichtungs-Token, Ordner und Rechte.
2. [Reverse-Proxy und HTTPS](reverse-proxy.md): nötig, sobald der Server aus dem Internet erreichbar ist.
3. [Erste Schritte](first-steps.md): was du nach der ersten Anmeldung prüfst.
4. [Personen und Rechte](users.md): Konten für alle im Haus.
5. [Konfiguration](configuration.md): alle Umgebungsvariablen.

## Die Bibliothek pflegen

- [Musikbibliothek und Einlesen](library.md)
- [Metadaten, Cover und Songtexte](metadata.md)
- [Cover-Prüfung und Retusche](cover-check.md)
- [Bibliothek aufräumen](cleanup.md)

## Neue Musik holen

- [Downloads](downloads.md): Prowlarr, qBittorrent und SABnzbd.
- [Anfragen und Neuerscheinungen](requests.md)
- [Alte Musik im Download-Ordner](leftovers.md)

## Betrieb

- [Wiedergabe und Geräte](playback.md): Umwandeln, Chromecast, Subsonic-Apps, Android-App.
- [Sicherung und Updates](backup-and-updates.md)
- [Fehlerbehebung](troubleshooting.md)

## Was du vorher entscheiden solltest

| Frage | Kurze Antwort |
|-------|---------------|
| Nur zu Hause oder auch von unterwegs? | Von unterwegs: mit HTTPS davor oder über ein VPN. Siehe [Reverse-Proxy und HTTPS](reverse-proxy.md). |
| Darf Fjolka deine Musikdateien ändern? | Nur zum Hören bindest du den Musikordner schreibgeschützt ein. Downloads, Aufräumen und Künstlerdateien brauchen Schreibrechte. Siehe [Installation](installation.md#musikordner-nur-lesen-oder-beschreibbar). |
| Darf Fjolka online nachschlagen? | Standardmäßig fragt es Dienste wie MusicBrainz und LRCLIB. Das lässt sich abschalten, siehe [Konfiguration](configuration.md#online-dienste). |

**Verwaltung** und **Einstellungen** sind in diesem Handbuch Seiten der Web-App. Beide findest du im Menü hinter deinem Profilbild. **Verwaltung** sehen nur Admins.
