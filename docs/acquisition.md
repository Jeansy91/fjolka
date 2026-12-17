# Acquisition: wishes

Milestone 6 replaces Lidarr. It ships in steps. This page describes the first two:
**wishes** (people ask for music that isn't in the library, admins approve) and
**downloads** (approved albums are searched through Prowlarr and sent to qBittorrent or
SABnzbd). Importing finished downloads into the library follows in the next step.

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

- Remote path mapping (client in a container) is not done; the importer step handles it.
- The cutoff only caps scoring; there are no upgrades of existing downloads.
- Leftover title words only cost points, so "Kid A Mnesia" can still match "Kid A".
- The catalog has no track length; size bounds use the kind of release.

## What comes next

- **Importer:** matches finished downloads, tags and moves them into the library.
- **Release radar:** checks monitored artists for new releases and wants them automatically.
