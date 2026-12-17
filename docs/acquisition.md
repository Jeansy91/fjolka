# Acquisition: wishes

Milestone 6 replaces Lidarr. It ships in steps; this page describes the first one,
**wishes**: people ask for music that isn't in the library, admins approve, and the
approved albums wait on a list. Nothing is searched or downloaded yet.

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
- `wanted_albums`: status `wanted`, `searching`, `downloading`, `imported`, `failed`; only `wanted` is used so far.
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

## What comes next

- **Search and download:** Prowlarr search, quality profiles and download clients turn `wanted` albums into downloads.
- **Importer:** matches finished downloads, tags and moves them into the library.
- **Release radar:** checks monitored artists for new releases and wants them automatically.
