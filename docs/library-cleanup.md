# Library cleanup ("Bibliothek aufräumen")

Administration, **Bibliothek aufräumen** (admin only) applies the rules of the importer to files that are in the library already: names, tags, lyrics, cover, stray files.
The principle is **preview first**: a scan only reads and writes a plan into the database; files change only when an admin clicks "Anwenden", and the last run can be undone.
Code: `internal/cleanup`, API `internal/api/cleanup.go`, UI `web/src/components/admin/CleanupSection.svelte`, tables from migrations `0018_library_cleanup.sql`, `0030_original_year.sql` and `0042_cleanup_case_renames.sql`.
The rules come from the import settings (template, replacement table, tag removal list, cover mode, see [acquisition.md](acquisition.md)), so the importer and the cleanup always agree.

## Categories

| Category | Finding | Apply |
|----------|---------|-------|
| Dateinamen (`rename`) | File or folder differs from the template (`NN Title`, folder with the artist's *current* MusicBrainz name, see below) | Moves the file; `.lrc`, cover and other files of the folder follow when all audio left it; plays, likes, playlists stay (the path in the database is updated); empty old folders go |
| Tags ergänzen (`fill`) | `ORIGINALDATE` or `ORIGINALYEAR` is missing and known, or a value sits under another spelling (`ORIG YEAR`, `DISC`, ...) and the standard tag is missing | Adds the tags, existing values are never overwritten; the only tags removed are the spellings carried over |
| Tags entfernen (`tags`) | Tags from the removal list (or unknown ones when enabled), and other spellings of standard tags | Rewrites the tags; other spellings move to the standard tag; lyrics are written to `.lrc` first |
| Doppelte Tags (`containers`) | More than one tag container (ID3v1, APE, two ID3v2, ...) | Leaves exactly one (ID3v2.4 for MP3) |
| Songtexte (`lyrics`) | Lyrics only in the tag, no `.lrc` | Writes `<name>.lrc`; the tag text is removed by "Tags entfernen" |
| Cover (`cover`) | Cover per the cover mode missing or different (only with "Auch Cover prüfen") | Writes `cover.jpg` and/or embeds it |
| Verwaiste Dateien (`orphans`) | `.lrc` (and `.txt` starting with a track number) without a matching audio file in the folder | Moves to the trash |
| Leere Ordner (`folders`) | Folders without any audio or other file below | Removes them |

Deleted data is not possible: orphans go to `.fjolka-trash/<run>` inside the library (ignored by the scanner); **Papierkorb leeren** deletes it for good, after a confirmation.
Lyrics rows in the database cannot become orphans: they cascade with their track.

## Case of names, interrupted renames

On a mount that ignores case (a Windows drive) `a` and `A` are one entry. A change of case renames directly and, where that does nothing, in two steps through a temporary name; a folder is renamed once per run. A folder with an open file can't be renamed there (`in_use`).
The intent of every rename is stored in `cleanup_renames` first, and the next start finishes or reverts what a dying server left, before the library is scanned. Lyrics files (`.lrc`, `.txt`) follow their audio file and are never overwritten.
Renames that block each other (02 → 01, or two files swapping names) are ordered or go through a temporary name.

## Duplicates

A rename finding is a duplicate when another file has the target name (`exists`) or the target folder holds the title in another audio format (`other_format`). Duplicates are listed under "Doppelt" and are not part of "Alle anwenden".
The admin keeps one file; the other goes to the trash with its lyrics (which move to the kept file when it has none). Likes, plays, playlists and ratings move to the kept track (`internal/trackdata`), and the kept file takes the target name, keeping its extension.
Files whose lengths differ by more than 3 seconds are only settled one by one, after a confirmation. Undo brings back file, track and the data as it was; fetched lyrics and playlists you edited since stay as you left them, mixes and similarity are rebuilt.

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

`POST /api/cleanup/scan` starts a background scan at low priority. It works in phases (names, years, tracks, folders), reads tracks in keyset batches of 200 ordered by id and stores the position in the same transaction as the findings.
Memory stays flat, so 70,000 tracks on a Raspberry Pi 5 are fine: the scan can be **paused**, and after a restart a running scan is marked paused and **resumed** where it stopped, without duplicate findings.
Progress (phase, done of total, skipped) is shown in the UI. Files outside the library, missing or unreadable ones are skipped and counted. The scan never changes a file.
A finding is a snapshot: after changing the import settings, scan again.

## Apply and undo

- "Alle anwenden", "Auswahl anwenden" or per category; single findings can be ignored (and restored) under "Ignoriert".
- Before applying, the library scanner is held back (`Scanner.Hold`) so it cannot see half-moved files and drop tracks; an apply waits for a running scan and vice versa.
- Safety is the importer's: regular files only (no links), the real parent folder must be inside the library, nothing is overwritten (link then remove, no rename over an existing file), tags are written to a temporary copy that is verified, then renamed.
  A failure marks that finding `failed` with a reason and the run goes on.
- Every step is logged in `cleanup_undo`. **Rückgängig machen** reverts the last finished run: renames, written lyrics files, trashed files, removed folders, removed tags (written back from the log) and added tags (removed again, unless their value changed since).
  Not undoable: embedded cover changes and the removal of duplicate containers.
- After "Tags entfernen" the lyrics findings of the same track are settled (`with_tags`), because the `.lrc` was written by that step.

## Limits

The empty-folder count can be stale after renames until the next scan (apply reports such findings as skipped). Leftover files of a folder (cover, `.lrc`) only follow when every audio file of it moved to the same target folder.
The `.txt` rule is a heuristic (track number at the start of the name, audio present). Apply needs a writable library (`library_not_writable` otherwise).

## API (admin)

`GET /api/cleanup` (status, counts, last run, trash), `POST /scan {checkCover}`, `/scan/pause`, `/scan/resume`, `GET /items?category&status&offset&limit`, `POST /ignore {ids, ignore}`,
`POST /apply {category, ids}` (no ids: all pending, without duplicates), `GET /items?category=rename&status=duplicate` (both files compared), `POST /duplicates {ids, keep, differentLength}` or `{from, to, keep}`, `POST /undo`, `POST /trash/empty`. Errors: `busy`, `scan_running`, `library_not_found`, `library_not_writable`, `nothing_to_do`.
