<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/logo/fjolka-logo-dark.svg">
    <img src="assets/logo/fjolka-logo.svg" alt="Fjolka" height="72">
  </picture>
</h1>

[![CI](https://github.com/Jeansy91/fjolka/actions/workflows/ci.yml/badge.svg)](https://github.com/Jeansy91/fjolka/actions/workflows/ci.yml)
[![Security](https://github.com/Jeansy91/fjolka/actions/workflows/security.yml/badge.svg)](https://github.com/Jeansy91/fjolka/actions/workflows/security.yml)
[![License: AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-blue.svg)](LICENSE)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-support-FF5E5B?logo=ko-fi&logoColor=white)](https://ko-fi.com/jeansy91)

<p align="center">
  <img src="docs/screenshots/discover-light.png" alt="Fjolka's Discover page: discovery range, fresh find, daily mixes and the queue" width="900">
</p>

Fjolka is a self-hosted music server for your own library with a focus on discovery. It
plays your files like any music app, and it learns from what you listen to: radios for a
song or an artist, daily mixes, a "fresh find" and a discovery range that decides how far
from your favourites it may stray. It stays fast with large libraries, speaks English and
German, and works with mobile apps through the Subsonic API.

<p align="center">
  <img src="docs/screenshots/discover-dark.png" alt="Dark theme" width="32%">
  <img src="docs/screenshots/mix.png" alt="A daily mix" width="32%">
  <img src="docs/screenshots/mobile-discover.png" alt="Phone layout" width="14%">
</p>

The screenshots show a made-up demo library.

## Features

- Library scanner for large libraries, browse and search
- Streaming with on-the-fly transcoding (Opus/AAC, up to 320 kbit/s)
- Multi-user accounts with likes, listening history and an editable queue
- Synced lyrics from `.lrc` files, embedded tags or LRCLIB
- MusicBrainz matching, with a preference for cover art without the "Parental Advisory"
  logo and an optional retouch of it
- Artist biographies and photos from Wikipedia
- `artist.nfo` and artist images in your artist folders, shared with Jellyfin and Kodi (see [docs/artist-files.md](docs/artist-files.md))
- Similarity graph from ListenBrainz, Last.fm and your own listening
- Song and artist radio, daily mixes and a discovery mix, with a reason for every song
- Theme playlists: name a theme ("Metal", "Kinderlieder") and get a dynamic playlist shaped by your likes and plays, plus ready-made genre playlists
- Discovery range control: from favourites to uncharted
- Wishes and requests per profile, with optional admin approval and a quota
- Downloads: Prowlarr search, qBittorrent and SABnzbd, quality profiles and upgrades
- Import tagged from MusicBrainz and named like Picard, with cover and lyrics
- New releases of monitored artists, release radar and a weekly discovery of albums
  outside your library
- Library cleanup (names, tags, covers, orphaned lyrics) and a cover check
- Subsonic/OpenSubsonic API with per-app passwords
- Play on Chromecast and AirPlay devices (see [docs/casting.md](docs/casting.md))
- See what plays on your other devices, continue there or here, and control them from any of your browsers
- German and English interface, three themes in light and dark (or following the system)
- Images for amd64 and arm64, including Raspberry Pi 5

## Planned

An audio analyzer, a Spotify taste import, smart playlists, an offline PWA and an optional
Soulseek (slskd) source. None of this is available yet; see the [roadmap](docs/roadmap.md).

## Quick start

You need Docker with Compose. Create a folder with these two files.

`compose.yaml`:

```yaml
services:
  fjolka:
    image: ghcr.io/jeansy91/fjolka:0.3
    restart: unless-stopped
    depends_on:
      postgres:
        condition: service_healthy
    environment:
      FJOLKA_DATABASE_URL: postgres://fjolka:${POSTGRES_PASSWORD}@postgres:5432/fjolka
    ports:
      - "8090:8090"
    volumes:
      - /srv/music:/music:ro   # your music folder, read-only (enough to listen)
      # To import downloads, remove ":ro" above and mount your download client's folder:
      # - /srv/downloads:/downloads
      # See docs/acquisition.md.
      - cache:/cache

  postgres:
    image: pgvector/pgvector:pg17
    restart: unless-stopped
    environment:
      POSTGRES_USER: fjolka
      POSTGRES_PASSWORD: ${POSTGRES_PASSWORD:?set POSTGRES_PASSWORD in .env}
      POSTGRES_DB: fjolka
    volumes:
      - postgres:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U fjolka -d fjolka"]
      interval: 5s
      timeout: 3s
      retries: 20

volumes:
  postgres:
  cache:
```

`.env`:

```sh
POSTGRES_PASSWORD=choose-a-long-random-password
```

Then run `docker compose up -d`. The server prints a one-time setup token to its log:
`docker compose logs fjolka` (look for "SETUP NOT FINISHED"). Open http://localhost:8090 and
create the admin account with that token. The first scan starts automatically.

Images are published at `ghcr.io/jeansy91/fjolka` with the tags `0.4.0`, `0.4` and `latest`
(newest release); `edge` is the current development state. `0.4` follows patch releases; the
version is below 1.0, so read the [changelog](CHANGELOG.md) before moving to a new minor version.

To build from source instead, clone the repository, copy `.env.example` to `.env`, set
`MUSIC_DIR` and run `docker compose up -d --build`. Its `compose.yaml` uses `build: .`.
Configuration options are listed in [docs/development.md](docs/development.md#configuration).

## Optional: cover retouch

Many explicit albums carry the "Parental Advisory" logo on the cover. Fjolka first looks for
a cover without it; where none exists, the optional retouch service can paint the logo out.
It suggests a result per album, you compare before and after, and nothing changes without
your confirmation. The original cover is always kept.

The service is a separate image, `ghcr.io/jeansy91/fjolka-retouch`, for amd64 and arm64
(Raspberry Pi 5 included). It runs on the CPU, needs no GPU and about 1 GB of memory. To
enable it, add the service and a volume to the quick-start `compose.yaml` above, and tell
Fjolka where to find it:

```yaml
services:
  fjolka:
    # ... as above, plus:
    environment:
      FJOLKA_RETOUCH_URL: http://retouch:8091

  retouch:
    image: ghcr.io/jeansy91/fjolka-retouch:latest
    restart: unless-stopped
    volumes:
      - retouch-models:/models
    security_opt:
      - no-new-privileges:true
    cap_drop:
      - ALL
    read_only: true
    tmpfs:
      - /tmp
    mem_limit: 3g

volumes:
  retouch-models:
```

Then run `docker compose up -d`. The first start downloads the model (about 200 MB). When
Administration, Library, Parental Advisory logos shows "ready", press "Check library". Fjolka has the same
steps as a guide in that card. Do not publish the service's port: it has no authentication.

With the `compose.yaml` of this repository the service is already defined in the profile
`retouch`: set `FJOLKA_RETOUCH_URL=http://retouch:8091` in `.env` and run
`docker compose --profile retouch up -d`. Tags: `latest` (newest release), `edge` (`main`)
or a version such as `0.4`, chosen with `FJOLKA_RETOUCH_TAG`. Details, limits and speed are in
[docs/retouch.md](docs/retouch.md).

## Exposing Fjolka

Fjolka has no TLS of its own. If it is reachable from the internet:

- Put it behind a reverse proxy with HTTPS.
- Finish the setup right away. Creating the first account needs a one-time setup token that
  only the server log shows (or `FJOLKA_SETUP_TOKEN`), so a stranger who finds the page can't
  claim it. Or set `FJOLKA_ADMIN_USER` and `FJOLKA_ADMIN_PASSWORD` to create the admin on start.
- Use a strong `POSTGRES_PASSWORD` and do not publish the database port.
- Keep the optional retouch service on the internal network. It has no authentication.

## Mobile apps

Apps such as Symfonium, DSub, Substreamer and Feishin connect through the Subsonic API at
`/rest`. Create an app password for each app under Settings, Apps. See
[docs/subsonic.md](docs/subsonic.md).

Fjolka's own Android app with background playback and Android Auto is a prototype, see
[docs/android.md](docs/android.md).

<p align="center">
  <img src="docs/screenshots/settings-apps.png" alt="Settings, Apps: app passwords for Subsonic clients" width="60%">
</p>

## Privacy

Everything works offline with your own files and your own listening. Online features are on
by default and each one sends only what it needs:

| Service | Used for | Switch off |
|---------|----------|------------|
| MusicBrainz, Cover Art Archive | IDs and cover art (album titles, artist names) | `FJOLKA_METADATA_ONLINE=false` |
| Wikidata, Wikipedia | Artist biographies and photos | `FJOLKA_METADATA_ONLINE=false` |
| Deezer | Search outside the library (search words); playlist import | `FJOLKA_DEEZER_SEARCH=false` (search) |
| ListenBrainz | Similar artists, popular songs | `FJOLKA_METADATA_ONLINE=false` |
| LRCLIB | Lyrics (title, artist, album, length) | `FJOLKA_LYRICS_ONLINE=false` |
| Prowlarr, qBittorrent, SABnzbd | Searches and downloads, only the services you set up (album and artist names) | leave them unconfigured |
| fanart.tv, Last.fm | Only with your API key | leave the key unset |
| Google Cast sender script (gstatic.com) | Chromecast in Chrome and Edge, loaded by the browser, nothing is sent from the server | Settings, Playback, Chromecast switch (per device) |

The Subsonic apps and your browser talk only to your server. There is no telemetry.
Details are in the [configuration table](docs/development.md#configuration).

## More screenshots

[Album](docs/screenshots/album.png) ·
[Artist with similar artists](docs/screenshots/artist.png) ·
[Radio](docs/screenshots/radio.png)

## Documentation

- [Architecture](docs/architecture.md)
- [Design](docs/design.md)
- [Roadmap](docs/roadmap.md)
- [Development](docs/development.md)
- [Subsonic API](docs/subsonic.md) (connect Symfonium, DSub and other apps)
- [Android app](docs/android.md) (prototype)
- [Chromecast and AirPlay](docs/casting.md)
- [Cover retouch](docs/retouch.md)
- [Requests, downloads and import](docs/acquisition.md)
- [Cover check](docs/covercheck.md)
- [Library cleanup](docs/library-cleanup.md)
- [Artist files (artist.nfo and images)](docs/artist-files.md)
- [Changelog](CHANGELOG.md)

Documentation is written in English.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Please report security issues privately as described in [SECURITY.md](SECURITY.md).

## Support

If Fjolka is useful to you, you can support its development on [Ko-fi](https://ko-fi.com/jeansy91).

## License

Fjolka is licensed under the [GNU Affero General Public License v3.0](LICENSE).
