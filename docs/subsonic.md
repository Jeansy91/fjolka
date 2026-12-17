# Subsonic API

Fjolka speaks the [Subsonic REST API](http://www.subsonic.org/pages/api.jsp) (version 1.16.1) with
[OpenSubsonic](https://opensubsonic.netlify.app/) extensions, so existing apps such as Symfonium, DSub,
Substreamer or Feishin can browse the library, play music and show covers.

The API is served at `/rest/{method}` and `/rest/{method}.view`, with GET or form-encoded POST (OpenSubsonic
`formPost`). Answers are XML by default, JSON with `f=json` and JSONP with `f=jsonp&callback=...`. API errors
keep HTTP status 200 as the specification expects; a song or cover that doesn't exist answers 404. Cross-origin
requests are allowed (CORS), because every request carries its own credentials and no cookies are used.

## Connecting an app

1. In the web app open **Settings → Apps** and create an app password, one per app or device.
   The secret is shown once; copy it right away.
2. In the app enter the server address (the one you use in the browser), your username and the app password
   as the password. Apps that support API keys (OpenSubsonic `apiKeyAuthentication`) take the app password as
   the key and need no username.

Revoking an app password in Settings signs that app out immediately. Deleting a user removes their app
passwords. Everybody manages only their own; admins can't see the app passwords of others.

## Why app passwords

The Subsonic token login (`t=md5(password+salt)&s=salt`) can only be checked if the server knows the password
in plain text. Fjolka stores account passwords only as Argon2id hashes and never accepts them on the Subsonic
API. An app password is a random secret (20 characters, about 100 bits) that exists for one purpose: if one
leaks, you revoke it, and neither your account nor your other apps are affected.

Accepted logins (the secret is an app password of the user):

| Parameters | Notes |
| --- | --- |
| `u` + `p` | plain, or `p=enc:<hex>` |
| `u` + `t` + `s` | `t = md5(secret + s)` |
| `apiKey` | the secret itself; no `u`. Combining `apiKey` with `u`, `p`, `t` or `s` is error 43. |

Failed attempts are rate limited per client address and per username (10 in 15 minutes, as for the web login).
Successful logins are cached for a minute, because every stream and cover request authenticates; revoking an
app password, changing a role or password and deleting a user drop the cache at once. `last_used_at` is written
at most every five minutes.

### Where the secrets are stored

Per app password the database holds a SHA-256 hash (to find it by API key and to check plain logins) and the
secret encrypted with AES-256-GCM (to check tokens). The key comes from `FJOLKA_SECRET_KEY`, 32 random bytes,
base64 encoded:

```sh
openssl rand -base64 32
```

Set it in `.env` (`FJOLKA_SECRET_KEY=...`). Keep it with your backups, separate from the database dump:
without it, a restored database can still check plain passwords and API keys but not tokens.

If `FJOLKA_SECRET_KEY` is not set, Fjolka generates a key on first start and stores it in the database (the
`settings` table) and logs a warning once. That works, but anyone who has the database has the key too, so
setting the variable is recommended. When you set it later, existing app passwords are re-encrypted on the next
start and the key in the database is removed. If you change or remove the variable afterwards, app passwords
sealed with the old key can no longer be used for token logins (plain password and API key keep working); create
new ones or put the old key back.

## Supported endpoints

| Endpoint | Status |
| --- | --- |
| `ping`, `getLicense`, `getOpenSubsonicExtensions` | supported (`getOpenSubsonicExtensions` needs no login) |
| `getMusicFolders` | supported (one folder, id 1) |
| `getUser`, `getUsers` | supported (`getUsers` and other users in `getUser`: admins only) |
| `getArtists`, `getIndexes`, `getArtist`, `getAlbum`, `getSong`, `getMusicDirectory` | supported |
| `getAlbumList`, `getAlbumList2` | supported, see below |
| `getRandomSongs`, `getSongsByGenre`, `getGenres` | supported |
| `getArtistInfo`, `getArtistInfo2`, `getAlbumInfo`, `getAlbumInfo2` | supported |
| `stream`, `download`, `getCoverArt`, `getAvatar` | supported (`getAvatar` always answers 404) |
| `search2`, `search3` | later (milestone 5, part 3) |
| `scrobble`, `getNowPlaying` | later (milestone 5, part 2) |
| `star`, `unstar`, `getStarred`, `getStarred2` | later (milestone 5, part 2) |
| playlists (`getPlaylists`, `getPlaylist`, `createPlaylist`, ...) | later (milestone 5, part 3) |
| `getLyrics`, `getLyricsBySongId` | later (milestone 5, part 3) |
| `getSimilarSongs`, `getSimilarSongs2`, `getTopSongs` | later (milestone 5, part 3) |
| podcasts, internet radio, bookmarks, shares, chat, jukebox, video, `getScanStatus`, `startScan` | not planned for now |

Unknown methods answer error 0 ("Unknown method").

OpenSubsonic extensions: `formPost`, `apiKeyAuthentication`, `transcodeOffset`.

### Details

- **IDs** are prefixed strings: `ar-12` (artist), `al-34` (album), `tr-56` (song). `getCoverArt` accepts all
  three (a song's cover is its album's). Cover ids carry the cover revision (`al-34_2`), so apps that cache by
  id fetch a new cover after it was replaced.
- **Artists** are album artists, sorted by Fjolka's sort key (a leading "The", "Die", "Der" or "Das" is
  ignored, reported in `ignoredArticles`) and grouped by first letter, `#` for digits and symbols.
  `getIndexes` serves the same data in folder form and honours `ifModifiedSince`.
- **`getAlbumList(2)`** types: `random`, `newest`, `alphabeticalByName`, `alphabeticalByArtist`, `byYear`
  (`fromYear`, `toYear`; descending if `fromYear > toYear`), `byGenre`, `recent`, `frequent`, `starred`;
  `highest` (best rated) has no ratings to go by and behaves like `frequent`. `size` is at most 500, `offset`
  works for all but `random`. `recent` and `frequent` use your own play history (the last 5,000 and 20,000
  plays; skipped plays don't count for `frequent`). Fjolka only has likes on songs, so an album counts as
  **starred when you like at least one of its songs** (`starred` is the time of the latest like), and
  `type=starred` lists those albums, most recently liked first.
- **`getRandomSongs`** (`size`, `genre`, `fromYear`, `toYear`) picks random ids from the id range instead of
  sorting the whole song table, so it stays fast with 70,000+ songs.
- **Songs** carry the usual attributes plus OpenSubsonic ones: `played`, `bpm` (0), `sortName`, `mediaType`,
  `musicBrainzId`, `genres`, `artists`, `albumArtists`, `displayArtist`, `displayAlbumArtist`, `samplingRate`,
  `channelCount` and `bitDepth` where known. `path` is made up (`Artist/Album/file.ext`), not the real path.
  There are no `comment`, `isrc` or ReplayGain values, because Fjolka doesn't store them yet.
- **`stream`**: `format=raw` always sends the original. `format` (`mp3`, `opus` or `ogg`, `aac` or `m4a`) and
  `maxBitRate` (kbit/s, rounded down to 64, 96, 128, 160, 192, 256 or 320) convert with ffmpeg unless the file
  already has that format at or below `maxBitRate`. Without `format` the original is sent, unless `maxBitRate`
  is lower than its bitrate; then it becomes MP3. `maxBitRate=0` means no limit. `timeOffset` (seconds) starts
  a converted stream later (it implies a conversion). `estimateContentLength` is accepted and ignored.
  The original supports HTTP Range. A stream request alone does not count as a play.
- **`download`** always sends the original file.
- **`getCoverArt`** serves the same cover as the web app (a clean or retouched cover if there is one). `size`
  snaps to the nearest pre-scaled size (64, 128, 256, 512; larger asks for 512; no size sends the original).
  Thumbnails are WebP. Responses carry an `ETag` and `Cache-Control`.
- **`getArtistInfo(2)`** returns the biography (English first, German first if the client sends
  `Accept-Language: de`), the MusicBrainz id, the photo URL and similar artists that are in your library.
  Similar artists that are not in the library are left out.

## Tested clients

- py-sonic (libsonic) 1.0.3: token and legacy (`enc:`) login, browsing, streaming (original and converted),
  covers (automated end-to-end run against a generated library).
- Further clients are added here as they are tried.

## For developers

`internal/subsonic` registers every method by name (`Server.register`), so an endpoint is a function
`func(c *call) error` that fills `c.resp` (or writes a file) and a line in a `register...` function. The
response structs in `response.go` carry both XML and JSON tags and follow the official schema. The tests
validate the XML of every endpoint with `xmllint` against `internal/subsonic/testdata/subsonic-rest-api.xsd`
(the 1.15.0 schema as shipped with Airsonic, GPL-3.0; attributes that OpenSubsonic adds are removed before
validating).
