# Acquisition: wishes

Milestone 6 replaces Lidarr. It ships in steps. This page describes the first three:
**wishes** (people ask for music that isn't in the library, admins approve),
**downloads** (approved albums are searched through Prowlarr and sent to qBittorrent or
SABnzbd) and the **import** (finished downloads are matched, tagged and filed into the library).

## The flow

1. **Search.** The Requests tab (`/requests`) searches MusicBrainz for artists and albums
   (release groups). Results show what is already in the library, wanted, or requested.
2. **Discography.** An artist page (`/requests/artist/<mbid>`) lists their release groups as
   albums, EPs, singles and "others" (anything with a secondary type: live, compilation,
   soundtrack, remix ...). Library artist pages have a lazily loaded "Missing from your
   library" section (`GET /api/artists/{id}/missing`) with albums and EPs.
3. **Request.** A person requests an album, or asks to monitor an artist. Admins, and everybody
   whose effective approval rule is "no approval", are approved immediately.
4. **Approval.** Admins approve or reject (with an optional note) in the "Approvals" section.
5. **Result.** An approved album request creates a row in `wanted_albums`. An approved artist
   request adds the artist to `monitored_artists`. It does **not** make all of the artist's
   albums wanted: monitoring is about future releases, and people pick albums themselves.

## Rules (Settings, Requests, admin)

The two settings are the **defaults for everyone**. Each member can have their own override
(Settings, People: "Wishes need approval" Default/Yes/No and "Weekly limit"
Default/Unlimited/number). Effective rule = the person's override, else the default. Admins
are always approved and have no quota, whatever is stored.

| Setting | Values |
|---------|--------|
| `requests.approval` | `always` (default): requests of members wait for an admin. `never`: approved at once |
| `requests.weekly_quota` | Requests per member in the last 7 days, `0` = unlimited. Withdrawn requests don't count, rejected ones do. Admins have no quota |
| `users.request_approval`, `users.request_weekly_quota` | Per-person overrides, `NULL` = use the default; quota `0` = unlimited |

Refused with a code: `already_in_library`, `already_wanted`, `already_monitored`,
`already_requested` (409), `quota_exceeded` (429, with `limit`, `used`, `resetsAt`), `offline` (503).
Title and artist of a request always come from MusicBrainz (via the catalog), never from the client.

## Data

Migration `0013_acquisition.sql`:

- `catalog_artists`, `catalog_release_groups`: cache of MusicBrainz data, keyed by MBID. A
  discography is refreshed when older than 7 days; when MusicBrainz is down the old data is served
  (`stale: true`).
- `requests`: kind `album` or `artist`, status `pending`, `approved`, `rejected`, `cancelled`.
  One open request per album or artist.
- `wanted_albums`: status `wanted`, `searching`, `downloading`, `imported`, `failed`. Since 0014 also `quality_profile_id`, `status_detail`, `search_attempts`, `last_searched_at`, `next_search_at`.
- `monitored_artists`: `monitor_new` and `last_checked_at` are for the release radar.

Migration `0014_downloads.sql` adds the download tables and `0015_import.sql` the import state, see below.

Everything depends on `FJOLKA_METADATA_ONLINE`. When it is `false` there is no search and no
covers; the page says so and still lists existing requests and cached discographies.
Covers of albums outside the library come from the Cover Art Archive through
`GET /api/acquisition/cover/{mbid}`, so browsers never contact it.

## API

| Endpoint | |
|----------|-|
| `GET /api/acquisition/info` | The person's effective rules (override or default), quota usage, `online`, and (admin) `pending` |
| `GET /api/acquisition/search?q=&limit=` | `{artists, albums}` from MusicBrainz with library/wanted/requested/monitored marks |
| `GET /api/acquisition/artists/{mbid}` | Cached discography `{artist, groups: {albums, eps, singles, others}, fetchedAt, stale, online}`; admins can add `?refresh=1` |
| `GET /api/artists/{id}/missing` | Same for a library artist, without what the library has; `{available: false}` without an MBID |
| `GET /api/acquisition/cover/{mbid}?size=250\|500` | Front cover of a release group |
| `GET /api/requests?scope=all&status=` | Own requests; admins can list all |
| `POST /api/requests` | `{"kind": "album"\|"artist", "mbid": ...}` |
| `DELETE /api/requests/{id}` | Withdraw your own pending request |
| `POST /api/requests/{id}/approve`, `.../reject` | Admin; reject takes `{"note"}` |
| `GET /api/monitored`, `PATCH`/`DELETE /api/monitored/{mbid}` | List; admin: `{"monitorNew"}`, remove |
| `GET /api/wanted`, `DELETE /api/wanted/{mbid}` | List; admin: remove |
| `GET`/`PUT /api/settings/requests` | Admin: the defaults `{approval, weeklyQuota}` |
| `GET /api/settings/requests/users` | Admin: people with overrides, `{items: [{id, approval, weeklyQuota}]}` |
| `PUT /api/settings/requests/users/{id}` | Admin: `{approval: "always"\|"never"\|null, weeklyQuota: null\|0\|N}`; null = default |

## Downloads

Migration `0014_downloads.sql` adds `prowlarr_config` (one row), `download_clients`,
`quality_profiles` and `downloads`. Secrets (Prowlarr API key, client passwords and API keys)
are sealed with the same AES-GCM key as the Subsonic passwords (`FJOLKA_SECRET_KEY`, or the key kept in the
database) and re-sealed at startup when the key changes. The API never returns them; it
answers `"set": true` instead, and an empty value on update keeps the stored one.
Everything is configured in the web app (Settings, Downloads, admin only).

### Pieces

- `internal/prowlarr`: `GET /api/v1/search?query=&categories=3000&type=search` and `/api/v1/indexer`
  with `X-Api-Key`, one request per second. Release downloads go through Prowlarr's proxy link
  (which carries the key); Fjolka fetches the .torrent/.nzb itself, or takes the magnet link
  Prowlarr redirects to. Those links never reach the browser.
- `internal/downloadclient`: qBittorrent WebUI v2 (cookie login, logs in again on 403, torrent
  hash computed from the file or magnet so the download can be found again, tag `fjolka-<id>`)
  and SABnzbd (`/api?mode=...`, `nzo_id`). Both have a connection test that also reports a
  missing category.
- `internal/release`: parses release titles (format, bit depth, bitrate, year, source, flags) and
  scores them against a quality profile. Pure logic, table-tested.
- `internal/acquisition`: search, grab, poll and the job.

### Quality profiles

A profile is an ordered list of formats (best first), a "good enough" cutoff, a minimum seeder
count and preferred and ignored words. Formats: `flac24`, `flac`, `alac`, `mp3_320`, `mp3_v0`,
`mp3_256`, `aac_256`, `mp3_v2`, `aac`, `ogg`, `mp3`. Two profiles are seeded ("Verlustfrei bevorzugt", the default,
and "Nur verlustfrei"). Exactly one is the default; new wishes use it, and the manual search can choose another.

### Scoring

A release is rejected (with a code the manual search shows) when: `wrong_artist`, `wrong_album`,
`discography`, `compilation`, `live`, `karaoke` (unless the wish is such a release), `format_unknown`,
`format_not_allowed`, `few_seeders` (torrents), `ignored_word`, `size_small`, `size_large`
(bounds from typical bitrate per format times a typical length for album, EP or single), `blocklisted`.

The score of the rest: `(formats - rank) * 1000` where formats better than the cutoff count as the cutoff
(so a well seeded FLAC beats a 24-bit release when FLAC is the cutoff) plus a small tie-break for the rank;
seeders `min(70, 10*log2(1+s))`; usenet +50; year exact +50, one off +20, two or more off -100; title with extra words
0 +40, each extra word beyond one -30; preferred words +100 each (up to 3); source CD +30, WEB +20, vinyl -60, tape -100.

### The job

`Service.Run` (started from `cmd/fjolka`) loops: poll downloads, then search one due album.
It waits 30 s while downloads are active, 5 min when idle (or until the next album is due), 2 s between searches, and
wakes at once when a request is approved. Per album: search Prowlarr (category 3000, a few query
variants), evaluate, grab the best, and record `downloads`. Nothing found means `wanted` with `next_search_at`
backoff 30 min, 2 h, 6 h, then 24 h after ten tries. A failed or vanished download is blocklisted (its row stays with status `failed`)
and the next best release is tried right away; after 3 failures the album becomes `failed` until an admin retries.
A search stuck for 15 minutes is reset. At most one live download per album (unique index). Completed downloads
have status `completed` ("waits for import"); `client_path` is the path as the client sees it.

### Download API

| Endpoint | |
|----------|-|
| `GET /api/downloads` | Downloads with progress; members only see their own wishes (no release titles' URLs, no clients) |
| `GET`/`PUT /api/settings/prowlarr`, `POST .../test` | Admin: `{url, apiKey, enabled}`; test accepts unsaved values |
| `GET`/`POST /api/download-clients`, `PATCH`/`DELETE .../{id}`, `POST .../test` | Admin |
| `GET`/`POST /api/quality-profiles`, `PATCH`/`DELETE .../{id}`, `POST .../{id}/default` | Admin; a profile in use as default can't be deleted |
| `POST /api/wanted/{mbid}/search` | Admin: interactive search, `{profileId?}`; returns releases with score, `rejected` codes and a `token` |
| `POST /api/wanted/{mbid}/grab` | Admin: `{token}` or the release key; also lets rejected releases through ("Trotzdem laden") |
| `POST /api/wanted/{mbid}/retry`, `PUT .../profile` | Admin: search again now; change the album's profile |
| `DELETE /api/downloads/{id}?files=1` | Admin: cancel, optionally with files |

Errors from Prowlarr or a client answer 502 `upstream` (URLs and keys removed); `not_configured`, `no_client`, `expired` (search results are cached 25 minutes), `download_active`, `name_taken`, `default_profile` are listed in the code. Without a secret key the endpoints storing secrets answer 503.

### Limits

- The cutoff only caps scoring; there are no upgrades of existing downloads.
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
  `FJOLKA_DOWNLOADS_DIR` switches importing off; Settings, Downloads, Import says so.
- Fjolka needs to **read the download folder** and to **write the library folder**
  (`FJOLKA_MUSIC_DIR`). Reading music stays possible from a read-only mount; only importing needs
  write access. In the container Fjolka runs as user 1000, so that user needs write access to the
  library (`chown`, or a mount without `:ro`). When the library isn't writable, Settings, Downloads,
  Import says so and finished downloads wait; they are imported once it works.
- A download client in another container reports paths as *it* sees them. Give the client a
  **path mapping** (client dialog): the folder as the client sees it, for example `/downloads`, and the
  same folder as Fjolka sees it, for example `/downloads/torrents` (inside the downloads folder). Only the part below the client's
  folder is replaced. **Test** checks that Fjolka can read its side of the mapping. Without a mapping
  the path is used as it is, which works when both share the same path. Paths with `\` (Windows
  clients) are understood.

Recommended: one data folder for everything. When `/srv/data` holds the library and the
downloads on one filesystem, the importer can hardlink instead of copying.

```yaml
services:
  fjolka:
    volumes:
      - /srv/data/music:/music          # writable for user 1000
      - /srv/data/downloads:/downloads  # ":ro" is enough for copying
  qbittorrent:
    volumes:
      - /srv/data/downloads:/downloads
# Same path on both sides: no path mapping needed (FJOLKA_DOWNLOADS_DIR=/downloads is the default).
# Client in another layout: client dialog path /data/torrents, path in Fjolka /downloads/torrents
```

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

### Steps

1. **Find the files.** Audio files (flac, mp3, m4a, aac, ogg, oga, opus, wav, wv) of the download
   folder, in natural order. Ignored: hidden files, `sample`, `samples`, `proof` folders, `.nfo`,
   `.log`, `.cue`, other images. Tags and lengths are read one file after the other.
2. **Match.** Fjolka lists the releases of the wished release group at MusicBrainz (with their
   media), sorts them by how close their track count is to the number of files (then by the
   preferences below) and looks up the first five in full, at most three of the same layout. A
   perfect fit stops the search early. Requests go through the shared MusicBrainz client, so the rate limit holds.
3. **Score.** Each file is paired with the track it fits best: title 50 % (tag, or the file name),
   length 30 % (identical within 2 s or 1 %, falling to nothing at three times the tolerance of
   5 s or 3 %), track number 20 %. Unknown parts are left out. Confidence = mean pair score ×
   share of tracks that have a file × share of files that have a track, ×0.9 when the number of discs differs.
4. **Decide.** The import runs by itself when **every track has a file, every file has a track, the number of discs fits and
   the confidence is at least 0.80**. Otherwise the download becomes `import_blocked` with reasons and the
   comparison, and nothing is written. Equal releases are told apart by: the release the files are
   tagged with, clean over unknown over explicit (as for artwork), official, CD or digital over
   vinyl, worldwide release, earliest.
5. **Name.** The template (default `{albumartist}/{album} ({year})/{disc:?}{track:02} - {title}.{ext}`; `{disc:?}` gives `1-`
   only for releases of several discs) is applied to the release. Characters that Windows or Linux forbid
   become `_`, trailing dots and spaces go, reserved names such as `CON` get a prefix, names are cut on a character boundary
   (120 bytes for folders, 150 for files, 230 for the whole path). `{year}` is the release's year, else that of the release group.
6. **Check.** The album is **not imported when it is in the library already** (same release group, release, or artist and title)
   or when a target file exists: reason `already_in_library` or `target_exists`. Fjolka never overwrites a file. Upgrades come later.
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

**Cleanup.** Every other tag is subject to the `TagPolicy` (`internal/importer/policy.go`, `DefaultTagPolicy`), the one place that decides what stays:

- `Remove` is checked first: `COMMENT*`, `DESCRIPTION`, `ENCODER*`, `ENCODED_BY`, `SOFTWARE`, `RIPPER`, `ORGANIZATION`, `URL`, `WWW*`, `ITUN*` (iTunNORM, iTunSMPB), `PUBLISHER`, `GROUPING` and a few more.
- `Keep` stays as it is: `GENRE`, `LYRICS` (also `UNSYNCEDLYRICS`, `USLT`), `REPLAYGAIN_*`, `R128_*`, credits (`COMPOSER`, `LYRICIST`, `CONDUCTOR`, ...), `LABEL`, `CATALOGNUMBER`, `BARCODE`, `ISRC`,
  `ASIN`, `WORK`, `MOVEMENT*`, sort tags, other `MUSICBRAINZ_*` and `ACOUSTID_*`.
- `RemoveUnknown` (on) drops every tag in neither list. Entries compare case-insensitively; a trailing `*` matches a prefix.
- Identical repeated values are collapsed ("ARTIST=A" twice); different values of a multi-valued tag (several artists, genres) stay.

The defaults are meant to be adapted to a MusicBrainz Picard setup (tagging options): change the struct, nothing else. The rename template is likewise one setting.
`importer.PlanTags` / `PlanCleanup` return a `TagChange` (result, removed, changed) without touching a file, and `importer.PlanRename` returns a `RenamePlan`;
a later library cleanup can show them as a dry-run preview.

**One tag container per file.** Tags stored twice confuse tools that read MusicBrainz IDs. After writing, `importer.StripExtraTags` leaves one container:
an MP3 keeps one ID3v2.4 tag (TagLib writes v2.4; ID3v1 and APEv2 blocks at the end and extra stacked ID3v2 tags are removed), a FLAC file keeps its first Vorbis comment block
(further ones become padding; ID3v2/ID3v1/APE around the stream are removed), an MP4 file keeps its first `ilst` atom (further ones become `free` atoms of the same size).
`importer.InspectTags` reports such problems (`id3v1`, `apev2`, `id3v2_multiple`, `id3v2_version`, `id3v2_in_flac`, `vorbis_multiple`, `ilst_multiple`, `duplicate_value`) without changing a file.
TagLib's WebAssembly build has no option to strip tag types, so this is done on the file layout in Go; audio data is never touched. Limits: Ogg/Opus and WAV have no extra check
(they have one container anyway), an MP4 file with the duplicate `ilst` in an unusual place isn't found, and lyrics3 or other exotic trailers stay.
A hard link is only used when the tags already equal the planned ones and the file is clean, so a seeded file is never changed.

### Cover

Setting **Save the cover** (`import.cover`): `folder` (default: `cover.jpg` in the album folder), `embedded` (in every file) or `both`.
The image is the one Fjolka's artwork system chooses for the new album (`artwork.Service.Pick`: the preference clean, fill or local, a retouched or manually chosen cover),
and the cover of the download only when there is none (or a picture embedded in the downloaded files). A cover file that exists is never replaced.
Embedded covers are the front cover only, a JPEG of at most 1000 pixels (ffmpeg through `imaging.Service.JPEG`; small JPEGs are kept as they are) and
**replace** all pictures the file had. Files are written to a temporary copy and renamed, so a seeded hard link is never changed.
`importer.PlanCover` / `ApplyCover` take any folder and files, so a later library cleanup can use them with a preview. Without ffmpeg JPEG and small PNG covers are used as they are.
After a new cover file the album folder is read again (`Scanner.RescanPath`), because an unchanged audio file would not show the new folder image.

### Lyrics

After the import Fjolka asks LRCLIB (`internal/lyrics`, respects `FJOLKA_LYRICS_ONLINE`) for each track without lyrics and saves the answer as `<name>.lrc` next to the audio:
synced if available, else the plain text (the library reads both from a `.lrc`). Lyrics in the tags, a `.lrc` in the download (copied along) or an existing file are kept and not asked for.
Lookups run one at a time with a pause of one second; a missing answer or an unreachable LRCLIB changes nothing but the count in the summary (`Lyrics: 12 of 14` in the activity list).
Nothing else is written for songs without lyrics.

### Modes

Settings, Downloads, Import (admin; stored as `import.mode_torrent`, `import.mode_usenet`, `import.template`, `import.remove_from_client`, `import.cover`):

| Mode | What happens | Default for |
|------|--------------|-------------|
| `copy` | Copy, the download stays (torrents keep seeding) | torrents |
| `move` | Copy, then delete the imported files and the download folder when no audio is left in it. A torrent loses its files | Usenet |
| `hardlink` | Link instead of copy when the tags already fit and both folders share a file system; otherwise copy, so a seeded file is never changed | |

"Remove from the client after the import" (off by default) takes Usenet downloads and moved torrents out of the client, with their files.
Copied torrents are never removed.

### Safe against crashes

A download being imported is `importing`; at start it goes back to `completed`. The folder of an import is stored
(`import_dir`); a repeated run replaces its own files there and removes leftovers of temporary names, but never files it doesn't own.
When a move deleted its source before the crash, the import is finished from what is in the library. Temporary problems
(MusicBrainz not answering, library missing or not writable) don't block: the download stays `completed` with
`error` set (`musicbrainz_unavailable`, `library_missing`, `library_not_writable`) and is tried again after 10 or 2 minutes.

### Review (admin)

Wishes, section "Review imports" ("Import prüfen" in German, admins only) lists blocked imports: the reasons (`source_missing`, `no_audio`, `unreadable`, `offline`, `no_release`,
`low_confidence`, `missing_tracks`, `extra_files`, `disc_mismatch`, `already_in_library`, `target_exists`, `template_conflict`, `write_failed`),
the releases that were compared with their confidence and a track list: MusicBrainz track and length next to the matched file and its length. Buttons:
**Import with this release** (imports what fits: tracks without a file stay empty, files without a track are left out; the library check still applies),
**Check again** (from scratch, for example after fixing the path mapping) and **Discard** (blocklists the release, deletes it from the client with its files, the album is searched again).
Members see "Wird importiert" and then "In der Bibliothek" on their wishes, nothing more.

### Import API (admin)

| Endpoint | |
|----------|-|
| `GET`/`PUT /api/settings/import` | `{modeTorrent, modeUsenet, template, removeFromClient, cover}` plus `library: {path, status: ok\|not_found\|not_writable\|not_set}` |
| `POST /api/settings/import/preview` | `{template}` gives `{ok, error?, single, multi}`, example paths |
| `GET /api/imports` | Blocked imports with `report: {reasons, files, candidates: [{mbid, confidence, rows ...}]}` |
| `POST /api/downloads/{id}/import` | `{releaseMbid}`: import with this release |
| `POST /api/downloads/{id}/recheck`, `.../discard` | See above; 409 `not_blocked` when no decision is pending |

## What comes next

- **Upgrades:** better quality for albums in the library.
- **Release radar:** checks monitored artists for new releases and wants them automatically.
