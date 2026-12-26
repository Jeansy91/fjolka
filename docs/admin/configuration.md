# Configuration

Fjolka reads its settings from environment variables. Many other things are set in the web app. This page lists both.

## How settings reach the server

With Docker Compose there are two files. `.env` only holds values for `compose.yaml`. A variable reaches Fjolka only if it is listed under `environment` of the `fjolka` service:

```yaml
    environment:
      FJOLKA_METADATA_ONLINE: ${FJOLKA_METADATA_ONLINE:-}
```

Then set `FJOLKA_METADATA_ONLINE=false` in `.env` and run `docker compose up -d`. An empty value means the default. The exception are variables with a text default, such as `FJOLKA_APPLE_MUSIC_COUNTRY`: write the default into the line (`${FJOLKA_APPLE_MUSIC_COUNTRY:-us,de,gb,fr}`), or the server does not start.

In the tables, **Passed on** says whether the [compose.yaml of the repository](https://github.com/Jeansy91/fjolka/blob/main/compose.yaml) already has that line. The example in [Installation](installation.md) has only `FJOLKA_DATABASE_URL` and `FJOLKA_SECRET_KEY`. Add all other lines yourself.

A value Fjolka cannot read stops the server. The log shows `fatal` and the name of the variable.

## Accounts and database

| Variable | Default | Passed on | Meaning |
|----------|---------|-----------|---------|
| `FJOLKA_DATABASE_URL` | local database | yes | PostgreSQL connection |
| `FJOLKA_ADMIN_USER`, `FJOLKA_ADMIN_PASSWORD` | unset | yes | Create this admin on start if no account exists |
| `FJOLKA_SETUP_TOKEN` | random | yes | Token for the web setup, at least 16 characters |
| `FJOLKA_SECRET_KEY` | generated, kept in the database | yes | 32 random bytes in base64 (`openssl rand -base64 32`); encrypts app passwords and stored secrets |

## Library and scanning

| Variable | Default | Passed on | Meaning |
|----------|---------|-----------|---------|
| `FJOLKA_MUSIC_DIR` | `/music` | no | Music folder inside the container |
| `FJOLKA_DOWNLOADS_DIR` | `/downloads` | no | Where finished downloads are read; several folders separated by `:`; empty switches importing off |
| `FJOLKA_SCAN_ON_START` | `true` | no | Scan when the server starts |
| `FJOLKA_SCAN_INTERVAL` | `1h` | yes | Scan regularly, for example `30m`; `0` switches it off |
| `FJOLKA_SCAN_WORKERS` | CPU count, at most 8 | no | Files read at the same time |

## Network and proxy

| Variable | Default | Passed on | Meaning |
|----------|---------|-----------|---------|
| `FJOLKA_LISTEN` | `:8090` | no | Address the server listens on |
| `FJOLKA_TRUSTED_PROXIES` | loopback and private ranges | yes | Whose forwarded headers are believed; `none` for nobody |
| `FJOLKA_SECURE_COOKIES` | `auto` | yes | `auto`, `true` or `false` |
| `FJOLKA_CAST_URL` | address of the request | yes | Address Chromecasts controlled by the server fetch from |

See [Reverse proxy and HTTPS](reverse-proxy.md).

## Playback and cache

| Variable | Default | Passed on | Meaning |
|----------|---------|-----------|---------|
| `FJOLKA_CACHE_DIR` | `/cache` in Docker | no | Converted songs, thumbnails and covers |
| `FJOLKA_TRANSCODE_CACHE_SIZE` | `2G` | yes | Limit for converted songs (`K`, `M`, `G`, `T`) |
| `FJOLKA_TRANSCODE_WORKERS` | half the CPU count | no | Conversions that run at the same time |

## Online services

| Variable | Default | Passed on | Meaning |
|----------|---------|-----------|---------|
| `FJOLKA_METADATA_ONLINE` | `true` | yes | MusicBrainz matching and what builds on it, such as online covers, artist information, ListenBrainz and Deezer search |
| `FJOLKA_LYRICS_ONLINE` | `true` | yes | Look up missing lyrics on LRCLIB |
| `FJOLKA_DEEZER_SEARCH` | `true` | yes | Deezer as second source when searching music outside the library |
| `FJOLKA_APPLE_MUSIC` | `true` | yes | Apple Music in the manual cover picker |
| `FJOLKA_APPLE_MUSIC_COUNTRY` | `us,de,gb,fr` | yes | Stores to search, in this order |
| `FJOLKA_FANARTTV_KEY` | unset | yes | fanart.tv key for more covers and artist images |
| `FJOLKA_LASTFM_KEY` | unset | yes | Last.fm key; a key saved in the web app wins |
| `FJOLKA_LISTENBRAINZ_TOKEN` | unset | yes | Optional ListenBrainz user token |
| `FJOLKA_MUSICBRAINZ_URL` | `https://musicbrainz.org` | no | Your own MusicBrainz mirror |
| `FJOLKA_MUSICBRAINZ_RATE` | `1` | no | Requests per second to it; `0` means no limit (mirror only) |
| `FJOLKA_LRCLIB_URL` | `https://lrclib.net` | no | Your own LRCLIB instance |

## Playlist import and cover retouch

| Variable | Default | Passed on | Meaning |
|----------|---------|-----------|---------|
| `FJOLKA_IMPORT_MAX_UPLOAD` | `200M` | no | Largest export a person may upload, at least `1M` |
| `FJOLKA_RETOUCH_URL` | unset | yes | Address of the retouch service, for example `http://retouch:8091` |

## Variables only compose.yaml uses

| Variable | Meaning |
|----------|---------|
| `POSTGRES_PASSWORD` | Database password, required |
| `MUSIC_DIR` | Music folder on the host (repository `compose.yaml`) |
| `FJOLKA_PORT` | Port on the host, default `8090` |
| `FJOLKA_RETOUCH_TAG` | Image tag of the retouch service, default `latest` |
| `FJOLKA_RETOUCH_THREADS` | Threads of the retouch service, `0` means automatic |

Variables for development and tests, such as service addresses for mirrors, are listed in [development.md](../development.md#configuration).

## Set in the web app

These need no variable and no restart.

| Where | What |
|-------|------|
| **Administration › Library** | Scan, matching, cover source and size, artist files, Last.fm key, retouch |
| **Administration › Cover check** | Cover check and its minimum resolution |
| **Administration › Tidy up** | [Cleaning up the library](cleanup.md) |
| **Administration › Requests** | Approval and weekly limit for [requests](requests.md) |
| **Administration › Downloads** | Prowlarr, download clients, quality profiles, import and release settings |
| **Administration › Chromecast** | Your own receiver ID |
| **Administration › People** | [Accounts and roles](users.md) |
| **Settings** | Each person's profile, appearance, playback, password, apps and Spotify |
