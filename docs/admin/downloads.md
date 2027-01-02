# Downloads

This page takes you from nothing to the first imported album. Fjolka searches albums through Prowlarr, sends them to qBittorrent (torrents) or SABnzbd (Usenet), and files the finished download into your library.

![Administration, Downloads: Prowlarr and download clients](../screenshots/admin-downloads.png)

You need a running Fjolka (see [Installation](installation.md)), Prowlarr with at least one indexer, and qBittorrent or SABnzbd or both. All settings are under **Administration › Downloads**. Only admins see it.

## 1. Mount the folders

Fjolka must write to the music folder and read the download folder. It runs as user 1000 in the container.

In this example all three containers see the same files under different paths:

| Folder on the host | qBittorrent sees | SABnzbd sees | Fjolka sees |
|---|---|---|---|
| `/srv/downloads/torrents` | `/data` | not mounted | `/downloads/torrents` |
| `/srv/downloads/usenet` | not mounted | `/sab` | `/downloads/usenet` |
| `/srv/music` | not mounted | not mounted | `/music` |

Only the volume lines are shown. Keep the rest of your services as they are.

```yaml
services:
  fjolka:
    volumes:
      - /srv/music:/music            # no ":ro", imports write here
      - /srv/downloads:/downloads
      - cache:/cache
  qbittorrent:
    volumes:
      - /srv/downloads/torrents:/data
  sabnzbd:
    volumes:
      - /srv/downloads/usenet:/sab   # completed folder: /sab/complete
```

Then:

1. Give user 1000 write access to the music folder. Give it read access to the downloads, and write access if you use **Moving** (the default for Usenet).
2. Restart with `docker compose up -d`.

Fjolka reads downloads only below `FJOLKA_DOWNLOADS_DIR` (default `/downloads`). If your folders are somewhere else, set it in the `environment` of the fjolka service. Separate several folders with `:`, for example `/downloads/torrents:/downloads/usenet`.

## 2. Connect Prowlarr

1. In Prowlarr, copy the API key. You find it under **Settings › General › Security**.
2. In Fjolka, fill in **Address**, for example `http://prowlarr:9696`, and **API key**.
3. Keep **Search through Prowlarr** on.
4. Press **Test connection**. A good answer names the number of indexers and how many are enabled.
5. Press **Save**.

Fjolka searches the audio category (3000), at most one request per second.

## 3. Add the download clients

Press **Add client** and pick the **Kind**.

| Field | qBittorrent | SABnzbd |
|---|---|---|
| **Address** | `http://qbittorrent:8080` | `http://sabnzbd:8080` |
| Login | **User name** and **Password** of the Web UI | **API or NZB key** |
| **Category** | `fjolka` | `fjolka` |
| **Path in the download client** | `/data` | `/sab` |
| **Path in Fjolka** | `/downloads/torrents` | `/downloads/usenet` |

- **SABnzbd key:** you find both keys under **Config › General** in SABnzbd. Use the **API key**. The NZB key can only add downloads: Fjolka then shows no progress and deletes nothing in SABnzbd. In that case also fill in **Completed folder**, as Fjolka sees it, including the category folder, for example `/downloads/usenet/complete/fjolka`. The field appears after **Test connection** has recognised the NZB key.
- **Category:** create the category `fjolka` in SABnzbd. **Test connection** warns if it is missing. It does not check the category in qBittorrent.
- **Download folder (optional)** (qBittorrent only): the folder new torrents go to, as qBittorrent sees it. Empty uses qBittorrent's default. That default must lie inside the mapped folder.
- With several clients of one kind, the lowest **Priority** number is used first.

Press **Test connection**, then **Save**.

## 4. Understand path mapping

A client reports where it saved a download, in its own words. qBittorrent says `/data/Artist - Album`. Fjolka has no `/data`. The mapping replaces the client's part:

```text
/data/Artist - Album      what qBittorrent reports
/data  ->  /downloads/torrents
/downloads/torrents/Artist - Album      what Fjolka reads
```

- Fill in both paths or none.
- The path in Fjolka must lie inside `FJOLKA_DOWNLOADS_DIR`.
- If the client and Fjolka see the same path, you need no mapping.
- **Test connection** tells you if Fjolka cannot find or read its side.

## 5. Check the quality profiles

A profile lists the allowed formats, best first. Two exist at the start: "Verlustfrei bevorzugt" (the default, lossless and good MP3) and "Nur verlustfrei" (lossless only). Under **Quality profiles** you can change them or add your own:

- **Good enough from:** formats above this one do not rank higher.
- **Minimum seeders**, **Preferred words**, **Ignored words**.
- **Size limit** (usual by default): how large a release may be. A slider shows the size in GB, up to no upper limit, and the form lists the size per album for each allowed format. Without an upper limit, a download can also contain more than the album.
- **Prefer explicit editions** (on by default): releases marked clean, edited or censored are taken only when nothing else exists.
- **Look for upgrades** (off by default): albums below the cutoff are searched again and replaced.

See [quality profiles](../acquisition.md#quality-profiles) and [scoring](../acquisition.md#scoring).

## 6. Choose how files are imported

Under **Import**, check that the two status lines say the library is writable and the download folder is readable.

| Mode | What happens | Default for |
|---|---|---|
| **Copying** | The download stays. Torrents keep seeding. | torrents |
| **Moving** | Files are copied, then removed from the download folder. A torrent loses its files. | Usenet |
| **Hard link** | No extra space. Works only if the tags already fit and both folders are on one mount. Otherwise Fjolka copies. | |

> **Note:** Two separate Docker volumes, as in the example above, are two mounts, so hard links are not possible there. For hard links, mount one parent folder, for example `/srv/data:/data`, and set `FJOLKA_MUSIC_DIR=/data/music` and `FJOLKA_DOWNLOADS_DIR=/data/downloads`. Decide this before the first scan: a new library path makes Fjolka see all songs as new.

Other settings on the same card:

- **File names:** the template. The default gives `Artist/Album (1997)/01 Title.flac`, and `2-03 Title.flac` for several discs. The preview shows the result while you type. **Replacement characters for file names** covers `?`, `:` and the like.
- **Save the cover:** **In the files** (default), **In the album folder** (`cover.jpg`) or both.
- **Remove these tags:** download leftovers that are removed on import.
- **Remove from the client after the import** (off by default): for Usenet downloads and moved torrents, with their files. Copied torrents are never removed.
- **Delete from the SABnzbd history after the import** (off by default): deletes the history entry for good. Needs the API key.
- **Delete incomplete downloads automatically** (on by default): see [What waits for review](#what-waits-for-review).

When Fjolka gives up on a finished Usenet download (incomplete, discarded, cancelled with files and the like), it deletes the job folder itself, because SABnzbd doesn't. The download folder must be writable for Fjolka for this.

## 7. Get the first album

1. Open **Requests**, search an album and press **Wish** or **Request** (see [Requests](requests.md)).
2. **Being searched** on the **Albums** tab shows the search. To choose a release yourself, open the **⋯** menu, press **Search manually**, then **Download**. **Download anyway** takes one that was rejected.
3. **On the way** shows the progress.
4. When the download is done, Fjolka imports it. It looks for finished downloads every 30 seconds while something is running.
5. The status turns to **In the library**.

## What waits for review

An import runs by itself only if every track has a file, every file has a track, the number of discs fits and the match is at least 80 %. An album that is already in your library, a file that exists already, or an unreadable file also stops it. Fjolka never overwrites a file.

If Fjolka picked the release itself and songs of the album are clearly missing, it deletes the download with its files, blocks the release for this album and tries the next one. If only incomplete ones turn up, the album shows **Only incomplete ones found** and is searched again once a day. To decide yourself, switch off **Delete incomplete downloads automatically** under **Import**.

If a release Fjolka picked does not fit for another reason, it is set aside and the next one is tried, up to five. Releases you picked yourself always wait for you. Everything that needs you appears under **Requests**, **Waiting for you**. **Review** shows the reasons and a track-by-track comparison:

- **Import with this release:** takes what fits.
- **Find another release:** compare with a different MusicBrainz release.
- **Check again:** for example after you fixed a path mapping.
- **Discard:** blocks the release, deletes it with its files and searches again.

A release that fails to download is blocked and the next one is tried. After three failures the album is marked failed until you press **Search again**.

A Usenet release that SABnzbd can't complete counts as broken: it stays blocked, also from other indexers and after **Search again**. These don't count towards the three failures; after every five of them the search pauses for a while instead. If that happens often, check your news server.

Failed, cancelled and discarded downloads are always deleted from SABnzbd for good. **Remove from the client after the import** deletes imported downloads for good too, from the history and its archive. **Delete from the SABnzbd history after the import** deletes only the entry and leaves the files. If SABnzbd is still processing a job or doesn't answer, Fjolka tries again later. When you switch one of the two on, earlier imports are cleaned up as well. If SABnzbd archives finished jobs by itself, Fjolka still finds them there. If SABnzbd pauses a download of Fjolka as a duplicate, Fjolka resumes it.

## Look back at imports

- **Requests**, tab **History**, **Downloads:** the downloads of the last 7 days with files, cleaned tags, cover and lyrics of each import.
- **Administration › Import history:** the covers of everything new, to tick off or replace. See [Cover check and retouch](cover-check.md#import-history).

## If something does not work

| Symptom | Check |
|---|---|
| Test says the key or password was refused | Copy it again. After you change an address, you must enter the secret again. |
| "Fjolka can't find the download folder" | Path mapping and volumes. |
| Library not writable | Remove `:ro`, give user 1000 write access. |
| Nothing is found | Indexers in Prowlarr, the quality profile, **Search manually** to see why releases are rejected. "Too large" is changed with the profile's **Size limit**. |

More in [Troubleshooting](troubleshooting.md) and the [download reference](../acquisition.md#downloads). For music that already lies in the download folder, see [Old music in the download folder](leftovers.md).
