# Old music in the download folder

Download folders often hold albums that never reached your library. Fjolka finds them, matches them with MusicBrainz and lets you sort them in or delete them. It is under **Administration › Downloads folder**.

![Music found in the download folder](../screenshots/admin-leftovers.png)

## Before you start

- The download folder is mounted and listed in `FJOLKA_DOWNLOADS_DIR` (default `/downloads`), see [Downloads](downloads.md#1-mount-the-folders).
- Sorting in and deleting need write access to the download folder and the music folder for user 1000. Searching works read-only.
- Online lookups must be on.

## Search the folder

Press **Search the folder**. This changes nothing. Matching takes a few seconds per album, and you can leave the page. **Stop** and **Resume** control it. If MusicBrainz is busy, Fjolka keeps trying.

Folders that still change (unfinished downloads) are left out. **Search again** looks for new files.

## The views

| View | Meaning |
|---|---|
| **Sort in** | missing from your library and clearly recognised |
| **Better quality** | you have it, but this copy is better |
| **Already there** | in your library at least as good |
| **Unsure** | have a look: tracks missing or extra, poor match |
| **Not recognised** | search for the release yourself |
| **Audiobooks** | audiobooks and audio dramas are not sorted in |
| **In use** | used by a Fjolka download or a torrent in qBittorrent; left alone |
| **Ignored**, **In progress**, **Done**, **Trash** | as named |

## Act on entries

- **Sort in** or **Replace:** moves the album into the library like a finished download, with tags and names from your import settings. For many at once, select them or use **Sort in all**.
- **Check** or **Identify:** open an entry, see the files, search with **Artist and album, or a MusicBrainz link**, **Compare** and **Sort in like this**.
- **Delete:** moves the music to `.fjolka-trash` in the download folder. **Restore** brings it back. **Empty trash** removes it for good.
- **Ignore:** hides the entry until its files change.

Covers, `.nfo`, `.cue` and similar files of a sorted-in album go to the trash. Other files stay where they are.

## Safety

Nothing is moved without your click. Before moving, the files must be as the search saw them and not in use. If a torrent client cannot be reached, nothing is moved. Deleting duplicates checks the library again first.

More detail: [reference](../acquisition.md#old-music-in-the-downloads-folder).
