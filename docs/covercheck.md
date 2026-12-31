# Cover check

The cover check looks at the cover every album shows right now and flags covers that are not
clean, so that an admin can fix them. It is part of the server, needs no extra service and
**never changes a cover or a file**. It only fills a review queue in the admin settings.
Fixing is up to you: pick another cover, restore the original after a retouch, or run the
[retouch](retouch.md) feature.

## What is checked

The image checked is exactly what the cover endpoint serves: the stored cover in the artwork
cache (downloaded or retouched) if there is one, else the folder image, else the picture
embedded in an audio file (which of the two the library uses: [folder images](#folder-images)). JPEG, PNG and WebP are read; images above 50 megapixels or 20 MiB are
reported as failed instead of being decoded.

| Issue | Severity | Value | When |
|-------|----------|-------|------|
| `low_resolution` | problem | shorter side in px | shorter side below the minimum size (setting, default 500, range 200 to 3000) |
| `upscaled` | problem | estimated real size in px | image of 600 px or more that looks enlarged 2x or 4x (the finest detail is interpolated) |
| `jpeg_quality` | problem below 60, hint below 75 | estimated quality | JPEG whose quantisation table is an IJG table scaled to a low quality; tables of other encoders are skipped |
| `blocky` | hint | blockiness ratio | visible 8x8 blocks (step across block edges over step inside blocks above 1.5), for JPEGs below quality 75 and for images of unknown history with a size divisible by 8 (PNG and WebP only above 2.2, because minimalist art reaches 1.7 by chance) |
| `not_square` | hint | width / height | aspect ratio more than 2 % away from 1 |
| `border` | problem | depth in % of the side (largest) | the margin of a scan or photograph: a plain white, grey, black or beige colour reaches at least 1.5 % (and less than 20 %) into the image on at least two sides, ending in a straight, sharp edge |
| `skewed` | problem | angle in degrees (positive = clockwise) | the straight edges of the border lean the same way by 0.7 degrees or more |
| `parental_advisory` | problem | detector score | the retouch feature found the logo on this cover |

The border and skew checks work on a copy scaled down to 512 px. The background colour is
taken from the outer pixels of each side and followed inwards, tolerating noise and slight
gradients. They report nothing for flat covers, when the background covers more than 55 % of
the image (minimal designs), when the edge is not one plain colour, or when the "border" is a
large area of the design. Black or white borders only count if the interior differs clearly.

Many covers have a frame or a plain background by design. These are left alone, so nothing is
reported when:

- a figure or lettering reaches into the plain ground, which makes an edge ragged;
- on one side the plain colour goes more than 2 % deep without ending in a straight, sharp edge;
- all four sides have a straight border of about the same width (a scan is rarely that exact);
- an edge is not quite straight (cut paper is);
- the margin has a strong colour such as red or yellow;
- type or a logo stands in the margin (the background returns behind it on more than 30 % of
  the lines).

The price is that some real margins are missed, for example one that is equally wide on all
four sides and not skewed. Glare, stickers and other logos are not detected.

`parental_advisory` uses the results of the retouch feature. If a retouch service is
configured and reachable, a cover without a result is sent to its detection (nothing is
painted) before it is judged; covers already known to be free of the logo are skipped, like the
retouch job does. Without that service only findings that are already stored are shown.
Results are remembered with the version of the detector that gave them; once the service
reports a newer one, the check and the retouch scan look again at covers without a logo and
at automatic findings, so false ones disappear. A proposal stays if the logo is found at
about the same place again. Boxes drawn by hand and accepted or rejected covers stay as
they are.

Which edition of the audio a cover belongs to (explicit, clean) is no issue: it says nothing
about what the picture shows.

Thresholds are chosen to be conservative: a wrong flag costs an admin more than a miss. They
are named constants in `internal/covercheck`.

## Folder images

The library scanner chooses the local cover once per folder:

1. Folder images are ranked by name: `cover`, `folder`, `front`, `album`, `albumart`, then
   names starting with `albumart`, then any other image (which may be a back cover).
2. The best ranked image is used if its shorter side is at least 500 px (fixed, not the
   minimum size setting) or cannot be read.
3. A smaller one, typically a Windows Media Player leftover (`Folder.jpg`,
   `AlbumArtSmall.jpg`, `AlbumArt_{GUID}_Large.jpg`), is compared with the other named
   images and with the art embedded in the audio files of the folder (the first of up to
   three files in name order that has art). The largest shorter side wins; on a tie the folder
   image does.

A folder without images uses embedded art. For an album spread over several folders, a small
folder image loses against the covers of the other folders. Nothing is deleted or changed on
disk. The review queue names the file a flagged cover comes from.

## Review queue

Admins find the flagged albums under Administration, Cover check. Problems come first, then hints. Each entry
can be checked again, ignored or unignored. An ignored album stays ignored while its cover
stays the same; a new cover (or a changed file) is checked again from scratch.

Entries with `not_square` or `border` offer "Make square": keep a section of the
cover or stretch it (also behind the button on the cover of an album, and in the import review). The files in the music
folder stay unchanged.

## Import history

Administration, Import history lists what came into the library, newest first, so that you can
look at the new covers and tick them off. It has nothing to do with the flags of the review
queue: every album is listed, also one without a cover.

There is one entry per album, with its latest import:

| Kind | Meaning | Time |
|------|---------|------|
| `download` | a download was imported | when the files were placed in the library |
| `upgrade` | the imported download replaced an older copy | the same |
| `folder` | imported from the downloads folder ([old music](acquisition.md#old-music-in-the-downloads-folder)) | when it was imported |
| `added` | no such import: the scanner found the album | when the album was added |

The history is derived from the stored imports, so it covers imports of the past too. Imports
are matched to albums by their MusicBrainz release group; an album without one counts as
`added`. Albums of kind `added` are only listed on request.

A tick belongs to the cover you saw. An album is open again when its cover changes or when it
is imported again. Shrinking the stored covers does not reopen anything, because the picture
stays the same. A cover that changed while you looked at it cannot be ticked off.

Both endpoints are admin only.

- `GET /api/import-history`: `state` (`open`, the default, `done` or `all`), `days` (default
  30, `0` for everything), `added=true` to include albums without an import, `limit` (default
  50, at most 200) and `cursor` (the `next` of the previous page). It returns `items`, `next`,
  `total` (albums in that state) and `counts` (`open` and `done` for the same `days` and
  `added`). Size, format, source and issues of an item come from the cover check and are empty
  until it has looked at the current cover; issues are also empty for an ignored result.
- `POST /api/import-history/review` with `{"items": [{"albumId": 1, "rev": 0}], "reviewed":
  true}` (1 to 500 items) answers `{"applied": [ids]}`. Ticking applies only where `rev` is
  still the album's cover revision. `"reviewed": false` removes the ticks, whatever the `rev`.

## When it runs

- After every library scan and after the artwork job finishes.
- On demand (`POST /api/covercheck/run`, or for one album `POST /api/albums/{id}/covercheck`).

The job is incremental. Every result stores a fingerprint of the image: the cover revision
(`albums.art_rev`) plus path, size and modification time of the file it was read from. An
album is checked again only when the fingerprint changed, when the checks changed (a new
`checkerVersion`), when a failed check is more than a day old, when the minimum size moved
across the image's size, or when the retouch feature found a logo since. Finding the due albums
takes one stat call per album.

The minimum size takes effect on the next run. A cover whose retouch result appears while no
cover changes is picked up on the next run too; albums checked before a retouch service was
connected are looked at for logos only when their cover changes.

## Performance

The job runs sequentially, one album at a time, on the CPU only. On a development machine a
1500x1500 JPEG takes about 50 ms (decoding is more than half of it) and a PNG of the same size
about 80 ms, with a few MB of memory. For a library of 7,000 albums the first run therefore
takes a few minutes, later runs only touch changed covers. Raspberry Pi 5 numbers are not
measured yet.

## API

All endpoints are admin only. `GET /api/covercheck/status` returns the progress of the job, the
counts of the review queue, the number of flagged albums per issue and the settings.
`GET /api/covercheck/albums` lists results (`status`, `severity`, `issue`, `limit`,
`offset`), `PUT /api/covercheck/settings` sets `minSize`. Per album: `GET`, `POST`,
`POST .../ignore` and `POST .../unignore` on `/api/albums/{id}/covercheck`.
