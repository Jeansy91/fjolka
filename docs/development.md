# Development

## Layout

| Path | What |
|------|------|
| `cmd/fjolka` | Server entry point |
| `internal/config` | Settings from environment variables |
| `internal/db` | Connection pool and embedded SQL migrations (`internal/db/migrations`) |
| `internal/scanner` | Incremental library scanner |
| `internal/job` | One run of a task at a time, in the background or synchronously (used by the scanner and most background jobs) |
| `internal/auth` | Accounts, password hashing, sessions |
| `internal/httppace` | Shared by the web service clients: pause between requests, `Retry-After`, User-Agent |
| `internal/musicbrainz` | MusicBrainz web service client (rate limit, retries) |
| `internal/metadata` | Matching job that fills in MusicBrainz IDs |
| `internal/artwork` | Online cover art: Cover Art Archive, fanart.tv, logo-free-first ranking, cover job |
| `internal/coverfile` | Finds and reads the image the cover endpoint serves for an album (shared by retouch and cover check) |
| `internal/covercheck` | Cover check job: image heuristics (borders, skew, resolution, upscaling, JPEG quality), review queue |
| `internal/artistinfo` | Artist biographies and photos: Wikidata, Wikipedia, fanart.tv, the job |
| `internal/artistnames` | Names MusicBrainz knows for artists, and the merging of rows that are one artist, see [Artists with several names](#artists-with-several-names) |
| `internal/artistfiles` | artist.nfo and artist images in the artist folders, read and written like Jellyfin does, see [artist-files.md](artist-files.md) |
| `internal/listenbrainz` | ListenBrainz client: similar artists (labs API), play counts of recordings (rate limit, retries) |
| `internal/lastfm` | Last.fm client: similar artists and tracks (needs an API key) |
| `internal/similarity` | Similarity graph job: ListenBrainz, Last.fm and local co-listening |
| `internal/discovery` | Radio engine: candidates, scoring by discovery range, sequencing, reasons; radio stations; daily mixes; fresh finds |
| `internal/playlistimport` | Playlist import from Spotify, Deezer, YouTube Music and CSV files: providers, matching, loading of missing albums, background job (see [playlist-import.md](playlist-import.md)) |
| `internal/playback` | Devices of a person: the last playback state of every browser, the event stream and commands between them |
| `internal/playlists` | Playlists of a person (songs, name, visibility, suggestions switch), shared by the JSON API and the Subsonic API |
| `internal/acquisition` | Wishes and downloads: MusicBrainz catalog cache, requests, approval and quota, monitored artists, wanted albums, Prowlarr search, download clients, quality profiles, the search and poll job, the release job, upgrades, the release radar and weekly discovery, see [acquisition.md](acquisition.md) |
| `internal/prowlarr` | Prowlarr client: search, indexer list, release fetch (rate limit) |
| `internal/downloadclient` | qBittorrent WebUI v2 and SABnzbd clients behind one interface |
| `internal/release` | Release title parsing, quality profiles, scoring and rejection reasons |
| `internal/importer` | Import of finished downloads: reading the files, matching them to a MusicBrainz release, tags and tag policy, one tag block per file, file name template, cover files, copy, move or hard link, path mapping, replacement table, lyrics files (files only, no database) |
| `internal/cleanup` | Library cleanup: background scan into a plan table, preview, apply with undo log, trash, see [library-cleanup.md](library-cleanup.md) |
| `internal/cast` | Chromecasts found and controlled by the server: mDNS, CASTV2, play sessions (see [casting.md](casting.md#devices-found-by-the-server)) |
| `internal/musicassistant` | Connection to Music Assistant: API client, stored access and source setup (see [casting.md](casting.md#music-assistant)) |
| `internal/settings` | Server-wide settings stored in the database |
| `internal/library` | Read queries (browse, search) with cursor pagination |
| `internal/api` | HTTP handlers: JSON API, streaming, covers, web app |
| `internal/textnorm` | Accent-folding and sort keys |
| `web/` | Svelte 5 web app (Vite, Paraglide i18n) |

## Requirements

- Go (version in `go.mod`)
- Node.js 22 or newer and npm
- PostgreSQL 16 or newer with the `pg_trgm` extension (bundled with PostgreSQL)
- ffmpeg, for transcoding and for the tests (they generate small audio files). Without it Fjolka only streams original files.

## Running locally

```sh
# Database (any way you like; this uses Docker)
docker run -d --name fjolka-db -p 5432:5432 \
  -e POSTGRES_USER=fjolka -e POSTGRES_PASSWORD=fjolka -e POSTGRES_DB=fjolka \
  pgvector/pgvector:pg17

# Server on :8090
FJOLKA_MUSIC_DIR=/path/to/music go run ./cmd/fjolka

# Web app with hot reload on :5173, proxying /api to :8090
cd web && npm install && npm run dev
```

## Configuration

| Variable | Default | Meaning |
|----------|---------|---------|
| `FJOLKA_DATABASE_URL` | `postgres://fjolka:fjolka@localhost:5432/fjolka` | PostgreSQL connection |
| `FJOLKA_MUSIC_DIR` | `/music` | Library root. Read-only is fine as long as nothing is downloaded; the importer needs write access, see [acquisition.md](acquisition.md#import) |
| `FJOLKA_DOWNLOADS_DIR` | `/downloads` | Where the importer reads finished downloads, as Fjolka sees them. Several folders separated by `:`. Path mappings of download clients must lie inside; empty switches importing off, see [acquisition.md](acquisition.md#folders-containers-and-permissions) |
| `FJOLKA_LISTEN` | `:8090` | HTTP address |
| `FJOLKA_WEB_DIR` | `web/dist` | Built web app; empty disables it |
| `FJOLKA_APP_DIR` | unset (`/app/android` in Docker) | Folder with the Android app the server offers, `fjolka.apk` and `fjolka.json`; without them there is no app, see [android.md](android.md#updates) |
| `FJOLKA_SCAN_ON_START` | `true` | Scan when the server starts |
| `FJOLKA_SCAN_INTERVAL` | `1h` | Periodic scan, `0` disables |
| `FJOLKA_SCAN_WORKERS` | CPU count, max 8 | Files read in parallel |
| `FJOLKA_ADMIN_USER`, `FJOLKA_ADMIN_PASSWORD` | unset | Create this admin on start if no account exists. Otherwise the web app asks for the first account, which needs the setup token. |
| `FJOLKA_SETUP_TOKEN` | random | One-time token for the first-run setup in the web app (at least 16 characters; dashes, spaces and case are ignored). Without it a random token is generated on each start and printed to the log (`docker compose logs fjolka`). Held in memory only, invalid after the setup, ignored when an account exists or `FJOLKA_ADMIN_USER` is set. A configured token is not printed. |
| `FJOLKA_TRUSTED_PROXIES` | loopback and private ranges | Comma-separated IPs/CIDRs whose `X-Forwarded-For` and `X-Forwarded-Proto` are believed (login rate limit, Secure cookie). `none` trusts nobody |
| `FJOLKA_SECURE_COOKIES` | `auto` | `auto` sets the Secure flag on the session cookie when the request came over HTTPS (also via a trusted proxy); `true` always sets it, `false` never forces it |
| `FJOLKA_CAST_URL` | address of the request | Address Chromecasts controlled by the server fetch songs and covers from, e.g. `http://192.168.1.10:8090`, see [casting.md](casting.md#devices-found-by-the-server) |
| `FJOLKA_SECRET_KEY` | generated, kept in the database | Base64 32-byte key for the Subsonic app passwords and the Prowlarr and download client secrets, see [subsonic.md](subsonic.md) |
| `FJOLKA_FFMPEG` | `ffmpeg` | ffmpeg binary for transcoding |
| `FJOLKA_CACHE_DIR` | user cache dir + `/fjolka` (`/cache` in Docker) | Transcodes and cover thumbnails |
| `FJOLKA_TRANSCODE_CACHE_SIZE` | `2G` | Limit for cached transcodes (`K`, `M`, `G`, `T`) |
| `FJOLKA_TRANSCODE_WORKERS` | half the CPU count | Concurrent ffmpeg processes |
| `FJOLKA_LYRICS_ONLINE` | `true` | Look up lyrics on LRCLIB when there are no local ones (sends title, artist, album and length); the importer also saves them as `.lrc` files |
| `FJOLKA_LRCLIB_URL` | `https://lrclib.net` | LRCLIB instance, can be self-hosted |
| `FJOLKA_METADATA_ONLINE` | `true` | Look up MusicBrainz IDs for music without them (sends album titles and artist names) |
| `FJOLKA_MUSICBRAINZ_URL` | `https://musicbrainz.org` | MusicBrainz server, a local mirror works too |
| `FJOLKA_MUSICBRAINZ_RATE` | `1` | Requests per second to that server, `0` for no limit (mirror) |
| `FJOLKA_COVERART_URL` | `https://coverartarchive.org` | Cover Art Archive (also used when `FJOLKA_METADATA_ONLINE` is on) |
| `FJOLKA_FANARTTV_KEY` | unset | fanart.tv API key; without it fanart.tv is skipped |
| `FJOLKA_APPLE_MUSIC` | `true` | Offer Apple Music (iTunes Search API, no key) as a cover source in the manual cover picker; sends artist and album title; follows `FJOLKA_METADATA_ONLINE` |
| `FJOLKA_APPLE_MUSIC_COUNTRY` | `us,de,gb,fr` | Two-letter Apple Music stores, comma-separated and searched in this order until one has the album (a single code works too) |
| `FJOLKA_APPLE_MUSIC_URL` | `https://itunes.apple.com` | iTunes Search API, for mirrors and testing |
| `FJOLKA_DEEZER_SEARCH` | `true` | Offer Deezer (public API, no key) as a second search source for music outside the library; sends the search words; follows `FJOLKA_METADATA_ONLINE` |
| `FJOLKA_DEEZER_URL` | `https://api.deezer.com` | Deezer API for the search and the playlist import, for mirrors and testing |
| `FJOLKA_SPOTIFY_URL` | `https://open.spotify.com` | Spotify web player (embed pages) for the playlist import |
| `FJOLKA_YTMUSIC_URL` | `https://music.youtube.com` | YouTube Music (InnerTube) for the playlist import |
| `FJOLKA_IMPORT_MAX_UPLOAD` | `200M` | Largest export (YouTube Takeout ZIP) a person may upload to the playlist import |
| `FJOLKA_WIKIDATA_URL` | `https://www.wikidata.org` | Wikidata, for artist information (follows `FJOLKA_METADATA_ONLINE`) |
| `FJOLKA_WIKIPEDIA_URL` | `https://{lang}.wikipedia.org` | Wikipedia; `{lang}` becomes `de` or `en` |
| `FJOLKA_LISTENBRAINZ_URL` | `https://api.listenbrainz.org` | ListenBrainz API (play counts of recordings; follows `FJOLKA_METADATA_ONLINE`) |
| `FJOLKA_LISTENBRAINZ_LABS_URL` | `https://labs.api.listenbrainz.org` | ListenBrainz labs API (similar artists) |
| `FJOLKA_LISTENBRAINZ_TOKEN` | unset | Optional ListenBrainz user token, sent as `Authorization: Token <t>` |
| `FJOLKA_LASTFM_URL` | `https://ws.audioscrobbler.com/2.0/` | Last.fm API |
| `FJOLKA_LASTFM_KEY` | unset | Last.fm API key; an admin can also store one in the administration (that one wins). Without a key Last.fm is skipped |

Prowlarr and the download clients have no environment variables: an admin enters them under Administration, Downloads.
Tests of the acquisition package use fake Prowlarr, qBittorrent and SABnzbd servers (`httptest`) and a fake MusicBrainz that can list more release groups (`fakeMB.addGroup`) to test new releases; the release job, `RunRadar` and the weekly lists are driven by calling `releasePass`, `BuildRadar` and `BuildWeekly` directly, with the clock set through `Options.Now`. Tests that wipe the database must not share one with another running test process.

## Tests

```sh
createdb fjolka_test   # a dedicated database: tests wipe it
FJOLKA_TEST_DATABASE_URL=postgres://fjolka:fjolka@localhost:5432/fjolka_test \
  go test -p 1 ./...
cd web && npm run check && npm test && npm run build
```

`-p 1` is needed because the database tests share one database.
Tests that need PostgreSQL or ffmpeg are skipped when those aren't available.

## Scanner

A scan walks the music folder and compares each audio file's size and modification time
with the database. Only new or changed files are read (TagLib, compiled to WebAssembly, so
the binary stays pure Go). Tags are written in batches of 250 per transaction. Files that
disappeared are removed afterwards (a path that differs from the disk in upper and lower case only is the same song on a
drive that ignores case: its row takes the spelling of the disk and keeps its ID, likes and playlist entries), then album totals and covers are refreshed. If the music
folder is missing (for example an unmounted network share) the scan aborts instead of
emptying the library.

Albums are grouped by MusicBrainz album ID when the tags have one, otherwise by album artist
and album title. Covers come from `cover.*`, `folder.*`, `front.*` images next to the files,
or from embedded art. The cleanup apply holds the scanner (`Scanner.Hold`) so a scan never sees half-moved files.

## Artists with several names

The scanner keeps one `artists` row per name in the tags. A band that changed its name but
kept its MusicBrainz ID (Eskimo Callboy, now Electric Callboy) would be listed twice, so the
rows of one ID are merged (`internal/artistnames`).

**Names.** `artist_names` holds what MusicBrainz knows per ID: the `current` name, `former`
names (an ended alias of type "Artist name" or without a type) and other `alias` spellings.
The artist info job stores them from the answer it fetches anyway, and first looks up IDs
that have none yet (one request each, IDs shared by several rows before everything else).
`artist_names_checked` remembers which IDs were asked.

**Merge.** `artistnames.Reconcile` runs after every scan, after matching, after names were
looked up and at startup. Members are the rows of an ID whose name is one of its names; a row
like "X feat. Y" with the same ID stays separate. The main row is the one named like the
current name (else the main one so far, else the one with most albums, else the oldest), the
others point to it with `artists.merged_into`. It is one transaction, idempotent, and writes
nothing when nothing changed, so it also undoes merges (another ID, names gone) and repairs
what a concurrent scan wrote.

**What queries see.** `tracks.artist_id` and `albums.artist_id` are always the main artist, so
queries need nothing special; `credited_artist_id` is the row of the name in the tags when that
differs (NULL otherwise). Use the credited row where the files matter: tags and file names
(cleanup), MusicBrainz matching, lyrics lookups. SQL function `main_artist(id)` resolves old
links, `artists_by_key(names)` finds artists by any name, `artists.alt_keys` holds the other
names for search, and the `search_key` of their songs and albums ends with them.

Likes, ratings, similar artists and mixes move to the main row when rows are merged; they
don't move back when a merge is undone.

`GET /api/artists/{id}` returns `formerNames`, `currentName` (MusicBrainz' name if the library
only has the old one, else null) and `otherNames` (other merged names from the tags).

## API

All list endpoints use cursor pagination: pass `next` from the response as `cursor`.
JSON responses carry a weak `ETag` and `Server-Timing`, and are gzip-compressed.

| Endpoint | |
|----------|-|
| `GET /api/stats` | Library totals |
| `GET /api/artists?cursor=&limit=` | Album artists A–Z |
| `GET /api/artists/{id}` | Artist with albums, totals, genres, top songs (yours, else everyone's), albums by others it appears on and its [other names](#artists-with-several-names) |
| `GET /api/artists/{id}/image?size=&v=` | The artist's photo (404 without one); `size` and `v` work like for covers, `v` is `imageRev` |
| `GET /api/artists/{id}/tracks` | All songs by the artist in album order (max. 1,000), for play all and shuffle |
| `GET /api/albums?sort=title\|recent&cursor=&limit=` | Albums |
| `GET /api/albums/random?limit=` | Random albums |
| `GET /api/albums/{id}` | Album with tracks and more albums by the same artist |
| `GET /api/albums/{id}/cover?size=&v=` | Cover image (a chosen online cover, else the local one); with `size` 64, 128, 256 or 512 a square WebP thumbnail. `v` is the album's `coverRev`: a new value busts caches, and with online art the answer is cached as immutable. A cover from the music folder or embedded art is cached for a day and then, with `v`, still shown at once while the browser checks it in the background (`stale-while-revalidate`) |
| `GET /api/albums/{id}/cover/candidates` | Covers the album could have, live: the local one and online ones, see below |
| `PUT /api/albums/{id}/cover` | Admin: `{"candidate": "<id>"}`, `{"source": "local"}` or `{"source": "auto"}` |
| `POST /api/albums/{id}/cover/upload` | Admin: multipart with `file` (JPEG, PNG or WebP, 20 MB), answers like `PUT`; errors `unsupported_image` (415) and `image_too_large` (413) |
| `POST /api/albums/{id}/cover/square` | Admin: make the current cover square, `{"mode": "crop"\|"stretch", "x", "y", "size", "rev"}`; `x`, `y`, `size` are the section to keep in pixels of the upright picture (`crop` only), `rev` is the `coverRev` that was looked at. The result is stored like an upload, scaled to `maxSize`; files in the music folder stay unchanged. Answers like `PUT`; errors `cover_changed` (409) and 400 for a section outside the picture |
| `GET/PUT /api/settings/artwork` | Admin: `{"preference": "clean"\|"fill"\|"local", "maxSize": 0\|500\|600\|800\|1000\|1200\|1400}` (PUT takes either or both), plus `fanart` (key set) and `online`. `maxSize` is the longest edge in px that downloaded covers are scaled to (0 = no limit) |
| `POST /api/artwork/run` | Admin: run the artwork job now |
| `POST /api/artwork/shrink` | Admin: downscale stored downloaded covers to `maxSize` in the background (progress in `artwork.shrink` of the metadata status) |
| `GET /api/tracks/{id}/stream` | Original audio file, supports `Range` |
| `GET /api/tracks/{id}/stream?format=opus\|aac\|mp3&bitrate=&start=` | Transcoded audio, see below |
| `GET /api/tracks/{id}/lyrics` | Lyrics, see below |
| `POST /api/tracks/lookup` | `{"ids": [1,2,3]}` (at most 5,000, else 400) answers `{"items": [Track]}` in that order, once per occurrence; unknown and deleted IDs are left out. The web player restores its queue with it |
| `GET /api/search?q=&limit=&type=&offset=` | Artists, albums and tracks; case- and accent-insensitive. Without `type`, albums also match by album artist and tracks by artist and album, title matches first. With `type=artists\|albums\|tracks` only that kind is searched, by the artist name, album title or song title alone; `offset` pages through it and `total` is the number of matches |
| `GET /api/scan`, `POST /api/scan?full=1` | Scan status, start a scan (admin) |
| `GET /api/metadata/status` | MusicBrainz matching: counts of matched, unmatched and pending albums and artists, running state, current item |
| `POST /api/artistinfo/run` | Admin: run the artist information job now |
| `GET /api/artistfiles` | Admin: `{write, language, running, startedAt?, finishedAt?, processed, total, error?, writable, counts: {folders, artists, nfo, images, backdrops, broken}, last: {nfoRead, nfoWritten, imagesRead, imagesWritten, writeFailed}}`. `language` is `"de"`, `"en"` or `""` while none was chosen (English is used). `artists` are the album artists except "Various Artists", `folders` those with a found folder; `writable` is false when the music folder can't be written to; `writeFailed` counts files the run could not create |
| `PUT /api/artistfiles/settings` | Admin: `{write, language}`; a missing field and an empty `language` stay as they are. Switching `write` on starts the job. Answers like the `GET` |
| `POST /api/artistfiles/run` | Admin: run the artist files job now (202, 409 while it runs) |
| `GET /api/discovery/status` | Similarity job: `online`, `lastfm` (key set), running state, progress, `counts` (artists checked and total, artist and track links, popular tracks) |
| `POST /api/discovery/sync` | Admin: run the similarity job now |
| `GET/PUT /api/settings/discovery` | Admin: `{"lastfmKey": "<key>"}` stores the Last.fm key (`""` removes it, a missing field changes nothing); answers `{"lastfm": bool, "online": bool}`, never the key |
| `GET /api/themes` | `{forYou: [Theme], mine: [Theme], suggestions: [{key, name, nameDe, nameEn, icon}]}`. `forYou` are the ready-made genre playlists (made first when they are not from today or were made with another range), `mine` the person's own themes (newest first), `suggestions` up to 12 catalogue themes with at least 15 tracks in the library (Metal and Kinderlieder first). `Theme` is `{id, kind: "custom"\|"genre", name, query, terms: [genre], albums: [{id, hasCover, coverRev}], trackCount, durationMs, palette: 0..5, icon, iconAuto, iconChosen, rangeUsed, refreshedAt}` (`icon` is the one to show, `iconAuto` the fitting one, `iconChosen` whether the person picked one). Suggestions carry `icon` too. Names follow `?lang=de\|en`, else `Accept-Language`. Never cached |
| `GET /api/themes/preview?q=metal` | What a typed theme matches: `{query, name, themeKey, icon, terms: [{label, tracks}], trackCount, artistCount}`; counts 0 for nothing. 400 without text |
| `POST /api/themes` | `{query, name?, icon?}` makes a theme of the person's own (no or an empty `icon` leaves it to the server, an unknown one is 400): 201 with the theme and `tracks: [{track, reason}]`. 422 `{"error": "no_match"}` when nothing matches, 409 `{"error": "too_many_themes"}` at 30 themes |
| `GET /api/themes/{id}` | A theme with its tracks; made anew first when it is not from today or was made with another range. 404 for other people's themes |
| `POST /api/themes/{id}/refresh` | Make the theme anew now; answers like `GET` |
| `PATCH /api/themes/{id}` | `{name?, icon?}` (at least one) renames a custom theme or changes its icon (`""` goes back to the fitting one) and answers the theme. 400 for an empty name or unknown icon, 409 `{"error": "not_custom"}` for a ready-made one |
| `DELETE /api/themes/{id}` | Removes a custom theme (204); 409 `not_custom` for a ready-made one |
| `POST /api/themes/{id}/keep` | Turns a ready-made playlist into a custom theme (a copy) and answers it |
| `POST /api/themes/{id}/playlist` | `{name?}` saves the tracks a theme has now as a normal playlist: 201 `{playlistId}` |
| `GET /api/mixes` | The person's mixes `{items: [{id, kind: "daily"\|"discovery", position, artists: [{id, name}], genre, albums: [{id, hasCover, coverRev}], trackCount, durationMs, palette, rangeUsed}]}`, daily mixes first, the discovery mix last. Regenerates first when the stored mixes are not from today (server time) or were made with another range. Empty list with little history. Never cached |
| `GET /api/mixes/{id}` | A mix with `tracks: [{track, reason}]`; 404 for unknown mixes and for mixes of other people |
| `POST /api/mixes/refresh` | Regenerate the mixes now; answers like `GET /api/mixes` |
| `GET /api/discover/fresh?limit=7` | `{items: [{album, reason}]}`: albums by library artists the person never played that are similar to their top artists (`reason` is `similar_artist` with the artist it is similar to); random albums with `reason: null` fill up or stand in without history. `limit` max 20 |
| `GET /api/discover/rediscover?limit=5` | `{items: [{album, plays, lastPlayedAt, likedSongs}]}`: albums the person played at least 5 times (skips not counted) or liked at least 2 songs of, without any play in the last 90 days; a varying selection of the strongest, one per artist, without various or unknown artists. `lastPlayedAt` is `null` for never played ones. `limit` max 20 |
| `GET /api/radio?seed=track:1\|artist:2&range=0..4&exclude=1,2&limit=20&after=7` | Next batch of a song or artist radio: `{seed, context, items: [{track, reason}]}`. `range` defaults to the profile's discovery range, `limit` to 20 (max 50), `exclude` takes at most 500 IDs (played or queued), `after` is the last queued track. 404 for an unknown seed, 400 for bad parameters. Never cached |
| `GET /api/radio/stations` | Seeds for the radio page: `top` (most played artists of 90 days), `liked` (artists of recently liked songs), `fresh` (never played, similar to the top artists), `likedMore` (more liked artists exist than the 12 listed); each `{kind: "artist", artist, reason}` |
| `GET /api/radio/stations/liked?offset=0&limit=24` | Further pages of the liked artists (newest like, then most liked songs, then a stable per-user shuffle): `{items: [station], more}`; limit 1..60 |
| `GET /api/leftovers`, `POST /api/leftovers/scan`, `/scan/stop` | Admin: old music in the downloads folders (state, scan progress, counts, trash); start or resume and stop a scan |
| `GET /api/leftovers/items?view=&offset=&limit=`, `/items/{id}`, `/items/{id}/search?q=`, `POST /items/{id}/match` | Admin: the albums found, one with its comparison, choose another release |
| `POST /api/leftovers/import`, `/trash`, `/restore`, `/trash/empty`, `/ignore` | Admin: import, move to the trash, bring back, empty the trash, ignore; see [acquisition.md](acquisition.md#old-music-in-the-downloads-folder) |
| `/api/acquisition/*`, `/api/requests`, `/api/monitored`, `/api/wanted`, `/api/settings/requests` | Wishes and approvals, see [acquisition.md](acquisition.md) |
| `/api/releases`, `/api/discover/radar`, `/api/discover/weekly`, `/api/arrivals`, `/api/settings/releases`, `/api/albums/{id}/upgrade` | New releases, release radar, weekly discovery, arrivals, upgrades, see [acquisition.md](acquisition.md#new-api) |
| `POST /api/metadata/match` | Start matching (admin); body `{"retryUnmatched": true}` also retries recent misses |

Albums, tracks and artists carry `coverRev` (see Cover art). The metadata status has an `artwork` object with the cover job's progress and an `artistInfo` object with the progress of the artist information job.

Artists carry `hasImage` and `imageRev`. The artist detail also has `bio` and `wikipediaUrl` (each `{de, en}`, `null` for a missing language; the client picks the language, as the UI language is a per-device setting), `website`, `imageSource` (`fanart` or `wikipedia`) and `imageCreditUrl`.

Artists and albums in the JSON carry `mbid` (MusicBrainz artist and release ID, `null` if unknown);
albums also `releaseGroupMbid`.

### Metadata matching

Libraries rarely have MusicBrainz IDs (MBIDs) on every file. A background job fills in
what the tags don't provide, so MBIDs can be the stable identity for covers, bios and
discovery. It runs after every scan and on demand (Administration → Library), one run at a time,
and stops on shutdown. Progress is logged and shown in the web app.

For each album without a release ID it searches MusicBrainz by title and album artist and
scores every candidate from 0 to 1: title similarity 0.45, artist similarity 0.30, track count
0.12, year 0.05 and MusicBrainz' own search score 0.08 (missing track count or year doesn't
count). Titles are compared after folding case, accents and punctuation; edition notes
like "(Deluxe Edition)" or "- 2011 Remaster" are ignored, but different numbers
("Hits 50" vs "Hits 51") are not close. A match is accepted only if

- title and artist similarity are each at least 0.85 and the score is at least 0.85,
- no candidate from a different release group is within 0.03 (reissues of the same
  release group don't compete, the closest track count and year win).

"Various Artists", similar names and albums without an artist are searched by title only and
need title similarity 0.95, a track count within two and a score of 0.90. Otherwise the album
is marked `unmatched` and tried again after 30 days (or when you ask for a retry).

A matched release, or one whose ID came from the tags, is then looked up once with its
tracks. Local tracks take the recording and release track IDs of the track on the same disc
and position when the titles roughly agree (0.6), else a unique track with almost the same
title (0.9). The release group and, from single-artist credits whose name agrees with
the library's, the album and track artist IDs are stored too. Artists still without an ID
and without a matched album are searched by name; only one exact (normalized) name among the results, with a
search score of at least 95 is accepted, so ambiguous names such as "Nirvana" stay
unmatched. "Various Artists" gets MusicBrainz' fixed ID.

IDs are never overwritten: tag values always win. Every album, artist and track records
`mb_source` (`tags`, `matched` or `manual`); albums and artists also `mb_status`
(`pending`, `matched`, `unmatched`), `mb_score` and `mb_checked_at`. The scanner keeps matched
values on rescans; album keys don't change when an ID is matched. An album whose tags gain
a different release ID becomes `pending` again.

The public server allows one request per second and Fjolka keeps to that (it also
backs off on 503/429 and honours `Retry-After`), so a library of 6,000 albums and a few
thousand artists takes hours on the first run. Point `FJOLKA_MUSICBRAINZ_URL` at a local
mirror and set `FJOLKA_MUSICBRAINZ_RATE=0` to avoid that.

### Cover art

Covers from the music folder (see Scanner) can be replaced by online art. This sends
MusicBrainz IDs to MusicBrainz, the Cover Art Archive (which redirects images to
`*.archive.org`) and, with a key, fanart.tv, so it follows `FJOLKA_METADATA_ONLINE`.
Behind a restrictive proxy these hosts must be reachable.

**Preference** (Administration → Library, admin, stored in the `settings` table):

- `clean` (default): use an online cover known to have no Parental Advisory logo; otherwise
  keep the online cover the job chose before, if it is still offered and not known to have
  the logo (so a later look doesn't bring back a local cover with the logo); otherwise keep
  the local cover; otherwise take the best online cover. "Clean" is about the picture only,
  never about the edition of the audio.
- `fill`: local covers win; online covers only for albums without one.
- `local`: never go online.

Changing it drops earlier automatic decisions and runs the job again. Covers picked by an
admin ("Change cover" in the album menu) are never replaced automatically until the admin
chooses "Automatic" again.

An admin can also make the current cover square ("Make square" in the album menu, in the
cover check and in the import review), by cropping or stretching it. The result counts as a
picture picked by hand.

**Job.** After matching (scan, then match, then artwork; also `POST /api/artwork/run`) the job
handles albums with a release group that were never checked, and, under `clean`, albums
without a cover known to be logo-free that were checked more than 30 days ago. For each it lists the
releases of the release group at MusicBrainz (shared rate limit), asks the Cover Art Archive
for the front images of the best-ranked 12 releases one after another, adds fanart.tv
covers (`/v3/music/albums/<release-group>`, only with a key), ranks them and decides by the
preference. The 1200 px image (else 500 px, else the original) is downloaded to
`$FJOLKA_CACHE_DIR/artwork/<content hash>.<ext>`; unused files are removed after a run.
A failed lookup leaves the album due; five failures in a row end the run.

**Ranking** (`artwork.Rank`, a pure function). Candidates are ordered by, in this order:

1. known to have no Parental Advisory logo, then unknown, then known to have one. Only text
   about the logo in the release disambiguation or the image comment counts: "parental
   advisory", "advisory logo" (label, sticker) and an upper-case "PA"; negated ("no",
   "without", "ohne", "sans", "sin", "senza", "zonder") it means there is none. Words such as
   "clean", "edited", "censored", "explicit" or "content warning" say nothing about the
   picture. Contradicting text counts as unknown. An image comment overrides the release's
   disambiguation.
2. images of a clean or edited edition (`edition.OfDisambiguation`, or Apple's "cleaned"),
   which usually are printed without the logo. This is only a tie-break: it is not exposed,
   stored or counted and replaces no local cover. An explicit edition gets no penalty.
3. an image of the release the album is already matched to
4. official releases
5. approved images
6. larger images (1000 px and more count the same)
7. fanart.tv: more likes
8. earlier release date
9. Cover Art Archive before fanart.tv, then by ID

fanart.tv covers have no release information, so they are neutral (logo unknown) and rank
after Cover Art Archive images of the same tier. Releases are pre-ranked the same way to
choose the 12 to ask about, so logo-free images and clean editions are always among them.

**Apple Music** (picker only, `FJOLKA_APPLE_MUSIC`) is searched by artist and album title in
the stores of `FJOLKA_APPLE_MUSIC_COUNTRY`, one after another until one has the album. The
first store takes at most 5 requests, a whole lookup at most 10 (Apple allows about 20 a
minute per IP address). Artist IDs are the same in every store, so once the artist is found
the following stores only list the artist's albums. Compilations (artist "Various Artists",
"Verschiedene Interpreten", "VA" ...) are searched by title.

**Own cover.** An admin can upload a picture (`POST /api/albums/{id}/cover/upload`): JPEG, PNG
or WebP (judged by content), at most 20 MB and 50 megapixels. A JPEG with an EXIF orientation
is turned upright, the maximum cover size applies, and the pick is manual. It needs neither
online lookups nor a MusicBrainz match.

**Storage.** `albums.art_source` (`local`, `caa`, `fanart`, `apple`, `upload`, `retouch`,
null = undecided), `art_manual`,
`art_path` (file in the artwork cache), `art_url`, `art_release_mbid`, `art_clean`
(true = the image is known to have no Parental Advisory logo, false = it is known to have one,
null = unknown), `art_checked_at` and `art_rev`. `art_rev` grows whenever the
stored image changes; the web app puts it in the cover URL (`?v=`).

**Candidates.** `GET /api/albums/{id}/cover/candidates` returns `{mode, online, fanart,
candidates}`; `mode` is `manual` after an admin pick. `?source=upload|local|caa|apple|fanart`
asks one source (`upload` lists the uploaded cover while it is in use). Each candidate has
`id`, `source`, `previewUrl` (served by this server, so browsers never contact the services),
`width`/`height` when known (read from the image itself; the Cover Art Archive's thumbnail
names don't tell), `savedWidth`/`savedHeight` when the maximum cover size will scale it down,
release `country` (for Apple Music the store), `date`, `disambiguation`, `status`, the image
`comment`, `clean` (true = no Parental Advisory logo, false = with it, null = unknown),
`current`. The list is cached for ten minutes per
album (a listing with unknown sizes is asked again after one) and ordered: the uploaded
cover, logo-free ones, the local cover, unknown, those with the logo.

### Artist biographies and photos

Artists with a MusicBrainz ID (and at least one album, except "Various Artists") get a short
biography and a photo. This sends MusicBrainz IDs to MusicBrainz and Wikidata, article
titles to Wikipedia, the ID to fanart.tv (with a key) and downloads pictures from
`upload.wikimedia.org` and `assets.fanart.tv`, so it follows `FJOLKA_METADATA_ONLINE`.

**Job.** After the artwork job (scan, match, artwork, artist info; also `POST /api/artistinfo/run`)
it handles artists never looked at, and again after 90 days. Per artist, one request at a time:

1. MusicBrainz `artist/<id>?inc=url-rels+aliases` (shared rate limit) for the Wikidata ID, a
   direct Wikipedia link, the official homepage and the names (see
   [Artists with several names](#artists-with-several-names)).
2. Wikidata `Special:EntityData/<Q>.json` for the German and English article titles (they
   win over MusicBrainz' Wikipedia link) and the official website (P856, else MusicBrainz').
3. Wikipedia REST `page/summary/<title>` in English and German: plain-text `extract`
   (at most 2,000 characters), the page URL and the article picture. Disambiguation pages and
   missing articles count as "none".
4. With a fanart.tv key: `v3/music/<id>` for `artistthumb` and `artistbackground`.

Requests to Wikimedia are paced (400 ms apart), send Fjolka's User-Agent, and a 429 or 503 is
retried up to three times, waiting for `Retry-After` (else 5 s, doubling). Network errors leave the
artist due, so the next run retries; five failures in a row end the run. "Nothing found" is
remembered for 90 days. What was found before is kept if a later lookup finds less.

**Picture.** The fanart.tv `artistthumb` with the most likes wins (the first on a tie); else
the Wikipedia picture (English article first, then German); else none and the web app keeps
the album cover. Wikipedia pictures come from `upload.wikimedia.org`: the original if it is a JPEG,
PNG or WebP of at most 1000 px, else the 960 px thumbnail. Hosts other than Wikimedia (or the
configured mirror) are never fetched. The file is stored as
`$FJOLKA_CACHE_DIR/artists/<content hash>.<ext>` and served through the thumbnail pipeline of
`GET /api/artists/{id}/image`. The web app credits the source ("Image: Wikipedia" or "fanart.tv",
linked) and the text ("Text: Wikipedia (DE), CC BY-SA 4.0"). The fanart.tv background is only stored.

**Storage.** Table `artist_info` (one row per looked-up artist, removed with the artist):
`wikidata_qid`, `bio_de`, `bio_en`, `wikipedia_de_url`, `wikipedia_en_url`, `website`,
`image_source`, `image_path`, `image_url`, `image_credit_url`, `image_rev` (grows when the stored
picture changes), `background_url`, `checked_at`, `nfo_bio`.

A biography (`nfo_bio`) and a picture (`image_source` `local`) from the artist folder win over
the looked-up ones, see below. The job doesn't download a picture for an artist with a local one.

### Artist files (artist.nfo and images)

Package `artistfiles`; what users see is described in [artist-files.md](artist-files.md).

**Job.** After every library scan (also offline, after imports and cleanup renames), again when
the artist information job ends, on `POST /api/artistfiles/run` and when writing is switched on.
A trigger during a run leads to one more pass.
A run waits while the library is being scanned or cleanup moves files (status: running, total 0).

**Folders.** One query over `tracks` joined with `albums`. The artist folder is an ancestor of
the artist's tracks, below the library root, whose name is the artist's name (folded; also the
sort name, "Beatles, The", the MusicBrainz name, and the characters the naming template
replaces); of several the one with most tracks. Otherwise it is the common parent of the album
folders (disc folders aside) if it holds at least two albums and nothing but this artist's
tracks. Two artists never get the same folder.

**Reading.** An NFO or picture is read again only when its name, size or modification time
changed. All access goes through `os.Root`, so links can't leave the library. NFO files of up
to 1 MB (UTF-8, ISO-8859-1, windows-1252; trailing text ignored) give `nfo_bio`, the
MusicBrainz ID of an artist that has none (`mb_source` `nfo`, only if the name in the file
fits) and genres (`artist_genres.source` `nfo`). Pictures of up to 12 MB (JPEG, PNG, WebP by
content) are copied into the artist cache. What Fjolka wrote itself is recognised by hashes, in
the comment of the NFO and in `artist_files`, and doesn't come back as a local file.

**Writing** (setting `artistfiles.write`, off by default) creates `artist.nfo`, `folder.<ext>`
and `backdrop.<ext>` where none exists, under a hidden temporary name that is then linked into
place, mode 0644. Existing files are never changed. A failed backdrop download is retried after
7 days, five failures in a row stop the downloads of a run.

**Storage.** Table `artist_files` (one row per album artist): folder, names and stamps of the
files found, broken NFO, failed backdrop download and the hashes of what was written.

### Radio

`internal/discovery` builds a radio in four steps: seed, candidates, scoring, sequencing. It only
reads the database; with an empty similarity graph it falls back to genre, decade and the person's
favourites, so a fresh install works. Everything is a handful of queries and at most 2000 candidate
rows (60 to 130 ms on 70,000 tracks).

**Candidates.** Tracks of the seed artist; tracks of similar library artists (both directions,
sources merged with the weights of the similarity section); with range 3 or more also of second-degree
artists (similarity damped by half); `track_similarity` neighbours of the seed song (artist radio: of
the artist's eight best known songs); same genre (track or album, case-insensitive) and same decade;
the person's likes and most played songs (range 0 and 1, or when the graph is thin).

**Score.** `sim` combines the relations as `1 - prod(1 - part)`: similar track, similar artist,
same artist (0.65), genre (0.4), decade (0.15). `affinity` is 0.5 if liked, plus 0.3 and 0.2 for
the track's and the artist's play counts (saturating). Then

    score = wSim*sim + wAff*affinity*(0.35 + 0.65*sim) + wNewTrack*[never played] + wNewArtist*[artist never played]
          + wDeep*deepness + wSecond*[second-degree only] - penalties + jitter

| Range | wSim | wAff | wNewTrack | wNewArtist | wDeep | wSecond |
|---|---|---|---|---|---|---|
| 0 Favourites | 0.8 | 1.5 | -0.5 | -0.4 | 0 | 0 |
| 1 Familiar | 1.0 | 1.0 | -0.2 | -0.1 | 0 | 0 |
| 2 Close | 1.0 | 0.5 | 0 | 0 | 0 | 0 |
| 3 New | 1.0 | 0 | 0.3 | 0.25 | 0.15 | 0.15 |
| 4 Uncharted | 0.9 | -0.35 | 0.6 | 0.5 | 0.35 | 0.3 |

`deepness` is 1 for a recording nobody plays on ListenBrainz and 0 for a hit (from
`track_popularity`, 0.5 if unknown). Penalties: played in the last 2 hours (2.0), skipped in the last
30 days (0.7). **Adaptation:** plays with the context of this radio (`radio:track:<id>` or
`radio:artist:<id>`) in the last 6 hours: the track again (1.2), 0.9 per skip of the artist (at most 3),
+0.25 per song of the artist played to the end (at most 3). The web player reports that context with
every play. Jitter up to 0.12 makes refreshes differ.

**Sequencing.** Best score first, but the tracks of one artist are at least 8 positions apart (7
other songs in between; the seed artist of an artist radio 3). If the candidates can't fill the
batch like that, the largest distance that does is used, down to "not back to back"; only when even
that is impossible, one artist follows itself, in runs spread over the batch. An artist with many
songs left goes early enough not to pile up at the end. In radios and playlist suggestions a
distance above 4 is only kept with songs that fit well (the seed artist or related by more than the
decade, and a score of at least half the mean of the best ones, as many as the batch has; if that
mean is zero or less, at most 0.5 below it), so a just skipped or recently heard song isn't pulled
in for it; up to 4 every candidate takes part. A radio keeps the distance across batches: the last
songs of `exclude` (sent in playback order) and `after` count as heard. Song radios start with the
seed song, artist radios with one of the artist's three best known songs.

A joint credit ("A x B") counts as each artist in it. Package `artistnames` keeps them in
`artists.credit_ids`: from the MusicBrainz IDs in the tags (`tag_mbids`), or without any from the
name, which is only split where known artists are in it. Negative ids are artists without a row of
their own. The API sends them as `creditIds` of a track, which the shuffle of the clients uses.

**Reasons** (`reason.code`): `seed`, `similar_track`, `similar_artist`, `same_artist`, `co_listened`,
`liked`, `often_played`, `new_to_you`, `deep_cut`, `genre`, `fetched` (new music loaded for the person, `artistName` is the artist it is similar to, if known), `library` (filler). Own history comes
first at range 0 and 1, deep cuts at range 3 and 4, relations in between.

The web player starts a radio with the first batch, and when five or fewer songs are left it fetches
the next one, excluding what was played and queued (the last 500). The range is the profile's
`discovery_range` (see Mixes); the web app keeps a copy in local storage for the time before sign-in.

### Mixes

`internal/discovery/mixes.go`. A person gets up to six daily mixes and one discovery mix.

**Taste profile.** The 60 strongest artists: every play of the last 120 days that was not skipped counts
with a half-life of 40 days, every like 1.5 (at most 12 per artist). "Various Artists" and unknown artists
are left out.

**Clusters.** Graph among those artists: edge weight is the artist similarity (sources merged as in the
radio, both directions) plus a weak edge (0.2) between artists of the same genre. Groups come from greedy
modularity maximisation (Clauset-Newman-Moore): every artist starts alone, the pair of groups whose merge
raises modularity most is merged until none does, groups are capped at 20 artists. It is deterministic and
needs no cluster count: unrelated tastes stay apart, a thin graph falls back to genres. A group needs two
artists and a total weight of 3 (one artist counts alone only with weight 5 and 15 % of everything
played). The six heaviest groups become mixes, numbered by weight. A new person gets one or two mixes or
none, and no discovery mix.

**Tracks.** 36 per mix. *Familiar:* the group's played and liked songs (most played and liked first,
recent plays and skips sink). *Discovery:* songs of similar library artists, neighbours of the most played
songs in `track_similarity`, unplayed songs of the group's artists, and with a thin graph its genre; the
score is that of the radio, with the group as the seed. Which artists are similar and may take part is
decided by the fit (below). The discovery share depends on the range: 10 %, 22 %, 35 %, 52 %, 70 %
(0 to 4); a short pool gives its place to the other. The sequencer of the radios orders them: each pool
(familiar, discovery, and in the discovery mix the guaranteed fetched songs) gets exactly its number of
places, spread over the mix, with the same distance between songs of an artist. Songs of the previous mixes
count slightly less, and an order identical to the previous day's is shuffled again.

**Reasons** are those of the radio (`same_artist` for a known artist, `liked`, `often_played`,
`similar_artist` with the group artist it comes from, `co_listened`, `deep_cut`, `new_to_you` ...).

**Fit** (`fit.go`; daily mixes and playlist suggestions, not radios, themes or the discovery mix).
Artists are counted per person: `artists.credit_ids[1]` of a joint credit, else the artist. The genres of a
person come from `artist_genres` of its own row (MusicBrainz, else Last.fm, else NFO), else of its joint
credits, else from the tags of its songs; spellings are unified and "rap" alone is "hip hop". Each person
has a vector of weight times idf (`ln(1 + N/df)` over the artists with genres, cached for 5 minutes). The
profile is the sum of the members' vectors, each by `0.5 + 0.5*weight/maxWeight`; the fit is the cosine.
A similar artist is as close as its average relation to the members (the best row pair per member), times
`min(1, fit/0.5)`, or times 0.3 without genres. The best 40 persons take part, their relation scaled so
that the best is 1, with at most 15 songs per person. Below a fit of 0.25 (ranges 0 to 2), 0.18 (3) or
0.10 (4) an artist's songs are dropped, also those from `track_similarity` and the genre. Both limits are
relative to the members' own fit (their mean cosine to the profile, weighted like the profile): below 0.5,
as in a very diverse playlist, the full fit is that value and the minimum shrinks in proportion. Songs of the
members, joint credits included, always stay. Without any genres among the members nothing is filtered.

**Discovery mix.** 30 songs, only never played songs of artists the person never played or liked, similar
to their ten strongest artists, scored like range 3 at least; reasons `similar_artist`, `co_listened` or
`deep_cut`. It is left out when fewer than 15 songs qualify. Up to 8 of its songs come from albums that were
loaded for the person lately (reason `fetched`, see [acquisition.md](acquisition.md#loading-new-music-for-the-mixes)),
at most 3 per album; the size stays 30.

**Storage and timing.** Tables `mixes` (artists, genre, up to four albums for the collage, the range it was
made with) and `mix_tracks` (position, track, reason as JSON), migration `0010`. `GET /api/mixes` returns
the stored mixes when all are from today (server time) and made with the current range, otherwise it
regenerates: one generation per person at a time (a mutex, and `pg_advisory_xact_lock` around the write),
old mixes are replaced in one transaction. Mix ids therefore change every day. At about 04:00 local time
mixes are prepared for people who played something in the last 14 days. Generating all mixes takes about
60 ms on 70,000 tracks. The `palette` of a daily mix is its position minus one (0..5), the discovery mix
has 6.

**Range per profile.** `users.discovery_range` (0..4, default 2) is part of `/api/me`. The web app saves
a change after 400 ms and reloads the mixes; a value in local storage from earlier versions is moved to
the profile once, if the profile is still at 2. Play context of a mix is `mix:<id>`.

### Theme playlists

`internal/discovery/themes*.go`. A person names a theme ("Metal", "Kinderlieder", "Weihnachten") and gets a
dynamic playlist of 50 songs; Fjolka also offers up to eight ready-made ones, "For you", picked from the
genres of the library.

**Resolving.** The typed text is normalised (lower case, no accents, "-" is a space, "&" is "and", "hiphop",
"rnb", "lofi" and friends are unified) and looked up among the names and aliases (German and English) of a
catalogue of about 35 themes (`themes_catalog.go`; from four letters on the start of a name counts). A
catalogue theme has genre terms, optional title keywords (Christmas), exclusions and, for the 80s and 90s, a
range of years. Any other text is a free-text theme: its words are the terms (the whole phrase first, its
single words if the phrase matches nothing). Terms match whole words with word prefix: `metal` matches "death
metal" and "metalcore", `rap` does not match "trap", `ska$` needs the whole word.

**Icons.** Every theme has an icon (`themes_icons.go`): catalogue themes their own, free-text themes one found
from the words of the query, with a small keyword table for moods and occasions (German and English), then the
genre terms of the catalogue (the broad ones, electronic, rock and pop, last), else `music`. It is resolved
when the theme is read, so only a person's own choice is stored (`theme_playlists.icon`, migration `0049`,
NULL = automatic). `ThemeIcons` lists the names the web app can draw.

**Genre data.** Genre tags of tracks and albums are split on `; , / |` and NUL (not on `&`). Artists get
genres from MusicBrainz (`artist?inc=genres+tags`, tags only when there are no genres) and, with a Last.fm
key, from `artist.getTopTags`, stored in `artist_genres` (lower case, weight relative to the top tag, at most
15 per source; noise tags like "seen live" are dropped). The similarity job fetches them in a second pass
(`artists.genres_checked_at`, asked again after 90 days, nothing is stored when a request fails). A track
matches with score 1.0 by its own or its album's genre, with the weight of an artist genre (from 0.5 on), 0.8
by a title keyword, 0.9 by year. "Various Artists" genres don't count.

**Matching in SQL, cheaply.** The distinct genre tags of the library (a few hundred, from two grouped scans and
the artist genres) are matched against the terms in memory, then one query selects the tracks that carry a
matching tag (expression indexes on `lower(genre)` of tracks and albums, `artist_genres(name)`). The
vocabulary is cached for 30 seconds for previews and suggestions.

**Ranking.** Candidates are split into the tracks the person knows (liked or played) and the others. The
discovery range sets the share of the others: 10, 25, 40, 55 and 70 % of 50. Known tracks rank by likes, the
decayed play count of the track, how much the person plays and likes the artist, and the fit to the theme;
the others by the fit to the theme, a similarity bonus (the best similarity to one of the person's ten top
artists of the theme, from the similarity graph), a lift for artists the person knows (low ranges) or for
never played artists (high ranges). Skipped songs and songs played in the last two hours sink, tracks of the
previous playlist lose a little, and jitter changes the choice every day. At most 3 songs per artist and 2 per
album (relaxed to 6 and 4 for small themes, a pool that is too small gives its places to the other), then
the radio's sequencer spreads the known and the new songs and keeps artists apart as in a radio. Reasons: `liked`, `often_played`,
`similar_artist`, `genre` (with the matched genre), `new_to_you`.

**Ready-made playlists.** The candidates are the catalogue themes (without occasions and moods) with at least
25 tracks and the genre tags of the library that no catalogue theme covers (at least 25 tracks). They are
scored by the share of the person's listening in the genre plus the size of the genre; the first ten are built
and the first eight with at least 15 songs are kept. A genre that stays keeps its playlist ID. The person can't
delete them, but keep one (a custom copy).

**Storage and timing.** Migration `0024`: `theme_playlists` (kind `custom` or `genre`, name, query, catalogue
key, matched genres, collage albums, range used, refreshed at) and `theme_tracks`. A person can have 30 custom
themes. A theme is made anew when it is not from today (server time) or was made with another range, when
opened or listed, on request, and at about 04:00 for people who played something in the last 14 days (the
nightly job that prepares the mixes).

### Similarity

`GET /api/artists/{id}` has `similar`: up to 12 artists, merged over all sources. Each source's
score counts with a weight (ListenBrainz 1.0, Last.fm 0.9, local 0.7) and the weighted scores are
added up. Artists in the library come first, then the others; items carry `id`, `name`, `mbid`,
`inLibrary`, the picture fields of an artist list item and `sources`.

**Tables** (migration `0009`). `artist_similarity` (artist, source, similar artist; the similar artist
is identified by MusicBrainz ID, else folded name; `similar_artist_id` points to the library artist,
found by ID and then by name, and is filled in again after every job for artists added later;
`score` 0..1 relative to the artist's best neighbour in that source), `track_similarity` (both tracks
in the library; sources `lastfm` and `local`), `track_similarity_checked` (when Last.fm was asked
about a track), `track_popularity` (ListenBrainz listener and listen counts per track, by recording
MBID) and `artists.similarity_checked_at`. Rows of one source are replaced as a whole.

**Job.** Runs 3 minutes after start, every 6 hours and from Administration → Library → Discovery. For every
library artist (not "Various Artists") that is due, i.e. never checked or not for 30 days, never
checked first: ListenBrainz similar artists (artists with a MusicBrainz ID) and the play counts of
their recordings in the library (those with a recording MBID; no token needed), Last.fm
`artist.getSimilar` (with a key; by MBID, falling back to the name). Then Last.fm
`track.getSimilar` for up to 200 tracks per run that someone played at least 3 times (skips don't
count) or liked, matched to library tracks by recording MBID or folded artist and title. A failed
request leaves the old rows and the artist due; five failures in a row stop the online part. One
exception: if ListenBrainz refuses the play counts with 401 or 403, the similar artists are stored
all the same, one warning is logged and play counts are skipped for the rest of the run. With
`FJOLKA_METADATA_ONLINE=false` only the local source runs.

**ListenBrainz parsing.** The labs answer is not documented and was not checked against the live
service. The parser accepts a plain array of rows, an array of objects with a `data` array, or an
object with `data`, nested as needed; a row has `artist_mbid` and/or `name` and a `score` (number or
numeric string). Rows equal to the seed are dropped. The algorithm name is in
`listenbrainz.SimilarAlgorithm` and may need updating.

**Local source.** A listening session is a run of one user's plays, each starting less than 30
minutes after the previous one; skipped plays are ignored. Items (artists, or tracks) in the same
session are related with the strength `cos = sessions(a, b) / sqrt(sessions(a) * sessions(b))`,
scaled by the best neighbour so the top one is 1. Sessions with more than 100 distinct artists (or
tracks) are ignored, tracks on the same album are not related, "Various Artists" is left out. Kept:
the 30 best artists per artist and the 20 best tracks per track. It is plain SQL, recomputed in one
transaction at the end of every job, with no network.

### Lyrics

Looked up in this order: an `.lrc` file with the same name as the audio
file, the `LYRICS` / `UNSYNCEDLYRICS` tags, then LRCLIB. Text with LRC
timestamps comes back as `lines` (`start` in ms, `[offset:]` applied,
per-word times dropped), anything else as `text`. LRCLIB answers, including
"nothing found" (retried after 30 days), are stored in the `lyrics` table;
local sources are read on each request so edits show up at once.

### Cover thumbnails

Thumbnails are made with ffmpeg on first request (scaled to fill, centre
cropped, WebP quality 82) and kept under `$FJOLKA_CACHE_DIR/covers`, keyed by
the source file's path, size and modification time. Parallel requests for
the same image share one ffmpeg run; a source that fails is not retried for
ten minutes and the original image is sent instead. The web app uses
`srcset`, so the browser picks the size that fits the layout and screen.

### Transcoding

With `format` set, the stream is converted by ffmpeg (stereo, tags stripped).
`bitrate` is in kbit/s and rounded down to 64, 96, 128, 160, 192, 256 or 320;
without it Opus uses 128 and AAC/MP3 use 192. The response is streamed while
ffmpeg runs and written to the cache at the same time, so the first byte
arrives quickly and later requests are plain files with `Range` support
(`X-Transcode: live` or `cache`). Least recently used files are deleted when
the cache passes its limit. `start` skips into the track; such streams are
not cached. The web app uses this to seek in a live transcode.

The web app streams the original when the browser can play it and the
listener picked "Original" quality (Settings → Playback, per device).
Otherwise it asks for Opus, or AAC/MP3 where Opus isn't supported, at the
chosen level: Maximum 320 kbit/s, High 192 (AAC/MP3 256), Normal 128 (160),
Data saver 64 (96). Formats the browser can't play use Maximum when
"Original" is picked. If an original fails to play, it retries once with a
transcode.
`GET /api/auth/status` reports `transcode: false` when ffmpeg is missing.

### Accounts and sessions

Every endpoint except `/api/health` and `/api/auth/*` needs a session. Logging in sets an
HttpOnly `fjolka_session` cookie (SameSite=Lax, `Secure` when the request came over HTTPS,
also behind a reverse proxy on the local network that sends `X-Forwarded-Proto`). Sessions
last 30 days and are extended while in use. Passwords are hashed with Argon2id.
Cross-site requests that change state are rejected (`http.CrossOriginProtection`).
After 10 failed logins within 15 minutes per IP or per username, logins are refused for a while.

| Endpoint | |
|----------|-|
| `GET /api/auth/status` | `{setupRequired, user}` |
| `POST /api/auth/setup` | Create the first (admin) account; only while none exists. Body `{username, password, displayName?, setupToken}`; a missing or wrong `setupToken` answers 403 `invalid setup token`, too many wrong ones 429 |
| `POST /api/auth/login`, `POST /api/auth/logout` | |
| `GET /api/me`, `PATCH /api/me`, `POST /api/me/password` | Own profile and password; `PATCH` takes `displayName`, `discoveryRange` (0..4, stored per profile, default 2) and `discoveryFetch` (bool, default true: load new music for the mixes, only for people without request limits) |
| `GET/POST /api/users`, `PATCH/DELETE /api/users/{id}` | Admin: manage accounts |
| `PUT /api/me/avatar` | Own profile picture: the raw image as body, JPEG or PNG, square, 64–1024 px a side, at most 2 MB (413; 400 for wrong dimensions, 415 for other formats). It is always re-encoded as JPEG (drops EXIF/GPS; transparency turns white). Answers the user |
| `DELETE /api/me/avatar` | Removes the picture (fine without one); answers the user |
| `GET /api/users/{id}/avatar?v=` | A person's picture as JPEG, for anyone signed in (404 without one), with an ETag; `v` is `avatarRev` from the user (0 = no picture) and makes the answer cacheable for good |

### Plays and likes

The web app reports each play when a track ends or the listener moves on (`POST /api/plays`
with `trackId`, `startedAt`, `playedMs`, `durationMs`, `skipped`, `context`). Only time
actually listened counts, seeking doesn't. A play is `skipped` when the listener left before
90 % of the track. Plays keep title, artist and album text, so history survives when a file
is removed. These are the per-user signals for discovery later on.

A second report with the same `trackId` and `startedAt` is the same play: it updates the
listening time, duration and `skipped`, unless it has less listening time than the stored
one. The web app relies on this when a page is reloaded during a song. A `startedAt` the
server replaces (missing, in the future or older than a year) never matches.

| Endpoint | |
|----------|-|
| `POST /api/plays`, `GET /api/plays?cursor=&limit=` | Report a play; listening history, newest first, each with `track`, `startedAt`, `skipped` and `context` (as reported, "" if none) |
| `GET /api/plays/albums?limit=` | Recently played albums |
| `GET /api/likes?cursor=`, `PUT/DELETE /api/likes/{trackId}` | Liked songs |

Tracks in API responses carry `liked` for the current user. Tracks and albums also carry `lossless`
(boolean): the file is stored in a lossless format, for albums every one of them.

Starting a scan is admin-only. The last admin can't be removed or demoted.

## Web API client

The web app talks to the server through `web/src/lib/api/`: one file per area (`library.ts`,
`playlists.ts`, ...) with its types and, as the default export, its methods; `index.ts` merges
them into `api`. A new method goes into the file of its area. A method name used in two
areas is a type error (`npm run check`).

## Web components

The components in `web/src/components/` are sorted into folders by area: `ui/` (generic parts
such as icons, modals, tabs, lists and toasts), `shell/` (header, search, profile menu),
`library/` (albums, artists, tracks, covers), `player/` (player bar, queue, lyrics, devices),
`discover/` (discovery page, mixes), `playlists/` (playlists and their imports), `requests/`
(requests pages, release search) and `admin/` (administration and settings sections). `ui/`
holds only parts that know nothing about the music library. A new component goes into the
folder of its area.

## Translations

UI strings live in `web/messages/{locale}/<area>.json` (`en`, `de`; areas such as `player`,
`playlists`, `downloads`). Add every new key to the file of its area in both languages.
Paraglide compiles them to typed functions (`m.key()`) during the build.

A new area needs both files and a line in the `pathPattern` list of
`web/project.inlang/settings.json`. `npm test` checks that list, that no key appears twice
and that both languages have the same keys in each file.
