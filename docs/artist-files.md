# Artist files (artist.nfo and images)

Fjolka can share what it knows about an artist with [Jellyfin](https://jellyfin.org), Kodi and
other players through files in the artist folders of your music library, and it uses the files
that are already there.

```text
music/
  Björk/              artist folder
    artist.nfo        biography, MusicBrainz ID, genres
    folder.jpg        artist picture
    backdrop.jpg      background picture
    Debut (1993)/
    Post (1995)/
```

## Which folder is the artist's

- A folder above the artist's tracks that is named like the artist. Sort names
  ("Beatles, The") and names with characters that file names can't hold are recognised.
- Else the common folder of the artist's albums, if it holds at least two of them and nothing
  by anybody else.

The music folder itself is never an artist folder, and "Various Artists" gets none. Artists
whose folder can't be told for sure are left alone.

A folder that directly holds songs is treated like an album folder as far as pictures go:
`folder.jpg` there is an album cover, so Fjolka neither reads nor writes artist pictures in it.
The `artist.nfo` is used all the same.

## What is read

Reading is always on and needs no internet connection. It happens after each library scan.

| File | Taken from it |
|------|---------------|
| `artist.nfo` | biography, MusicBrainz artist ID (only for an artist without one, and only if the name in the file fits), genres |
| `folder`, `poster`, `cover`, `jacket`, `default` or `albumart` (`.jpg`, `.jpeg`, `.png`, `.webp`, up to 12 MB) | the artist picture; the first name in this order wins |

A broken `artist.nfo` is reported in the log and counted, and left as it is.

## What wins

1. A biography in `artist.nfo` is shown instead of the Wikipedia summary.
2. A picture in the artist folder is shown instead of the fanart.tv or Wikipedia picture.
3. Remove the file, and the online text or picture comes back.

A MusicBrainz ID in the tags of your songs wins over the one in the NFO. Text and pictures that
Fjolka wrote itself don't count as yours: a Wikipedia biography keeps its source and license,
also after Jellyfin saved the file again.

## What is written

Writing is **off** until an admin switches it on under Administration, Library, because it puts files into your music folder.
The language of the biographies (German or English) is chosen with it.

Only missing files are created. **Fjolka never changes or replaces a file**, whoever made it.

- `artist.nfo`, if there is a MusicBrainz ID or a biography. A comment in it names the
  Wikipedia article the text is from and its license (CC BY-SA 4.0).
- `folder.<ext>`, the artist picture, if there is none under any of the names above.
- `backdrop.<ext>`, the fanart.tv background (needs `FJOLKA_FANARTTV_KEY`), if there is no
  `fanart` or `backdrop` image.

With online lookups on, the NFO of an artist with a MusicBrainz ID is written after the artist
was looked up, so it isn't half empty. A file you delete is written again at the next run; to
keep it away, switch writing off.

## The music folder has to be writable

The usual Docker setup mounts the music folder read-only, which is enough to read the files.
For writing, remove `:ro` from the music volume in your `compose.yaml` and make sure user 1000
may write there:

```yaml
    volumes:
      - ${MUSIC_DIR:-./music}:/music
```

While the folder is read-only, the status says so and nothing is written. If only single
artist folders belong to someone else (common on a NAS), Administration, Library says how many files could not
be created, and the log names the first one.

## Jellyfin and Kodi

Both read these files from the artist folder. In Jellyfin, local files win over its online
sources; refresh the metadata of the library to pick up new ones. If Jellyfin saves NFO files
itself, it may rewrite an `artist.nfo`; Fjolka reads the new version at the next scan.

## Library cleanup

When [library cleanup](library-cleanup.md) renames an artist folder, `artist.nfo` and the
artist images move along, and undo brings them back.
