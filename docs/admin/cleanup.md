# Cleaning up the library

This page shows how to bring older files into the same shape as imported ones: names, tags, lyrics, covers, duplicates, singles and EPs. It is under **Administration › Tidy up**.

![Clean up library: old and new file names](../screenshots/admin-cleanup.png)

## Before you start

- The music folder must be writable for user 1000 (no `:ro` on the volume).
- Back up your music. Undo covers most changes, not all.
- The rules come from the import settings under **Administration › Downloads** (file names, tags to remove, cover mode). Set them first, see [Downloads](downloads.md#6-choose-how-files-are-imported).

## Check, preview, apply

1. Press **Check the library**. The check only reads and builds a plan. You can **Pause** and **Resume** it. Tick **Check covers too** if you want cover findings.
2. Open a category and look at **Before** and **After**.
3. **Ignore** what you do not want. Ignored entries are under **Ignored**.
4. Press **Apply all** or select entries and apply them. Confirm.

Files change only after you confirm. One exception: singles and EPs can be removed automatically after an import, see [Singles and EPs](#singles-and-eps). For singles this is on by default, for EPs only once you switch it on.

A finding shows the state at the time of the check. Check again after you change settings.

## What is checked

| Category | Finds | Undo |
|---|---|---|
| **File names** | files or folders that differ from the template | yes |
| **Singles** | singles whose songs are all on an album | yes |
| **EPs** | EPs whose songs are all on albums | yes |
| **Fill in tags** | missing original date and year, unusual tag spellings | yes |
| **Remove tags** | tags on your removal list | yes |
| **Doubled tags** | several tag blocks or repeated values in one file | no |
| **Lyrics** | lyrics only inside the tag, saved as `.lrc` | yes |
| **Covers** | missing covers per your cover setting | no |
| **Orphaned files** | lyrics files without a song | yes |
| **Empty folders** | folders without anything | yes |

Likes, plays and playlists stay when files are renamed. MP3 files that only have ID3v2.3 and ID3v1 tags are left alone.

## Duplicates

In **File names**, the filter **Duplicates** lists files that cannot be renamed because the title is at the target already, possibly in another format. Both files are shown with format, length and size.

- **Keep this one** keeps one file. The other goes to the trash. Likes, plays, playlists and ratings move to the kept one.
- **Keep the recommended one of all** keeps the better file of each pair: lossless before lossy, then the higher quality.
- Files with different length are probably different recordings. Decide each one yourself.

**Apply all** never touches duplicates.

## Singles and EPs

A single or EP is removed only if every song is on an album of the same album artist; the songs may be on several albums. A B-side, remix, live version or an edit of another length keeps the whole release. An EP never counts as an album. A lossless song is never replaced by a lossy one, and an explicit one not by a clean one. MusicBrainz must call the release a single or an EP.

Each finding shows the title, the artist, the folder and the album (or albums) the songs are on.

Each of the two categories has its own switch **Remove automatically after every import**, which does this for new imports without asking. For singles it is on by default; switch it off if you want to decide yourself. For EPs it is off until you switch it on. Requested EPs stay. What was removed is under **Removed automatically**; **Bring back** restores it.

Fjolka can also leave such EPs out when it loads new music, see [Requests and new releases](requests.md#new-releases-and-upgrades).

## Delete an album

1. Open the album, then the **⋯** menu, and choose **Delete album**. The dialog shows how many playlists and likes it affects.
2. Confirm. The files go to the trash.

Until the trash is emptied, you can bring the album back under **Deleted albums** on this page with **Restore**, with its likes, ratings, playlist entries and plays. Restoring is refused if a file of the same name is in the library again.

Fjolka does not download a deleted album again on its own, if the album was matched with MusicBrainz. Anyone can still request it, which lifts the block. Only admins can delete albums.

## Trash and undo

- **Undo** reverts the last run. Changes to covers and doubled tag blocks cannot be undone.
- Removed files go to `.fjolka-trash` inside the music folder. Nothing is deleted until you press **Empty the trash**. After that, neither undo nor **Restore** can bring them back.

## Network folders

- Tidying a library on a NAS share works but takes time. The check can be paused.
- To rewrite tags, Fjolka copies each file to the temporary folder of the server (`/tmp` or `TMPDIR`). It needs room for a few songs.
- On shares that ignore upper and lower case (Windows), a file that is open, for example playing, can block the renaming of its folder. Try again later.
- If the share is mounted read-only, the page says the folder is not writable.

Full rules: [Library cleanup](../library-cleanup.md).
