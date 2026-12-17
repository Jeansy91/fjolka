# Changelog

All notable changes to Fjolka are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html). While the version is below 1.0.0, minor releases may contain breaking changes; they are called out in the release notes.

## [Unreleased]

### Changed

- The discovery range slider has a smaller knob and a smaller highlighted stop.
- The discovery range slider can be dragged with mouse or finger; it snaps to the nearest stop when released.

### Fixed

- On phones the artist tiles of the Radio page are three small tiles per row instead of two huge ones.

### Added

- MusicBrainz matching: a background job (after every scan, or from Settings) fills in MusicBrainz IDs for albums, tracks and artists that the tags lack, using only confident matches. IDs from the tags are never overwritten. Artist and album pages link to MusicBrainz. Settings: `FJOLKA_METADATA_ONLINE`, `FJOLKA_MUSICBRAINZ_URL`, `FJOLKA_MUSICBRAINZ_RATE`; endpoints `GET /api/metadata/status` and `POST /api/metadata/match`.
- Online cover art: Fjolka looks up covers at the Cover Art Archive (and fanart.tv with `FJOLKA_FANARTTV_KEY`) for albums with a MusicBrainz release group and prefers clean (non-explicit) editions, ranked by the release disambiguation and image comments. Admins set the preference (clean, fill gaps, music folder only) in Settings → Library and can pick any cover per album ("Change cover"); picks are never replaced automatically. Endpoints `GET /api/albums/{id}/cover/candidates`, `PUT /api/albums/{id}/cover`, `GET/PUT /api/settings/artwork`, `POST /api/artwork/run`; `FJOLKA_COVERART_URL`.
- Artist biographies and photos: for artists with a MusicBrainz ID, a job after the artwork job looks up the Wikipedia summary (German and English, shown in the UI language with the other as fallback) via Wikidata, and a photo (fanart.tv artist thumbnail with `FJOLKA_FANARTTV_KEY`, else the Wikipedia picture). The artist page shows the photo, a short biography with "Show more", the source credit (Wikipedia, CC BY-SA) and the website; artist lists and search use the photo. Settings → Library shows the progress. Endpoints `GET /api/artists/{id}/image`, `POST /api/artistinfo/run`; `FJOLKA_WIKIDATA_URL`, `FJOLKA_WIKIPEDIA_URL`.
- Similarity graph: a background job collects similar artists from ListenBrainz (no key needed) and optionally Last.fm, similar tracks from Last.fm, ListenBrainz play counts per track, and a local source from what the people on the server listen to in the same session (works offline). Artist pages show "Similar artists" (in-library artists as avatars, others as chips). Settings → Library → Discovery shows the progress, starts the job and stores the Last.fm API key. Endpoints `GET /api/discovery/status`, `POST /api/discovery/sync`, `GET/PUT /api/settings/discovery`; `FJOLKA_LISTENBRAINZ_URL`, `FJOLKA_LISTENBRAINZ_LABS_URL`, `FJOLKA_LISTENBRAINZ_TOKEN`, `FJOLKA_LASTFM_URL`, `FJOLKA_LASTFM_KEY`.
- Song and artist radio: endless radios from the similarity graph, your plays and likes, with a reason ("Similar to Björk") for every song, shown in the queue. The discovery range sets how far a radio strays from what you know; skips and finished songs in a radio steer its next batches. Start it from the song menu, the artist page, Discover, or the new Radio page, which offers your artists, artists of liked songs and new ones similar to your favourites. Works without similarity data through genre and decade. Endpoints `GET /api/radio` and `GET /api/radio/stations`.
- Daily mixes: up to six mixes per person, one for each group of artists you listen to (found from your plays of the last 120 days, likes and the similarity graph), numbered "Mix 1", "Mix 2" … with a 2x2 cover collage, the main artists and an accent colour. Each has 36 songs, familiar ones and discoveries mixed by the discovery range (about 10 % at "Favourites" up to 70 % at "Uncharted"), with a reason for every song. A separate "Discovery mix" holds only songs by artists you never played. Mixes are made once a day (prepared at 04:00 for people who listened in the last 14 days) and again when the range changes. They show on Discover and on their own page `/mixes/{id}`; with little listening history there are few or none. Endpoints `GET /api/mixes`, `GET /api/mixes/{id}`, `POST /api/mixes/refresh`.
- The "fresh find" on Discover is now an album by an artist you never played that is similar to your taste, with the actual reason ("Because you listen to Björk"); endpoint `GET /api/discover/fresh`.
- The discovery range is stored in your profile and follows you between devices (`discoveryRange` in `GET`/`PATCH /api/me`); the radio uses it when no range is given. A value stored in the browser by an earlier version is moved to the profile once.
- Optional cover retouch for the "Parental Advisory" logo: when no clean edition of a cover exists, an external retouch service (`FJOLKA_RETOUCH_URL`, Compose profile `retouch`) detects the logo and paints over it. Nothing changes without an admin confirming it per album in a before/after comparison (draggable divider, zoom, adjustable area); the original is always kept and can be restored from the album menu. Settings → Library has a "Parental Advisory logos" card that checks the library for proposals and lists them for review. Endpoints under `/api/retouch/` and `/api/albums/{id}/retouch/`.
- Logo: app icon in all three themes, logo and wordmark files, favicon and Apple touch icon; the header now shows the logo.
- Architecture and design documentation.
- Repository tooling: CI for Go and the web frontend, container image builds with Trivy scans, security checks (govulncheck, npm audit, gitleaks), CodeQL, Dependabot, issue and pull request templates.

[Unreleased]: https://github.com/Jeansy91/fjolka/commits/main
