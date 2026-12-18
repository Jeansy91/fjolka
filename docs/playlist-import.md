# Playlist import

Take over a playlist from Spotify, Deezer or YouTube Music (or a CSV export) as a Fjolka playlist. The songs the library has are in the playlist at once; for the songs it lacks, Fjolka finds the album on MusicBrainz and, for people without request limits, loads it automatically. When the album has been imported, the missing songs appear in the playlist at their original position.

## What you can paste

| Service | Links | Notes |
|---|---|---|
| Spotify | `open.spotify.com/playlist/{id}` (also `?si=` and `intl-xx/` forms), `spotify:playlist:{id}`; Liked Songs: `spotify:liked`, `open.spotify.com/collection/tracks` | Without a connected account: read from the public embed page, **public playlists only**. The embed page may cut long playlists after about 100 songs; the import then says it is truncated. No ISRC, no album names. **With your own Spotify account connected** (see below): your own playlists in full, private ones too, with ISRC, album and explicit flag, and your Liked Songs. |
| Deezer | `deezer.com/{lang}/playlist/{id}`, `link.deezer.com/...`, `deezer.page.link/...` | Public Deezer API, no key. Only public playlists. |
| YouTube Music, YouTube | `music.youtube.com/playlist?list=...`, `youtube.com/playlist?list=...`, watch and `youtu.be` links with `list=` | Uses YouTube's **unofficial InnerTube endpoint** (the one the web player uses, as the library ytmusicapi does). It can change without notice. Public and unlisted playlists. |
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

If your Fjolka runs behind an https address, you can instead register `https://music.example.com/api/spotify/callback` as a second Redirect URI of your app and save it as the redirect address (`PUT /api/spotify/app`, `redirectUri`): the browser then lands on Fjolka, which finishes the connection by itself (you must be signed in to Fjolka in that browser) and returns you to Settings. Nothing needs to be pasted.

Then **Import, "Meine Spotify-Playlists"** lists your playlists and Liked Songs (already imported ones are marked and can't be ticked twice). Tick as many as you like and import them at once; **sync is on by default** for your own lists, so new songs follow every day. The background sync uses the stored token (refreshed automatically; Spotify may rotate the refresh token, the new one is kept). **Disconnect** forgets the tokens in Fjolka; Spotify has no revoke call, you can remove the app's access in your Spotify account page.

Good to know:

- **Other people's and Spotify's own playlists** (the "Today's Top Hits" kind) are not given out by the API, even to a connected account. Fjolka then falls back to the public embed page (public lists, may be cut after about 100 songs). **A trick for complete copies:** in Spotify select all songs of the foreign playlist, "Zu Playlist hinzufügen", new playlist. That playlist is yours and imports in full.
- Tokens are stored encrypted with the server key (`FJOLKA_SECRET_KEY`, same as app passwords), never logged, and never leave the server. The scopes are `playlist-read-private`, `playlist-read-collaborative` and `user-library-read`: Fjolka can read, never change.
- If Spotify answers "too many requests", Fjolka waits for the time Spotify names (`Retry-After`) and tries again.
- Liked Songs are read newest first, up to 10,000 songs.

## How songs are matched

1. **By name in the library.** Title and artist are compared after removing additions like `(feat. X)`, `- Remastered 2011`, `(Explicit)` or `[Official Video]`; a length within 5 seconds is preferred, up to 12 seconds is accepted. If there are several editions, the **explicit one wins over the clean one**.
2. **On MusicBrainz** (in the background, one request per second, answers cached): by ISRC when the source has one, else by artist and title. A recording that is in the library under its MusicBrainz ID counts as matched. Otherwise the album is the release group of the recording: official albums before singles before compilations, clean editions last.
3. Nothing found: the song is `not_found`.

Rows have one of these states: `pending` (not looked up yet), `matched`, `missing` (the album is known, nobody asked for it), `queued` (the album is wanted), `not_found`, `removed` (you took the song out of the playlist).

## Loading missing albums

Only for people **without request limits** (admins, or members whose approval is off and whose weekly limit is unlimited) and with downloads set up, the same rule as the weekly discovery fetch, and only while the import's `fetchMissing` switch is on (default). The albums become wanted albums with the source `playlist`: no request is created, nothing counts against a quota. Albums that are in the library or wanted already are skipped. At most **50 albums per import** are outstanding at a time; as they arrive, the next ones follow, in the order of the list.

Everybody else sees the song as `missing` with its album (`releaseGroup`) and can wish for it like any other album. Songs of an album that somebody wished for count as `queued`.

When an album is imported, the job puts its songs in the playlist after the nearest preceding song of the source list that is in the playlist (before the next one if there is none before, at the end if there is none at all). Every song is inserted once; a song you removed by hand does not come back.

## Keeping in sync

`sync` reads the source again every day and appends songs that are new (matched by the service's song id, else title and artist) to the end of the playlist. "Match now" (`POST /api/playlist-import/{id}/sync`) does it right away. A failed read is recorded in `lastError` and tried again after two hours. Deleting the playlist deletes the import; "forget source" (`DELETE /api/playlist-import/{id}`) keeps the playlist.

## Settings

| Variable | Default | Meaning |
|---|---|---|
| `FJOLKA_DEEZER_URL` | `https://api.deezer.com` | Deezer API, for mirrors and testing |
| `FJOLKA_SPOTIFY_URL` | `https://open.spotify.com` | Spotify web player (embed pages) |
| `FJOLKA_SPOTIFY_ACCOUNTS_URL` | `https://accounts.spotify.com` | Spotify sign-in and token endpoint |
| `FJOLKA_SPOTIFY_API_URL` | `https://api.spotify.com` | Spotify Web API |
| `FJOLKA_YTMUSIC_URL` | `https://music.youtube.com` | YouTube Music (InnerTube) |

MusicBrainz lookups follow `FJOLKA_METADATA_ONLINE`; without them songs that are not in the library are `not_found`.

## Adding a service

Write a `Provider` (see `internal/playlistimport/provider.go`: `ID`, `Name`, `Example`, `Parse` to recognise links without network access, `Fetch` to read the list) in its own file and add one `Register` line to `DefaultRegistry`. A service with logins (Apple Music, Deezer) additionally implements `UserFetcher` (`FetchFor(ctx, userID, ref)`): the service calls it instead of `Fetch` whenever it knows the person, the sync too, and the provider falls back to `Fetch` where the account doesn't help. A reference that only an account can read (like Spotify's `me:liked`) returns `ErrNeedsAccount` from `Fetch`. Nothing else changes: matching, loading, ordering and sync work on the common `Source`.

## API

All routes need a signed-in person and only see their own imports. Errors are `{"error": "...", "code": "..."}` with the codes `unsupported_url` (400), `invalid_file` (400), `sync_unsupported` (400), `file_too_large` (413), `playlist_not_found` (404), `empty_playlist` (422), `rate_limited` (429), `provider_unreachable` (502) and `account_required` (409, the source needs the connected account).

| Route | |
|---|---|
| `GET /api/playlist-import/providers` | `{"items": [{"id", "name", "example", "file"}], "canFetch": bool, "online": bool}` |
| `POST /api/playlist-import/preview` `{"url"}` | `{"provider", "providerName", "name", "description", "imageUrl", "url", "trackCount", "truncated"}`, nothing is saved |
| `POST /api/playlist-import` `{"url", "name"?, "sync"?, "fetchMissing"?}`, or `{"provider": "spotify", "ref": "<playlist id or me:liked>", ...}` (what `GET /api/spotify/playlists` lists), or `multipart/form-data` with `file` and the same fields | `201 {"import": {...}, "playlistId": 12}` |
| `GET /api/playlist-import` | `{"items": [import]}` |
| `GET /api/playlist-import/{id}?status=&limit=&offset=` | `{"import": {...}, "tracks": {"items": [track], "total": n}}` |
| `PATCH /api/playlist-import/{id}` `{"sync"?, "fetchMissing"?}` | the import |
| `POST /api/playlist-import/{id}/sync` | `202`, the import (`working` is true until done) |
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
