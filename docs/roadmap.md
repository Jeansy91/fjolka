# Roadmap

Milestones in planned order. Each one ships as a set of small pull requests.

Release v0.1.0 contains milestones 1 to 5. Release v0.2.0 contains milestone 6. Release v0.3.0 adds playlists (web app, sharing, import from Spotify, Deezer and YouTube Music), theme playlists and more discovery ahead of milestone 7. Release v0.4.0 adds the Android app (prototype), casting, playback across devices and library upkeep. Release v0.5.0 adds automatic cleanup of incomplete downloads and singles, deleting albums, new Android Auto pages and the handbook.

1. **Foundation** *(done)*: Go server, PostgreSQL migrations, incremental library
   scanner, browse and search API, streaming with range requests, web app shell
   (header, player, three themes in light and dark, German and English).
2. **Users and playback** *(done)*: login and per-user profiles, play queue, play history and likes,
   on-demand transcoding (Opus/AAC), pre-scaled cover images, virtualized lists.
3. **Metadata** *(done)*: MusicBrainz matching, covers from the Cover Art Archive and fanart.tv
   (clean first); artist biographies and photos from Wikipedia and fanart.tv; artist and album
   pages with rich data; lyrics (embedded tags, `.lrc` files next to the audio, and LRCLIB
   as an online source; time-synced lyrics scroll along in the player).
4. **Discovery v1** *(done)*: similarity graph from ListenBrainz, Last.fm and local listening, song and artist radios,
   daily mixes and a discovery mix, the discovery range control (stored per profile), "why this?" reasons.
   Weekly discovery of music outside the library (request button, no previews) and the release radar arrived with milestone 6.
   Web playlists with discoveries mixed in (a per-person setting, a switch per playlist) followed.
5. **Subsonic API** *(done)*: OpenSubsonic-compatible endpoints for mobile apps, with app passwords, search, stars,
   playlists (mixes included), play queue, lyrics, and the discovery radio behind the apps' "instant mix" buttons.
6. **Acquisition** *(done, slskd optional)*: Prowlarr search, qBittorrent/SABnzbd, importer, requests and quotas, new releases of monitored artists, quality upgrades, the release radar, weekly discovery outside the library, and cleanup of names, tags, covers and orphaned lyrics of the existing library. Still optional: slskd (Soulseek) as an additional source, not implemented yet.
7. **Extras**: audio analyzer (embeddings, BPM, key), Spotify taste import, smart
   playlists, offline PWA, the Android app with Android Auto (prototype, see [android.md](android.md)).
