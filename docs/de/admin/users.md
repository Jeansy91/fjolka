# Personen und Rechte

Jede Person im Haus bekommt ein Konto. Alle teilen sich die Bibliothek und haben eigene Plays, Likes, Playlists und Mixe. Hier erfährst du, wie du Konten verwaltest und was die Rollen dürfen.

![Verwaltung, Personen](../../screenshots/admin-people-de.png)

## Rollen

Es gibt zwei Rollen.

| Möglich für | Mitglied | Admin |
|-------------|----------|-------|
| Hören, suchen, Playlists anlegen, liken und disliken | ja | ja |
| Subsonic-API mit eigenen App-Passwörtern | ja | ja |
| Musik wünschen | ja, mit deinen Regeln für Freigabe und Limit | ja, sofort angenommen, ohne Limit |
| Wünsche freigeben oder ablehnen | nein | ja |
| **Verwaltung** öffnen (Bibliothek, Cover, Aufräumen, Downloads, Personen) | nein | ja |
| Albumcover ändern, Chromecasts per IP-Adresse hinzufügen | nein | ja |

Mindestens ein Admin bleibt immer bestehen.

## Eine Person hinzufügen

1. Öffne **Verwaltung › Personen**.
2. Drücke **Person hinzufügen**.
3. Fülle **Benutzername**, **Anzeigename** (freiwillig), **Passwort** und **Rolle** aus.
4. Drücke noch einmal **Person hinzufügen**.

Ein Benutzername hat 1 bis 64 Zeichen: Buchstaben, Ziffern, `.`, `_`, `-` und `@`. Groß- und Kleinschreibung ist bei der Anmeldung egal. Er lässt sich später nicht ändern. Ein Passwort braucht mindestens 8 Zeichen.

Gib der Person die Adresse und das erste Passwort. Ändern kann sie es unter **Einstellungen › Sicherheit**.

## Rolle ändern

Öffne das Menü neben dem Namen und wähle **Zum Admin machen** oder **Zum Mitglied machen**.

## Passwörter

- Jede Person ändert ihr Passwort unter **Einstellungen › Sicherheit**. Andere Geräte werden dann abgemeldet.
- Ein Admin vergibt für jemand anderen über **Passwort setzen** im Menü ein neues. Die Person wird überall abgemeldet.
- In beiden Fällen werden alle App-Passwörter des Kontos widerrufen. Handy-Apps brauchen ein neues.

Kommt niemand mehr als Admin hinein, siehe [Fehlerbehebung](troubleshooting.md#das-admin-passwort-ist-vergessen).

Nach 10 Fehlversuchen für einen Namen von derselben Adresse innerhalb von 15 Minuten ist die Anmeldung eine Weile gesperrt. Außerdem gelten Grenzen von 30 je Adresse und 50 je Benutzername.

## Zwei-Faktor-Anmeldung und Passkeys

Jede Person entscheidet selbst unter **Einstellungen › Sicherheit**, ob sie das nutzt, siehe [Dein Konto](../user/account.md#zwei-faktor-anmeldung). In der Liste siehst du, wer es tut. Beides bleibt, wenn sich ein Passwort ändert: Hatte vielleicht jemand Fremdes Zugriff auf ein Konto, setze es ebenfalls zurück.

Hat jemand Handy und Wiederherstellungscodes verloren, öffne das Menü neben dem Namen und wähle **2FA und Passkeys zurücksetzen**. Fjolka entfernt den zweiten Faktor, die Wiederherstellungscodes und alle Passkeys der Person und meldet sie überall ab. Das Passwort bleibt. Für dich selbst geht das nicht. Bist du der einzige Admin, nutze den [Befehl auf dem Server](troubleshooting.md#der-zweite-faktor-ist-verloren).

App-Passwörter gelten ohne zweiten Faktor, weil Subsonic-Apps nicht danach fragen können. Sie öffnen nur die Subsonic-Schnittstelle, nicht die Web-App.

## App-Passwörter

Subsonic-Apps bekommen nicht das Kontopasswort. Jede Person erstellt unter **Einstellungen › Apps** mit **App-Passwort erstellen** eines pro App und entzieht es mit **Widerrufen**. Es wird nur einmal angezeigt. Admins sehen die App-Passwörter anderer nicht. Siehe [subsonic.md](../../subsonic.md).

## Eine Person entfernen

Wähle im Menü neben dem Namen **Entfernen** und bestätige. Plays, Likes und Playlists der Person werden gelöscht. Das lässt sich nicht rückgängig machen. Die Musik bleibt. Dich selbst kannst du nicht entfernen.

## Profilbilder

Jede Person legt ihr Bild unter **Einstellungen › Profil** mit **Bild hochladen** selbst fest und löscht es mit **Entfernen**. Das Bild liegt in der Datenbank. Admins können keine Bilder für andere setzen.

## Wunschregeln je Person

Bei jedem Mitglied stehen unter **Verwaltung › Personen** zwei Einstellungen:

- **Wünsche brauchen Freigabe**: Standard, **Ja** oder **Nein**.
- **Wochenlimit**: Standard, **Unbegrenzt** oder eine Anzahl pro Woche.

Den Standard für alle stellst du unter **Verwaltung › Wünsche** ein. Siehe [Anfragen und Neuerscheinungen](requests.md).
