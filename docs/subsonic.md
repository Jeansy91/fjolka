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
passwords. Changing an account's password (your own, or an admin setting a new one) revokes all of that
person's app passwords too, so a leaked app password doesn't survive the password change; create new ones
afterwards. Everybody manages only their own; admins can't see the app passwords of others.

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

Failed attempts are rate limited per client address and username (10 in 15 minutes), per address overall (30)
and per username across all addresses (50), as for the web login, but with counters of their own: a busy
Subsonic client can't lock the web login of the same address and the other way round. Successful logins give
their count back, so a client that sends a fresh salt with every request doesn't use up its budget. The
per-username limit holds even when somebody spoofs their address; the price is that someone who keeps failing
for a name can lock that user out of the Subsonic API (and the web login) for up to 15 minutes after the last failure.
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
start. The key in the database is removed afterwards, but only once no app password and no stored download
client or Prowlarr secret is sealed with it any more. If you change or remove the variable afterwards, app passwords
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
| `stream`, `download`, `getCoverArt`, `getAvatar` | supported (`getAvatar` serves the profile picture of `username`, to anyone signed in; error 70 with HTTP 404 without one) |
| `search3`, `search2`, `search` | supported, see below (`search` is the deprecated one and finds songs only) |
| `star`, `unstar`, `getStarred`, `getStarred2`, `setRating` | supported |
| `scrobble`, `getNowPlaying` | supported |
| `getPlaylists`, `getPlaylist`, `createPlaylist`, `updatePlaylist`, `deletePlaylist` | supported; your daily and discovery mixes show up as read-only playlists |
| `savePlayQueue`, `getPlayQueue`, `savePlayQueueByIndex`, `getPlayQueueByIndex` | supported |
| `getLyrics`, `getLyricsBySongId` | supported |
| `getBookmarks`, `createBookmark`, `deleteBookmark` | supported |
| `getSimilarSongs`, `getSimilarSongs2`, `getTopSongs` | supported, see "Discovery in apps" |
| `getInternetRadioStations`, `getPodcasts`, `getNewestPodcasts`, `getShares`, `getChatMessages` | answer with an empty list |

Not supported: podcasts (managing and downloading), internet radio (managing), shares, chat, jukebox, video,
`getScanStatus`, `startScan` and user management through the API (`createUser`, `updateUser`, `deleteUser`,
`changePassword`). Unknown and unsupported methods answer error 0 ("Unknown method"); the server logs them at
debug level with the app's name, which helps to see what an app is missing.

OpenSubsonic extensions: `formPost`, `apiKeyAuthentication`, `transcodeOffset`, `songLyrics`, `indexBasedQueue`.

### Details

- **IDs** are prefixed strings: `ar-12` (artist), `al-34` (album), `tr-56` (song). `getCoverArt` accepts all
  three (a song's cover is its album's). Cover ids carry the cover revision (`al-34_2`), so apps that cache by
  id fetch a new cover after it was replaced.
- **Artists** are album artists, sorted by Fjolka's sort key (a leading "The", "Die", "Der" or "Das" is
  ignored, reported in `ignoredArticles`) and grouped by first letter, `#` for digits and symbols.
  `getIndexes` serves the same data in folder form and honours `ifModifiedSince`.
- **`getAlbumList(2)`** types: `random`, `newest`, `alphabeticalByName`, `alphabeticalByArtist`, `byYear`
  (`fromYear`, `toYear`; descending if `fromYear > toYear`), `byGenre`, `recent`, `frequent`, `starred`;
  `size` is at most 500, `offset`
  works for all but `random`. `recent` and `frequent` use your own play history (the last 5,000 and 20,000
  plays; skipped plays don't count for `frequent`). `starred` lists the albums you starred, most recently
  starred first; `highest` lists the albums you rated, best first (see "Stars and ratings").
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
  `Accept-Language: de`), the MusicBrainz id, the photo URL and similar artists (`count`, default 20, at most
  100) from the similarity graph (ListenBrainz, Last.fm and what people on the server listen to). Artists in your
  library come first. With `includeNotPresent=true` the others follow, with a name and no id.
- **JSON** answers never contain `null`: an empty list is left out (or `[]` where the OpenSubsonic specification
  requires the key, such as `structuredLyrics`), so apps that read lists directly don't trip over it.

### Discovery in apps

Fjolka's radio is the engine behind the "radio" or "instant mix" button of most apps:

| App button | Request | What Fjolka does |
| --- | --- | --- |
| Symfonium "Instant mix" (song, album, artist), Feishin "Play similar" | `getSimilarSongs2` / `getSimilarSongs` | the discovery radio for that seed |
| DSub "Radio" / "Play similar" | `getSimilarSongs` | the same |
| Artist page "Top songs" | `getTopSongs` | the artist's most played songs |
| Artist page "Similar artists" | `getArtistInfo2` | similar artists from the similarity graph |
| Playlists tab | `getPlaylists` | your daily mixes and the discovery mix, read-only |

- **`getSimilarSongs(2)`** takes `id` of a song (`tr-`), album (`al-`) or artist (`ar-`) and `count` (default 50, at
  most 500). It runs the same radio as the web app, for you: your discovery range from the profile, your plays and
  likes, and the similarity graph (the radio works without it through genre and decade). A song radio starts with
  the song itself, as in the web app. An album starts the radio of its artist, a compilation the radio of its
  first song. The engine makes 50 songs per round; a longer list takes several rounds, which don't repeat songs.
  Songs carry your stars and ratings like everywhere else. Apps ask once and play the list, so the radio can't
  adapt to skips on the way as it does in the web app, but songs you skipped recently still rank lower.
- **`getTopSongs`** takes the artist's `name` as `artist` and `count` (default 50, at most 500). Songs are ordered
  by your own plays, then everybody's plays on the server, then ListenBrainz listens (if the similarity job
  stored them), then album order. Nothing is fetched online during a request. An unknown artist gives an empty list.
- **Mixes** are made when an app asks for the playlists and you have none from today, exactly as the web app
  makes them (see Playlists).

### Search

- **`search3`** (tag based) and **`search2`** (folder style) find the same things: `artistCount`, `albumCount` and
  `songCount` (default 20, at most 500) with `artistOffset`, `albumOffset` and `songOffset`. Case and accents are
  ignored and every word of the query has to match, like in the web search: an artist or album by its name, an
  album also by its artist, a song by title, artist or album. Exact matches come first, then prefix matches, then
  shorter names. Artists are album artists, as everywhere in the API.
- **An empty query** (`""`, two quote characters or `*` count as empty) matches everything, in id order, so apps
  such as Symfonium or DSub can read the whole library page by page with `songOffset`. Every page is cheap, also
  deep into a library of 70,000 songs.
- **`search`** (deprecated, API 1.0) takes `any`, `title`, `artist` or `album` as words, finds songs only and honours
  `count` and `offset`. `totalHits` is only exact on the last page; counting the rest would cost a full count.

### Stars and ratings

- **`star` / `unstar`** take `id` (song, album or artist), `albumId` and `artistId`, each possibly several times,
  up to 1,000 ids per request. A star on a song is a like in the web app (the heart), shared both ways, and it removes a dislike the
  song had. The Subsonic API has no dislike: it is set in Fjolka's own apps. Albums
  and artists have their own stars, which the web app doesn't show yet. An unknown id fails `star` (error 70)
  without changing anything; starring again keeps the first date.
- **`getStarred`, `getStarred2`** list starred artists, albums and songs, newest first. They have no paging, so
  they are capped at 2,000 artists, 2,000 albums and 5,000 songs. Artists without albums of their own (only
  appearing on compilations) are not listed, as nowhere else in the API.
- **`setRating`** stores 1 to 5 for a song, album or artist; 0 removes it. `userRating` is your own rating and
  shows wherever songs, albums and artists do. There is no `averageRating`.
- `starred` and `userRating` are always yours; other people's stars and ratings are never visible.

### Scrobbling

- **`scrobble`** with `submission=true` (the default) records a play, exactly like the web app does: it shows up
  in the history, in "recently played" and in the song's `playCount`, and it feeds discovery and mixes. `time`
  (milliseconds since 1970, one per `id`) is when the song started, without it that is now; times in the future
  or more than a year back count as now. The play counts as played in full. The same person and song within five
  seconds is the same play, so apps that resend after a bad connection don't count twice.
- With `submission=false` the song is "now playing": Fjolka keeps it in memory (nothing is written to the
  database) until the song's length plus two minutes have passed, or until its play is reported.
  **`getNowPlaying`** lists what everybody on the server is listening to, `playerName` is the app's `c`.

### Playlists

- IDs are `pl-12`. A playlist belongs to one person, who alone can change or delete it. Everybody else,
  admins included, gets error 50 for a public playlist and error 70 (not found) for a private one. The songs
  can be in a playlist more than once, up to 10,000 songs and 1,000 playlists per person. `getPlaylists` lists
  your playlists and the public ones of others (`readonly: true`, as the OpenSubsonic field says, for the ones
  you can't change); admins can ask for another person's with `username`, and see all of that person's
  playlists.
- `createPlaylist` makes a playlist (`name`, `songId`...) or, with `playlistId`, replaces the songs of one of
  yours (and renames it if `name` is given). `updatePlaylist` takes `name`, `comment`, `public`, `songIdToAdd`
  and `songIndexToRemove` (0-based, counting the songs as `getPlaylist` lists them; removals happen before adds).
  A playlist's `coverArt` is the cover of the first song that has one. Songs that leave the library disappear
  from playlists. `getPlaylist` returns only the saved songs, never the suggestions the web app can mix in
  while a playlist plays, so editing by index stays correct.
- **Disliked songs** (and the same song on another release) are left out of `getSimilarSongs(2)` and of the mixes,
  unless a radio is started from that very song. Albums, playlists and search still show them.
- **Mixes are playlists too.** Your daily mixes ("Mix 1" ...) and the discovery mix appear in `getPlaylists` with
  ids `mx-34`, `readonly: true`, you as owner, and the artists (or the hint of the discovery mix) as comment.
  The names are English, or German if the app sends `Accept-Language: de`. Mixes are made anew every day, so
  their ids change; `getPlaylist` returns their songs. Changing or deleting a mix is error 50. Other people's
  mixes are never visible.

### Play queue, bookmarks and lyrics

- **`savePlayQueue`** stores one queue per person (up to 2,000 songs): `id` (repeated), `current` (a song id) and
  `position` (milliseconds); `c` of the request is kept as `changedBy`, so another app can tell who saved it.
  `savePlayQueueByIndex` (`indexBasedQueue`) names the current song by its place in the queue (`currentIndex`),
  which also works when a song is in the queue twice. Without ids the queue is removed. `getPlayQueue` and
  `getPlayQueueByIndex` return it, or nothing if none was saved; songs that are gone are left out.
- **Bookmarks** (`createBookmark`, `getBookmarks`, `deleteBookmark`): one per song and person, up to 1,000 are listed.
- **`getLyricsBySongId`** (`songLyrics`) returns synced lyrics (`line` with `start` in milliseconds) or plain
  lyrics, with `lang="xxx"` (unknown) because Fjolka doesn't know the language. **`getLyrics`** finds a song by
  `artist` and `title` (case ignored, both exactly) and answers with text. Both look where the web app looks: an
  `.lrc` file next to the song, the tags, and LRCLIB if the server allows online lyrics, which is then remembered.

## Tested clients

- py-sonic (libsonic) 1.0.3: token and legacy (`enc:`) login, browsing, streaming (original and converted),
  covers, search, stars, playlists, similar songs, top songs and similar artists (automated end-to-end run
  against a generated library).
- Further clients are added here as they are tried.

## For developers

`internal/subsonic` registers every method by name (`Server.register`), so an endpoint is a function
`func(c *call) error` that fills `c.resp` (or writes a file) and a line in a `register...` function. The
response structs in `response.go` carry both XML and JSON tags and follow the official schema. The tests
validate the XML of every endpoint with `xmllint` against `internal/subsonic/testdata/subsonic-rest-api.xsd`
(the 1.15.0 schema as shipped with Airsonic, GPL-3.0; attributes that OpenSubsonic adds are removed before
validating; the schema is older than OpenSubsonic, so `lyricsList` and `playQueueByIndex` are checked by other tests).
