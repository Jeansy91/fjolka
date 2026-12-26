# Music library and scanning

This page explains how Fjolka reads your music folder, what it takes from your files and what to check when music is missing.

![Administration, Library](../screenshots/admin-library.png)

## The music folder

Fjolka reads one folder: `FJOLKA_MUSIC_DIR`, `/music` in Docker. Mount your music there:

```yaml
services:
  fjolka:
    volumes:
      - /srv/music:/music:ro
```

Read-only is enough to listen. Remove `:ro` if Fjolka should import downloads, tidy up files or write artist files. Then user 1000 needs write access.

Any folder layout works. `Artist/Album (Year)/01 Title.flac` is a good one, and it is what imports create.

## Scanning

A scan starts when the server starts, then every hour, and when you press **Scan library** under **Administration › Library**. Only new or changed files are read, so later scans are quick. Change the rhythm with `FJOLKA_SCAN_INTERVAL` (`0` switches the periodic scan off), see [Configuration](configuration.md).

The card shows the number of artists, albums and songs, and what the last scan added, changed and removed.

Read file types: MP3, FLAC, M4A, MP4, AAC, OGG, OGA, Opus, WAV, AIF, AIFF, WV, APE, WMA, MPC and DSF. Hidden files and folders (names starting with a dot) are skipped.

After a scan Fjolka goes on by itself: it matches music with MusicBrainz, looks for covers and artist information (see [Metadata](metadata.md)), reads artist files and runs the [cover check](cover-check.md).

## What Fjolka takes from your files

Tags are what counts, not file names. Fjolka reads title, artist, album artist, album, disc and track number, year, genre, compilation flag and MusicBrainz IDs.

- Albums are grouped by the MusicBrainz album ID. Without one, by album artist and title.
- A file without a title tag takes its file name. Missing names show as "Unknown Artist" or "Unknown Album". Compilations without an album artist go under "Various Artists".
- Covers come from images next to the songs (`cover`, `folder`, `front` and similar) or from the pictures inside the files. Details: [folder images](../covercheck.md#folder-images).
- Lyrics can lie next to a song as a `.lrc` file.

Well tagged files give the best result. A tagger such as MusicBrainz Picard helps before the first scan.

## Moving and deleting files

Fjolka knows a song by its path. If you rename or move a file yourself, Fjolka sees an old song gone and a new one, and likes, plays and playlist entries of the old one are lost. A change of upper and lower case only is kept. To rename without losing anything, use [Cleaning up the library](cleanup.md).

If the music folder is missing, for example a network share that is not mounted, the scan stops and removes nothing.

## When music is missing

1. Press **Scan library** and read the result on the card.
2. Check the file type and that the file is not hidden.
3. Check that user 1000 may read the folder.
4. Look at `docker compose logs fjolka`. Unreadable files are listed there.

See [Troubleshooting](troubleshooting.md).
