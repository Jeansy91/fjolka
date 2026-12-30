# Metadata, covers and lyrics

This page shows where Fjolka gets covers, artist information, similar music and lyrics, what it sends out and how you correct the result. Most settings are under **Administration › Library**.

## What is looked up where

| What | Source | What is sent |
|---|---|---|
| MusicBrainz IDs | MusicBrainz | album titles and artist names |
| Covers | Cover Art Archive, fanart.tv | MusicBrainz IDs |
| Covers in the picker | also Apple Music | artist and album title |
| Biography | Wikipedia, found through MusicBrainz and Wikidata | IDs and article titles |
| Artist photo | fanart.tv, else Wikipedia | IDs and article titles |
| Similar artists and tracks | ListenBrainz (MusicBrainz IDs), Last.fm (artist and track names) | see left |
| Lyrics | LRCLIB | title, artist, album, length |

`FJOLKA_METADATA_ONLINE=false` switches the online lookups off. Lyrics have their own switch, `FJOLKA_LYRICS_ONLINE`. `FJOLKA_APPLE_MUSIC=false` removes Apple Music. See [Configuration](configuration.md).

## MusicBrainz matching

Music without MusicBrainz IDs in its tags is matched after each scan. Only confident matches are taken. IDs from your tags are never overwritten. MusicBrainz allows one request per second, so a large library takes hours the first time.

The **Metadata** card shows how many albums and artists are matched. **Match with MusicBrainz** starts a run, **Retry unmatched** looks again at the failures (otherwise they are retried after 30 days).

## Keys

- **fanart.tv** (extra covers and artist pictures): set `FJOLKA_FANARTTV_KEY` in `.env` and restart. Your `compose.yaml` must pass it to the fjolka service.
- **Last.fm** (more similar music): create a free key at `last.fm/api/account/create` and paste it into **Last.fm API key** in the **Discovery** card. It can also be set as `FJOLKA_LASTFM_KEY`. The stored key wins.
- **ListenBrainz** needs no key.

## Covers

Under **Cover art** choose **Which covers to use**:

- **Prefer without logo** (default): an online cover known to have no Parental Advisory logo wins. Else your own cover stays. An album without one gets the best online cover.
- **Fill gaps:** your covers, online ones only where there is none.
- **Music folder only:** nothing is downloaded.

"Known to have no logo" comes from the text notes at the source, not from looking at the picture. A cover that says nothing about it is unknown. To find and remove logos in pictures, see [Cover check and retouch](cover-check.md).

**Maximum cover size** limits downloaded covers. **Shrink existing covers** applies it to earlier downloads. Covers in your music folder stay unchanged.

### Choose or upload a cover

Open the album page and use the button on the cover, **Change cover**. You see covers from your music folder, the Cover Art Archive, fanart.tv and Apple Music, marked **No logo** or **Parental Advisory** where known.

- Pick a cover, or **Upload a picture** (JPEG, PNG or WebP, up to 20 MB).
- A cover you choose or upload stays until you select **Automatic**.

### Make a cover square

For a cover that is not square, use **Make square** on the same button. Choose **Crop** (drag and zoom to the section you want) or **Stretch**. The files in the music folder stay unchanged. The function is also in the cover check and the import history.

## Lyrics

For each song Fjolka uses the first of these:

1. a `.lrc` file next to the song,
2. lyrics in the tags,
3. LRCLIB. The answer is remembered; "nothing found" is asked again after 30 days.

Imported downloads also get a `.lrc` file, so the lyrics stay with your music.

## Artist information and artist files

Biographies (German and English) and photos are fetched after matching.

Fjolka also reads `artist.nfo` and pictures such as `folder.jpg` in your artist folders, like Jellyfin and Kodi. Your files win over online data. In the **Artist files** card you can switch on **Create missing files** and choose the **Biography language**. It needs a writable music folder and never changes an existing file. **Sync now** runs it at once. Details: [Artist files](../artist-files.md).

## Renamed artists

Some artists change their name, such as Eskimo Callboy, now Electric Callboy. Fjolka shows them as one artist, in the web app, in Android Auto and in Subsonic apps, and finds them by either name. It recognises them by their MusicBrainz ID and the names MusicBrainz knows for them.

This happens by itself after a scan and once the artist information has been fetched. Your files and their tags are not changed. It needs the online lookups; with `FJOLKA_METADATA_ONLINE=false` no names are fetched from MusicBrainz.

## Similar music

The **Discovery** card builds a graph of similar artists and tracks from ListenBrainz, Last.fm and what people on your server listen to. It updates by itself every few hours; **Check now** starts it at once. Radios and mixes use it. Without online lookups only your listening history counts.
