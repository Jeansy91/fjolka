# Anfragen und Neuerscheinungen

Auf dieser Seite legst du fest, wer neue Musik bekommt: Freigaben, Limits, beobachtete Künstler und automatische Downloads. Was die Personen tun, steht unter [Musik anfragen](../user/requests.md). Suche und Download müssen eingerichtet sein, siehe [Downloads](downloads.md). Bis Prowlarr und ein Download-Client eingerichtet sind, blendet Fjolka den Tab **Wünsche**, diesen Abschnitt und alles andere aus, was nur für neue Musik da ist.

![Verwaltung, Wünsche](../../screenshots/admin-requests-de.png)

## So läuft ein Wunsch

1. Jemand sucht unter **Wünsche** und drückt bei einem Album **Anfragen** (oder **Wünschen**), oder fragt, einen Künstler zu beobachten.
2. Ist eine Freigabe nötig, wartet er auf einen Admin.
3. Ein freigegebenes Album erscheint im Tab **Alben** unter **Wird gesucht**. Ein freigegebener Künstler wird beobachtet.

Wünsche von Admins werden sofort angenommen und haben kein Limit.

## Freigabe und Wochenlimit

Die Standards stehen unter **Verwaltung › Wünsche**:

- **Freigabe (Standard für alle):** **Admin gibt frei** (Standard) oder **Automatisch freigeben**.
- **Wünsche pro Mitglied und Woche (Standard für alle):** `0` heißt unbegrenzt. Gezählt werden die letzten 7 Tage. Zurückgezogene Wünsche zählen nicht.

Für eine einzelne Person öffnest du **Verwaltung › Personen** und setzt **Wünsche brauchen Freigabe** und **Wochenlimit**. Siehe [Personen und Rechte](users.md).

## Über Wünsche entscheiden

Unter **Wünsche** beginnt der Tab **Alben** mit **Wartet auf dich**: offene Anfragen, Importe zum Prüfen und Alben, deren Downloads fehlgeschlagen sind. Bei einer Anfrage drückst du **Freigeben** oder **Ablehnen**, mit optionalem Grund. **Alle anzeigen** öffnet die ganze Liste.

**Entfernen** nimmt einen Wunsch aus der Liste. Bei einem freigegebenen Album fällt es auch von der Liste der gesuchten Alben, außer es lädt gerade oder ist importiert.

## Beobachtete Künstler

**Künstler beobachten** (Mitglieder: **Beobachten anfragen**) verfolgt Neuerscheinungen. Ältere Alben kommen nur, wenn du **Auch ältere Alben laden** anhakst.

Im Tab **Künstler** schalten Admins je Künstler:

- **Neues:** Neue Alben werden am Erscheinungstag gesucht.
- **Ältere Alben:** Alle bisherigen Studioalben, die in der Bibliothek fehlen, kommen auf die Wunschliste. Livealben und Compilations nicht.

Ein Mitglied mit Wochenlimit, das ältere Alben will, braucht immer eine Freigabe. Ältere Alben werden erst gesucht, wenn nichts anderes wartet. Schaltest du **Ältere Alben** aus, verschwinden die noch nicht geladenen.

## Neuerscheinungen und Upgrades

Unter **Verwaltung › Downloads**, Karte **Neuerscheinungen und Upgrades**:

| Einstellung | Bedeutung |
|---|---|
| **Prüfung auf Neuerscheinungen** | alle 6 oder 12 Stunden, täglich (Standard), alle 3 Tage oder wöchentlich |
| **Gleichzeitige Suchen** | wie viele Alben gleichzeitig gesucht werden (Standard 3) |
| **Neue EPs ebenfalls automatisch suchen** | standardmäßig aus; Singles und Livealben werden so nie gesucht |
| **EPs auslassen, die ganz auf Alben enthalten sind** | standardmäßig an; eine EP wird nicht von selbst geladen, wenn alle ihre Songs auf Alben in der Bibliothek sind. Wünsche werden immer geladen |
| **Upgrades für die ganze Bibliothek** | sucht auch bessere Kopien von Alben, die schon vor Fjolka da waren |

Unter dieser Einstellung listet **Ausgelassene EPs**, was nicht geladen wurde, mit den Alben, auf denen die Songs sind. **Trotzdem laden** holt die EP doch. Solange ein Album desselben Künstlers noch geladen wird, steht bei einer automatisch gesuchten EP unter **Wird gesucht** **Wartet auf ein Album**. Mehr dazu: [EPs, die schon auf Alben sind](../../acquisition.md#eps-that-are-on-albums-already) (englisch). EPs, die schon in der Bibliothek liegen, behandelst du unter [Aufräumen](cleanup.md#singles-und-eps).

Im Tab **Alben** zeigen **Demnächst** und **Neu erschienen**, was beobachtete Künstler veröffentlichen. Upgrades brauchen **Upgrades suchen** im Qualitätsprofil. Auf einer Albumseite merkt **Upgrade suchen** ein einzelnes Album vor.

## Release-Radar und Wochentipps

Jede Person sieht auf der Entdecken-Seite ein Release-Radar und wöchentliche Tipps zu Alben außerhalb der Bibliothek. Beides kann man dort wünschen, mit denselben Regeln.

> **Hinweis:** Wer weder Freigabe noch Wochenlimit hat, das gilt auch für Admins, bekommt bis zu 3 Alben pro Woche aus seinen Tipps automatisch geladen. Dafür müssen Downloads eingerichtet sein. Jede Person kann das unter **Einstellungen › Wiedergabe** mit **Neue Musik für Mixe automatisch laden** ausschalten. Willst du es bei einem Mitglied verhindern, verlange eine Freigabe oder setz ein Wochenlimit.

## Neuzugänge

Ihre importierten Wünsche der letzten 30 Tage sehen die Personen auf der Seite Wünsche unter **Neu in deiner Bibliothek**. E-Mails oder Push-Nachrichten gibt es nicht.

Mehr dazu: [Acquisition-Referenz](../../acquisition.md#rules-administration-requests), [Neuerscheinungen](../../acquisition.md#new-releases-of-monitored-artists) (englisch).
