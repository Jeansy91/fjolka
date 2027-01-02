<p align="center">
  <br>
  <picture><source media="(prefers-color-scheme: dark)" srcset="assets/logo/fjolka-logo-dark.svg"><img src="assets/logo/fjolka-logo.svg" height="80" alt="Fjolka"></picture>
  <br><br>
</p>

<h3 align="center">A music server for your own library that helps you discover it.</h3>

<p align="center">
  Self-hosted, fast with large libraries, in English and German.<br>
  It plays your files and learns from what you listen to: radios, daily mixes and a range control<br>
  that decides how far from your favourites it may stray. Mobile apps connect through the Subsonic API.
</p>

<p align="center">
  <a href="#quick-start"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/badges/docker-dark.svg"><img src="docs/badges/docker.svg" height="56" alt="Run with Docker"></picture></a>
  &nbsp;
  <a href="https://github.com/Jeansy91/fjolka/releases/latest"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/badges/android-dark.svg"><img src="docs/badges/android.svg" height="56" alt="Android app"></picture></a>
</p>

<p align="center">
  <a href="https://jeansy91.github.io/fjolka/">Website</a> &middot;
  <a href="https://jeansy91.github.io/fjolka/admin/">Admin guide</a> &middot;
  <a href="https://jeansy91.github.io/fjolka/user/">User guide</a> &middot;
  <a href="https://github.com/Jeansy91/fjolka/wiki">Wiki</a> &middot;
  <a href="CHANGELOG.md">Changelog</a> &middot;
  <a href="https://github.com/Jeansy91/fjolka/issues/new/choose">Report a bug</a>
</p>

<p align="center">
  <a href="https://github.com/Jeansy91/fjolka/releases/latest"><img src="https://img.shields.io/github/v/release/Jeansy91/fjolka?sort=semver&style=flat" alt="Latest release"></a>
  <a href="https://github.com/Jeansy91/fjolka/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/Jeansy91/fjolka/ci.yml?branch=main&label=CI&style=flat" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/Jeansy91/fjolka?style=flat" alt="License: AGPL-3.0"></a>
</p>

<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/discover-dark.png"><img src="docs/screenshots/discover-light.png" width="900" alt="The Discover page: discovery range, fresh find, daily mixes and radios"></picture>
</p>

> [!NOTE]
> Fjolka is below version 1.0. A new minor version may contain breaking changes, so read the [changelog](CHANGELOG.md) before you move to one.

## Features

<table>
<tr>
<td valign="top" width="50%">

**Discover** ([guide](docs/user/discover.md))
- Radios for a song or an artist, daily mixes and a discovery mix, with a reason for every song
- A discovery range from favourites to uncharted
- Theme and genre playlists shaped by your likes and plays
- Weekly picks of albums outside your library

**Library** ([guide](docs/user/library.md))
- Scanner, browse and search for large libraries
- [Playlists](docs/user/playlists.md), with import from Spotify, Deezer and YouTube Music
- Synced [lyrics](docs/admin/metadata.md), artist biographies and photos
- [MusicBrainz matching and covers](docs/admin/metadata.md), optionally [without the "Parental Advisory" logo](docs/admin/cover-check.md)
- [Cleanup](docs/admin/cleanup.md) of names, tags, duplicates and singles
- `artist.nfo` and images shared with Jellyfin and Kodi

</td>
<td valign="top" width="50%">

**Requests and downloads** ([guide](docs/admin/requests.md))
- Wishes per person, with optional approval and a weekly limit
- [Prowlarr, qBittorrent and SABnzbd](docs/admin/downloads.md), quality profiles and upgrades
- Import tagged from MusicBrainz and named like Picard
- New releases of monitored artists and a release radar

**Listening everywhere** ([guide](docs/user/devices.md))
- Transcoding to Opus or AAC, up to 320 kbit/s
- [Chromecast and AirPlay](docs/user/devices.md)
- Continue on another device, or control it from your browser
- [Android app](docs/user/apps.md) (prototype) and any Subsonic or OpenSubsonic app

**People and privacy** ([guide](docs/admin/users.md))
- Accounts with their own likes, history and mixes
- Optional two-factor sign-in with an authenticator app, and passkeys
- Per-app passwords for mobile apps
- No telemetry, online lookups can be [switched off](#privacy)
- Three themes, light and dark
- Images for amd64 and arm64, including Raspberry Pi 5

</td>
</tr>
</table>

## Screenshots

All screenshots show a made-up demo library.

<table>
<tr>
<td><img src="docs/screenshots/library.png" alt="The library"></td>
<td><img src="docs/screenshots/album.png" alt="An album page"></td>
</tr>
<tr>
<td><img src="docs/screenshots/mix.png" alt="A daily mix"></td>
<td><img src="docs/screenshots/playlist.png" alt="A playlist"></td>
</tr>
</table>

<details>
<summary><b>More screenshots</b></summary>
<br>

<table>
<tr>
<td><img src="docs/screenshots/artist.png" alt="An artist page with similar artists"></td>
<td><img src="docs/screenshots/radio.png" alt="A radio"></td>
</tr>
<tr>
<td><img src="docs/screenshots/requests.png" alt="The requests page"></td>
<td><img src="docs/screenshots/settings-apps.png" alt="Settings, Apps: app passwords for Subsonic clients"></td>
</tr>
<tr>
<td><img src="docs/screenshots/discover-glut.png" alt="The Discover page in the Glut theme"></td>
<td><img src="docs/screenshots/discover-fjord.png" alt="The Discover page in the Fjord theme"></td>
</tr>
<tr>
<td align="center"><img src="docs/screenshots/mobile-discover.png" width="200" alt="Discover on a phone"></td>
<td align="center"><img src="docs/screenshots/mobile-player.png" width="200" alt="The player on a phone"></td>
</tr>
</table>

</details>

## Quick start

You need Docker with Compose. Create a folder with these two files.

`compose.yaml` (replace `/srv/music` with your music folder):

```yaml
services:
  fjolka:
    image: ghcr.io/jeansy91/fjolka:0.5
    restart: unless-stopped
    depends_on:
      postgres:
        condition: service_healthy
    environment:
      FJOLKA_DATABASE_URL: postgres://fjolka:${POSTGRES_PASSWORD}@postgres:5432/fjolka
      FJOLKA_SECRET_KEY: ${FJOLKA_SECRET_KEY:-}
    ports:
      - "8090:8090"
    volumes:
      - /srv/music:/music:ro   # read-only is enough to listen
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
# Letters and digits only: openssl rand -hex 24
POSTGRES_PASSWORD=replace-with-a-long-random-password
# Recommended, encrypts stored passwords: openssl rand -base64 32
# FJOLKA_SECRET_KEY=
```

Start it and read the one-time setup token from the log (look for `SETUP NOT FINISHED`):

```sh
docker compose up -d
docker compose logs fjolka
```

Open <http://localhost:8090>, enter the token and create the admin account. The music folder is scanned from the start. The [installation guide](docs/admin/installation.md) explains folder permissions and writable folders.

<details>
<summary><b>Image tags</b></summary>

| Tag | Contents |
|---|---|
| `0.5.1` | that exact release |
| `0.5` | patch releases of 0.5 |
| `latest` | the newest release |
| `edge` | the current development state |

Images are published at `ghcr.io/jeansy91/fjolka`.

</details>

<details>
<summary><b>Requirements</b></summary>

- Linux with Docker and Compose on amd64 or arm64 (Raspberry Pi 5 works)
- A folder with your music, readable for user ID 1000
- For requests (optional): Prowlarr and qBittorrent or SABnzbd, and a writable music folder

</details>

<details>
<summary><b>Configuration</b></summary>

Settings are environment variables; many others are set in the web app. A variable in `.env` reaches the server only if `compose.yaml` passes it on under `environment`.

| Variable | Default | Meaning |
|---|---|---|
| `FJOLKA_SCAN_INTERVAL` | `1h` | how often to look for new files, `0` = never |
| `FJOLKA_ADMIN_USER`, `FJOLKA_ADMIN_PASSWORD` | unset | create the admin on start |
| `FJOLKA_METADATA_ONLINE` | `true` | MusicBrainz matching and what builds on it |
| `FJOLKA_TRANSCODE_CACHE_SIZE` | `2G` | limit for converted songs |

All of them: [configuration](docs/admin/configuration.md).

</details>

<details>
<summary><b>Reverse proxy and HTTPS</b></summary>

Fjolka has no TLS of its own. If it is reachable from the internet, put it behind a reverse proxy with HTTPS or use a VPN, finish the setup right away and never publish the database port. Examples for Caddy, nginx and Traefik: [reverse proxy and HTTPS](docs/admin/reverse-proxy.md).

</details>

<details>
<summary><b>Updates and backups</b></summary>

Back up the database, your `.env` and `compose.yaml`, and the covers in `/cache/artwork` (uploaded and retouched covers cannot be recreated). Database changes are one-way, so back up before you update:

```sh
docker compose pull
docker compose up -d
```

Commands for backup and restore: [backup and updates](docs/admin/backup-and-updates.md).

</details>

<details>
<summary><b>Cover retouch (optional)</b></summary>

Where no cover without the "Parental Advisory" logo exists, a second service can paint it out. It suggests a result per album, you compare before and after, and the original is kept. It runs on the CPU, needs about 1 GB of memory and has no authentication, so keep it on the internal network. Setup: [retouch.md](docs/retouch.md).

</details>

<details>
<summary><b>Building from source</b></summary>

```sh
git clone https://github.com/Jeansy91/fjolka.git
cd fjolka
cp .env.example .env    # set MUSIC_DIR and POSTGRES_PASSWORD
docker compose up -d --build
```

An image you build yourself does not contain the Android app. For development see [development.md](docs/development.md).

</details>

## Privacy

Everything works offline with your own files and your own listening. Online features are on by default and each one sends only what it needs. Your browser and Subsonic apps talk to your server, with the exception of the Cast script below. There is no telemetry.

| Service | Used for and what is sent | Switch off |
|---|---|---|
| MusicBrainz, Cover Art Archive | IDs and covers: album titles, artist names | `FJOLKA_METADATA_ONLINE=false` |
| Wikidata, Wikipedia | artist biographies and photos | `FJOLKA_METADATA_ONLINE=false` |
| ListenBrainz | similar artists and popular songs | `FJOLKA_METADATA_ONLINE=false` |
| LRCLIB | lyrics: title, artist, album, length | `FJOLKA_LYRICS_ONLINE=false` |
| Deezer | search outside the library: search words | `FJOLKA_DEEZER_SEARCH=false` |
| Apple Music | manual cover picker: artist and album title | `FJOLKA_APPLE_MUSIC=false` |
| Deezer, Spotify, YouTube Music | playlist search (search words) and playlist import (links, your connected Spotify account) | `FJOLKA_METADATA_ONLINE=false` stops the search; import runs only when you use it |
| Prowlarr, qBittorrent, SABnzbd | album and artist names, only to the services you set up | leave them unconfigured |
| fanart.tv, Last.fm | only with your API key | leave the key unset |
| Google Cast script (gstatic.com) | Chromecast from Chrome and Edge, loaded by the browser | Settings, Playback, **Google Cast in the browser** (per device) |

The optional retouch service downloads its model once on first start.

## Planned

An audio analyzer, a Spotify taste import, smart playlists, an offline PWA and an optional Soulseek (slskd) source. None of this exists yet, see the [roadmap](docs/roadmap.md).

## Documentation

- [Admin guide](docs/admin/index.md) and [user guide](docs/user/index.md), German in [docs/de](docs/de/admin/index.md)
- Reference: [requests, downloads and import](docs/acquisition.md), [casting](docs/casting.md), [Subsonic API](docs/subsonic.md), [Android app](docs/android.md), [playlist import](docs/playlist-import.md)
- [Library cleanup](docs/library-cleanup.md), [cover check](docs/covercheck.md), [retouch](docs/retouch.md), [artist files](docs/artist-files.md)
- [Architecture](docs/architecture.md), [design](docs/design.md), [development](docs/development.md), [roadmap](docs/roadmap.md)
- [Changelog](CHANGELOG.md)

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## Security

Please report security issues privately as described in [SECURITY.md](SECURITY.md).

## Support

Fjolka is free. If it is useful to you, you can support its development.

<a href="https://ko-fi.com/jeansy91"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/badges/kofi-dark.svg"><img src="docs/badges/kofi.svg" height="56" alt="Support on Ko-fi"></picture></a>

## License

Fjolka is licensed under the [GNU Affero General Public License v3.0](LICENSE).
