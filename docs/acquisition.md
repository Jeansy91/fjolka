# Acquisition: wishes

Milestone 6 replaces Lidarr. It ships in steps. This page describes the first four:
**wishes** (people ask for music that isn't in the library, admins approve),
**downloads** (approved albums are searched through Prowlarr and sent to qBittorrent or
SABnzbd), the **import** (finished downloads are matched, tagged and filed into the library) and
**new releases, upgrades and discovery** (the release job, quality upgrades, the release radar and the weekly list).

**Without Prowlarr and a download client** (both enabled, set up under Administration, Downloads)
the web app hides what is only there to get music that isn't in the library: the Requests tab (its
address says that nothing is set up), the release radar, the weekly list and the "not in your library"
tile on Discover, search hits from outside the library, "Missing from your library" on artist pages,
the wish buttons of imported playlists, the switch for loading new music, and under Administration the
Requests section and the per-person wish rules. "Leftovers" is also hidden when there is no downloads
folder. Nothing is deleted: wishes and monitored artists are back once it is set up.

## The flow

1. **Search.** The Requests tab (`/requests`) searches MusicBrainz (or Deezer) for artists and albums
   (release groups). Results show what is already in the library, wanted, or requested.
2. **Discography.** An artist page (`/requests/artist/<mbid>`) lists their release groups as
   albums, EPs, singles and "others" (anything with a secondary type: live, compilation,
   soundtrack, remix ...). Library artist pages have a lazily loaded "Missing from your
   library" section (`GET /api/artists/{id}/missing`) with albums and EPs.
3. **Request.** A person requests an album, or asks to monitor an artist. Admins, and everybody
   whose effective approval rule is "no approval", are approved immediately.
4. **Approval.** Admins approve or reject (with an optional note) in the "Approvals" section.
5. **Result.** An approved album request creates a row in `wanted_albums`. An approved artist
   request adds the artist to `monitored_artists`. By default it does **not** make the artist's
   albums wanted: monitoring is about future releases, and people pick albums themselves. Whoever asks can
   choose to have the [older albums](#older-albums-of-monitored-artists) loaded too.

## Rules (Administration, Requests)

The two settings are the **defaults for everyone**. Each member can have their own override
(Administration, People: "Wishes need approval" Default/Yes/No and "Weekly limit"
Default/Unlimited/number). Effective rule = the person's override, else the default. Admins
are always approved and have no quota, whatever is stored.

| Setting | Values |
|---------|--------|
| `requests.approval` | `always` (default): requests of members wait for an admin. `never`: approved at once |
| `requests.weekly_quota` | Requests per member in the last 7 days, `0` = unlimited. Withdrawn pending requests don't count; approved and rejected ones do, also after they were removed from the list (see Removing wishes). Admins have no quota |
| `users.request_approval`, `users.request_weekly_quota` | Per-person overrides, `NULL` = use the default; quota `0` = unlimited |
| `users.discovery_fetch` | The person's switch for loading new music for their mixes (default on); only has an effect without limits, see [Loading new music for the mixes](#loading-new-music-for-the-mixes) |

Refused with a code: `already_in_library`, `already_wanted`, `already_monitored`,
`already_requested` (409), `quota_exceeded` (429, with `limit`, `used`, `resetsAt`), `offline` (503).
Title and artist of a request always come from MusicBrainz (via the catalog), never from the client.

### Removing wishes

Every wish in "Meine Wünsche" has a "Entfernen" button; "Erledigte entfernen" removes all finished ones at once. Admins can remove anybody's wish through the API.

- Pending: withdrawn, the row is deleted and the quota is free again (as cancelling was before).
- Rejected and cancelled: leave the list.
- Approved album: leaves the list, and the album is dropped from the wanted list too when it is still `wanted`, `searching` or `failed`, was added for that wish (`source = 'request'`, `requested_by` is the person, not an upgrade) and no other approved wish for the same album is left. A running download is not cancelled (admins do that under Downloads), an imported album stays in the library, albums found by artist monitoring or the upgrade search are not touched.
- Approved artist: leaves the list; the artist stays monitored (admins manage that under "Beobachtet") and older albums that were queued stay wanted.
- Quota: approved and rejected wishes are not deleted but hidden (`requests.removed_at`, migration 0021) and still count for the 7 days of the quota window, so removing them does not let anybody ask for more than the quota allows. Hidden rows older than the window are deleted for good the next time somebody removes a wish.

## Data

Migration `0013_acquisition.sql`:

- `catalog_artists`, `catalog_release_groups`: cache of MusicBrainz data, keyed by MBID. A
  discography is refreshed when older than 7 days; when MusicBrainz is down the old data is served
  (`stale: true`).
- `requests`: kind `album` or `artist`, status `pending`, `approved`, `rejected`, `cancelled` (old rows from before wishes could be removed; withdrawing now deletes). `removed_at` hides a removed approved or rejected wish.
  One open request per album or artist.
- `wanted_albums`: status `wanted`, `searching`, `downloading`, `imported`, `failed`. Since 0014 also `quality_profile_id`, `status_detail`, `search_attempts`, `last_searched_at`, `next_search_at`.
- `monitored_artists`: `monitor_new`, `last_checked_at` and (0016) `known_groups` drive the release job, see New releases; (0027) `monitor_past` and `past_loaded_at` the older albums.

Migration `0014_downloads.sql` adds the download tables and `0015_import.sql` the import state, see below.

Everything depends on `FJOLKA_METADATA_ONLINE`. When it is `false` there is no search and no
covers; the page says so and still lists existing requests and cached discographies.
Covers of albums outside the library come from the Cover Art Archive through
`GET /api/acquisition/cover/{mbid}`, so browsers never contact it. Pictures of Deezer search
results are the exception, see [Deezer](#deezer).

## API

| Endpoint | |
|----------|-|
| `GET /api/acquisition/info` | The person's effective rules (override or default), quota usage, `online`, and (admin) `pending` |
| `GET /api/acquisition/search?q=&limit=&songs=1&type=&broad=1&source=` | `{artists, albums, songs}` with library/wanted/requested/monitored marks, see [Search](#search) |
| `GET /api/acquisition/resolve?kind=artist\|album&artist=&title=` | The MusicBrainz entry of a Deezer hit: `{artist}` or `{album}`; 404 `not_found` without a confident match |
| `GET /api/acquisition/artists/{mbid}` | Cached discography `{artist, groups: {albums, eps, singles, others}, fetchedAt, stale, online}`; admins can add `?refresh=1` |
| `GET /api/artists/{id}/missing` | Same for a library artist, without what the library has; `{available: false}` without an MBID |
| `GET /api/acquisition/cover/{mbid}?size=250\|500` | Front cover of a release group |
| `GET /api/requests?scope=all&status=` | Own requests; admins can list all |
| `POST /api/requests` | `{"kind": "album"\|"artist", "mbid": ..., "past": bool}`; `past` (optional, artists only) also asks for the older albums. Requests are listed with `past` |
| `DELETE /api/requests/{id}` | Remove a wish, whatever its status: a pending one is withdrawn (deleted, quota given back), a decided one is hidden. Members: their own (else 404); admins: anybody's. See Removing wishes |
| `DELETE /api/requests?done=1` | Remove all of your finished wishes (rejected, cancelled, approved artists, approved albums that are imported or no longer wanted); answers `{removed: n}` |
| `POST /api/requests/{id}/approve`, `.../reject` | Admin; reject takes `{"note"}` |
| `GET /api/monitored`, `PATCH`/`DELETE /api/monitored/{mbid}` | List (each with `monitorNew`, `monitorPast` and `pastPending`: older albums wanted but not queued yet); admin: `{"monitorNew", "monitorPast"}` (both optional, at least one, else 400), remove. `GET /api/acquisition/artists/{mbid}` has `monitorPast` on the artist |
| `GET /api/wanted?filter=active\|loading\|searching\|failed\|done&mbids=&limit=&cursor=`, `DELETE /api/wanted/{mbid}` | List, see [Wanted list](#wanted-list); admin: remove |
| `GET /api/acquisition/counts` | `{pending, blocked, wanted, failed, downloads, active, monitored, releases, arrivals}`; `pending`, `blocked` and `failed` (wanted albums with status `failed`) are 0 for members |
| `GET`/`PUT /api/settings/requests` | Admin: the defaults `{approval, weeklyQuota}` |
| `GET /api/settings/requests/users` | Admin: people with overrides, `{items: [{id, approval, weeklyQuota}]}` |
| `PUT /api/settings/requests/users/{id}` | Admin: `{approval: "always"\|"never"\|null, weeklyQuota: null\|0\|N}`; null = default |

## Wanted list

`GET /api/wanted` lists albums newest first. Filters: `active` (status `wanted`, `searching` or
`downloading`), `failed`, `done` (imported), and two that split `active` without overlap:

- `loading`: the current download is `queued`, `downloading`, `completed` or `importing` (for
  members `import_blocked` too), or the status is `downloading` and there is no blocked or set
  aside download.
- `searching`: every other active album (a `set_aside` download means searching). For admins,
  albums whose current download is `import_blocked` are in neither, as the import review shows
  them.

The `download` of an album has `title` (release name), `indexer`, `client`, `size` (bytes) and
`error` (code) for admins only.

## Search

`GET /api/acquisition/search` asks MusicBrainz, or with `source=deezer` Deezer (other values:
400). The kinds are searched at the same time.

- With `type=artists|albums|tracks` only that kind is searched (one request) and the other lists
  are empty; albums and songs then match by title alone, unless `broad=1` (title or artist, as
  without `type`). `type=tracks` searches songs without `songs=1`.
- `songs` is only searched with `songs=1`, as it costs another request. Each song has the `album`
  it is best known from (MusicBrainz: an official studio album if there is one) and
  `libraryTrackId` when the library has it.
- Answers of both sources are kept in memory for an hour (at most 300), so repeating a search
  costs nothing. The library, wanted and requested marks are always read fresh.
- Requests to MusicBrainz that a person waits for (search, resolve, discography, missing albums,
  wishing, the gap search and the cover picker) go before background jobs, still at most one per
  second. They are retried at most twice, wait at most 5 s for a retry and 10 s for an answer.

### Deezer

Deezer is a fast second source (public API, no key; the search words are sent to Deezer). It is
on unless `FJOLKA_DEEZER_SEARCH=false` or `FJOLKA_METADATA_ONLINE=false`; switched off it answers
503 `deezer_off`, and 502 `unavailable` when Deezer fails. Cover and artist pictures (`coverUrl`,
`imageUrl`) are loaded by the browser from Deezer.

Deezer hits have `deezerId` and no MusicBrainz data of their own. `mbid` is only filled when the
library, the catalog or the wishes know the same artist and title (otherwise `""`), and the marks
are matched the same way. Of duplicates the explicit edition is kept. To open or wish for a hit,
the web app asks `GET /api/acquisition/resolve`, which looks in the library and catalog first and
then searches MusicBrainz once; the artist name (and for albums the title, ignoring notes in
brackets) has to agree.

## Downloads

Migration `0014_downloads.sql` adds `prowlarr_config` (one row), `download_clients`,
`quality_profiles` and `downloads`. Secrets (Prowlarr API key, client passwords and API keys)
are sealed with the same AES-GCM key as the Subsonic passwords (`FJOLKA_SECRET_KEY`, or the key kept in the
database) and re-sealed at startup when the key changes. The API never returns them; it
answers `"set": true` instead, and an empty value on update keeps the stored one.
Everything is configured in the web app (Administration, Downloads, admin only).

### Pieces

- `internal/prowlarr`: `GET /api/v1/search?query=&categories=3000&type=search` and `/api/v1/indexer`
  with `X-Api-Key`, one request started per second (requests may overlap, see The job). Release downloads go through Prowlarr's proxy link
  (which carries the key); Fjolka fetches the .torrent/.nzb itself, or takes the magnet link
  Prowlarr redirects to. Those links never reach the browser.
- `internal/downloadclient`: qBittorrent WebUI v2 (cookie login, logs in again on 403, torrent
  hash computed from the file or magnet so the download can be found again, tag `fjolka-<id>`)
  and SABnzbd (`/api?mode=...`, `nzo_id`). Both have a connection test that also reports a
  missing category. SABnzbd accepts its API key or its restricted NZB key, see
  [SABnzbd with the NZB key](#sabnzbd-with-the-nzb-key).
- `internal/release`: parses release titles (format, bit depth, bitrate, year, source, flags) and
  scores them against a quality profile. Pure logic, table-tested.
- `internal/acquisition`: search, grab, poll and the job.

### Quality profiles

A profile is an ordered list of formats (best first), a "good enough" cutoff, a minimum seeder
count, preferred and ignored words and a size limit (`maxSizePercent`, see Scoring). Formats: `flac24`, `flac`, `alac`, `mp3_320`, `mp3_v0`,
`mp3_256`, `aac_256`, `mp3_v2`, `aac`, `ogg`, `mp3`. Two profiles are seeded ("Verlustfrei bevorzugt", the default,
and "Nur verlustfrei"). Exactly one is the default; new wishes use it, and the manual search can choose another.

### Scoring

A release is rejected (with a code the manual search shows) when: `wrong_artist`, `wrong_album`,
`discography`, `compilation`, `live`, `karaoke` (unless the wish is such a release), `format_unknown`,
`format_not_allowed`, `few_seeders` (torrents), `ignored_word`, `size_small`, `size_large`
(bounds from typical bitrate per format times a typical length for album, EP or single), `blocklisted`.
The upper bound can be changed per profile: `maxSizePercent` is a percentage of the usual one (100, the default;
50 to 1000), 0 means no upper limit (migration `0053_max_size.sql`). The lower bound stays. It applies to searches
for upgrades too. A larger limit also lets through downloads that hold more than the album.
For an upgrade the playing time of the library album is known (each track once; only when every length is known): postings far too small
for it are `size_small` before anything is downloaded. Longer releases stay possible, the typical upper bound (as set in the profile) holds.

The score of the rest: `(formats - rank) * 1000` where formats better than the cutoff count as the cutoff
(so a well seeded FLAC beats a 24-bit release when FLAC is the cutoff) plus a small tie-break for the rank;
seeders `min(70, 10*log2(1+s))`; usenet +50; year exact +50, one off +20, two or more off -100; title with extra words
0 +40, each extra word beyond one -30; for an upgrade +60 once when the title names an edition word the library album has
("Deluxe", "Anniversary" ...); preferred words +100 each (up to 3); source CD +30, WEB +20, vinyl -60, tape -100.

### Explicit editions are preferred

The owner's rule: always prefer the explicit (uncensored) edition of songs and albums over a clean, edited or
censored one. It is about the **audio**; covers are a separate matter and stay free of the Parental Advisory logo
(see the artwork preference "clean"; an edition says nothing certain about the picture). The shared reader is `internal/edition`: `OfTitle` (indexer results, library
album titles), `OfDisambiguation` (MusicBrainz release disambiguation) and
`Kind.Rank` (explicit 2, unmarked 1, clean 0). A word like "Clean" only counts as a marker inside brackets, as a
part between " - ", as a token of a scene name (`Artist-Album-CLEAN-WEB-2020-GRP`) or in phrases like "clean
version" / "radio edit"; "Clean Bandit" and an album called "Clean" are no markers, and nothing is read from a title when the wanted
artist or title contains a marker word itself. Titles with both an explicit and a clean marker count as unmarked.

- **Search**: the profile switch **"Explicit-Versionen bevorzugen"** (`quality_profiles.prefer_explicit`, on by default
  also for existing profiles, migration `0022`) subtracts 10000 from the score of a release marked clean/edited/censored
  and adds 40 for one marked explicit. 10000 is more than all format steps together, so a clean release is
  **not rejected** but only chosen when no other acceptable release exists (a lone clean release is still downloaded). The
  manual search shows an "Explicit" / "Clean" tag.
- **Import**: among releases of a release group that fit the files equally, `importer.Prefer` ranks explicit before
  unmarked before clean (after "the release the files are tagged with", which still wins: the files are what they are).
  `metadata.BestRelease` (matching library albums) does the same for releases of one group whose scores differ by less than 0.005.
  A clean release never wins over an explicit one at equal fit; a clearly better fit still wins.
- **Songs**: `pickRelease` (the album a song is shown with) picks the explicit release after the tier, before the date.
- **Upgrades**: with the profile switch on, a library album whose **title** says clean/edited/censored
  ("Album (Clean Version)") counts as an upgrade candidate even when it meets the cutoff (it still needs "Look for upgrades" for
  the automatic hourly round; admins can always ask by hand). Only a result marked explicit, in the same or a better
  format, replaces it (the import accepts it for the same reason). The album page says "Clean-Version: eine Explicit-Version wird gesucht".
- **Not affected**: new releases, the radar and the catalog work with release groups, where there is no edition to choose.

Limits: the scanner keeps neither the MusicBrainz release nor tags such as `ITUNESADVISORY`/`rtng`, so a clean album is
only recognized by its title. Reading those tags (and storing the result per album) would be the next step. The
whole-library upgrade round (`upgrades.library`) does not look for clean albums.

### The job

`Service.Run` (started from `cmd/fjolka`) runs two loops side by side, so a slow indexer doesn't hold up imports:

- **Downloads and imports**: polls the clients, queues upgrades and imports finished downloads. Imports stay **one at a time**
  (the MusicBrainz rate limit and the scanner). It waits 30 s while downloads are active, else 5 min.
- **Searches**: keeps up to **`parallelSearches`** albums searching (Administration, Downloads, "Parallel searches", `search.parallel`,
  1 to 10, default 3; a change takes effect without restart). A free slot takes the next due album at once. An error or
  panic in one search stays with that album. The Prowlarr client still **starts** at most one request per second, shared by all searches.

Both wake at once when a request is approved or a release is chosen, and `Run` returns when both and all searches have ended.

Due albums are searched in this order: all others before [older albums](#older-albums-of-monitored-artists) (`source = 'catalog'`), then never searched or longest due first, then oldest wish first, then (for wishes added at the same moment) newest release first.

Per album: search Prowlarr (category 3000, a few query variants), evaluate, grab the best, and record `downloads`. The
interactive search runs its queries at the same time and orders the results the same way every time. Nothing found means
`wanted` with `next_search_at` backoff 30 min, 2 h, 6 h, then 24 h after ten tries. A failed or vanished download is
blocklisted (its row stays with status `failed`) and the next best release is tried right away (deleted incomplete releases:
[Releases that don't fit](#releases-that-dont-fit)); after 3 failures the album
becomes `failed` until an admin retries.

A Usenet release the client reports as failed is **broken** (`broken`, migration `0054`), unless SABnzbd failed it as a duplicate. It stays
blocklisted when the blocklist is cleared, and so is the same posting on other indexers (same title regardless of punctuation, size
within 10 %). Broken releases don't count towards the 3 failures. Instead the search pauses after every 5 broken releases of an album
(30 min, 2 h, 6 h ...), so an expired news server doesn't run through all of them; releases set aside then go to an admin, and an
upgrade is given up after 4 such rounds or when releases were set aside. An admin can still take a broken release by hand. Torrent
errors (a full disk, say) don't make a release broken.

A search stuck for 15 minutes is reset. At most one live download per album
(unique index). Completed downloads have status `completed` ("waits for import"); `client_path` is the path as the client sees it.

### Releases that don't fit

A downloaded release is a **misfit** when its import is blocked for `missing_tracks`, `extra_files`, `low_confidence`,
`disc_mismatch`, `no_audio`, `unreadable`, `not_better` or `fewer_tracks`. When the job chose the release (not an admin, and no
MusicBrainz release was chosen for the import), no one is asked yet:

1. The download becomes **`set_aside`** (`error = misfit`, migration `0028`): its files stay at the client, and it is not the
   album's live download any more. The wanted album becomes `wanted` with detail `trying_next` and is searched right away.
2. The release is **blocklisted**, and so is the same posting on other indexers (same title, size within 10 %). This holds for
   releases an admin discards and for broken ones as well. Other failed downloads are only blocked by their ID.
3. When the next release is imported, the set aside ones are removed from their clients with their files (`failed`, `misfit`).
4. When nothing else is found, or **5 releases** are set aside, the best one (highest confidence, then fewest missing tracks,
   then score, then oldest) goes back to `import_blocked` for an admin to decide; the others are removed. The same happens when
   three failed downloads would end the search, or on a fifth broken release. A query that failed or Prowlarr not answering decides nothing: the search is retried.
5. An **upgrade** is never put before an admin this way: the set aside releases are removed and the upgrade is given up
   (`upgrade_none`). The library keeps what it has.

A misfit that is **only a single** is not set aside. When an album or EP was wanted and a release the job chose has one to three files, each shorter than
15 minutes and together at most half of the smallest release compared (at least 4 tracks), it is deleted at the client with its files (`failed`, `error = single`)
and the next release is tried. It stays blocked like a misfit. The limit of 5 is shared with incomplete releases, see below.

A **clearly incomplete** download is not set aside either, unless "Delete incomplete downloads automatically" (`import.delete_incomplete`,
on by default) is switched off. It must be a release the job chose, blocked for `missing_tracks` and nothing else than `low_confidence`,
`extra_files` or `fewer_tracks` (`unreadable` and `no_audio` can come from a server or permission problem), and against **every** release
compared more tracks must be missing than files are left over (else it is probably another edition). An album ripped as one file or with
joined tracks is not one: the files together must be shorter than the release minus half the length of its missing tracks, or, when
lengths are unknown, no file may be 15 minutes or longer (and at least one length must be known). Nor is it deleted when an earlier run
of the import already put files into the library. It is deleted at the client with its files (`failed`, `error = incomplete`), stays
blocked like a misfit, and the next release is tried. Singles and incomplete releases are counted together: after every 5 the best set
aside release goes to an admin, without one the search backs off.

When an album has had incomplete releases deleted and nothing else is left to take, it stays `wanted` with detail `only_incomplete`
and is searched again in 24 hours. Upgrades don't wait like this: they keep their own backoff and are given up as before.

Switching the setting on again (and migration `0045`, once) sends the waiting imports with `missing_tracks` back to the importer, which
decides with the files at hand. Releases chosen by hand keep waiting. Migration `0051` does the same once for `missing_tracks` and
`disc_mismatch`, since videos no longer count (see Import).

Misfits, singles, incomplete and discarded releases don't count towards the 3 failures. **Retry** with "clear blocklist" leaves them blocked; an
admin can still take one in the manual search. Cancelling a download or removing the album also removes set aside downloads
from their clients. A torrent another download uses too is left in the client.

Migration `0028` also sends imports that were blocked before back to the importer once, as the matching got better.

### Download API

| Endpoint | |
|----------|-|
| `GET /api/downloads?filter=active\|failed\|done\|past&limit=&cursor=` | Downloads with progress; `past` is `imported`, `failed` and `set_aside`; members only see their own wishes (no release titles' URLs, no clients). `albumId` is the library album of an `imported` download (also for members). Status `set_aside` counts as active |
| `GET`/`PUT /api/settings/prowlarr`, `POST .../test` | Admin: `{url, apiKey, enabled}`; test accepts unsaved values |
| `GET`/`POST /api/download-clients`, `PATCH`/`DELETE .../{id}`, `POST .../test` | Admin |
| `GET`/`POST /api/quality-profiles`, `PATCH`/`DELETE .../{id}`, `POST .../{id}/default` | Admin; a profile in use as default can't be deleted. Profiles have `maxSizePercent` (0 or 50 to 1000); each entry of `formats` has `maxAlbumBytes`, the usual largest album size |
| `POST /api/wanted/{mbid}/search` | Admin: interactive search, `{profileId?}`; returns releases with score, `rejected` codes and a `token` |
| `POST /api/wanted/{mbid}/grab` | Admin: `{token}` or the release key; also lets rejected releases through ("Trotzdem laden"). When the album's live download is `import_blocked`, that one is discarded (kept waiting if the new release can't be sent) |
| `POST /api/wanted/{mbid}/retry`, `PUT .../profile` | Admin: search again now; change the album's profile |
| `DELETE /api/downloads/{id}?files=1` | Admin: cancel, optionally with files. For a `set_aside` download only that one is dropped |

Errors from Prowlarr or a client answer 502 `upstream` (URLs and keys removed); `not_configured`, `no_client`, `expired` (search results are cached 25 minutes), `download_active`, `name_taken`, `default_profile` are listed in the code. Without a secret key the endpoints storing secrets answer 503.

### Limits

- The cutoff caps scoring; upgrades of albums in the library are a separate step, see Upgrades.
- Leftover title words only cost points, so "Kid A Mnesia" can still match "Kid A".
- The catalog has no track length; size bounds use the kind of release.

## Import

Finished downloads (status `completed`, "waits for import") are imported one at a time by the same
job that searches and polls. Migration `0015_import.sql` adds the path mapping to `download_clients`,
the states `importing` and `import_blocked` to `downloads`, and `import_report`, `import_summary`, `import_dir`,
`import_release_mbid`, `import_retry_at` and `imported_at`. The code is in `internal/importer`
(files only) and `internal/acquisition/import.go` (database and the flow).

### Folders, containers and permissions

- **Downloads folder.** Fjolka reads downloads only below `FJOLKA_DOWNLOADS_DIR` (default
  `/downloads`). Several folders are separated by `:` like `PATH`, for example
  `/downloads/torrents:/downloads/usenet` when torrent and Usenet downloads live on different
  mounts. The local path of every path mapping must be inside one of them (checked on save with
  `..` and symbolic links resolved; `/downloads2` does not count as `/downloads`). So does the
  folder of a download without a mapping: the import is blocked with a reason when it lies outside.
  The client dialog shows the allowed folders and Test reports a path outside. An empty
  `FJOLKA_DOWNLOADS_DIR` switches importing off; Administration, Downloads, Import says so.
- Fjolka needs to **read the download folder** and to **write the library folder**
  (`FJOLKA_MUSIC_DIR`). Reading music stays possible from a read-only mount; only importing needs
  write access. In the container Fjolka runs as user 1000, so that user needs write access to the
  library (`chown`, or a mount without `:ro`). When the library isn't writable, Administration, Downloads,
  Import says so and finished downloads wait; they are imported once it works.
- A download client in another container reports paths as *it* sees them. Give the client a
  **path mapping** (client dialog): the folder as the client sees it, for example `/downloads`, and the
  same folder as Fjolka sees it, for example `/downloads/torrents` (inside the downloads folder). Only the part below the client's
  folder is replaced. **Test** checks that Fjolka can read its side of the mapping. Without a mapping
  the path is used as it is, which works when both share the same path. Paths with `\` (Windows
  clients) are understood.

Recommended for hard links: one data folder for everything, mounted **once**. A hard link only works
within one mount, so two volume lines such as `/srv/data/music:/music` and `/srv/data/downloads:/downloads`
do not allow it, even when both folders are on one disk; the importer then copies. Mount the parent folder
instead and point Fjolka at the folders inside it:

```yaml
services:
  fjolka:
    environment:
      FJOLKA_MUSIC_DIR: /data/music
      FJOLKA_DOWNLOADS_DIR: /data/downloads
    volumes:
      - /srv/data:/data            # one mount; writable for user 1000
  qbittorrent:
    volumes:
      - /srv/data/downloads:/data/downloads
# Same path on both sides: no path mapping needed.
# Client in another layout: client dialog path /downloads, path in Fjolka /data/downloads
```

Decide this before the first scan: a new library path makes Fjolka see all songs as new. With two separate
mounts everything else works, only without hard links (no path mapping is needed when the client and Fjolka
both see the downloads as `/downloads`).

Two folders, when torrents and Usenet are kept apart:

```yaml
services:
  fjolka:
    environment:
      FJOLKA_DOWNLOADS_DIR: /downloads/torrents:/downloads/usenet
    volumes:
      - /srv/torrents:/downloads/torrents
      - /mnt/usenet:/downloads/usenet
# qBittorrent: /data/torrents -> /downloads/torrents; SABnzbd: /data/complete -> /downloads/usenet
```

### SABnzbd with the NZB key

SABnzbd has two keys. The **API key** can do everything. The **NZB key** may only add downloads
(`addfile`, `addurl`, `addlocalfile`) and ask `version` and `auth`; queue, history, categories and
deleting are refused. Enter either one as "API or NZB key" in the client dialog. The connection
test asks `mode=auth` (which needs no key to ask) to see which one it is; `badkey` is refused as a
wrong key, and an empty key is never sent. Older SABnzbd versions that don't know `mode=auth` are
treated as having a full key.

With the NZB key Fjolka runs in add-only mode:

- It sends downloads as usual, but never calls queue, history or delete. Removing a download in
  Fjolka (cancel, import with "remove from client" or "delete from the SABnzbd history") only drops Fjolka's own record; the job stays in SABnzbd.
- The category isn't checked by the test.
- **Fjolka finds finished downloads in the completed folder.** Enter the **Fertig-Ordner** (completed
  folder) in the client dialog, as Fjolka sees it and including SABnzbd's category subfolder, for
  example `/downloads/usenet/fjolka` when SABnzbd's completed folder is `/data/complete` and the
  category `fjolka`. It must be inside `FJOLKA_DOWNLOADS_DIR`; the field is stored as the client's
  `save_path` (SABnzbd ignores it otherwise), so there is no extra column or migration. The path
  mapping of the client is not needed for it.
- SABnzbd names the job folder after the name Fjolka sent (the release title). Fjolka looks for a
  folder of that name, ignoring case and any characters SABnzbd replaced, and accepts SABnzbd's
  `.1`, `.2` suffix for names that exist already. Only folders with changes since the download was
  sent count, so an older job of the same name is not taken.
- A folder counts as finished when its files have not changed for two minutes (SABnzbd may still be
  unpacking or moving). Then the download is completed with that folder as its path and the importer
  runs as for any other download.
- Until then the download shows "Lädt" with unknown progress (stored as progress -1). If it doesn't
  show up within three days it fails with "Nicht im Fertig-Ordner aufgetaucht" and the album goes
  back to the search.
- All reads go through the downloads folders (`os.Root`): a link in the completed folder that leads
  out is not followed, and a folder outside `FJOLKA_DOWNLOADS_DIR` is not read.

### Steps

1. **Find the files.** Audio files (flac, mp3, m4a, aac, ogg, oga, opus, wav, wv) of the download
   folder, in natural order. Ignored: hidden files, `sample`, `samples`, `proof` folders, `.nfo`,
   `.log`, `.cue`, other images. Tags and lengths are read one file after the other.
2. **Match.** Fjolka lists the releases of the wished release group at MusicBrainz (with their
   media), sorts them by how close their track count is to the number of files (then by the
   preferences below) and looks up the first five in full, at most three of the same layout. A
   perfect fit stops the search early. Requests go through the shared MusicBrainz client, so the rate limit holds.
3. **Score.** Each file is paired with the track it fits best: title 50 % (tag, or the file name; both also without the track
   number, artist, album and release noise of scene names such as `Artist-Title-16BIT-WEB-FLAC-2024-GRP`, which only adds candidates,
   so no score gets worse),
   length 30 % (identical within 2 s or 1 %, falling to nothing at three times the tolerance of
   5 s or 3 %), track number 20 %. Unknown parts are left out. Confidence = mean pair score ×
   share of tracks that have a file × share of files that have a track, ×0.9 when the number of discs differs.

   **Videos** don't count for completeness: recordings MusicBrainz marks as video, and every track of a video-only medium
   (DVD-Video, VHS, VCD, SVCD, HD-DVD, LaserDisc, UMD, Betamax; not DVD, DVD-Audio or Blu-ray, which may hold audio). A video
   without a file is not missing, and a download of the CD alone doesn't differ in the number of discs. A file that fits a video
   (audio ripped from a DVD) is still matched and imported, but songs get their files first. A release of nothing but videos
   counts all of them.
4. **Decide.** The import runs by itself when **every track has a file, every file has a track, the number of discs fits and
   the confidence is at least 0.80**. Otherwise nothing is written; a misfit chosen by the job makes room for the next
   release (see Releases that don't fit), everything else becomes `import_blocked` with reasons and the comparison. Equal releases are told apart by: the release the files are
   tagged with, explicit over unknown over clean (the audio edition, see above), official, without videos, CD or digital over
   vinyl, worldwide release, earliest.
5. **Name.** The template (default `{albumartist_current}/{album} ({original_year})/{disc-}{track:02} {title}.{ext}`) is applied to the release,
   which gives Picard's file names: `01 Airbag.flac`, with several discs `2-03 The Tourist.flac` (`02-03 ...` from ten discs).
   `{disc-}` is `1-` only for releases of several discs (`{disc:?}` is the older spelling of the same). The folder part of the template stays as set.
   Characters a file name can't hold are swapped for look-alikes from the **replacement table** (see below), not `_`. Trailing dots and spaces go, reserved names such as `CON` get a prefix,
   names are cut on a character boundary (120 bytes for folders, 150 for files, 230 for the whole path). `{year}` is the release's year, else that of the release group; `{original_year}` is the year of the first release (the release group's), else `{year}`: a 2016 reissue of "OK Computer" is filed under 1997. `{bitdepth}` (e.g. 24; empty when unknown, as for MP3) and `{samplerate}` (kHz: 44.1, 48, 96) are measured from each file and therefore only allowed in the file name.

   *Which artist name goes into the folder?* `{albumartist_current}` is the artist's **current MusicBrainz name** (`Artist.Name` of the credit), so a band that renamed itself
   (Eskimo Callboy, now Electric Callboy, same MBID) always lands in one folder, whatever the release credited. `{albumartist}` is the name as **credited on this release** and `{artist}` the track artist.
   The **tags always keep the credited name**; only file and folder names use the current one. When the current name is unknown `{albumartist_current}` falls back to the credited one.
   Folders already in the library are not renamed by the import; "Bibliothek aufräumen" does that, see [library-cleanup.md](library-cleanup.md).
6. **Check.** The album is **not imported when it is in the library already** (same release group, release, or artist and title)
   or when a target file exists: reason `already_in_library` or `target_exists`. Fjolka never overwrites a file. A better copy of an album is the one exception, see Upgrades.
7. **Write.** Each file is written to a hidden temporary name (`.fjolka-<id>-…`, which the scanner ignores)
   next to its destination, tagged, and only when all files are complete renamed to the final names.
   A `.lrc` file next to a downloaded file is copied along.
8. **Scan.** The scanner reads the album folder (`Scanner.RunPath`, waiting for a running scan).
9. **Cover and lyrics** (see below). Neither can fail the import.
10. **Record.** The download becomes `imported`, the wanted album `imported`, with a summary (files, tags cleaned, cover, lyrics) that admins see in the activity list.
    The album leaves "Missing from your library" and shows up in the library.

### Tags

Written from the chosen release, the audio stays untouched: title, artist, album artist (with sort names), album, track and disc number and totals, `DATE` (release),
`ORIGINALDATE` (release group), media, release country and status, `MUSICBRAINZ_ALBUMID`, `_RELEASEGROUPID`, `_ARTISTID`, `_ALBUMARTISTID`,
`_TRACKID` (recording), `_RELEASETRACKID`, and `COMPILATION` for Various Artists. The source file is never modified: tags are written to the copy.

**Release data.** Also written, but not managed, so a file keeps its own value when MusicBrainz has none: `ORIGINALYEAR`, `DISCSUBTITLE` (title of the medium), `LABEL`, `CATALOGNUMBER`, `BARCODE`, `ISRC` and `RELEASETYPE` (lower case primary type, then secondary types). MusicBrainz's placeholders `[none]` and `[no label]` are skipped.

**Other spellings** are carried over to the standard tag instead of being lost, then dropped: `ORIGYEAR`, `ORIG YEAR`, `ORIG_YEAR`, `ORIGINAL YEAR`, `ORIGINAL_YEAR` to `ORIGINALYEAR`; `ORIGDATE`, `ORIGINAL DATE`, `ORIGINAL_DATE`, `ORIGINALRELEASEDATE`, `ORIGINAL RELEASE DATE` to `ORIGINALDATE`; `DISC`, `DISK`, `DISKNUMBER`, `DISC NUMBER`, `DISK NUMBER` to `DISCNUMBER` (`2/3` also fills a missing `DISCTOTAL`); `TOTALDISKS`, `DISKTOTAL` to `DISCTOTAL`. The release's data wins. A value that holds no year or number is treated like any other tag.

### Where the values come from

| Values | Source | Note |
|--------|--------|------|
| Bit depth, sample rate, bitrate, channels | The audio stream of the file | Measured from this file, not a property of the original release: a 24-bit file says nothing about the first release. Text tags claiming them are removed |
| Label, catalog number, barcode, ISRC, disc and track numbers, disc title, date, country, media | The MusicBrainz release | The edition the files are matched to |
| Original date and year, release type | The MusicBrainz release group | The album across all its editions |

**Cleanup.** Every other tag is subject to the `TagPolicy` (`internal/importer/policy.go`), the one place that decides what stays:

- **Protected** tags are never removed, whatever the list says (`importer.Protected`): `MUSICBRAINZ_*`, `ACOUSTID_*`, `REPLAYGAIN_*`, `R128_*`, `ISRC`, `LABEL`, `ORGANIZATION`, `PUBLISHER`,
  catalog number and barcode tags, `GENRE`, credits (`COMPOSER`, `LYRICIST`, `CONDUCTOR`, `PERFORMER*`, ...), sort tags, `RELEASETYPE`, `COMPILATION`/`TCMP`, totals and `METADATA_BLOCK_PICTURE` (the embedded picture).
  `ORGANIZATION` and `PUBLISHER` used to be removed; they are protected now because they hold the label for many taggers. The settings screen lists them.
- The **removal list** (`import.tag_remove`, Administration, Downloads, Import, "Diese Tags entfernen") is edited as chips: add, remove, reset to defaults. Entries compare case-insensitively;
  a trailing `*` matches a prefix (`COMMENT*`). The defaults are the former built-in removals plus all tags of the owner's Picard "Delete Comments" list (`DefaultRemove`), plus audio properties stored as text (`BITDEPTH`, `SAMPLERATE`, `SAMPLINGRATE`, `BITRATE`, `CHANNELS`, `CODEC` and their spellings).
  Entries that name a protected tag are refused on save.
- **Remove unknown tags** (`import.tag_remove_unknown`, off by default): drops every tag that is neither protected nor otherwise known. An explicit switch because it deletes things nobody listed.
- Identical repeated values are collapsed ("ARTIST=A" twice); different values of a multi-valued tag (several artists, genres) stay.
- **Lyrics in tags** (`LYRICS`, `UNSYNCEDLYRICS`, `USLT`, `SYLT`) are removed from the audio file. Before that the text is written to `<name>.lrc` next to the file, unless one exists; nothing is lost.

`importer.PlanTags` / `PlanCleanup` return a `TagChange` (result, removed, changed) without touching a file, and `importer.PlanRename` returns a `RenamePlan`;
the library cleanup shows them as a dry-run preview.

**One tag container per file.** Tags stored twice confuse tools that read MusicBrainz IDs. After writing, `importer.StripExtraTags` leaves one container:
an MP3 keeps one ID3v2.4 tag (TagLib writes v2.4; ID3v1 and APEv2 blocks at the end and extra stacked ID3v2 tags are removed), a FLAC file keeps its first Vorbis comment block
(further ones become padding; ID3v2/ID3v1/APE around the stream are removed), an MP4 file keeps its first `ilst` atom (further ones become `free` atoms of the same size).
`importer.InspectTags` reports such problems (`id3v1`, `apev2`, `id3v2_multiple`, `id3v2_version`, `id3v2_in_flac`, `vorbis_multiple`, `ilst_multiple`, `duplicate_value`) without changing a file.
TagLib's WebAssembly build has no option to strip tag types, so this is done on the file layout in Go; audio data is never touched. Limits: Ogg/Opus and WAV have no extra check
(they have one container anyway), an MP4 file with the duplicate `ilst` in an unusual place isn't found, and lyrics3 or other exotic trailers stay.
A hard link is only used when the tags already equal the planned ones and the file is clean, so a seeded file is never changed.

### Cover

Setting **Save the cover** (`import.cover`): `folder` (`cover.jpg` in the album folder), `embedded` (in every file, the default for new installs) or `both`.
The image is the one Fjolka's artwork system chooses for the new album (`artwork.Service.Pick`: the preference clean, fill or local, a retouched or manually chosen cover),
and the cover of the download only when there is none (or a picture embedded in the downloaded files). A cover file that exists is never replaced.
Embedded covers are the front cover only, a JPEG of at most 1000 pixels (ffmpeg through `imaging.Service.JPEG`; small JPEGs are kept as they are) and
**replace** all pictures the file had. Files are written to a temporary copy and renamed, so a seeded hard link is never changed.
`importer.PlanCover` / `ApplyCover` take any folder and files; the library cleanup uses them with a preview. For new installs the default is `embedded`; a stored choice is never changed. Without ffmpeg JPEG and small PNG covers are used as they are.
After a new cover file the album folder is read again (`Scanner.RescanPath`), because an unchanged audio file would not show the new folder image.

### Lyrics

Embedded lyrics are taken out of the audio file (see Tags) and kept as `<name>.lrc`: the importer extracts them (synced text as it is, plain text as plain `.lrc`) when no `.lrc` exists.
After that Fjolka asks LRCLIB (`internal/lyrics`, respects `FJOLKA_LYRICS_ONLINE`) for each track still without lyrics and saves the answer as `<name>.lrc`:
synced if available, else the plain text (the library reads both from a `.lrc`). A `.lrc` in the download (copied along) or an existing file is kept and not asked for.
In move mode the source files are only deleted when their lyrics are safe in a file. Lookups run one at a time with a pause of one second; a missing answer or an unreachable LRCLIB changes nothing but the count in the summary (`Lyrics: 12 of 14` in the activity list).

### ID3

An MP3 gets exactly one ID3v2.4 tag; no ID3v1 and no APEv2 (see "One tag container per file").

### File name replacements

Administration, Downloads, Import, "Ersatzzeichen für Dateinamen" (`import.replacements`, JSON `{"windows": true, "table": [{"from", "to"}]}`). The defaults follow Picard:
`\` → `⧵`, `/` → `∕` (U+2215), `"` → `″`, `*` → `＊`, `:` → `꞉`, `<` → `＜`, `>` → `＞`, `?` → `？`, `|` → `ǀ`. A `/` that is part of a **title** becomes `∕` with spaces around it
when the title already has the look-alike (Picard's rule); in artist and album names it is `∕`. Rows can be added, removed and reset. A row is valid when "from" is one printable character, used once, and "to" has at most 8 bytes,
contains no `/`, `\` or control character (it may be empty, then the character is dropped). The switch **Windows-kompatible Dateinamen** (`windows` in the same setting, on by default) decides whether the table applies:
off, only `/` and NUL are replaced (what Linux needs). The live preview and the cleanup use the same table. A NUL byte never survives.

### Modes

Administration, Downloads, Import (admin; stored as `import.mode_torrent`, `import.mode_usenet`, `import.template`, `import.remove_from_client`, `import.clear_history`, `import.delete_incomplete`, `import.cover`, `import.tag_remove`, `import.tag_remove_unknown`, `import.replacements`):

| Mode | What happens | Default for |
|------|--------------|-------------|
| `copy` | Copy, the download stays (torrents keep seeding) | torrents |
| `move` | Copy, then delete the imported files and the download folder when no audio is left in it. A torrent loses its files | Usenet |
| `hardlink` | Link instead of copy when the tags already fit and both folders share a file system; otherwise copy, so a seeded file is never changed | |

"Remove from the client after the import" (off by default) takes Usenet downloads and moved torrents out of the client, with their files.
Copied torrents are never removed. A Usenet download is removed for good, from SABnzbd's history and history archive (`archive=0`).

"Delete from the SABnzbd history after the import" (`import.clear_history`, off by default) permanently deletes only the entry of an imported Usenet download; the files stay.
Since SABnzbd 4.3 deleting a history entry only moves it to the history archive; Fjolka sends `archive=0`, which older versions ignore.
With only this one on, the job is deleted from SABnzbd without asking it to delete files. Both settings apply only to successfully imported downloads, and this one
never to torrents. SABnzbd's own duplicate detection relies on its history (the archive included), so it no longer recognizes a purged download.

When either setting is switched on, and with migration 0057 for installations that have one of them on, earlier imported Usenet downloads are deleted at SABnzbd too.
Only their entry goes, never a folder.

Whatever Fjolka gives up on is always deleted permanently (`archive=0`), independent of these settings: failed, cancelled, discarded and set aside downloads that are dropped.
A cancel keeps the files when asked to. If the deletion of a failed or imported Usenet download doesn't work, it is noted (`purge_pending`) and repeated: at most 20 per round,
failed ones first, and a slow round ends after about 10 seconds. SABnzbd ignores a deletion while it still processes a job (verifying, extracting, moving) and reports success,
so Fjolka checks the history afterwards and tries again later. Only jobs Fjolka recorded are touched.

SABnzbd can archive finished jobs by itself (its history retention). When a download of Fjolka is neither in the queue nor in the history, Fjolka looks for it in the
archive before counting it as gone.

A torrent client deletes the files of a removed torrent itself. SABnzbd deletes only the incomplete files of failed jobs, never the folder of a finished one, so Fjolka deletes
that folder itself (the downloads folder must be writable for it) after the job was removed from SABnzbd. This applies to incomplete, single and discarded releases,
to set aside ones that are dropped and to cancels with files. The folder stays, with a line in the log, unless all of this holds:

- The recorded path (after path mapping) is a folder, not a link or single file, strictly inside a downloads folder.
- Its name is the job name Fjolka sent (SABnzbd's `.1` suffix allowed), and it is neither a shared folder (downloads folder, save path or mapped folder of a client) nor part of or around the library.
- No other download that isn't failed has a path equal to, inside or above it (nor a later cancelled one, or a running job of the same name that may have written it), and no old music in it is queued or being imported.

A deletion that fails (read-only mount, permissions) is logged once and not repeated. If the download client was removed from Fjolka, its folders stay.

A job that SABnzbd's duplicate detection **paused** (label "Duplicate", in any language) is resumed; jobs paused by hand or for another reason stay paused.

### Safe against crashes

A download being imported is `importing`; at start it goes back to `completed`. The folder and the planned files of an import
are stored (`import_dir`, `import_summary`), and right before the files get their names, the size and modification time of each.
A repeated run (also "Check again") replaces only files that match this record, so only its own, and removes leftovers of temporary
names. Files with the same names that it didn't write, or that were changed since, are treated as somebody else's
(`target_exists`, or an upgrade moves them to its backup). The same goes for the files of an import interrupted under an earlier
version of Fjolka, which recorded none of this: if such an import is blocked because of its own half-finished files, remove them by hand.
When a move deleted its source before the crash, the import is finished from what is in the library. Temporary problems
(MusicBrainz not answering, library missing or not writable) don't block: the download stays `completed` with
`error` set (`musicbrainz_unavailable`, `library_missing`, `library_not_writable`) and is tried again after 10 or 2 minutes.

### Review (admin)

Wishes, section "Review imports" ("Import prüfen" in German, admins only) lists blocked imports: the reasons (`source_missing`, `no_audio`, `unreadable`, `offline`, `no_release`,
`low_confidence`, `missing_tracks`, `extra_files`, `disc_mismatch`, `fewer_tracks`, `already_in_library`, `target_exists`, `template_conflict`, `write_failed`),
the releases that were compared with their confidence and a track list: MusicBrainz track and length next to the matched file and its length. Buttons:
**Import with this release** (imports what fits: tracks without a file stay empty, files without a track are left out; the library check still applies),
**Check again** (from scratch, for example after fixing the path mapping) and **Discard** (blocklists the release, deletes it from the client with its files, the album is searched again; not when the import was stopped because the album is in the library).
An album counts as in the library by its release group (also when MusicBrainz merged the wanted group into another one), its release, or its artist and title. It also does when an album of the same artist and title has the same songs under another release group
(at least 90 % of the tracks by title and length within 5 seconds, the track counts at most 10 % apart); choosing a release by hand overrides only this last rule.
Clearly incomplete downloads the job chose don't get here, see [Releases that don't fit](#releases-that-dont-fit).
Members see "Wird importiert" and then "In der Bibliothek" on their wishes, nothing more.

### Import API (admin)

| Endpoint | |
|----------|-|
| `GET`/`PUT /api/settings/import` | `{modeTorrent, modeUsenet, template, removeFromClient, clearHistory, deleteIncomplete, cover}` plus `library: {path, status: ok\|not_found\|not_writable\|not_set}` |
| `POST /api/settings/import/preview` | `{template}` gives `{ok, error?, single, multi, many, special, reissue}`, example paths |
| `GET /api/imports` | Blocked imports with `report: {reasons, files, candidates: [{mbid, confidence, rows ...}]}` |
| `POST /api/downloads/{id}/import` | `{releaseMbid}`: import with this release |
| `POST /api/downloads/{id}/recheck`, `.../discard` | See above; 409 `not_blocked` when no decision is pending |

## Old music in the downloads folder

Downloads folders often hold music that no download of Fjolka owns: old downloads, copies, rips. An admin can have
it sorted. Migration `0036_leftovers.sql`; the code is in `internal/importer/group.go` and
`internal/acquisition/leftovers*.go`.

**The scan never changes a file.** Only what an admin asks for afterwards moves anything.

### What the scan finds

- A folder with audio is one album; disc folders (`CD1`, `Disc 2`, ...) belong to the folder above. A folder that
  only says format or quality (`FLAC`, `MP3`, `320`, `24bit`, `WEB`) is an item of its own, named by the folder above. Loose files in a
  downloads folder are grouped by artist and album. A folder with several albums gives one item per album, unless it
  looks like a mix.
- Left alone: hidden names, `Sample`, `Scans` and the like, `incomplete` and `_UNPACK_*` folders, links, the library,
  and folders with audio files whose name is not valid UTF-8 (the scan says how many).
- Albums with unfinished files next to them (`.part`, `.!qB`, `.aria2`, ...) or changed in the last 10 minutes are only
  counted as busy. Directly in a downloads folder, an unfinished file only holds back the file whose name it extends or
  whose stem it shares.

Each item is matched to a MusicBrainz release and compared with the library. A match is not looked up again while the
files don't change. Items without a match are looked up again by a new scan, an hour after the last time at the
earliest; ignored ones are not.

A busy MusicBrainz doesn't end the scan. A failed lookup goes to the end of the queue after a pause of 30 seconds,
doubling up to 15 minutes and starting over after a success; meanwhile the scan stays `running` with the error
`musicbrainz_unavailable`. An item that fails 4 times while others succeed is left for a later scan. After 24 hours
without any success the scan pauses. The answers an item got are kept until it is done, so a later try only asks for the rest (empty search results are asked again), and a try that got a new answer counts as progress, not as a failure. A restart resumes a scan that was running or paused this way, not one an admin
stopped. A resumed or continued scan keeps its start time and doesn't look up again what it looked up since.

Finding the release group:

1. The release ID in the tags.
2. Artist and title of the tags, then of the folder name (brackets such as "(The Remixes)" or "(Live)" are part of
   it), as a phrase, also without edition notes ("(Expanded
   Edition)", ": Bonus Track Version", a trailing "CD"). A clear result is taken. Folder names may be in the scene
   form, with or without spaces (`Artist-Album Name-16BIT-WEB-FLAC-2021-GRP`).
3. Else the plausible groups of all results and of a search for the words of the title by the artist
   (`metadata.RankGroups`): artist similarity at least 0.85 ("ae" counts as "ä"), title similarity at least 0.6,
   numbers in both titles that don't contradict ("Folge 63" is not "Folge 114"), and no studio release for a title that
   says "live". The files are compared with up to 3 groups and the best match wins. Such a match counts only if at
   least half of the files have a track with a mean score of 0.6, and it is never `fits` or `better` when less than
   half of the paired tracks have a length on both sides (`no_lengths`). Compilations and unknown artists don't get
   this step. A title may start with the artist or the release's whole credit ("A x B: Title"). An artist written with "ae", "oe" or "ue" that finds nothing is searched again with umlauts.
A library album without a release group (tagged with a release that isn't resolved yet) is also found by artist and
title. Such an album can make an item a `duplicate` or `unsure`, never `fits` or `better`, and the item isn't imported
(`already_in_library`).

| Verdict | Meaning |
|---------|---------|
| `fits` | Not in the library, every track has a file |
| `better` | In the library in a lower quality (or the clean edition), with no more tracks than this |
| `duplicate` | Every track is in the library already, and no file is better than what the library has |
| `unsure` | An admin should look: tracks missing or left over, poor match, unreadable files, or a partly matching library album |
| `unknown` | No release found; choose one by searching or pasting a MusicBrainz link |
| `audiobook` | The release group is an audiobook or audio drama: not sorted into the library |
| `in_use` | Belongs to a download of Fjolka, or to any torrent of an enabled qBittorrent client (seeding torrents are never moved) |

### What an admin can do

- **Audiobooks** are left out of "all fitting", "all better" and imports without a chosen release. An admin can still
  import one by choosing the release in the dialog; they can be trashed or ignored like anything else. Matches made
  before this was recorded are looked up once (by the next scan or before an import) and are not `fits` until then.
- **Search** that finds nothing with every word tries the item's artist with any of the other words, then any word.
- **Import** moves the album into the library like a finished download, one at a time. `better` replaces the library's
  version, as an [upgrade](#upgrades) does. If the library changed in the meantime so that this is no longer what was
  asked for, the item is not imported and shows its new verdict.
- **Trash** moves the audio and the side files to `<downloads folder>/.fjolka-trash/<item>/`, from where **Restore**
  brings them back. Restore never overwrites. **Empty trash** deletes for good. "All duplicates" compares each one with
  the library again right before moving it and leaves it when a library file is missing.
- **Ignore** hides an item until its files change.

Side files are the lyrics next to the audio and, when the album has its folder to itself, covers, `.nfo`, `.cue`,
`.log` and the like. Everything else (a film, a setup program) stays where it is, and so does its folder. After an
import the side files go to the trash.

Before anything is moved, the files must be as the scan saw them (else: scan again), not be in use, and both the
downloads and the library folders must be writable. When a torrent client can't be reached, nothing is moved.
An import interrupted by a crash waits for the admin (`interrupted`); queued ones go on.

### API (admin)

| Endpoint | |
|----------|-|
| `GET /api/leftovers` | `{dirs, state, scan, clientsDown, counts, trash: {items, files, bytes}}` |
| `POST /api/leftovers/scan`, `/scan/stop` | Start or resume (202); stop (204) |
| `GET /api/leftovers/items?view=&offset=&limit=` | `view`: `fits`, `better`, `duplicate`, `unsure`, `unknown`, `audiobook`, `in_use`, `ignored`, `queued`, `imported`, `trash` |
| `GET /api/leftovers/items/{id}` | Item with `report` and `fileNames` |
| `GET /api/leftovers/items/{id}/search?q=`, `POST .../match` `{release}` | Search releases; compare with one |
| `POST /api/leftovers/import` | `{ids, release?}` or `{view: "fits"\|"better"}`: `{queued}` |
| `POST /api/leftovers/trash` | `{ids}` or `{view: "duplicate"}`: `{moved, failed}` |
| `POST /api/leftovers/restore` `{ids}`, `/trash/empty`, `/ignore` `{ids, ignore}` | |

## New releases of monitored artists

Migration `0017_radar.sql`. The job `Service.RunReleases` (started from `cmd/fjolka`) checks the monitored artists
one at a time. An artist is due when `last_checked_at` is empty (a new artist, right away) or older than the interval
(Administration, Downloads, "New releases and upgrades": 6, 12, 24 (default), 72 or 168 hours). Between two artists it
pauses 10 seconds on top of the MusicBrainz rate limit of 1 request per second, so a long list is spread out. A failed
check (MusicBrainz down) leaves the artist alone for an hour. With lookups off (`FJOLKA_METADATA_ONLINE=false`) nothing is checked.

A check refreshes the artist's discography in the catalog cache (a browse of release groups, 2 or 3 requests) and compares it with
`monitored_artists.known_groups`, the dated release groups seen at the last check (`detectReleases`, pure and tested):

- The **first check** of an artist records the catalogue and reports only releases that are still to come, so adding an artist doesn't flood anything.
- Later, a group that is **not known**, is an **album or EP without a secondary type** (live albums, compilations, remixes and singles are ignored) and is dated **no earlier than the day the artist was added** is a new release. A late addition of an old record is no news.
- Groups **without a date** stay unknown until MusicBrainz dates them. Partial dates count generously: `2026-03` and `2026` are as new as the end of their period, and "released" from the first day of it. Wanting an album a little early costs nothing, because the search backs off while nothing is found.

New releases are stored in `release_events`. On the day of release (checked on every round of the job and after every check) an event is
**handled**: with `monitor_new` on, an album becomes wanted (`wanted_albums.source = new_release`, `requested_by` the person who added the artist,
so it is approved the way monitoring is: by an admin, without a request and without using anybody's quota), an EP when "Search new EPs automatically too" is on
(`releases.auto_eps`, off by default; see also [EPs that are on albums already](#eps-that-are-on-albums-already)); albums in the library or already wanted are skipped. Releases dated in the future are listed as "Demnächst" (upcoming) until their day.
With `monitor_new` off the events are only recorded for the radar. The Requests page lists "Demnächst" and "Neu erschienen" (the last 8 weeks) for everybody; admins turn auto-want per artist on and off as before.

Besides the monitored artists the job keeps the discography of **artists people listen to** (played, not skipped, in the last year, or liked) up to date, one per round,
once a week each, because the release radar reads them. Artists that are only in the library, without plays, show up on the radar when their discography is cached for other reasons (an artist page, the "Missing" section).

### Older albums of monitored artists

Migration `0027_monitor_past.sql`. Monitoring can include the back catalogue: `past` on an artist request (copied to
`monitored_artists.monitor_past` on approval), or `monitorPast` on `PATCH /api/monitored/{mbid}` (admins).

**Approval.** As for any request, with one exception: a member with a weekly quota who asks with `past` always waits for an
admin, even when their approval rule is `never`, because one wish would otherwise buy a whole discography around the quota.

**Queueing** happens in the release check, in the same transaction as the detection of new releases. An artist with
`monitor_past` and empty `past_loaded_at` is due right away, before artists whose last check is merely old (not within an
hour of a failed check). The albums become `wanted_albums` with `source = 'catalog'` and `requested_by` the person who added
the artist, without a request and without using anybody's quota:

- Albums without a secondary type, and EPs only when "Search new EPs automatically too" (`releases.auto_eps`) is on at that moment. They need a date and must be out; upcoming releases are left to the new release path. Turning the EP setting on later does not fetch older EPs that were skipped; switch `monitorPast` off and on again for that.
- Albums in the library are skipped, by release group ID and, for library albums of the artist without one, by title. Albums already wanted are left as they are.
- The first time all of them are queued. Later checks only add groups MusicBrainz didn't list before and that aren't new releases, which are late additions of old records. An album removed from the wanted list is therefore not added again.

**Switching off** (`monitorPast: false`) and removing the artist from monitoring take the albums off the wanted list that
nothing has happened to yet: `source = 'catalog'`, not an upgrade, status `wanted`, `searching` or `failed`, and no approved
album wish for them. Running downloads and imported albums stay. An album that also credits another monitored artist with
`monitor_past` is not removed but handed over to that artist (`artist_mbid`, and `requested_by` the person who added them),
so switching that one off removes it. Switching on again queues the whole back catalogue anew.

**Single wishes take over.** When an album wish is approved (or a playlist import asks for the album) while it waits as a
`catalog` album that is not imported yet, the row becomes that wish (`source` `request` or `playlist`, `requested_by` the
person): it is searched like any wish, they see it arrive, and removing the wish treats it as their own.

**Search order.** `catalog` albums are searched only when no other wanted album is due, so a large discography doesn't hold
up somebody's single wish. They show up under "Neu in deiner Bibliothek" for the person who added the artist, but don't count
as new music for the mixes.

## EPs that are on albums already

With `releases.skip_covered_eps` (on by default; Administration, Downloads, "Skip EPs that are fully on albums") Fjolka doesn't load an EP by itself when the library's albums hold all its songs.

**Which wanted albums:** primary type EP, not an upgrade, and `source` `new_release`, `catalog` or `discovery`. Requests by people and playlist imports are always loaded.

**When it counts as covered:** by the song rule of the [cleanup of singles and EPs](library-cleanup.md#singles-and-eps) (albums of the same album artist, same recording or same title and artist with at most 5 seconds difference). **Every official edition** of the EP must be covered, so an edition with an extra song is enough to load it.

**Waiting for albums:** while an album of the same artist is on its way (downloading, searching, or wanted with fewer than 3 fruitless searches), the EP waits, for at most 7 days. The wanted album then has the detail `waits_for_album` ("Waiting for an album").

A skipped EP leaves the wanted list and is noted in the table `skipped_eps` (migration 0050). The three automatic sources don't want it again. An admin sees these under the setting and can load one anyway: it is wanted again and not skipped a second time.

| Endpoint (admin) | |
|----------|-|
| `GET /api/acquisition/skipped-eps` | `{items: [{mbid, title, artist, albums: [{id, title}], skippedAt}]}`, newest first, at most 200; an album `id` is 0 when it is no longer in the library |
| `POST /api/acquisition/skipped-eps/{mbid}/load` | 204; loads the EP anyway |

## Upgrades

A profile with **"Look for upgrades"** (`quality_profiles.upgrade`, off by default) makes albums of the library below its cutoff (or, with no cutoff, below its best format) eligible for a new search.
The quality of an album is that of its **worst files**: `release.FormatOf` maps extension, codec, bit rate and bit depth to a format code (`flac24`, `flac`, `alac`, `mp3_320` from 310 kbit/s, `mp3_v0` from 245, `mp3_v2` from 200, `aac_256` ...);
WAV and other formats outside the profiles are never upgraded. Formats compare by the global order of `release.Formats`.

Who is looked at, once an hour (`queueUpgrades`, at most 3 started per round and 5 under way):

1. Albums **Fjolka imported** (`wanted_albums.status = imported`) whose profile (the album's own or the default) has upgrades on.
2. Albums an admin marked: the **"Look for upgrade"** button on the album page (admins, `POST /api/albums/{id}/upgrade`). It works whatever the profile flag says, as long as the album is below the cutoff and has a MusicBrainz release group.
3. With the setting **"Upgrades for the whole library"** (`upgrades.library`, off by default) albums that were in the library before Fjolka, judged by the default profile (which needs the flag too). Without the setting pre-existing albums are never touched unless an admin marks them.

An upgrade is a wanted album with `upgrade = true`. The search works as for any wish (postings too small for the album are refused and
the library's edition words score, see Scoring), but only releases **better than what the library has** are taken. Fruitless searches back off for 1, 3 and then 7 days; after 4 of them (or after repeated failed
downloads) the album goes back to `imported`, rests 30 days (`upgrade_retry_at`) and may be tried again.

**An upgrade never loses tracks, and takes the same release when it can.** The MusicBrainz release of the library album
(`albums.mbid`) is looked up first and wins when it fits; else, among equal fits, a release with as many tracks as the library
is preferred, and one with fewer never beats one that keeps them all. A download with fewer files than the library has distinct
tracks (by disc and track number, else title, so an MP3 and a FLAC of one track count once; all editions of the release group
together) is refused with `fewer_tracks` (detail `14>12`), also for a release an admin chose.

**Import of an upgrade** (the importer's "already in library" check is skipped for these downloads only):

1. The download must be better than the library copy (`not_better` blocks it for review), unless an admin picked the release by hand ("Trotzdem laden"). The old files must all be below the library folder (`upgrade_unsafe`).
2. New names come from the same template. A target that exists and isn't one of the old files still blocks (`target_exists`). Old files that sit exactly where a new file goes are **moved to a hidden backup folder** `.fjolka-backup-<id>` in the library (the same file system, so a rename), then the new files are written and renamed into place as for any import.
3. When writing fails, the files the import placed are removed and **everything is moved back**; the download is blocked with `write_failed` (or `target_exists`). Files of others are neither removed nor overwritten; an old file whose place was taken meanwhile stays in the backup. After a complete rollback the stored plan is forgotten, so the next attempt runs all checks again. (Only when a repeated run fails after all files had been placed before, the new files stay and the backup is kept.)
4. After a successful write the scanner reads the new album, then **plays, likes, ratings, bookmarks, playlist entries and album ratings move** from the old tracks to the new ones (same disc and track number, else same title), the remaining old files are moved to the backup, the folders are scanned again so the old tracks leave the database, empty folders go, then cover and lyrics as usual, and only then the **backup folder is deleted**. If moving the old files fails, the backup stays.
5. The activity list shows "Upgrade: MP3 320 → FLAC".

Limits: a crash between moving the old files and finishing leaves them in `.fjolka-backup-<id>` (hidden, ignored by the scanner). The repeated import finds them there, goes on, and at the end deletes the backup or, when it fails, moves the files back. A file is never overwritten inside the backup; a second one of the same name goes to `.again-<n>` there. If the repeated import is discarded, or the library was scanned in between and no longer lists any old file of the album, the backup stays in place for you to move back or delete by hand. `.lrc` files of the old files are left alone (a new file with the same name stem uses it).
Tracks matched by title or number can be wrong for editions with different track orders; plays and likes then follow the position.

## Release radar

On the Discover page, "Release-Radar" shows, per profile, albums and EPs from the last 8 weeks (and up to 4 months ahead, marked "Erscheint ...") of artists the person **listens to** (played, not skipped, in the last year, or liked), artists **in the library** and **monitored** artists, in that order of precedence.
Each entry has the cover (the library's, else the Cover Art Archive through `/api/acquisition/cover/{mbid}`), the date, why it is there, whether it is in the library, wanted or requested, and a "Wünschen"/"Anfragen" button through the normal request flow (approval, quota).
Only dates with at least month precision count: a bare year says too little and would fill the radar in the last months of a year.

It is built from the cached discographies only, with a few queries and no MusicBrainz request: `RunRadar` rebuilds the lists of everybody who was active in the last 60 days every hour when older than 6 hours, and `GET /api/discover/radar` rebuilds a stale one on the spot. The result is cached in `radar_items` (`radar_state.radar_at`); status marks are worked out when it is read. The page loads the radar after the rest, so a slow answer never delays the Discover page.

## Weekly discovery outside the library ("Neu für dich")

Every week (Monday to Sunday, server time) `RunRadar` makes, per active person, a list of up to 10 albums by artists **not in the library** (`weekly_picks`):

1. **Seeds**: the 12 library artists the person plays most (plays of the last year plus 3 per like), weighted by rank.
2. **Candidates**: rows of the similarity graph (`artist_similarity`: ListenBrainz, Last.fm, local co-listening) with a MusicBrainz ID and no library match, summed by seed weight, source (1.0, 0.9, 0.7) and score. The **discovery range** (0 favourites to 4 uncharted) sets the lowest score: 0.6, 0.45, 0.3, 0.15, 0. The reason is the seed with the largest share ("Weil du X hörst").
   Artists suggested in the last 4 weeks, monitored artists and Various Artists are left out.
3. **Album**: the artist's discography from the catalog cache (a few uncached ones are fetched from MusicBrainz per list, within its rate limit; without online lookups only cached ones are used). Among **studio albums** (primary type Album, no secondary type, dated) the one with the best **MusicBrainz rating** wins, where a rating counts as 3 votes of 3.5 stars plus the real votes (so one 5-star vote doesn't beat 30 votes of 4.4). Without ratings the **earliest** studio album introduces the artist.
4. Albums that are in the library, wanted or requested are dropped.

### Loading new music for the mixes

After a list is made, people **without request limits** get up to **3 albums a week** of it downloaded automatically (`autofetch.go`), so their mixes and radios have new music. Without limits means: effective approval `never` and no weekly quota (admins always qualify, see Rules). Further conditions: `users.discovery_fetch` is on (the person's switch, default on, Settings, Playback) and downloads are set up (Prowlarr and a client). Picks are taken in list order; albums in the library or already wanted are skipped. The albums become `wanted_albums` with `source = 'discovery'` and `requested_by` the person. **No request is created**, so nothing counts against a quota and nothing needs approval. A rebuild of the list in the same week never loads more than 3 per person and week (counted by `added_at` since Monday). They are searched, downloaded and imported like any wanted album and then appear under "Neu in deiner Bibliothek" with the note "automatisch geladen".

`GET /api/acquisition/info` has `autoFetch`: no limits and downloads configured, independent of the person's switch. `PATCH /api/me` takes `discoveryFetch` (bool), and `/api/me` returns it.

In the discovery engine, the tracks of albums that were imported for the person in the last 30 days (sources `discovery`, `request`, `new_release`) are "fresh fetched". Unplayed ones get a score bonus (`boostFresh`, 0.35) in radios and mixes, only among candidates that are related to the seed or the mix anyway. The discovery mix additionally holds up to 8 unplayed tracks of them (at most 3 per album, spread over albums and over the mix) even when the similarity graph doesn't know them; its size stays the same. The reason is `fetched` with the artist the album was suggested for (`weekly_picks.via_name`) when known. Mixes are made once a day, so an album that arrives later joins the next generation (or the range change / refresh).

Each entry has the cover, the reason, the button of the normal request flow and a link to the MusicBrainz discography page (`/requests/artist/<mbid>`). **No audio previews**: they would need another external service, and Fjolka contacts no new host for this. When this week's list isn't made yet, `GET /api/discover/weekly` answers `pending: true` (with last week's list if any) and asks the job to make it at once.

## Neu in deiner Bibliothek

On the Requests page members see "Neu in deiner Bibliothek": their own wishes (and new releases and older albums of monitored artists that were wanted on their behalf) imported in the last 30 days that are in the library, newest first, with a link to the album. No push or email. Albums loaded automatically for the mixes (source `discovery`) appear there too, marked "automatisch geladen". Upgrades don't appear there.

## New API

| Endpoint | |
|----------|-|
| `GET /api/releases` | `{upcoming, recent}`: events of monitored artists with the album fields, `upcoming`, `autoWanted`, `detectedAt` |
| `GET /api/discover/radar` | `{items: [album fields + reason, upcoming], online}` of the signed-in person |
| `GET /api/discover/weekly` | `{items: [album fields + via], week, pending}` |
| `GET /api/arrivals` | `{items}`: the person's wishes imported in the last 30 days, each with `source` (`request`, `new_release`, `catalog`, `discovery` or `playlist`) |
| `GET`/`PUT /api/settings/releases` | Admin: `{checkHours: 6..168, autoEps, skipCoveredEps, upgradeLibrary, parallelSearches: 1..10}` |
| `GET`/`POST /api/albums/{id}/upgrade` | Admin: `{format, formatLabel, cutoff, possible, searching}`; POST marks the album (409 `not_below_cutoff`, `unknown_quality`, `no_mbid`, `already_wanted`) |
| `PATCH /api/quality-profiles/{id}` | accepts `{"upgrade": bool}` |

## What comes next

- **Library cleanup:** fix names, tags (the Picard options of `TagPolicy`), covers and orphaned lyrics of albums that are in the library already, with a preview (`importer.PlanTags`, `PlanRename`, `PlanCover` are made for it).
- Optional: slskd (Soulseek) as a second source.
