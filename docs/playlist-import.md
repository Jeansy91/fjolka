# Playlist import

Take over playlists **and favorites** from Spotify, Deezer or YouTube Music (or a CSV export). A playlist becomes a Fjolka playlist; the favorites of a service (Spotify Liked Songs, Deezer favorites, YouTube Music liked music) become Fjolka **likes** (hearts), optionally also a playlist. The songs the library has are in the playlist at once; for the songs it lacks, Fjolka finds the album on MusicBrainz and, for people without request limits, loads it automatically. When the album has been imported, the missing songs appear in the playlist at their original position.

## What you can paste

| Service | Links | Notes |
|---|---|---|
| Spotify | `open.spotify.com/playlist/{id}` (also `?si=` and `intl-xx/` forms), `spotify:playlist:{id}`; Liked Songs: `spotify:liked`, `open.spotify.com/collection/tracks` | Without a connected account: read from the public embed page, **public playlists only**. The embed page may cut long playlists after about 100 songs; the import then says it is truncated. No ISRC, no album names. **With your own Spotify account connected** (see below): your own playlists in full, private ones too, with ISRC, album and explicit flag, and your Liked Songs. |
| Deezer | `deezer.com/{lang}/playlist/{id}`, `link.deezer.com/...`, `deezer.page.link/...` | Public Deezer API, no key. Only public playlists. |
| YouTube Music, YouTube | `music.youtube.com/playlist?list=...`, `youtube.com/playlist?list=...`, watch and `youtu.be` links with `list=` | Uses YouTube's **unofficial InnerTube endpoint** (the one the web player uses, as the library ytmusicapi does). It can change without notice. Public and unlisted playlists. |
| Deezer profile | `deezer.com/{lang}/profile/{id}`, `deezer.com/profile/{id}`, short links | Pasted in the link field it imports the favorites of the profile. Normally you use **Import, "Meine Playlists", Deezer** (see below). |
| CSV file | upload, up to 2 MB and 10,000 rows | Exportify (Spotify), TuneMyMusic, or any file with title and artist columns (`Title`, `Artist`, `Album`, `ISRC`, `Duration`; German `Titel`, `Künstler` work too). A Google Takeout file has only video ids and is refused. A file can't be read again, so it has no sync. |

Fjolka only ever contacts the hosts of these services, never the address you pasted (short links are followed to Deezer hosts only).

## Spotify with your own account

Spotify's Web API shows the songs of a playlist only to an app whose user **owns or collaborates on** it (since 2026, for apps in Development Mode, which is what every personal app is). So each person connects their **own Spotify account to their own small Spotify app**. Fjolka only needs the app's Client ID (no secret: the sign-in uses PKCE). Nobody shares an app, so there is no user limit to run into.

You need **Spotify Premium** on your own account (Spotify requires it to use the Web API with an app of your own). Fjolka walks you through this in **Settings, Spotify, "Mit Spotify verbinden"** (also offered in the import dialog); this is the same in short:

1. Open <https://developer.spotify.com/dashboard> and sign in with your Spotify account.
2. **Create app.** "App name" and "App description" can be anything, for example "Fjolka".
3. Under **Redirect URIs** enter exactly `http://127.0.0.1:8888/callback` and click **Add**. (Spotify allows `http` only for a loopback IP, so `localhost` does not work. With PKCE the port may differ, but it must match what Fjolka shows.)
4. If Spotify asks which API you use, tick **Web API**. Accept the Developer Terms of Service and the Design Guidelines.
5. **Save.** Open the app: the **Client ID** is on its overview page under "Basic Information". You don't need the secret. As the owner of the app you can use it without adding yourself in "User Management".
6. In Fjolka paste the Client ID (step 3 of the guide), then **sign in at Spotify** (step 4: a Spotify tab opens, agree).
7. Spotify then sends the browser to `http://127.0.0.1:8888/callback?code=...`. **That page does not load, which is expected**: copy the whole address from the address bar and paste it into Fjolka (step 5). Fjolka checks that the attempt is yours and still fresh (15 minutes), trades the code for tokens and shows "Verbunden als <your name>".

If you open Fjolka through an **https** address, the guide uses `{your address}/api/spotify/callback` by itself (step 2 shows it with a copy button, step 3 saves it with the Client ID): after you agreed at Spotify the browser lands on Fjolka, which finishes the connection, shows "Verbunden" and nothing is pasted. On plain http (LAN) the guide keeps `http://127.0.0.1:8888/callback` and the paste step. "Andere Adresse verwenden" in step 2 switches between the two, or takes another address (for example when you open Fjolka by its LAN address but have a public https domain). The server only checks the form of the address (https, or http on a loopback IP with a port); it does not compare the host with the request. In the same way, you can register `https://music.example.com/api/spotify/callback` as a second Redirect URI of your app and save it as the redirect address (`PUT /api/spotify/app`, `redirectUri`): the browser then lands on Fjolka, which finishes the connection by itself (you must be signed in to Fjolka in that browser) and returns you to Settings. Nothing needs to be pasted.

Then **Import, "Meine Playlists", Spotify** lists your playlists and Liked Songs (already imported ones are marked and can't be ticked twice). Tick as many as you like and import them at once; **sync is on by default** for your own lists, so new songs follow every day. The background sync uses the stored token (refreshed automatically; Spotify may rotate the refresh token, the new one is kept). **Disconnect** forgets the tokens in Fjolka; Spotify has no revoke call, you can remove the app's access in your Spotify account page.

Good to know:

- **Other people's and Spotify's own playlists** (the "Today's Top Hits" kind) are not given out by the API, even to a connected account. Fjolka then falls back to the public embed page (public lists, may be cut after about 100 songs). **A trick for complete copies:** in Spotify select all songs of the foreign playlist, "Zu Playlist hinzufügen", new playlist. That playlist is yours and imports in full.
- Tokens are stored encrypted with the server key (`FJOLKA_SECRET_KEY`, same as app passwords), never logged, and never leave the server. The scopes are `playlist-read-private`, `playlist-read-collaborative` and `user-library-read`: Fjolka can read, never change.
- If Spotify answers "too many requests", Fjolka waits for the time Spotify names (`Retry-After`) and tries again.
- Liked Songs are read newest first, up to 10,000 songs.

## Favorites become likes

A list that is the person's favorites at a service (`Liked Songs` of Spotify, the favorites of a Deezer profile, "liked music" of a YouTube Takeout; the person can correct the guess for Takeout lists) is imported with two switches, shown wherever such a list is picked:

- **"Als Lieblingssongs in Fjolka markieren"** (`likeSongs`, on by default for favorites): every song that is matched, now or later when its album arrives, is liked for the person, exactly once. A like that already exists is not touched (its date stays); a song the person unlikes is not liked again; Fjolka **never unlikes** anything, not even if the song disappears from the source. The date of the like is the date the person added the song at the service (`added_at` of Spotify, `time_add` of Deezer, the timestamp of the Takeout row), else now.
- **"Zusätzlich als Playlist anlegen"** (`alsoPlaylist`, off for favorites): with it off the import has **no playlist** (`playlistId` is 0) and only likes. The playlist is always made when likes are off.

Missing albums are loaded by the same rules as for playlists (`fetchMissing`, only for people without request limits). With sync on, new favorites are liked on the next read (daily or "Jetzt abgleichen"). A list that only likes has no playlist page, so **Playlists, "Übernahmen"** (`/playlists/imports`) lists every import with source, counts (da / wird geladen / fehlt), the working state, the sync switch and "Jetzt abgleichen"; a list without a playlist opens its detail page (`/playlists/imports/{id}`) with the missing songs. Deleting a playlist deletes its import (the likes stay).

## Deezer with a profile link

Deezer closed new API app registrations in 2025, so there is no login. Fjolka reads the **public profile** instead (no key): `GET /user/{id}`, `/user/{id}/playlists` (also lists the "Loved tracks" playlist, `is_loved_track`, which is shown as the favorites entry) and `/user/{id}/tracks` (the favorites, with `time_add`). In the dialog choose **"Meine Playlists", Deezer**, paste the link of your profile (guide: open deezer.com, profile picture, "Mein Profil", copy the address; in the app Profile, Share, Copy link; a private profile has to be made public in the settings under "Privatsphäre") and tick favorites and playlists. The profile is remembered per person (`import_profiles`). A profile that shows nothing is answered with `profile_private` (403), an unknown one with `profile_not_found` (404). Sync is on by default.

## YouTube Music with a Google Takeout

There is no open interface for a person's own library, so the person uploads their **Google Takeout** (takeout.google.com, only "YouTube und YouTube Music", ZIP; the dialog has a short guide) or single CSV files. The upload is limited to 200 MB (`FJOLKA_IMPORT_MAX_UPLOAD`), streamed to a temporary file that is deleted at once, and read **in memory**: nothing is extracted to disk. Only `.csv` files below a folder named `YouTube...` are read (any language; without such a folder all CSVs), each at most 32 MB and 128 MB together, a ZIP that compresses suspiciously well (ratio above 500 for files over 1 MB), has more than 20,000 entries or declares larger files is refused, names with `..`, an absolute path or a backslash are ignored, and at most 50,000 rows are taken in total (the rest is dropped and the list says so).

The folder and file names are in the language of the Google account, so a CSV is recognised **by its header**:

| Header has | Is | Becomes |
|---|---|---|
| video id and a time column (`Playlist Video Creation Timestamp`, `Zeitstempel ...`) | a playlist; the file name without `.csv` and `-videos` is its name | a playlist; names with *liked*, *mag ich*, *ich mag*, *gefällt*, *me gusta*, *j'aime* are the favorites (the person can correct it with "Das sind meine Lieblingssongs") |
| video id and a song title (and album, artist columns) | the saved songs of the music library | "Mediathek-Songs", likes off by default |
| playlist id and playlist title, no video id | the index `playlists.csv` | only gives the real titles of the playlists |
| anything else | unknown | listed as "unbekannt", skipped |

Rows with only a video id have **no title yet**: the background job (rate limit 5 a second, restart safe) asks YouTube's InnerTube endpoint (`/youtubei/v1/next`, like ytmusicapi's `get_watch_playlist`; `/player` is the fallback) for title, artists, album and length, strips "(Official Video)" and the "- Topic" of channel names, and keeps every answer in `ytmusic_videos` (a video on several lists costs one request). Rows wait in the state `unresolved` until then (the import shows them as "wird geladen"); a video YouTube doesn't know any more is `not_found`. Then the normal matching goes on.

An export can't be read again, so it has no sync. Importing a list of a **newer upload** again (same list name) adds only the songs that are new to the earlier import (`Updatable`), instead of making a second one. The last upload of a person is kept for 30 days (`import_archives`).

## Searching for playlists

The search of the web app also finds playlists: your own and the public ones of other profiles (by name, on your server), and playlists at the services below. Each service is asked by its own request, so a slow one holds up nothing; a result is imported with one click.

| Service | What is asked | Notes |
|---|---|---|
| Deezer | the public API, `/search/playlist`, no key | public playlists only |
| YouTube Music | the unofficial InnerTube endpoint `/youtubei/v1/search`, once for featured and once for community playlists | often without a song count |
| Spotify | the Web API, `/v1/search`, with **your connected account** (not without one) | at most 10 results (Development Mode). Playlists of other people may be cut at about 100 songs when imported (embed page) |

The **search text is sent to these services** when someone opens the search results page. `FJOLKA_METADATA_ONLINE=false` switches it off (the local search stays). A service gets 6 seconds; answers are kept in memory for 15 minutes.

## How songs are matched

1. **By name in the library.** Title and artist are compared after removing additions like `(feat. X)`, `- Remastered 2011`, `(Explicit)` or `[Official Video]`; a length within 5 seconds is preferred, up to 12 seconds is accepted. If there are several editions, the **explicit one wins over the clean one**.
2. **On MusicBrainz** (in the background, one request per second, answers cached): by ISRC when the source has one, else by artist and title. A recording that is in the library under its MusicBrainz ID counts as matched. Otherwise the album is the release group of the recording: official albums before singles before compilations, clean editions last.
3. Nothing found: the song is `not_found`.

Rows have one of these states: `pending` (not looked up yet), `matched`, `missing` (the album is known, nobody asked for it), `queued` (the album is wanted), `not_found`, `removed` (you took the song out of the playlist).

## Loading missing albums

Only for people **without request limits** (admins, or members whose approval is off and whose weekly limit is unlimited) and with downloads set up, the same rule as the weekly discovery fetch, and only while the import's `fetchMissing` switch is on (default) or once after "Search again" (below). The albums become wanted albums with the source `playlist`: no request is created, nothing counts against a quota. Albums that are in the library or wanted already are skipped. At most **50 albums per import** are outstanding at a time; as they arrive, the next ones follow, in the order of the list.

Everybody else sees the song as `missing` with its album (`releaseGroup`) and can wish for it like any other album. Songs of an album that somebody wished for count as `queued`.

When an album is imported, the job puts its songs in the playlist after the nearest preceding song of the source list that is in the playlist (before the next one if there is none before, at the end if there is none at all). Every song is inserted once; a song you removed by hand does not come back.

## Keeping in sync

`sync` reads the source again every day and appends songs that are new (matched by the service's song id, else title and artist) to the end of the playlist. "Match now" (`POST /api/playlist-import/{id}/sync`) does it right away. A failed read is recorded in `lastError` and tried again after two hours. Deleting the playlist deletes the import; "forget source" (`DELETE /api/playlist-import/{id}`) keeps the playlist.

## Search again

`POST /api/playlist-import/{id}/search` searches once more for every song that isn't there yet. Songs that were `not_found` are looked up again; answers of MusicBrainz (and YouTube titles that were not found) kept for more than an hour are asked anew. For people who may load albums (see above), the albums of `missing` songs are loaded once even with `fetchMissing` off, and wanted albums that are not on their way are searched again: given up ones too, with another release, as failed releases stay blocked. A download that waits for an admin's decision is left alone. `missing` and `queued` songs keep their album.

## Settings

| Variable | Default | Meaning |
|---|---|---|
| `FJOLKA_DEEZER_URL` | `https://api.deezer.com` | Deezer API, for mirrors and testing |
| `FJOLKA_SPOTIFY_URL` | `https://open.spotify.com` | Spotify web player (embed pages) |
| `FJOLKA_SPOTIFY_ACCOUNTS_URL` | `https://accounts.spotify.com` | Spotify sign-in and token endpoint |
| `FJOLKA_SPOTIFY_API_URL` | `https://api.spotify.com` | Spotify Web API |
| `FJOLKA_YTMUSIC_URL` | `https://music.youtube.com` | YouTube Music (InnerTube) |
| `FJOLKA_IMPORT_MAX_UPLOAD` | `200M` | Largest export (YouTube Takeout ZIP) a person may upload to the playlist import |

MusicBrainz lookups follow `FJOLKA_METADATA_ONLINE`; without them songs that are not in the library are `not_found`.

## Adding a service

A service that can list a person's own favorites and playlists additionally implements **`LibraryLister`** (`LibraryMode`, `Library`). The dialog's "Meine Playlists" picker is generic: it lists every registered service that has a `LibraryLister`, shows the favorites entry with the likes switches and imports the chosen lists by `provider` and `ref` (`CreateFromRef`). How the person lets Fjolka see their library depends on the mode: `account` (Spotify: connected account), `profile` (`ProfileLibrary`, Deezer: the link of a public profile, `ResolveProfile`) or `archive` (`ArchiveLibrary`, YouTube Music: an uploaded export, `ReadArchive`; a `TitleResolver` fills in titles of songs that are known by an id only). Apple Music or others plug in the same way. The refs of the listed sources are what `Fetch` / `FetchFor` read, and a source that is the person's favorites sets `Source.Favorites` and `SourceTrack.AddedAt`.


Write a `Provider` (see `internal/playlistimport/provider.go`: `ID`, `Name`, `Example`, `Parse` to recognise links without network access, `Fetch` to read the list) in its own file and add one `Register` line to `DefaultRegistry`. A service whose playlists can be searched additionally implements **`Searcher`** (`SearchPlaylists(ctx, userID, q, limit)`, returning refs that `Fetch` reads and links that `Parse` recognises); if that needs the person's account, **`AccountSearcher`** (`Connected`). A service with logins (Apple Music, Deezer) additionally implements `UserFetcher` (`FetchFor(ctx, userID, ref)`): the service calls it instead of `Fetch` whenever it knows the person, the sync too, and the provider falls back to `Fetch` where the account doesn't help. A reference that only an account can read (like Spotify's `me:liked`) returns `ErrNeedsAccount` from `Fetch`. Nothing else changes: matching, loading, ordering and sync work on the common `Source`.

## API

All routes need a signed-in person and only see their own imports. Errors are `{"error": "...", "code": "..."}` with the codes `unsupported_url` (400), `invalid_file` (400), `sync_unsupported` (400), `file_too_large` (413), `playlist_not_found` (404), `empty_playlist` (422), `rate_limited` (429), `provider_unreachable` (502) and `account_required` (409, the source needs the connected account), `profile_private` (403), `profile_not_found` (404), `search_unsupported` (404) and `offline` (503). The import has the extra fields `likeSongs`, `favorites`, `liked` (songs liked so far), `refreshable` (false for files and uploads), `ref`, and `counts.resolving`.

| Route | |
|---|---|
| `GET /api/playlist-import/providers` | `{"items": [{"id", "name", "example", "file", "library": "account"\|"profile"\|"archive"\|"", "search": "ready"\|"account"\|""}], "canFetch": bool, "online": bool}`; `canFetch` (here and in an import): albums can be loaded for you without asking (no request limits, downloads set up), whatever the import's `fetchMissing` says |
| `GET /api/playlists/search?q=&limit=` | own and public playlists whose name contains every word of `q`, own first, then by name: `{"items": [playlist as in GET /api/playlists], "total": n}`; `limit` 50 by default, at most 200 |
| `GET /api/playlist-import/search/{provider}?q=` | playlists at a service: `{"items": [{"provider", "providerName", "ref", "name", "owner", "imageUrl", "url", "trackCount", "playlistId"}]}`, at most 20; `trackCount` 0 and `owner` "" mean unknown, `playlistId` is your playlist of an earlier import (else 0), `url` is what `preview` and `POST /api/playlist-import` take. `search_unsupported` (404), `offline` (503), `account_required` (409), `rate_limited` (429), `provider_unreachable` (502); `q` over 200 characters: 400 |
| `GET /api/playlist-import/library/{provider}` | the person's library at a service: `{"provider", "mode", "connected", "account", "imageUrl", "sources": [{"ref", "kind": "favorites"\|"playlist"\|"library", "name", "imageUrl", "url", "trackCount", "importable", "updatable", "imported", "importId", "playlistId"}], "skipped", "skippedCount", "truncated", "uploadedAt"}`; not connected: `connected` false and no sources |
| `PUT /api/playlist-import/library/{provider}` `{"link"}` | remembers the public profile (Deezer) and answers like `GET`; `profile_private` (403), `profile_not_found` (404), `unsupported_url` (400) |
| `POST /api/playlist-import/library/{provider}/upload` `multipart/form-data` with `file` | reads an export (YouTube Music: Takeout ZIP or CSV) and answers like `GET`; `invalid_file` (400), `file_too_large` (413) |
| `DELETE /api/playlist-import/library/{provider}` | `204`, forgets the profile or the upload (imports stay) |
| `POST /api/playlist-import/preview` `{"url"}` | `{"provider", "providerName", "name", "description", "imageUrl", "url", "trackCount", "truncated"}`, nothing is saved |
| `POST /api/playlist-import` `{"url", "name"?, "sync"?, "fetchMissing"?, "likeSongs"?, "alsoPlaylist"?, "favorites"?}`, or `{"provider": "spotify", "ref": "<playlist id or me:liked>", ...}` (what `GET /api/spotify/playlists` lists), or `multipart/form-data` with `file` and the same fields | `201 {"import": {...}, "playlistId": 12}`; `playlistId` is 0 for a list that only likes (`likeSongs` true, `alsoPlaylist` false); `favorites` corrects whether the list counts as favorites; a list of an upload that exists already gets only the new songs and answers with the existing import |
| `GET /api/playlist-import` | `{"items": [import]}` |
| `GET /api/playlist-import/{id}?status=&limit=&offset=` | `{"import": {...}, "tracks": {"items": [track], "total": n}}` |
| `GET /api/playlist-import/gaps/{id}` | the songs of the source list that are not in the playlist (yet), for showing them greyed out at their place: `{"items": [gap], "total": n}` (at most 5000, source order; `removed` rows and songs already in place are left out). A gap: `{"position", "title", "artists", "album", "durationMs", "explicit", "status", "state", "progress", "releaseGroup", "afterSong", "beforeSong"}`. `status` is the raw state of the row; `state` is the display state: `matching` (lookup running, or found and waiting for its place), `missing` (album not asked for), `requested` (the person's request waits for an admin), `wanted` (album queued, not searched yet), `searching`, `downloading` (with `progress` 0 to 1), `importing`, `failed` (nothing found, or the download or import failed), `not_found`. `afterSong` / `beforeSong` are the song ids of the nearest earlier / later source rows that are in the playlist (null at the ends): the gap sits there, where the song will be put when it arrives. Only the owner; 404 otherwise |
| `GET /api/playlist-import/gaps/{id}/{position}/candidates?q=` | the manual search at a gap, for correcting what a song of the source list is. `q` empty searches the row's first artist and title. `{"query", "current", "library": [{"songId", "title", "artist", "album", "albumId", "durationMs", "hasCover", "coverRev"}], "musicbrainz": [recording]}`. `current` is the album the row is assigned to now (`{"mbid", "title", "artist", "type", "year", "status"}`) or null. `library` has up to 8 songs. `musicbrainz` has up to 10 recordings `{"mbid", "title", "artist", "lengthMs", "groups"}`; `groups` are the albums (release groups) the recording is on, once each, ordered official album before single before the rest, clean editions last, explicit first: `{"mbid", "title", "artist", "primaryType", "secondaryTypes", "year", "explicit", "clean", "status": "none"\|"library"\|"wanted"\|"requested", "albumId", "current"}`. MusicBrainz answers are cached for 7 days. Errors: `offline` (503, lookups are switched off), `musicbrainz_busy` (503), `lookup_failed` (502); 404 for somebody else's import or an unknown row |
| `PUT /api/playlist-import/gaps/{id}/{position}` `{"songId"}` or `{"recordingMbid", "releaseGroupMbid"}` | assigns the row, `204`. `songId`: a song of the library; the row is matched and the background job puts the song in place. Recording and album: the server asks MusicBrainz (or its cache) for the recording, checks that the album is one it is on and takes the album data from there, not from the client; then it decides like the automatic lookup: song with that recording in the library or on that album: matched; the album is in the library but the song is not: `not_found` (keeps the album); else `missing` (the album is loaded if the import has `fetchMissing` and the person may). An album that the row was queued for before is left alone. Rows that are in the playlist already can't be changed (`not_editable`, 409); `release_group_mismatch` (422), `recording_not_found` (404), `400` for bad ids; the errors of `candidates` apply too |
| `PATCH /api/playlist-import/{id}` `{"sync"?, "fetchMissing"?}` | the import |
| `POST /api/playlist-import/{id}/sync` | `202`, the import (`working` is true until done) |
| `POST /api/playlist-import/{id}/search` | `202`, the import: searches again for all songs that are not there yet |
| `DELETE /api/playlist-import/{id}` | `204`, forgets the source, keeps the playlist |
| `GET /api/playlists/{id}/import` | the import of a playlist, 404 if it was not imported; `GET /api/playlists/{id}` also has it as `import` |

The playlist exists when `POST` answers; looking up the other songs takes about a second each and happens in the background, so poll `GET /api/playlist-import/{id}` while `working` is true.

### Spotify accounts

Per person; all need a session. Errors carry a `code`: `spotify_no_app` (409), `spotify_not_connected` (409), `spotify_denied`, `spotify_bad_state`, `spotify_bad_address`, `spotify_code_rejected`, `invalid_client_id`, `invalid_redirect` (400), `rate_limited` (429), `provider_unreachable` (502).

| Route | |
|---|---|
| `GET /api/spotify/connection` | `{"configured", "clientId", "connected", "displayName", "redirectUri", "defaultRedirectUri", "customRedirect"}`; never tokens |
| `PUT /api/spotify/app` `{"clientId", "redirectUri"?}` | saves the person's Client ID (empty removes it); answers like `GET /api/spotify/connection` |
| `POST /api/spotify/connect` | `{"authorizeUrl", "redirectUri"}`; state and PKCE verifier are kept on the server for 15 minutes, bound to the person, usable once |
| `POST /api/spotify/callback` `{"url"}` or `{"code", "state"}` | finishes the connection; `url` is the whole pasted address; answers like `GET /api/spotify/connection` |
| `GET /api/spotify/callback?code=&state=` | for an https redirect address pointing at Fjolka: finishes with the session cookie, then `303` to `/settings/spotify?spotify=connected` or `?spotify=error&reason=login\|state\|code\|denied\|failed` |
| `DELETE /api/spotify/connection` | `204`, forgets the tokens |
| `GET /api/spotify/playlists` | `{"liked": {"ref": "me:liked", "trackCount", "imported", "playlistId"}, "items": [{"id", "ref", "name", "imageUrl", "trackCount", "owned", "url", "imported", "playlistId"}]}`; `owned` is own or collaborative, only those import in full |
