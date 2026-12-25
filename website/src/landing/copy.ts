// Landing page texts. Facts only from README.md and docs/; the discovery range and its headline use
// the app's own wording (web/messages), so they cannot drift.
import en_app from '../../../web/messages/en/discovery.json'
import de_app from '../../../web/messages/de/discovery.json'

export type Lang = 'en' | 'de'

const app = (m: typeof en_app) => ({
  headline: m.discover_title,
  rangeName: m.discover_range,
  you: m.range_you,
  labels: [m.range_favourites, m.range_familiar, m.range_close, m.range_new, m.range_uncharted],
  lines: [m.range_why_favourites, m.range_why_familiar, m.range_why_close, m.range_why_new, m.range_why_uncharted],
})

export const copy = {
  en: {
    app: app(en_app),
    title: 'Self-hosted music server with a focus on discovery',
    description:
      'Fjolka is a self-hosted music server for your own library. Radios, daily mixes and a discovery range decide how far from your favourites it may stray.',
    lead: 'Fjolka is a self-hosted music server for your own library, focused on discovery. It learns from what you play and like, and you decide how far it goes.',
    setUp: 'Set it up',
    github: 'Source on GitHub',
    rangeHint: 'Tap a ring, drag the edge or use the arrow keys.',
    listTitle: 'What could come up',
    listNote: 'Made-up songs. In the app they come from your library, with the reason for each one.',
    shotAlt: 'The Discover page of Fjolka: discovery range, fresh find, daily mixes and the queue',
    shotNote: 'Screenshots show a made-up demo library.',
    discover: {
      title: 'It tells you why',
      text: 'Start a radio from any song or artist, or let the daily mixes do it. Every suggestion carries its reason, such as “Similar to Marlow Quist”, so nothing feels random.',
      items: [
        ['Fresh find', 'One pick from your own library that you can play, turn into a radio or skip.'],
        ['Daily mixes and theme playlists', 'Name a theme like “Metal” and get a playlist shaped by your likes and plays.'],
        ['Outside your library', 'Every week an album by artists you do not have yet, matched to your listening.'],
      ],
      more: 'Discover, explained',
      mixAlt: 'A daily mix with its songs',
      radioAlt: 'The radio page with stations built from your artists and liked songs',
    },
    tidy: {
      title: 'Your library stays tidy',
      text: 'Fjolka matches albums with MusicBrainz, fetches covers, lyrics and artist biographies, and writes artist files that Jellyfin and Kodi read too.',
      items: [
        'Preview first: a scan only writes a plan. Files change when an admin applies it, and the last run can be undone.',
        'Fix names and tags, find duplicates and singles that are already on an album.',
        'A cover check, and an optional retouch that paints the “Parental Advisory” logo out. You compare before anything changes.',
        'Listening only needs read access to your music folder.',
      ],
      more: 'Cleaning up the library',
      albumAlt: 'An album page with its track list',
      artistAlt: 'An artist page with biography and similar artists',
    },
    requests: {
      title: 'Ask for what is missing',
      text: 'People request albums or artists. If you connect Prowlarr with qBittorrent or SABnzbd, Fjolka fetches and files them. Without them, this part simply stays off.',
      steps: [
        ['Request', 'Search for an album or artist and ask for it, or follow an artist for new releases.'],
        ['Approve', 'Admins approve or decline, and can set a weekly limit per person.'],
        ['Download', 'Quality profiles pick the release. Later upgrades replace weaker files.'],
        ['Import', 'Tagged from MusicBrainz, named like Picard, with cover and lyrics. Doubtful cases wait for review.'],
      ],
      more: 'Requests and new releases',
    },
    places: {
      title: 'Listen wherever you are',
      phoneAlt: 'The Discover page on a phone',
      items: [
        ['Any browser', 'German and English interface. See what plays on your other devices, continue there or here, and control them.'],
        ['Android app (prototype)', 'Playback with the screen off, offline downloads and Android Auto. Not in any app store yet.'],
        ['Subsonic apps', 'Symfonium, DSub and others connect through the Subsonic/OpenSubsonic API, each with its own app password.'],
        ['Chromecast and AirPlay', 'Send music to speakers and TVs on your network.'],
      ],
      more: 'Apps for your phone',
    },
    themes: { title: 'Three themes, light and dark', text: 'The same colours as in the app. Try them on this page.' },
    privacy: {
      title: 'No telemetry',
      text: 'Your browser and your apps talk to your server. The server asks outside services only for what a feature needs, such as cover art or lyrics, and you can switch those off.',
      more: 'What Fjolka asks outside',
    },
    host: {
      title: 'Run it yourself',
      text: 'You need Docker with Compose. Images exist for amd64 and arm64, including the Raspberry Pi 5.',
      compose: 'Put this into compose.yaml:',
      env: 'And a password into .env:',
      after: 'Run `docker compose up -d`. Look for the one-time setup token with `docker compose logs fjolka`, open http://localhost:8090 and create the admin account.',
      version: 'Fjolka is below version 1.0. Read the changelog before you move to a new minor version.',
      copy: 'Copy',
      copied: 'Copied',
    },
    guides: {
      title: 'Read on',
      admin: ['Admin guide', 'Install, configure and look after your server.'],
      user: ['User guide', 'Discover, search, play, request and use other devices.'],
      adminLinks: [['admin/installation', 'Installation'], ['admin/first-steps', 'First steps'], ['admin/backup-and-updates', 'Backup and updates']],
      userLinks: [['user/getting-started', 'Getting started'], ['user/discover', 'Discover'], ['user/apps', 'Mobile apps']],
    },
  },
  de: {
    app: app(de_app),
    title: 'Selbst gehosteter Musikserver, der beim Entdecken hilft',
    description:
      'Fjolka ist ein selbst gehosteter Musikserver für deine eigene Bibliothek. Radios, Tagesmixe und der Entdeckungsradius bestimmen, wie weit es von deinen Lieblingen weggeht.',
    lead: 'Fjolka ist ein selbst gehosteter Musikserver für deine eigene Bibliothek, mit Blick aufs Entdecken. Es lernt aus dem, was du hörst und likest, und du bestimmst, wie weit es geht.',
    setUp: 'Einrichten',
    github: 'Quellcode auf GitHub',
    rangeHint: 'Tippe auf einen Ring, zieh den Rand oder nutze die Pfeiltasten.',
    listTitle: 'Was dann laufen könnte',
    listNote: 'Erfundene Songs. In der App kommen sie aus deiner Bibliothek, jeder mit seiner Begründung.',
    shotAlt: 'Die Entdecken-Seite von Fjolka: Entdeckungsradius, frischer Fund, Tagesmixe und Warteschlange',
    shotNote: 'Die Screenshots zeigen eine erfundene Demo-Bibliothek.',
    discover: {
      title: 'Mit Begründung',
      text: 'Starte ein Radio aus jedem Song oder Künstler, oder lass die Tagesmixe machen. Jeder Vorschlag sagt, warum er da ist, etwa „Ähnlich wie Marlow Quist“.',
      items: [
        ['Frischer Fund', 'Ein Titel aus deiner Bibliothek zum Abspielen, als Radio starten oder Weiterblättern.'],
        ['Tagesmixe und Themen-Playlists', 'Nenne ein Thema wie „Metal“ und bekomm eine Playlist, die sich nach deinen Likes und Wiedergaben richtet.'],
        ['Über deine Bibliothek hinaus', 'Jede Woche ein Album von Künstlern, die du noch nicht hast, passend zu dem, was du hörst.'],
      ],
      more: 'Entdecken erklärt',
      mixAlt: 'Ein Tagesmix mit seinen Songs',
      radioAlt: 'Die Radio-Seite mit Sendern aus deinen Künstlern und gelikten Songs',
    },
    tidy: {
      title: 'Deine Bibliothek bleibt ordentlich',
      text: 'Fjolka gleicht Alben mit MusicBrainz ab, holt Cover, Songtexte und Künstlerbiografien und schreibt Künstlerdateien, die auch Jellyfin und Kodi lesen.',
      items: [
        'Erst die Vorschau: Ein Scan schreibt nur einen Plan. Dateien ändern sich erst, wenn ein Admin ihn anwendet, und der letzte Lauf lässt sich rückgängig machen.',
        'Namen und Tags richten, Duplikate finden und Singles, die längst auf einem Album sind.',
        'Eine Cover-Prüfung und auf Wunsch eine Retusche, die das „Parental Advisory“-Logo wegmalt. Du vergleichst, bevor sich etwas ändert.',
        'Zum Hören reicht Lesezugriff auf deinen Musikordner.',
      ],
      more: 'Bibliothek aufräumen',
      albumAlt: 'Eine Albumseite mit Titelliste',
      artistAlt: 'Eine Künstlerseite mit Biografie und ähnlichen Künstlern',
    },
    requests: {
      title: 'Wünsch dir, was fehlt',
      text: 'Alle können Alben oder Künstler anfragen. Verbindest du Prowlarr mit qBittorrent oder SABnzbd, holt Fjolka sie und sortiert sie ein. Ohne die Dienste bleibt dieser Teil einfach aus.',
      steps: [
        ['Anfragen', 'Album oder Künstler suchen und anfragen, oder einem Künstler für Neuerscheinungen folgen.'],
        ['Genehmigen', 'Admins genehmigen oder lehnen ab und können ein Wochenlimit pro Person setzen.'],
        ['Laden', 'Qualitätsprofile wählen das Release. Spätere Upgrades ersetzen schwächere Dateien.'],
        ['Importieren', 'Getaggt nach MusicBrainz, benannt wie bei Picard, mit Cover und Songtext. Zweifelsfälle warten auf Prüfung.'],
      ],
      more: 'Anfragen und Neuerscheinungen',
    },
    places: {
      title: 'Hör, wo du gerade bist',
      phoneAlt: 'Die Entdecken-Seite auf dem Handy',
      items: [
        ['Jeder Browser', 'Oberfläche auf Deutsch und Englisch. Sieh, was auf deinen anderen Geräten läuft, mach dort oder hier weiter und steuere sie.'],
        ['Android-App (Prototyp)', 'Wiedergabe bei ausgeschaltetem Bildschirm, Offline-Downloads und Android Auto. Noch in keinem App-Store.'],
        ['Subsonic-Apps', 'Symfonium, DSub und andere verbinden sich über die Subsonic/OpenSubsonic-API, jede mit eigenem App-Passwort.'],
        ['Chromecast und AirPlay', 'Schick Musik auf Lautsprecher und Fernseher in deinem Netz.'],
      ],
      more: 'Apps fürs Handy',
    },
    themes: { title: 'Drei Farbwelten, hell und dunkel', text: 'Dieselben Farben wie in der App. Probier sie auf dieser Seite aus.' },
    privacy: {
      title: 'Keine Telemetrie',
      text: 'Dein Browser und deine Apps sprechen mit deinem Server. Der Server fragt fremde Dienste nur, was eine Funktion braucht, etwa Cover oder Songtexte, und das lässt sich abschalten.',
      more: 'Was Fjolka nach außen fragt (Englisch)',
    },
    host: {
      title: 'Selbst betreiben',
      text: 'Du brauchst Docker mit Compose. Es gibt Images für amd64 und arm64, auch für den Raspberry Pi 5.',
      compose: 'Das kommt in die compose.yaml:',
      env: 'Und ein Passwort in die .env:',
      after: 'Starte mit `docker compose up -d`. Das einmalige Einrichtungs-Token zeigt `docker compose logs fjolka`. Öffne dann http://localhost:8090 und lege das Admin-Konto an.',
      version: 'Fjolka ist noch unter Version 1.0. Lies den Changelog, bevor du auf eine neue Minor-Version wechselst.',
      copy: 'Kopieren',
      copied: 'Kopiert',
    },
    guides: {
      title: 'Weiterlesen',
      admin: ['Admin-Handbuch', 'Server installieren, einrichten und pflegen.'],
      user: ['Benutzerhandbuch', 'Entdecken, suchen, abspielen, anfragen und andere Geräte nutzen.'],
      adminLinks: [['admin/installation', 'Installation'], ['admin/first-steps', 'Erste Schritte'], ['admin/backup-and-updates', 'Sicherung und Updates']],
      userLinks: [['user/getting-started', 'Erste Schritte'], ['user/discover', 'Entdecken'], ['user/apps', 'Apps fürs Handy']],
    },
  },
}
