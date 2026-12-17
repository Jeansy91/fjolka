# Fjolka

[![CI](https://github.com/Jeansy91/fjolka/actions/workflows/ci.yml/badge.svg)](https://github.com/Jeansy91/fjolka/actions/workflows/ci.yml)
[![Security](https://github.com/Jeansy91/fjolka/actions/workflows/security.yml/badge.svg)](https://github.com/Jeansy91/fjolka/actions/workflows/security.yml)
[![License: AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-blue.svg)](LICENSE)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-support-FF5E5B?logo=ko-fi&logoColor=white)](https://ko-fi.com/jeansy91)

Fjolka is a self-hosted, Spotify-like music app for your own music library, similar to Aurral but with much better performance.

## Vision

- **Discovery first:** finding new music is the core of the app.
- **Automatic playlists** that adapt to your listening habits.
- **Radios** based on a song or an artist.
- **Integrations** with Spotify, MusicBrainz and other services for metadata and recommendations.
- **Automatic downloads and requests** via Prowlarr.
- **Library management** for audio media using MusicBrainz, similar to Lidarr.
- **Fast:** smooth to use, even with large libraries.
- **Multilingual:** English and German from day one.

## Status

Early. Library scanning, browsing, search, streaming with transcoding, accounts,
likes, history, an editable queue and a Subsonic API for mobile apps work; see the
[roadmap](docs/roadmap.md) for what comes next.

## Quick start

```sh
cp .env.example .env   # set MUSIC_DIR to your music folder
docker compose up -d
```

Open http://localhost:8090 and create the admin account. The first scan starts
automatically.

## Documentation

- [Architecture](docs/architecture.md)
- [Design](docs/design.md)
- [Roadmap](docs/roadmap.md)
- [Development](docs/development.md)
- [Subsonic API](docs/subsonic.md) (connect Symfonium, DSub and other apps)

Documentation is written in English.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Please report security issues privately as described in [SECURITY.md](SECURITY.md).

## License

Fjolka is licensed under the [GNU Affero General Public License v3.0](LICENSE).
