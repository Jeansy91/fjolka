# Changelog

All notable changes to Fjolka are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html). While the version is below 1.0.0, minor releases may contain breaking changes; they are called out in the release notes.

## [Unreleased]

### Added

- **Your browsers as devices.** A "Devices" button in the player bar (it replaces the cast button; Chromecast moved into its panel) lists this and your other devices with what they play. You can play something of your own on each, continue another device's queue here ("Hier weiterhören"), send yours there, and use previous, play/pause and next on a device that is online; the bar says "Playing on …" while this one is quiet. Devices get a name from the browser that you can change, and offline ones can be forgotten. Nothing stops without you asking. New `GET /api/playback/devices`, `PUT`, `PATCH` and `DELETE /api/playback/devices/{id}`, `GET /api/playback/devices/{id}/state`, `POST /api/playback/devices/{id}/commands` and the event stream `GET /api/playback/events`.
- **Cast through the server.** The "Devices" panel always lists the Chromecasts the Fjolka server finds on its network, each once. It works in every browser, without HTTPS, and the music goes on with the browser closed; play, pause, skip, seek, volume and queue edits are sent to the server, and reopening Fjolka takes the running session over. Admins can add a device by IP address. Google's own chooser stays as "Other device". A browser that controls such a session shows up in your devices with what it plays; continuing another device's queue there goes to the Chromecast.
- **Playback survives a page reload.** The queue, position, shuffle and radio are kept in the browser. After reloading a playing tab the music goes on at the same spot (if the browser blocks autoplay, with the first click); a new tab or a later visit shows it paused. A running Chromecast session is taken over without restarting the song. Signing out forgets it, and a reload doesn't count as a second play or a skip.
- **Shuffle while a playlist is running.** A button in the player bar and in "Up next" switches random order on and off; the current song keeps playing, and switching off brings the original order back.
- **A better shuffle.** Artists and albums are spread evenly instead of playing in clumps, and songs you heard lately come later.
- The cover in the player bar leads to the album.
- **Server-side Chromecast playback (API).** The server can find Chromecasts itself (mDNS, or by address for Docker), lists each once, controls them and holds the queue, so playback goes on with the browser closed and plays are still recorded. New routes under `/api/cast/devices` and `/api/cast/player`, and `FJOLKA_CAST_URL` for the address devices fetch from. The browser route stays. See [docs/casting.md](docs/casting.md#devices-found-by-the-server).
- **Own Chromecast receiver name.** Admins can enter the application ID of their own Styled Media Receiver under Administration, Chromecast, so devices show "Fjolka" instead of "Default Media Receiver"; a step by step guide explains the registration at Google. New `GET /api/cast/config` (signed in) and `PUT /api/settings/cast` (admin). Empty keeps the default receiver. See [docs/casting.md](docs/casting.md#your-own-receiver-name).
- **Upload your own cover.** The cover picker takes a JPEG, PNG or WebP file (up to 20 MB), also by drag and drop. It works offline and without a MusicBrainz match, respects the maximum cover size and turns phone photos upright. `POST /api/albums/{id}/cover/upload`, migration `0032`.
- The cover check names the file a flagged cover comes from, so leftovers such as `Folder.jpg` are easy to recognise.
- **Older albums of monitored artists.** Monitoring an artist can now include the albums they released before: `past` on an artist request, or `monitorPast` on `PATCH /api/monitored/{mbid}` for admins. The release check adds them to the wanted list (albums without live, compilation and other secondary types, EPs with "Search new EPs automatically too" on), leaving out what is in the library. They are searched only when no other album is due, so single wishes don't wait behind a discography. Members with a weekly limit need an admin's approval for this. Switching it off, or removing the artist, takes the albums that are still waiting off the list again. Database migration 0027. See [docs/acquisition.md](docs/acquisition.md#older-albums-of-monitored-artists).
- **Published retouch image and setup guide.** The optional cover retouch service is now published as `ghcr.io/jeansy91/fjolka-retouch` for amd64 and arm64 (Raspberry Pi 5 included), with the same tags as the main image (`latest`, `edge`, `0.x`). Administration, Library, Parental Advisory logos has a step by step guide for adding it to your compose file. See [docs/retouch.md](docs/retouch.md).
- **Chromecast and AirPlay.** The player bar gets a cast icon when a Chromecast is on the network (Chrome, Edge, Chrome on Android; needs HTTPS) and an AirPlay icon in Safari. On a Chromecast the current song moves over at its position, the queue, radio and listening history stay in the web app, and play, pause, seek, volume, next and previous work as usual; "Playing on <device>" shows in the player bar. The receiver gets the original when the format is MP3, FLAC, AAC, Ogg or WAV and the quality is "Original", else an MP3. The Cast sender script comes from Google (`gstatic.com`) and is loaded only with the new per-device switch Settings, Playback, Chromecast (on by default); on an `http://` address a step by step guide explains the HTTPS setup. New `POST /api/cast/session` and the token routes `GET /api/cast/{token}/tracks/{id}/stream` and `/albums/{id}/cover` (HMAC-signed, 12 hours, read-only, kept out of logs); the content security policy allows `https://www.gstatic.com` for scripts. See [docs/casting.md](docs/casting.md).
- **Profile pictures.** Under Settings, Profile everyone can upload a picture, drag and zoom it in a round preview, or remove it again. It shows in the header, on the profile and in the people list; without one the initial stays.
- **A release that doesn't fit makes room for the next one.** When the import finds a track missing, files left over or a poor match, Fjolka blocks that release for the album (also the same posting on other indexers), keeps its files for now and downloads the next best release. If one fits, the others are deleted; if none does, the best one waits in "Review imports" as before. At most five releases per album are set aside. Releases an admin picked by hand still wait for a decision. Migration `0028`, which also lets imports that wait right now be checked again.
- **From a finished download to the album.** Finished downloads link to the album in the library. A waiting import has "Find another release" (the manual search; the waiting download is replaced) and a link to the compared MusicBrainz release.
- **Parallel searches.** Up to 10 wished albums are searched at Prowlarr at the same time (Administration, Downloads, default 3, before: one after the other), and a slow indexer no longer holds up imports.
- **Sharper retouch fill.** The fill was "washed out" compared with the cover around it. After LaMa, the retouch service now matches the detail of the surroundings: edge-aware sharpening up to about half of the Laplacian variance measured in a ring around the mask (about twice the measured detail on 300 px covers, no new specks), grain matching on grainy covers, and straight edges that run through the logo box (frame borders, horizons) are found with Canny and Hough and rebuilt as clean straight edges. Everything outside the mask is still byte-identical.
- **`method=patch` for `POST /inpaint`.** `POST /inpaint?x&y&w&h&method=lama|patch` (default `lama`, other values give 422). `patch` is an exemplar-based fill that copies real pixels from around the logo (no model, 0.1-3 s); it keeps flat colours, stripes and grainy backgrounds exactly crisp but can copy nearby objects on busy covers, so it is meant as a manual alternative. The web UI does not offer it yet.

### Changed

- The player bar on phones has two rows and now has previous and next buttons, the elapsed time and a seek slider. Tablets keep one row, now with previous and next.
- Apple Music covers are searched in several stores one after another. `FJOLKA_APPLE_MUSIC_COUNTRY` takes a comma-separated list; the default is now `us,de,gb,fr` instead of `us`.
- Database migrations that arrive after one with a higher number are applied too, instead of being skipped.
- **The search filters match the field itself.** On the search page, Albums only finds album titles and Songs only song titles (Artists already matched names only), in the library and in the search on MusicBrainz below it. "All", the search box and the Subsonic API still match title, artist and album, with title matches first; "Show all" appears only when the filter has more to show. Migration `0026` adds the title keys, which are filled for existing libraries on the first start. `GET /api/acquisition/search` has a new `type` parameter.
- **Administration has its own page.** Library, cover check, cleanup, requests, downloads and people moved from Settings to "Administration", a separate entry for admins in the profile menu; Settings holds only your own settings. Old links such as `/settings/downloads` lead to the new address.
- The retouch service uses Python 3.14, and `compose.yaml` pulls the published image (`FJOLKA_RETOUCH_TAG`, default `latest`) instead of building it.
- CI builds and tests the retouch image on every pull request and scans it with Trivy.
- Image builds in CI fetch current system packages at least once a day. The build cache used to keep old Alpine and Debian packages, so security fixes did not reach the images until the base image changed.
- The setup guides in the app show commands, environment variables and image names as inline code that no longer breaks in the middle of an option such as `--profile`.
- **Upgrades never lose tracks.** A better copy with fewer tracks than the album in the library is refused, also when chosen by hand. The import prefers the MusicBrainz release the library has, and the search skips postings that are too small for the album.

### Fixed

- **Playback stopping after one song.** On a Chromecast the end of a song was not noticed. A song that can't be played (missing or broken file) is now skipped with a note instead of stopping the queue, and skipping quickly no longer shows the player as paused.
- **Similar artists stopped loading.** ListenBrainz now wants a token for its list of an artist's popular songs, and Fjolka threw away the similar artists along with it, then gave up after five artists. It now asks for the play counts of the songs in your own library instead, which needs no token.
- **Small `Folder.jpg` files replaced larger covers.** Windows Media Player leaves hidden 200x200 images in album folders, and Fjolka used them although the songs hold a larger cover. A folder image below 500 px now only wins if nothing larger is embedded or in the folder. The first scan after the update looks at the affected albums again (migration `0032`); no music file is changed.
- **Albums missing in the US store had no Apple Music cover,** and compilations were not found when a store credits "Various Artists" in its own language.
- **Wrong sizes in the cover picker.** Cover Art Archive images were listed as 1200x1200 even when smaller or not square. The picker now measures every image and also shows the size it is stored at when a maximum cover size is set.
- **Ghost logo after retouching small covers.** On covers smaller than the 512 px model window (every 300 px cover) the fill padded the context with a mirrored copy of the logo, and the model painted that copy back next to the hole. Small windows are now scaled up to the model size instead of padded; only the masked pixels are pasted back, so everything outside the mask is still byte-identical.
- **The retouch service found no logo on real covers.** Real logos on 300 px covers are small, soft and have no thin inner border line, so the template match and the structure check rejected them. Detection now has a second path that looks for the dark / bright / dark band layout and the regular rhythm of the lettering anywhere in the image. `retouch/tools/evaluate.py` runs the detector over a folder of covers and reports hits, misses and timing.
- **Downloads with scene file names were not recognized.** Files without a title tag and a name such as `Artist-Title-16BIT-44-KHZ-WEB-FLAC-2024-GROUP.flac` now match their track: artist, album, release details and group are no longer compared with the title.

## [0.3.0] - 2026-12-18

This release is about playlists and discovery. Playlists are now part of the web app: they can be shared with other profiles, can mix in fitting songs you don't know yet, and can be imported (with favorites) from Spotify, Deezer and YouTube Music. Theme and genre playlists, music loaded automatically for your mixes, search outside the library and a cover picker with Apple Music add to discovery. Downloads and imports prefer explicit editions over clean ones.

### Upgrade notes

- **Database migrations 0019 to 0025 run automatically on start** and add the tables for the discovery fetch, playlist suggestions, wish removal, the Apple Music cover source, the explicit preference, theme playlists and the playlist import. There is no automatic way back, so back up the database before upgrading (`docker compose exec postgres pg_dump -U fjolka fjolka > fjolka.sql`).
- **Spotify: each person needs their own Spotify app for their own playlists.** Nothing is set up server-wide. Whoever wants their private playlists or Liked Songs creates a small app at developer.spotify.com and enters its Client ID under Settings, Spotify (an in-app guide walks through it); the account needs Spotify Premium. Public playlist links work without it. Over plain http in the LAN the guide uses `http://127.0.0.1:8888/callback` and a paste step; over https the redirect goes straight to Fjolka. See [docs/playlist-import.md](docs/playlist-import.md).
- **Uploads of YouTube Takeout ZIPs can be up to 200 MB** (`FJOLKA_IMPORT_MAX_UPLOAD`). If Fjolka runs behind a reverse proxy, allow request bodies of that size for `/api/playlist-import/` (for nginx `client_max_body_size`).
- **New settings, all with working defaults:** Settings, Playback has the switch for new music for your mixes (on for people without request limits, only with downloads set up) and "Suggestions in playlists" (off, few, some, many; default few, so suggestions appear in playlists after the upgrade); Settings, Library, Cover has the maximum cover size (default: original); quality profiles have "Explicit-Versionen bevorzugen" (on). New optional environment variables: `FJOLKA_APPLE_MUSIC` (default on), `FJOLKA_APPLE_MUSIC_COUNTRY` (default `us`), `FJOLKA_IMPORT_MAX_UPLOAD`, plus `FJOLKA_*_URL` mirrors for testing (see [docs/development.md](docs/development.md#configuration) and [docs/playlist-import.md](docs/playlist-import.md)).
- Downloads now prefer explicit releases. Existing quality profiles get the new switch turned on; turn it off in a quality profile to keep the old ranking.
- New outbound hosts, if your network restricts them: `itunes.apple.com` (Apple Music covers), `api.deezer.com`, `open.spotify.com`, `accounts.spotify.com`, `api.spotify.com` and `music.youtube.com` (playlist import, only when someone imports).

### Added

- **Playlist import from Spotify, Deezer and YouTube Music** (and CSV exports such as Exportify or TuneMyMusic). Paste a playlist link and Fjolka makes a playlist of the songs the library has, finds the albums of the others on MusicBrainz (by ISRC or artist and title; explicit editions are preferred) and, for people without request limits, loads those albums automatically (up to 50 at a time, the same rule as the discovery fetch; everybody else can wish for the album as usual). When an album is imported, its songs are inserted into the playlist at their original position, once; songs you removed stay out. "Keep in sync" reads the source daily and appends new songs. Spotify is read from the public embed page (public playlists only, long ones may be cut), YouTube Music through the unofficial InnerTube endpoint. New providers are one file and one registry line. See [docs/playlist-import.md](docs/playlist-import.md). Migration `0025` adds `playlist_imports`, `playlist_import_tracks`, a lookup cache and the wanted source `playlist`; `FJOLKA_DEEZER_URL`, `FJOLKA_SPOTIFY_URL` and `FJOLKA_YTMUSIC_URL` point to mirrors for testing. New routes under `/api/playlist-import`, and `GET /api/playlists/{id}` has an `import` field.
- **Your own Spotify playlists in full, and your Liked Songs.** Each person connects their own Spotify account to their own small Spotify app (a guide in Settings, Spotify walks through it: create the app at developer.spotify.com, paste its Client ID, sign in, paste the address the browser lands on). It uses the official Web API with PKCE, so only the Client ID is needed, and Spotify Premium on that account. The import dialog gets "Meine Spotify-Playlists": multi-select, already imported lists marked, sync on by default; `spotify:liked` imports the Liked Songs. Private and long playlists come with ISRC, album and explicit flag; other people's playlists still fall back to the public embed page. Tokens are stored encrypted with the server key, refreshed automatically and never logged; the daily sync uses them. `FJOLKA_SPOTIFY_ACCOUNTS_URL` and `FJOLKA_SPOTIFY_API_URL` point to mirrors for testing. New routes under `/api/spotify`, `POST /api/playlist-import` also takes `{provider, ref}`, and providers with logins implement `UserFetcher`. See [docs/playlist-import.md](docs/playlist-import.md).
- **Favorites and more services in the playlist import.** Favorites (Spotify Liked Songs, Deezer favorites, YouTube Music liked music) can become Fjolka likes (matched songs, now or when their album arrives; existing likes are untouched, nothing is ever unliked; the date is the date added at the service), with or without a playlist. "Meine Playlists" in the import dialog now lists the person's own lists for Spotify (connected account), Deezer (link to the public profile, no login) and YouTube Music (Google Takeout ZIP, any language; titles of video ids are looked up in the background). New "Übernahmen" overview at `/playlists/imports`, in-app step by step guides for the Deezer profile and the Takeout, and `FJOLKA_IMPORT_MAX_UPLOAD`. The Spotify guide uses Fjolka's own https address as redirect and finishes by itself. New routes `/api/playlist-import/library/{provider}`, see [docs/playlist-import.md](docs/playlist-import.md). Migration `0025` also adds `like_songs`, `import_profiles`, `import_archives` and `ytmusic_videos`.
- **Playlists in the web app, with discoveries mixed in.** The Playlists page lists your playlists, a playlist page plays, shuffles and edits one, and every song menu has "Add to playlist". With "Mix in discoveries" on, fitting songs you don't know yet appear between the songs of a playlist (like Spotify's Enhance, but a feature here): one after every 5, 3 or 2 songs, set under Settings, Playback, "Suggestions in playlists" (off, few, some, many). Each suggestion says why it fits, "+" makes it a real entry at its place and "×" drops it; Play and Shuffle include them and the queue marks them. Subsonic apps see only the songs you saved. Adds migration 0020.
- Shared playlists: a switch "Share with others" on a playlist makes it visible to all other profiles on the server. They see it on the Playlists page under "Shared by others", can play it and can save a copy as their own playlist ("Save as my playlist"), but not change it. Your own shared playlists carry a "Shared" marker. New `GET /api/playlists/shared` lists the public playlists of others; making a playlist public uses the existing `PATCH /api/playlists/{id}` with `public`. No migration; Subsonic already listed them.
- **Theme and genre playlists.** On the Discover page a person names a theme ("Metal", "Kinderlieder", "Weihnachten", or any genre) and gets a dynamic playlist of 50 songs from the library: matched by the genre tags of songs, albums and artists, ranked by likes, plays, similar artists and the discovery range (10 to 70 % songs and artists they never played), at most 3 songs per artist, made anew every day. About 35 built-in themes in German and English; up to eight ready-made genre playlists "For you" are picked from the genres of the library and the person's listening. 30 themes per person. Routes: `GET/POST /api/themes`, `GET /api/themes/preview`, `GET/PATCH/DELETE /api/themes/{id}`, `POST /api/themes/{id}/refresh|keep|playlist`. Migration `0024` adds `theme_playlists`, `theme_tracks` and `artist_genres`.
- The similarity job also collects the genres of artists (MusicBrainz genres and tags, Last.fm top tags with a key), asked again after 90 days; nothing extra is requested while offline.
- New music for your mixes: people without request limits (admins, or members whose approval is off and whose weekly limit is unlimited) get up to 3 albums a week from their weekly picks downloaded automatically. They are mixed into the discovery mix (up to 8 songs, marked "Neu für dich geladen" / "Fetched for you"), and lifted a little in daily mixes and radios. The new switch under Settings, Playback turns it off; it is only available with downloads set up. No request is created, so nothing counts against a limit. Migration `0019` adds `users.discovery_fetch` and the wanted source `discovery`.
- "Neu in deiner Bibliothek" lists automatically loaded albums too, marked as loaded automatically; the wanted list shows them as "Für deine Mixe".
- The search page also finds artists, albums and songs that are not in the library yet. Below the library results, "Not in your library" lists hits from MusicBrainz that can be wished for or requested (for a song, its album). The search box in the header links to it. Only shown when wishes are set up and the server is online.
- The search page has filter chips (All, Artists, Albums, Songs; the choice is in the address, so the back button works). "All" is a short overview with a row of artists, a row of albums and a few songs, each with a "Show all" link. A single kind lists all library matches page by page ("Load more"). `GET /api/search` takes `type` (`artists`, `albums`, `tracks`) and `offset` and then also returns `total`; without them it works as before.
- Wishes can be removed again: every wish in "My wishes" has a "Remove" button, whatever its status, and "Remove finished" clears rejected, withdrawn and finished wishes at once. Removing an approved album wish also takes the album off the wanted list while it is still waiting to be found (a running download and imported albums stay; monitored artists stay too). Admins can remove anybody's wish through the API (`DELETE /api/requests/{id}`). Removed wishes keep counting towards the weekly quota for the rest of the 7 days. Migration 0021 adds `requests.removed_at`.
- SABnzbd: the client accepts SABnzbd's restricted NZB key as well as the API key. The connection test recognizes it (`mode=auth`) and explains the limits. With the NZB key Fjolka only sends downloads, never lists or deletes, and spots finished downloads in a configurable completed folder (inside the downloads folder), with unknown progress until then. See [docs/acquisition.md](docs/acquisition.md).
- Apple Music as a cover source in the cover picker (iTunes Search API, no key, up to 3000 px; "cleaned" editions are marked clean). Works for albums without a MusicBrainz match. `FJOLKA_APPLE_MUSIC=false` turns it off, `FJOLKA_APPLE_MUSIC_COUNTRY` picks the store (default `us`). Only the picker uses it, not the automatic cover choice. Migration `0022` allows the cover source `apple`.
- Maximum cover size (Settings, Library, Cover): covers Fjolka downloads are fetched at or shrunk to at most 500 to 1400 px (default: original). "Vorhandene Cover verkleinern" shrinks covers already downloaded; covers in the music folder are never changed. The cover picker also shows the real size of Apple Music and fanart.tv images.

### Changed

- Explicit editions are preferred over clean, edited or censored ones, for the audio (covers still stay free of the Parental Advisory logo). Download search: a new quality profile switch "Explicit-Versionen bevorzugen" (on by default, migration `0023`) ranks releases marked Clean, Edited, Censored or Radio Edit last (they are still taken when nothing else is found) and explicit ones slightly higher; the manual search shows an Explicit/Clean tag. Import and library matching choose the explicit release of a release group at equal fit, and a song is shown with its explicit release. A library album titled "(Clean)" or "(Edited)" can be upgraded to the explicit edition. See [docs/acquisition.md](docs/acquisition.md).
- The cover picker loads each source on its own, with placeholder tiles and a status per source. A source that fails (for example MusicBrainz answering "busy") shows a message with "Try again" while the others still show their covers. `GET /api/albums/{id}/cover/candidates` takes `?source=local|caa|apple|fanart`.
- The discovery range slider can be dragged with mouse or finger; it snaps to the nearest stop when released.
- Settings and dialogs use Fjolka's own dropdowns instead of the browser's native ones: same look as text inputs, keyboard and type-ahead support, never clipped inside dialogs.
- The Windows replacement characters for file names (Settings, Downloads, Import) are edited in a dialog; the settings show a compact summary.

### Fixed

- Apple Music found nothing for some albums that exist there (e.g. "Goodnight, God Bless, I Love U, Delete." by †††), because Apple's text search doesn't return them. The cover search now also looks up the artist and matches the title in the artist's album list.
- Cover Art Archive lookups always failed: the archive sends image IDs as numbers, Fjolka expected text. This also stopped the automatic cover job after five failures in a row. When archive.org doesn't answer, the picker still lists the covers via the archive's direct links and shows why the lookup failed.
- The cover picker showed only "Covers could not be loaded" when MusicBrainz was busy. The Cover Art Archive is now also asked directly by release group when MusicBrainz fails.
- Apple Music found nothing for artists named only with symbols (e.g. "†††"): the search now tries the artist, the MusicBrainz sort name and the title alone, and logs each search.
- On iPhone, a strip of the page showed below bottom sheets when Safari's toolbar collapsed; the page behind an open dialog no longer scrolls.
- Radio page: "From your liked songs" stopped after 12 artists, and with likes made at the same time (for example starred in one go from a Subsonic app) these were simply the first artists of the alphabet. The section now loads more artists while scrolling and comes last, so "New for you" stays in reach. Artists are ordered by the day of their latest like, then by how many of their songs you like, then in a fixed shuffled order instead of by name. New `GET /api/radio/stations/liked?offset=&limit=`; `/api/radio/stations` also returns `likedMore`.
- On phones the open search box nearly touched the header line; it now has room above and below.

## [0.2.0] - 2026-12-17

This release is about getting music into the library and keeping it in good shape. It completes milestone 6 of the [roadmap](docs/roadmap.md): wishes and requests, downloads through Prowlarr, qBittorrent and SABnzbd, a tagging importer, new releases and quality upgrades, discovery outside the library, library cleanup and a cover check. It also closes several security gaps, one of them with a breaking change for automated setups.

### Upgrade notes

- **First-run setup needs a setup token (breaking for automated setups).** While no account exists, the server prints a one-time token to its log (`docker compose logs fjolka`) or uses `FJOLKA_SETUP_TOKEN` (16+ characters), and the web setup asks for it. Scripts that posted to `/api/auth/setup` must send `setupToken`, or create the admin with `FJOLKA_ADMIN_USER` and `FJOLKA_ADMIN_PASSWORD` instead. Existing installations with an account are not affected.
- **Importing downloads needs a writable library and a downloads mount.** Listening works as before with the music folder mounted read-only. To import, remove `:ro` from the music mount (the library must be writable for user 1000) and mount the folder your download client saves to (default `/downloads`, set with `FJOLKA_DOWNLOADS_DIR`). Both on the same filesystem allows hard links. See the comments in `compose.yaml` and [docs/acquisition.md](docs/acquisition.md).
- **Changing a password revokes the account's app passwords.** After a password change or an admin reset, Subsonic apps must be given a new app password (Settings, Apps).
- **Database migrations 0013 to 0018 run automatically on start** and add the tables for wishes, downloads, import, cover check, release radar and library cleanup. There is no automatic way back, so back up the database before upgrading (`docker compose exec postgres pg_dump -U fjolka fjolka > fjolka.sql`).
- If you moved to `FJOLKA_SECRET_KEY` and want the key stored in the database deleted, see the last Security entry: it is now kept until all secrets are re-encrypted.
- The new features are off until configured: Prowlarr and the download clients are set up by an admin under Settings, Downloads; nothing is requested or downloaded before that.

### Added

- Wishes: search MusicBrainz for artists and albums outside the library and request them per profile, with optional admin approval and a weekly quota (server defaults that admins can override per person). Monitored artists, wanted albums and a "missing from your library" section on artist pages.
- Downloads: approved albums are searched through Prowlarr and sent to qBittorrent or SABnzbd, with quality profiles, release scoring, retries with backoff, a blocklist, manual search, live status for members and an activity list. Settings, Downloads is admin only.
- Import: finished downloads are matched against the MusicBrainz releases of the wished album, tagged from the best one (junk tags and duplicate tag blocks removed), renamed with a template and filed into the library (copy, move or hard link, per-client path mapping for containers). Cover as `cover.jpg` and/or embedded, lyrics from LRCLIB as `.lrc` files. Doubtful matches wait under "Review import" for an admin.
- New releases: monitored artists are checked at MusicBrainz regularly (interval in Settings, Downloads); new albums (optionally EPs) are wanted automatically, upcoming releases are listed under "Coming soon" and wanted on release day.
- Upgrades: quality profiles can look for better copies of albums below their cutoff. The import replaces the files after keeping a backup (never deleted on failure) and carries plays, likes, ratings and playlists over. Existing albums only when an admin marks them or with the setting "Upgrades for the whole library".
- Discover: a per-profile release radar (new releases of artists you listen to, of the library and of monitored artists) and a weekly list of albums outside the library ("New for you", from the similarity graph and your discovery range), both with the request button. Wishes that reached the library appear under "New in your library".
- Cover check: a background job inspects the current cover of every album after each scan and flags covers that are not clean (borders, skew, uneven edges, low resolution, upscaling, JPEG artifacts, Parental Advisory logo, explicit edition). Admins review and can ignore flagged albums; nothing changes automatically. See [docs/covercheck.md](docs/covercheck.md).
- Library cleanup: Settings, "Tidy up the library" (admin) scans in the background (low priority, pausable, resumable, built for 70,000+ tracks) and lists what the import rules would change: file and folder names, unwanted tags, doubled tag blocks, lyrics only in tags, covers, orphaned `.lrc`/`.txt` files and empty folders. Apply all, a selection or one category, ignore findings, or undo the last run. Orphans go to `.fjolka-trash`. Plays, likes and playlists survive renames. See [docs/library-cleanup.md](docs/library-cleanup.md).
- Import settings: editable tag removal list (defaults include the Picard "Delete Comments" tags, protected tags are never removed), an editable replacement table for file names with a Windows-compatibility switch and a live preview.

### Changed

- Import naming follows Picard: `01 Airbag.flac`, `2-03 Title.flac` for several discs (`02-03` from ten), and characters such as `?`, `:`, `*` become look-alikes instead of `_`. The folder uses the artist's current MusicBrainz name (new token `{albumartist_current}`), while tags keep the credited name. Stored templates are not changed.
- Import tags: embedded lyrics are removed from the audio file after being saved as `.lrc`; `ORGANIZATION` and `PUBLISHER` are kept; new installations embed the cover by default (stored choices stay).
- Artist pages show albums and "Appears on" as one scrollable row with a "Show all" link to a new discography page (newest or oldest first). "Appears on" lists up to 60 albums.
- The MusicBrainz discography of an artist in the wishes view uses tabs (Albums, EPs, Singles, Live/compilations and more) with counts.
- Release cards show availability on the cover: a check and play button for albums in the library, a status badge for wanted or requested ones, and a "+" button to wish the rest.
- Admins change the cover, remove a logo or restore the original from a button on the album cover instead of the album menu.
- Box sets with three or more discs and a long track list show each disc as a collapsible row with track count, length and play button.

### Security

- First-run setup requires a one-time setup token, so the first visitor can no longer become the admin. The token is printed to the log (or set with `FJOLKA_SETUP_TOKEN`), wrong tokens are rate limited per client address, and it stops working after the setup. See the upgrade notes.
- Login rate limits no longer depend on the client address alone: failures are also counted per username across all addresses (50 in 15 minutes), so a spoofed `X-Forwarded-For` can't give unlimited guesses. IPv6 clients are grouped by /64, the Subsonic API has its own counters, and invalid or overlong usernames are rejected before any limiter or hashing work.
- Changing a password (your own or an admin reset) revokes all app passwords of that account.
- Import: only regular files are taken over (no links, pipes or devices); `.lrc` files are limited to 1 MiB of UTF-8 text and cover images to 20 MiB, and lyrics files next to library tracks are read with the same limits.
- Import: a move deletes only the files it imported and folders that are empty afterwards, never a shared downloads folder. Existing files are never overwritten, and a repeated import replaces only files it wrote itself. Templates need at least one `/`, so every album gets a folder.
- Settings: the saved key or password of Prowlarr and download clients is used only for the saved address; after changing the address it has to be entered again.
- Cover candidates, their previews and retouch images are admin only.
- Demoting an admin takes the same lock as deleting one, so concurrent changes can't remove the last admin.
- Added `Permissions-Policy`, `Cross-Origin-Opener-Policy`, `Cross-Origin-Resource-Policy` (not for `/rest/`) and, over HTTPS, `Strict-Transport-Security` headers.
- The encryption key stored in the database (used when `FJOLKA_SECRET_KEY` is not set) is only deleted after switching to `FJOLKA_SECRET_KEY` once app passwords, download client and Prowlarr secrets are all re-encrypted; before, download client secrets could become unreadable.

## [0.1.0] - 2026-12-17

First public release. Fjolka is a self-hosted music server for your own library with a focus on discovery: radios, daily mixes and similar artists built from your own listening. This release covers milestones 1 to 5 of the [roadmap](docs/roadmap.md); downloading and requesting music is not part of it yet.

### Added

#### Library and playback

- Library scanner for large collections: incremental, parallel, reads tags and embedded or folder cover art.
- Browse and search artists, albums and tracks.
- Streaming with range requests and on-the-fly transcoding (Opus/AAC, up to 320 kbit/s) for mobile or data-saver use and for formats the browser cannot play.
- Multi-user accounts with separate profiles, likes, listening history and an editable play queue.
- Synced lyrics from embedded tags, `.lrc` files next to the audio, or LRCLIB; time-synced lyrics scroll along in the player.
- German and English interface, three themes in light and dark.

#### Metadata

- MusicBrainz matching in the background; only confident matches are used and IDs from your tags are never overwritten.
- Cover art lookup at the Cover Art Archive (and optionally fanart.tv) with a preference for clean, non-explicit editions; admins can pick any cover per album.
- Optional cover retouch service that paints over the "Parental Advisory" logo, applied only after an admin confirms a before/after comparison. See [docs/retouch.md](docs/retouch.md).
- Artist pages with photo and short biography from Wikipedia, plus links to MusicBrainz.

#### Discovery

- Similarity graph from ListenBrainz, Last.fm (optional key) and local co-listening, which works offline. Artist pages show similar artists.
- Song and artist radio with a reason for every song ("Similar to ..."); skips and finished songs steer the next batches.
- Up to six daily mixes per person plus a separate discovery mix made of artists you never played.
- Discovery range control, stored in your profile, that sets how far mixes and radios stray from what you know.
- A "fresh find" on Discover: an album by an artist you never played that fits your taste.

#### Subsonic API

- Subsonic 1.16.1 / OpenSubsonic API at `/rest`, so apps such as Symfonium, DSub, Substreamer or Feishin can connect: browsing, search, streaming, covers, stars and ratings, scrobbling, playlists (your mixes included), play queue, bookmarks, lyrics, and Fjolka's radio behind "instant mix" buttons.
- Separate, revocable app passwords per app under Settings, Apps. See [docs/subsonic.md](docs/subsonic.md).

#### Project

- Container images for amd64 and arm64 (including Raspberry Pi 5) at `ghcr.io/jeansy91/fjolka`.
- Optional environment-based admin bootstrap, configuration reference in [docs/development.md](docs/development.md), architecture and design documentation.
- CI for Go and the web frontend, security scanning (govulncheck, npm audit, gitleaks, Trivy, CodeQL) and Dependabot.

### Security

- Browser hardening headers on every response: a strict `Content-Security-Policy` (no inline scripts), `X-Content-Type-Options`, `X-Frame-Options` and `Referrer-Policy`.
- Embedded cover pictures are only served if they are JPEG, PNG, WebP or GIF (also for Subsonic `getCoverArt`).
- Login, Subsonic and password-change attempts are limited per client address and username, with a looser limit per address, so nobody can lock the admin out from elsewhere. Attempts count before the password is hashed and at most three Argon2 checks run at once.
- ffmpeg only reads local files and pipes. Authenticated images are cached as `private`.
- `FJOLKA_TRUSTED_PROXIES` sets which peers may send `X-Forwarded-For`/`X-Forwarded-Proto` (default: loopback and private ranges); `FJOLKA_SECURE_COOKIES=true` forces the Secure cookie flag. See [docs/development.md](docs/development.md).
- A warning is logged at startup while no account exists, because the first visitor can create the admin account.
- `compose.yaml` requires `POSTGRES_PASSWORD` and runs Fjolka with `no-new-privileges` and no capabilities. **If you used the repository's compose file before without setting a password, put `POSTGRES_PASSWORD=fjolka` in your `.env`**, since the database was created with that default.

[Unreleased]: https://github.com/Jeansy91/fjolka/compare/v0.3.0...HEAD
[0.3.0]: https://github.com/Jeansy91/fjolka/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/Jeansy91/fjolka/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/Jeansy91/fjolka/releases/tag/v0.1.0
