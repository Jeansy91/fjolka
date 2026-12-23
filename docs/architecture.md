# Fjolka Architecture

Status: agreed baseline (2026-12). This document describes the target architecture; details will evolve as code lands.

## Goals and constraints

- **Discovery first:** recommendations, radios and auto playlists are the core of the product.
- **Fast web UI:** every view should render in under 100 ms, even with libraries of 70,000+ tracks.
- **Multi-user:** one shared library, separate profiles (plays, likes, mixes, radios) per user.
- **Replaces Lidarr:** Fjolka monitors artists, searches via Prowlarr, downloads, imports and tags on its own.
- **Runs on modest hardware:** must work on a Raspberry Pi 5; heavier features (audio analysis) are optional.
- **Mobile via Subsonic:** an OpenSubsonic-compatible API lets existing apps (e.g. Symfonium) connect.
- **Bilingual UI:** German and English from day one. Documentation is in English.

## Spotify API limits

Spotify removed recommendations, audio features and related artists for new apps in November 2024, and removed more endpoints in February 2026. Fjolka therefore uses Spotify only to **import a user's taste** (playlists, saved tracks, top artists) as a cold-start signal. The recommendation engine is built in-house.

- https://developer.spotify.com/blog/2024-11-27-changes-to-the-web-api
- https://developer.spotify.com/documentation/web-api/references/changes/february-2026

## Overview

```
                 ┌──────────────────────────┐
 Browser (PWA) ──▶                          │
 Subsonic apps ──▶   fjolka  (Go binary)    ├──▶ PostgreSQL + pgvector
                 │  API · Scanner · Stream  │
                 │  Jobs · Discovery        │◀── fjolka-analyzer (Python, optional)
                 │  Acquisition · Importer  │
                 └────────────┬─────────────┘
                              │
   MusicBrainz · ListenBrainz · Last.fm · Deezer · Cover Art Archive · fanart.tv · AcoustID
   Prowlarr · qBittorrent / SABnzbd · slskd (optional) · Spotify (import only)
```

Deployment is Docker Compose with three containers: `fjolka`, `fjolka-analyzer` (optional) and `postgres`. Images are built for amd64 and arm64.

## Stack

| Part | Choice | Why |
|---|---|---|
| Backend | **Go**, modular monolith, single binary | Low memory, good concurrency, fast startup, simple deploys. Rust would save some RAM but slow development; the real bottlenecks (DB, disk, ffmpeg, ML) are language-independent. |
| Database | **PostgreSQL + pgvector** | Concurrent writers (scanner, jobs, scrobbles), full-text + trigram search, vector similarity in one place. |
| Job queue | **River** (Postgres-backed) | No Redis needed; durable, retryable background jobs. |
| Audio analysis | **Python worker** with Essentia / CPU ONNX models | BPM, key, loudness, audio embeddings. Optional; off by default on a Pi. |
| Frontend | **Svelte 5 SPA / PWA**, Paraglide i18n | Small bundles, fast rendering, DE/EN from the start. |
| Transcoding | **ffmpeg** | On-demand Opus/AAC with a transcode cache. |

## Backend modules

The Go binary is split into internal packages with clear boundaries, so a module could later become its own service if needed.

- **api**: REST/JSON for the web UI, plus the OpenSubsonic API. Cursor pagination, ETags, compressed responses.
- **auth**: local users with Admin and User roles; OIDC/SSO later.
- **scanner**: incremental library scan (fsnotify plus mtime/size checks), tag reading, AcoustID fingerprinting for untagged files.
- **stream**: HTTP range requests, on-demand transcoding, ReplayGain, prefetch of the next track for gapless playback.
- **metadata**: lyrics from embedded tags, `.lrc` sidecar files or LRCLIB (synced where available, also exposed via the Subsonic lyrics endpoints); MusicBrainz as the source of truth (MBIDs are the primary keys), optional local MusicBrainz mirror to avoid the 1 req/s limit, covers from Cover Art Archive and fanart.tv. Images are pre-scaled to several sizes as AVIF/WebP.
- **discovery**: candidate generation, scoring, radios, mixes (see below).
- **acquisition**: monitoring, searching via Prowlarr (and optionally slskd), download client control, quality profiles, upgrades.
- **importer**: matches finished downloads against MusicBrainz, writes tags, renames and moves files into the library.
- **jobs**: scheduled and queued work (scans, metadata refresh, similarity sync, mix generation, release checks).

## Playback across devices

Every browser of a profile is a "device" (`internal/playback`, table `playback_devices`). It reports its queue and state with `PUT /api/playback/devices/{id}`; the server keeps the last state but does not interpret queue or progress. Each open app listens on `GET /api/playback/events?device=…&tab=…` (server-sent events, not gzip-compressed): `devices` carries the list of the profile's devices when something visible changes (not on plain progress ticks), `command` tells a device to play, pause, skip, seek or take over another device's queue (`POST /api/playback/devices/{id}/commands`). `GET …/{id}/state` returns queue and position for taking over. Open streams are held in memory (one server process); everything is bound to the signed-in user.

## Discovery

Three signals are combined:

1. **Sound:** nearest neighbours of audio embeddings in the library (pgvector). Only available when the analyzer runs.
2. **Collective:** similar artists and tracks from ListenBrainz and Last.fm, plus tags. Reaches music outside the library.
3. **You:** plays, skips (with skip position), likes, time of day, and the Spotify import as a cold start.

Pipeline: **seed → candidates → scoring → sequencing.** Scoring weighs similarity, freshness, the user's history and skip penalties; sequencing adds diversity (no artist repeats back-to-back, smooth BPM/energy transitions when analysis data exists).

Features built on top:

- **Song and artist radios**, endless and adaptive to skips. The Subsonic API exposes them as `getSimilarSongs` (the "instant mix" button of apps), the mixes as read-only playlists.
- **Daily mixes** from clusters of the user's taste.
- **Theme playlists.** A person names a theme ("Metal", "Kinderlieder") and gets a dynamic playlist; Fjolka also makes ready-made genre playlists "For you". Tracks are matched by genre tags of files, albums and artists (MusicBrainz and Last.fm genres, collected by the similarity job) and ranked by likes, plays and the discovery range. Made anew every day. See [development.md](development.md#theme-playlists).
- **Weekly discovery** of new-to-you artists outside the library, with a request button (implemented, see [acquisition.md](acquisition.md#weekly-discovery-outside-the-library-neu-für-dich)). Audio previews (Deezer) are not built: they need another external host.
- **Release radar** from new MusicBrainz releases of artists the person listens to, of the library and of monitored artists (implemented, see [acquisition.md](acquisition.md#release-radar)).
- **Playlists with discoveries.** Playlists are edited in the web app and over Subsonic. In the web app, fitting songs that are not in a playlist can be mixed in between its songs (`GET /api/playlists/{id}/suggestions`): the playlist's artists weigh by their number of songs, and candidates (their other songs, similar artists, related songs) are scored for the person's discovery range, like a mix. How often (one after every 5, 3 or 2 songs) is a per-person setting, `users.playlist_blend`, and each playlist has its own switch, `playlists.blend`. Suggestions are never stored in the playlist; Subsonic's `getPlaylist` returns only the saved songs, so apps that edit by index keep working.
- **Shared playlists.** A playlist can be made public (`PATCH /api/playlists/{id}` with `public`, `playlists.public`). `GET /api/playlists` still lists only a person's own playlists (so "Add to playlist" never offers others'); `GET /api/playlists/shared` lists the public playlists of the other people. Everyone can read and play a public playlist; every change answers 403 for anybody but the owner. The web app offers "Save as my playlist", which creates a copy through `POST /api/playlists`.
- **Smart playlists** defined by rules.
- Every recommendation shows a **reason** ("because you listen to X").

Without the analyzer (e.g. on a Pi), discovery keeps working through tags and the ListenBrainz/Last.fm graph, just without "sounds like" similarity.

## Acquisition (Lidarr replacement)

1. Users monitor artists or albums, or request them from discovery. Admins can require approval or set per-user quotas (implemented, see [acquisition.md](acquisition.md)).
2. Fjolka searches via the **Prowlarr** API (Torznab/Newznab) and optionally **slskd** (Soulseek, off by default).
3. The best result according to the **quality profile** (e.g. FLAC preferred, MP3 320 fallback) goes to **qBittorrent** or **SABnzbd**.
4. The **importer** matches the release against MusicBrainz, tags, renames and files it into the library (implemented, see [acquisition.md](acquisition.md#import)).
5. Fjolka keeps checking for **new releases** of monitored artists (new albums become wanted by themselves) and for **quality upgrades** of albums below the cutoff of a profile (implemented, see [acquisition.md](acquisition.md#new-releases-of-monitored-artists)).

## Data model (sketch)

- `users`, `roles`, `sessions`
- `artists`, `release_groups`, `releases`, `recordings` (keyed by MBID)
- `files` (path, format, bitrate, duration, hash, recording)
- `plays` (user, recording, started_at, played_ms, skipped, context)
- `likes`, `follows`
- `playlists` (static or smart, rules as JSON), `playlist_items`
- `similarity_edges` (from, to, source, weight)
- `embeddings` (recording, model, vector)
- `catalog_items` (known entities not in the library, e.g. for previews and requests)
- `requests`, `wanted_albums`, `monitored_artists`, `catalog_artists`, `catalog_release_groups` (see [acquisition.md](acquisition.md)); `prowlarr_config`, `download_clients`, `quality_profiles`, `downloads`, `release_events`, `radar_items`, `weekly_picks`, `radar_state` (see [acquisition.md](acquisition.md))

## Performance plan

- Precompute everything expensive in background jobs (similarity, mixes, image sizes).
- Virtualized lists and cursor pagination in the UI; never load the full library into the browser.
- Search via Postgres full-text plus trigram indexes.
- Client-side routing, aggressive HTTP caching, prefetch on hover.
- Measure: response time budgets per endpoint, tracked from the first release.

## Hardware targets

- **Raspberry Pi 5 (8 GB):** core app, streaming, discovery via external graphs. Analyzer off.
- **x86 server without GPU** (e.g. a 14th-gen Intel Core i9): everything on; initial analysis of ~70k tracks is expected to take roughly a night.

## Open points

- Exact embedding model for the analyzer (quality vs. CPU cost on arm64).
- Whether to ship a local MusicBrainz mirror as an optional fourth container.
- Scrobbling to external services (ListenBrainz/Last.fm) as a later addition.
