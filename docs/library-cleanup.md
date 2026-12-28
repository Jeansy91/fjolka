# Library cleanup ("Bibliothek aufräumen")

Administration, **Bibliothek aufräumen** (admin only) applies the rules of the importer to files that are in the library already: names, tags, lyrics, cover, stray files.
The principle is **preview first**: a scan only reads and writes a plan into the database; files change only when an admin clicks "Anwenden", and the last run can be undone.
Code: `internal/cleanup`, API `internal/api/cleanup.go`, UI `web/src/components/admin/CleanupSection.svelte`, tables from migrations `0018_library_cleanup.sql`, `0030_original_year.sql`, `0042_cleanup_case_renames.sql`, `0043_album_singles.sql`, `0044_cleanup_harmless_containers.sql`, `0046_album_delete.sql` and migration 0050.
The rules come from the import settings (template, replacement table, tag removal list, cover mode, see [acquisition.md](acquisition.md)), so the importer and the cleanup always agree.

## Categories

| Category | Finding | Apply |
|----------|---------|-------|
| Dateinamen (`rename`) | File or folder differs from the template (`NN Title`, folder with the artist's *current* MusicBrainz name, see below) | Moves the file; `.lrc`, cover and other files of the folder follow when all audio left it; plays, likes, playlists stay (the path in the database is updated); empty old folders go |
| Singles (`singles`) | A single whose songs are all on an album, see [Singles and EPs](#singles-and-eps) | Moves the single to the trash; likes, plays, playlists and ratings move to the album's tracks |
| EPs (`eps`) | An EP whose songs are all on albums, see [Singles and EPs](#singles-and-eps) | As for singles |
| Tags ergänzen (`fill`) | `ORIGINALDATE` or `ORIGINALYEAR` is missing and known, or a value sits under another spelling (`ORIG YEAR`, `DISC`, ...) and the standard tag is missing | Adds the tags, existing values are never overwritten; the only tags removed are the spellings carried over |
| Tags entfernen (`tags`) | Tags from the removal list (or unknown ones when enabled), and other spellings of standard tags | Rewrites the tags; other spellings move to the standard tag; lyrics are written to `.lrc` first |
| Doppelte Tags (`containers`) | More than one tag container (APE, two ID3v2, ...), ID3v2.2 or repeated values, see [Tag containers](#tag-containers) | Leaves exactly one (ID3v2.4 for MP3) |
| Songtexte (`lyrics`) | Lyrics only in the tag, no `.lrc` | Writes `<name>.lrc`; the tag text is removed by "Tags entfernen" |
| Cover (`cover`) | Cover per the cover mode missing or different (only with "Auch Cover prüfen") | Writes `cover.jpg` and/or embeds it |
| Verwaiste Dateien (`orphans`) | `.lrc` (and `.txt` starting with a track number) without a matching audio file in the folder | Moves to the trash |
| Leere Ordner (`folders`) | Folders without any audio or other file below | Removes them |

Deleted data is not possible: orphans go to `.fjolka-trash/<run>` inside the library (ignored by the scanner); **Papierkorb leeren** deletes it for good, after a confirmation.
Lyrics rows in the database cannot become orphans: they cascade with their track.

## Tag containers

An MP3 whose only problems are an ID3v2.3 tag and an ID3v1 block is **not** a finding: ordinary players read both, and rewriting a large library for them moves hundreds of gigabytes. With any other problem in the same file (APE, several containers, repeated values, ID3v2.2) it is one, and then everything is fixed. ID3v1 in other formats and ID3v2 in FLAC are findings.
A file Fjolka rewrites anyway (import, tags, fill) still ends up with exactly one clean container. Migration 0044 moved the harmless findings of the plan that existed at the upgrade to "Ignoriert"; one that is put back there is applied like any other.

## Case of names, interrupted renames

On a mount that ignores case (a Windows drive) `a` and `A` are one entry. A change of case renames directly and, where that does nothing, in two steps through a temporary name; a folder is renamed once per run. A folder with an open file can't be renamed there (`in_use`).
The intent of every rename is stored in `cleanup_renames` first, and the next start finishes or reverts what a dying server left, before the library is scanned. Lyrics files (`.lrc`, `.txt`) follow their audio file and are never overwritten.
Renames that block each other (02 → 01, or two files swapping names) are ordered or go through a temporary name.

## Duplicates

A rename finding is a duplicate when another file has the target name (`exists`) or the target folder holds the title in another audio format (`other_format`). Duplicates are listed under "Doppelt" and are not part of "Alle anwenden".
The admin keeps one file; the other goes to the trash with its lyrics (which move to the kept file when it has none). Likes, plays, playlists and ratings move to the kept track (`internal/trackdata`), and the kept file takes the target name, keeping its extension.
One file can be kept for a single song, for everything between two folders, or for every open duplicate at once. Instead of one of the two sides, "recommended" keeps the better file of each pair: lossless before lossy, then bit depth and sample rate, or format and bit rate. At equal quality the file at the target name stays, also when the other is more than 10 % larger at nearly the same length (embedded covers make that difference, not the sound). The side is decided when the run gets to the item; a pair that can't be compared is left open.
Files whose lengths differ by more than 3 seconds are only settled one by one, after a confirmation. Undo brings back file, track and the data as it was; fetched lyrics and playlists you edited since stay as you left them, mixes and similarity are rebuilt.

## Singles and EPs

Fjolka may download a single as long as its songs are on no album. Once an album with them is in the library, the single goes. EPs follow the same rule in their own category. A single or EP is removable only when all of this holds:

- MusicBrainz calls its release group a Single, for the category `eps` an EP (unknown type: never).
- **Every** track is on an album of the same album artist; different tracks may be on different albums. A B-side, remix, live version or an edit of another length keeps the whole release.
- The album's type is Album (an EP never counts as an album), without the secondary types Live, Remix, DJ-mix, Demo, Interview, Spokenword, Audiobook, Audio drama or Mixtape/Street. Compilations and soundtracks count.
- The same song: same recording ID, or same title and artist; in both cases the lengths are at most 5 seconds apart. One album track serves only one track of the single or EP.
- Nothing gets worse: a lossless track needs a lossless one, and a clean version never replaces an explicit or unmarked one.

The files go to the trash, with its cover and other files of its folder; they never move to the album's folder. A folder with other music in it, and pictures and `artist.nfo` of an artist folder, stay.

**Preview:** the scan lists singles and EPs that are in the library, for the admin to apply (and undo like any run). It looks up release group types at MusicBrainz for releases and albums that would make a finding.

**Automatically after an import** (singles: on by default, setting `cleanup.singles_auto`; EPs: off by default, setting `cleanup.eps_auto`): the imported folder is queued (`singles_queue`, survives restarts) and checked: what the new album covers, and the new release itself when it is covered already. Older ones without a new album are only listed by the scan. While a scan or another cleanup job runs, the check waits.
Each removed single or EP is a run of its own (kind `auto`, category `singles` or `eps`) that can be restored until the trash is emptied; it doesn't affect undoing the admin's last run. A restored one, or one ignored in the current plan, is not removed automatically again. An EP somebody asked for (request, playlist import or "load anyway") is not removed automatically either; the plan still lists it.

Not loading such EPs in the first place is a separate setting, see [acquisition.md](acquisition.md#eps-that-are-on-albums-already).

## Deleting an album

Admins can delete an album from the library (menu "⋯" on the album page) and restore it under Administration, Clean up library. Its audio files go to `.fjolka-trash/<run>` with their lyrics files; cover and other files of a folder follow when no music is left in it (files of the artist stay). An artist with nothing else goes too.
Nothing is deleted for good until the trash is emptied. Until then the album can be restored with likes, dislikes, ratings, bookmarks, playlist and theme entries, plays and lyrics:

- A playlist entry returns to its place, or to the end of the list when something else is there by now. What people changed since stays.
- When the artist or album has been loaded again meanwhile, the restored songs join it. When a file of the same name is in the library again, the restore is refused (`already_there`) and nothing changes.
- A deletion or restore is all or nothing, also when the server dies in between (the next start takes a deletion back and finishes a restore).

The files of all tracks must be inside the library folder (`file_problem` otherwise); a file that is missing already is no obstacle. While an import of the album is being written, deleting answers `busy`.

**Not downloaded again:** the album's release group leaves the wanted list, its running downloads leave their client, and release checks, older albums of monitored artists, the weekly list, its automatic loading and playlist imports skip it (table `deleted_albums`). A request by a person, an import or a restore lifts that. An album without MusicBrainz release group can't be blocked. While another album of the same release group is in the library (two copies), nothing is blocked and it stays wanted.

## Original release year

File names use `{original_year}`, the year the album first came out. The scan determines it per album in the phase `years` and stores it in `albums.original_date`:

1. the first release date of the release group cached from MusicBrainz (`catalog_release_groups`),
2. else `ORIGINALDATE` / `ORIGINALYEAR` (any spelling) of the album's first track file,
3. else a MusicBrainz lookup of the release group (cached; at most 10 minutes per scan, not offline),
4. else unknown: the name uses the release year and "Tags ergänzen" has no date to add.

When the library holds two albums of one artist with the same title (two editions), each keeps its **own** release year in file names, so they are not merged into one folder.
`{bitdepth}` and `{samplerate}` come from what the scanner measured in the audio stream.

## Renamed artists

A band can change its name and keep its MusicBrainz ID (Eskimo Callboy, now Electric Callboy). Folder names use the **current** MusicBrainz name (`{albumartist_current}`), the tags keep the name credited on each release.
For the cleanup the current name is read from the cached `catalog_artists` table (30 days; a missing or old entry is looked up at MusicBrainz in a time-boxed first phase of at most 10 minutes; offline the credited name is used).
Old albums under `Eskimo Callboy/...` therefore get a rename finding into `Electric Callboy/...`; it is applied on click and undoable. Two releases of one MBID with different credits end up in one folder.

## Scan

`POST /api/cleanup/scan` starts a background scan at low priority. It looks at up to 4 files at a time (at most the number of CPUs), as most of the time on a network mount is waiting. It works in phases (names, years, tracks, folders; singles and EPs are found at the start of the last one), reads tracks in keyset batches of 200 ordered by id and stores the position in the same transaction as the findings.
Memory stays flat, so 70,000 tracks on a Raspberry Pi 5 are fine: the scan can be **paused**, and after a restart a running scan is marked paused and **resumed** where it stopped, without duplicate findings.
Progress (phase, done of total, skipped) is shown in the UI. Files outside the library, missing or unreadable ones are skipped and counted. The scan never changes a file.
A finding is a snapshot: after changing the import settings, scan again.

## Apply and undo

- "Alle anwenden", "Auswahl anwenden" or per category; single findings can be ignored (and restored) under "Ignoriert".
- Before applying, the library scanner is held back (`Scanner.Hold`) so it cannot see half-moved files and drop tracks; an apply waits for a running scan and vice versa.
- Safety is the importer's: regular files only (no links), the real parent folder must be inside the library, nothing is overwritten (link then remove, no rename over an existing file).
  A failure marks that finding `failed` with a reason and the run goes on.
- To rewrite tags, the file is copied once to `fjolka-cleanup` in the temporary folder (`/tmp`, or `TMPDIR`; not the cache folder, which may be on a slow mount too), edited and verified there, written once to a hidden name next to the original, synced and renamed over it. A file that changed in the meantime is left alone. The temporary folder needs room for two copies of each of up to 4 files; when it can't be used, the work is done next to the original.
- "Tags ergänzen", "Tags entfernen", "Doppelte Tags" and "Songtexte" work on up to 4 files at a time (at most the number of CPUs); the others one by one.
- A run that is stopped (the server shuts down) ends as failed; the findings it did not reach stay open. At the next start the hidden temporary files an interrupted run left next to its files are removed; only names that run can have used are looked at.
- A run that renamed files ends with a scan of the library. A run that settled duplicates reads only the folders of the discarded and the kept files (the whole library with more than 50 of them, or when a file lay directly in the library folder).
- A finding whose file is gone is skipped, not failed.
- Every step is logged in `cleanup_undo`. **Rückgängig machen** reverts the last run, also a stopped or interrupted one: renames, written lyrics files, trashed files, removed folders, removed tags (written back from the log) and added tags (removed again, unless their value changed since).
  Not undoable: embedded cover changes and the removal of duplicate containers.
- After "Tags entfernen" the lyrics findings of the same track are settled (`with_tags`), because the `.lrc` was written by that step. After "Tags entfernen" and "Tags ergänzen" the track's "Doppelte Tags" finding is settled as well, as the rewritten file has one clean container.

## Limits

The empty-folder count can be stale after renames until the next scan (apply reports such findings as skipped). Leftover files of a folder (cover, `.lrc`) only follow when every audio file of it moved to the same target folder.
The `.txt` rule is a heuristic (track number at the start of the name, audio present). Apply needs a writable library (`library_not_writable` otherwise).

## API (admin)

`GET /api/cleanup` (status, counts, last run, trash), `POST /scan {checkCover}`, `/scan/pause`, `/scan/resume`, `GET /items?category&status&offset&limit`, `POST /ignore {ids, ignore}`,
`GET /api/albums/{id}/deletion` (what would go), `DELETE /api/albums/{id}`, `GET /albums` (deleted ones), `POST /albums/{id}/restore`, `POST /apply {category, ids}` (no ids: all pending, without duplicates), `GET /singles`, `PUT /singles {auto}`, `POST /singles/{id}/restore`, `GET /eps`, `PUT /eps {auto}`, `POST /eps/{id}/restore` (the same shapes; each lists and restores only its own), `GET /items?category=rename&status=duplicate` (both files compared), `POST /duplicates {ids, keep, differentLength}`, `{from, to, keep}` or `{all: true, keep}` (`keep`: `source`, `target` or `recommended`; exactly one of the three selectors), `POST /undo`, `POST /trash/empty`. Errors: `busy`, `scan_running`, `library_not_found`, `library_not_writable`, `nothing_to_do`, `already_there`, `file_problem`.
