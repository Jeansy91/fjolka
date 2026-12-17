# Changelog

All notable changes to Fjolka are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html). While the version is below 1.0.0, minor releases may contain breaking changes; they are called out in the release notes.

## [Unreleased]

### Added

- Wishes: search MusicBrainz for artists and albums outside the library and request them per profile, with admin approval (optional) and a weekly quota, both as server defaults that admins can override per person; monitored artists, wanted albums and a "missing from your library" section on artist pages.
- Downloads: approved albums are searched through Prowlarr and sent to qBittorrent or SABnzbd, with quality profiles, release scoring, retries with backoff, a blocklist, manual search, live status for members and an activity list. Settings, Downloads is admin only.
- Import: finished downloads are matched against the MusicBrainz releases of the wished album, tagged from the best one (junk tags and duplicate tag blocks removed), renamed with a template and filed into the library (copy, move or hard link, per-client path mapping for containers), with the cover as `cover.jpg` and/or embedded and lyrics fetched from LRCLIB as `.lrc` files. Doubtful matches wait in "Import prüfen" for an admin; the album then appears in the library and leaves "Missing from your library".
- New releases: monitored artists are checked at MusicBrainz regularly (interval in Settings, Downloads, spread out within the rate limit); new albums (and, optionally, EPs) are wanted automatically, upcoming releases are listed as "Demnächst" and wanted on release day.
- Upgrades: quality profiles can look for better copies of albums in the library that are below their cutoff; the import replaces the files after keeping a backup (never deleted on failure) and carries plays, likes, ratings and playlists over. Pre-existing albums only when an admin marks them or with the setting "Upgrades für die ganze Bibliothek".
- Discover: a per-profile release radar (new releases of artists you listen to, of the library and of monitored artists) and a weekly list of albums outside the library ("Neu für dich", from the similarity graph and your discovery range), both with the request button; wishes that reached the library appear under "Neu in deiner Bibliothek".
- Cover check: a background job looks at the current cover of every album after each scan and flags covers that are not clean (borders, skew, uneven edges, low resolution, upscaled images, JPEG artifacts, Parental Advisory logo, explicit edition). Admins review the flagged albums and can ignore them; nothing is changed automatically. See [docs/covercheck.md](docs/covercheck.md).

- Library cleanup: Settings, "Bibliothek aufräumen" (admin) scans the library in the background (low priority, pausable, resumable, for 70,000+ tracks) and lists what the import rules would change: file and folder names, tags from the removal list, doubled tag blocks, lyrics only in tags, cover, orphaned `.lrc`/`.txt` files and empty folders. Nothing changes during the scan; apply all, a selection or one category, ignore findings, then undo the last run. Orphans go to `.fjolka-trash` (emptied on request). Plays, likes and playlists survive renames. See [docs/library-cleanup.md](docs/library-cleanup.md).
- Import settings: editable tag removal list (chips, reset to defaults; defaults include the Picard "Delete Comments" tags, protected tags never removed, "remove unknown tags" as an explicit switch), an editable replacement table for file names with a Windows-compatibility switch and a live preview with several discs and special characters.

### Changed

- Import naming follows Picard: `01 Airbag.flac`, `2-03 Title.flac` for several discs (`02-03` from ten), characters such as `?`, `:`, `*` become look-alikes instead of `_`. The folder uses the artist's current MusicBrainz name (new token `{albumartist_current}`), so renamed artists (Eskimo Callboy, Electric Callboy) stay in one folder while tags keep the credited name. Existing stored templates are not changed.
- Import tags: embedded lyrics are removed from the audio file after being saved as `.lrc`; `ORGANIZATION` and `PUBLISHER` are kept; new installs embed the cover by default (stored choices stay).

- Artist pages show albums and "Appears on" as one scrollable row with a "Show all" link to a new discography page (newest or oldest first), so similar artists and missing albums stay close to the top. "Appears on" now lists up to 60 albums.
- The MusicBrainz discography of an artist on the wishes side uses tabs (Albums, EPs, Singles, Live/compilations and more) with counts instead of long stacked sections.
- Release cards show availability on the cover: a check and a play button for albums in the library, a status badge for wanted or requested ones, and a "+" button to wish the rest. Albums not in the library are slightly dimmed.
- Admins change the cover, remove a logo or restore the original from a button on the album cover instead of the album menu.
- Box sets with three or more discs and a long track list show each disc as a collapsible row with track count, length and a play button.

### Security

- Import: only regular files are taken over (no links, pipes or devices), `.lrc` files are limited to 1 MiB of UTF-8 text and cover images to 20 MiB; lyrics files next to library tracks are read with the same limits.
- Import: a move deletes only the files it imported and the folders that are empty afterwards, never a shared downloads folder; covers, tags and lyrics are handled for the imported files only; the album must get a folder (templates need at least one `/`); existing files are never overwritten, a repeated import replaces only files it wrote itself.
- Settings: the saved key or password of Prowlarr and download clients is used only for the saved address; after changing the address it has to be entered again.
- First-run setup now requires a one-time setup token. The server prints a random token to its log at start while no account exists (or uses `FJOLKA_SETUP_TOKEN`), and the setup form asks for it. Until now the first visitor to the web app could become the admin. Wrong tokens are rate limited per client address; the token lives in memory only and stops working after the setup. Breaking for automated setups that posted to `/api/auth/setup`: add `setupToken`, or use `FJOLKA_ADMIN_USER` and `FJOLKA_ADMIN_PASSWORD`.
- Login rate limits no longer depend on the client address alone: failures are also counted per username across all addresses (50 in 15 minutes), so a spoofed `X-Forwarded-For` can't give unlimited guesses. A person under attack can be locked out until the window passes. IPv6 clients are grouped by /64, the Subsonic API has its own counters, and successful logins give their count back. Usernames that are too long or contain invalid characters are rejected before any limiter or password hashing work, and the limiter prunes expired entries instead of clearing all counters when it grows large.
- Changing a password (your own or an admin reset) now revokes all app passwords of that account.
- Cover candidates, their previews and retouch images are admin only.
- Demoting an admin takes the same lock as deleting one, so two concurrent changes can't remove the last admin.
- Added `Permissions-Policy`, `Cross-Origin-Opener-Policy`, `Cross-Origin-Resource-Policy` (not for `/rest/`) and, over HTTPS, `Strict-Transport-Security` headers.
- The encryption key stored in the database (used when `FJOLKA_SECRET_KEY` is not set) is only deleted after switching to `FJOLKA_SECRET_KEY` once app passwords, download client and Prowlarr secrets are all re-encrypted; before, download client secrets could become unreadable. The startup warning now mentions these secrets.

## [0.1.0] - 2026-12-17

First public release. Fjolka is a self-hosted music server for your own library with a focus on discovery: radios, daily mixes and similar artists built from your own listening. This release covers milestones 1 to 5 of the [roadmap](docs/roadmap.md); downloading and requesting music is not part of it yet.

### Added

#### Library and playback

- Library scanner for large collections: incremental, parallel, reads tags and embedded or folder cover art.
- Browse and search artists, albums and tracks.
- Streaming with range requests and on-the-fly transcoding (Opus/AAC, up to 320 kbit/s) for mobile or data-saver use and for formats the browser cannot play.
- Multi-user accounts with separate profiles, likes, listening history and an editable play queue.
- Synced lyrics from embedded tags, `.lrc` files next to the audio, or LRCLIB; time-synced lyrics scroll along in the player.
- German and English interface, three themes in light and dark.

#### Metadata

- MusicBrainz matching in the background; only confident matches are used and IDs from your tags are never overwritten.
- Cover art lookup at the Cover Art Archive (and optionally fanart.tv) with a preference for clean, non-explicit editions; admins can pick any cover per album.
- Optional cover retouch service that paints over the "Parental Advisory" logo, applied only after an admin confirms a before/after comparison. See [docs/retouch.md](docs/retouch.md).
- Artist pages with photo and short biography from Wikipedia, plus links to MusicBrainz.

#### Discovery

- Similarity graph from ListenBrainz, Last.fm (optional key) and local co-listening, which works offline. Artist pages show similar artists.
- Song and artist radio with a reason for every song ("Similar to ..."); skips and finished songs steer the next batches.
- Up to six daily mixes per person plus a separate discovery mix made of artists you never played.
- Discovery range control, stored in your profile, that sets how far mixes and radios stray from what you know.
- A "fresh find" on Discover: an album by an artist you never played that fits your taste.

#### Subsonic API

- Subsonic 1.16.1 / OpenSubsonic API at `/rest`, so apps such as Symfonium, DSub, Substreamer or Feishin can connect: browsing, search, streaming, covers, stars and ratings, scrobbling, playlists (your mixes included), play queue, bookmarks, lyrics, and Fjolka's radio behind "instant mix" buttons.
- Separate, revocable app passwords per app under Settings, Apps. See [docs/subsonic.md](docs/subsonic.md).

#### Project

- Container images for amd64 and arm64 (including Raspberry Pi 5) at `ghcr.io/jeansy91/fjolka`.
- Optional environment-based admin bootstrap, configuration reference in [docs/development.md](docs/development.md), architecture and design documentation.
- CI for Go and the web frontend, security scanning (govulncheck, npm audit, gitleaks, Trivy, CodeQL) and Dependabot.

### Security

- Browser hardening headers on every response: a strict `Content-Security-Policy` (no inline scripts), `X-Content-Type-Options`, `X-Frame-Options` and `Referrer-Policy`.
- Embedded cover pictures are only served if they are JPEG, PNG, WebP or GIF (also for Subsonic `getCoverArt`).
- Login, Subsonic and password-change attempts are limited per client address and username, with a looser limit per address, so nobody can lock the admin out from elsewhere. Attempts count before the password is hashed and at most three Argon2 checks run at once.
- ffmpeg only reads local files and pipes. Authenticated images are cached as `private`.
- `FJOLKA_TRUSTED_PROXIES` sets which peers may send `X-Forwarded-For`/`X-Forwarded-Proto` (default: loopback and private ranges); `FJOLKA_SECURE_COOKIES=true` forces the Secure cookie flag. See [docs/development.md](docs/development.md).
- A warning is logged at startup while no account exists, because the first visitor can create the admin account.
- `compose.yaml` requires `POSTGRES_PASSWORD` and runs Fjolka with `no-new-privileges` and no capabilities. **If you used the repository's compose file before without setting a password, put `POSTGRES_PASSWORD=fjolka` in your `.env`**, since the database was created with that default.

[Unreleased]: https://github.com/Jeansy91/fjolka/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/Jeansy91/fjolka/releases/tag/v0.1.0
