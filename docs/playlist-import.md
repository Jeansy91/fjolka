# Playlist import

Take over a playlist from Spotify, Deezer or YouTube Music (or a CSV export) as a Fjolka playlist. The songs the library has are in the playlist at once; for the songs it lacks, Fjolka finds the album on MusicBrainz and, for people without request limits, loads it automatically. When the album has been imported, the missing songs appear in the playlist at their original position.

## What you can paste

| Service | Links | Notes |
|---|---|---|
| Spotify | `open.spotify.com/playlist/{id}` (also `?si=` and `intl-xx/` forms), `spotify:playlist:{id}` | Read from the public embed page, **public playlists only** (a private one must be made public for the import). The embed page may cut long playlists after about 100 songs; the import then says it is truncated. No ISRC, no album names. |
| Deezer | `deezer.com/{lang}/playlist/{id}`, `link.deezer.com/...`, `deezer.page.link/...` | Public Deezer API, no key. Only public playlists. |
| YouTube Music, YouTube | `music.youtube.com/playlist?list=...`, `youtube.com/playlist?list=...`, watch and `youtu.be` links with `list=` | Uses YouTube's **unofficial InnerTube endpoint** (the one the web player uses, as the library ytmusicapi does). It can change without notice. Public and unlisted playlists. |
| CSV file | upload, up to 2 MB and 10,000 rows | Exportify (Spotify), TuneMyMusic, or any file with title and artist columns (`Title`, `Artist`, `Album`, `ISRC`, `Duration`; German `Titel`, `Künstler` work too). A Google Takeout file has only video ids and is refused. A file can't be read again, so it has no sync. |

Fjolka only ever contacts the hosts of these services, never the address you pasted (short links are followed to Deezer hosts only).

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
| `FJOLKA_YTMUSIC_URL` | `https://music.youtube.com` | YouTube Music (InnerTube) |

MusicBrainz lookups follow `FJOLKA_METADATA_ONLINE`; without them songs that are not in the library are `not_found`.

## Adding a service

Write a `Provider` (see `internal/playlistimport/provider.go`: `ID`, `Name`, `Example`, `Parse` to recognise links without network access, `Fetch` to read the list) in its own file and add one `Register` line to `DefaultRegistry`. Nothing else changes: matching, loading, ordering and sync work on the common `Source`.

## API

All routes need a signed-in person and only see their own imports. Errors are `{"error": "...", "code": "..."}` with the codes `unsupported_url` (400), `invalid_file` (400), `sync_unsupported` (400), `file_too_large` (413), `playlist_not_found` (404), `empty_playlist` (422), `rate_limited` (429) and `provider_unreachable` (502).

| Route | |
|---|---|
| `GET /api/playlist-import/providers` | `{"items": [{"id", "name", "example", "file"}], "canFetch": bool, "online": bool}` |
| `POST /api/playlist-import/preview` `{"url"}` | `{"provider", "providerName", "name", "description", "imageUrl", "url", "trackCount", "truncated"}`, nothing is saved |
| `POST /api/playlist-import` `{"url", "name"?, "sync"?, "fetchMissing"?}` or `multipart/form-data` with `file` and the same fields | `201 {"import": {...}, "playlistId": 12}` |
| `GET /api/playlist-import` | `{"items": [import]}` |
| `GET /api/playlist-import/{id}?status=&limit=&offset=` | `{"import": {...}, "tracks": {"items": [track], "total": n}}` |
| `PATCH /api/playlist-import/{id}` `{"sync"?, "fetchMissing"?}` | the import |
| `POST /api/playlist-import/{id}/sync` | `202`, the import (`working` is true until done) |
| `DELETE /api/playlist-import/{id}` | `204`, forgets the source, keeps the playlist |
| `GET /api/playlists/{id}/import` | the import of a playlist, 404 if it was not imported; `GET /api/playlists/{id}` also has it as `import` |

The playlist exists when `POST` answers; looking up the other songs takes about a second each and happens in the background, so poll `GET /api/playlist-import/{id}` while `working` is true.
