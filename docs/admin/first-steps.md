# First steps

You have created the admin account. This page is a short round through the settings that matter in the first hour.

## Watch the first scan

Open **Administration › Library**. It shows the number of artists, albums and songs, and the progress of the scan. New and changed files are found again every hour. **Scan library** starts a scan right away.

A large library takes a while the first time. If nothing appears, see [Troubleshooting](troubleshooting.md#the-library-stays-empty). How scanning works is in [Music library and scanning](library.md).

## Let Fjolka match your music

In the card **Metadata**, Fjolka matches albums and artists with MusicBrainz. This gives it covers, artist information and similar artists. It starts after a scan by itself; **Match with MusicBrainz** starts it by hand. MusicBrainz allows one request per second, so thousands of albums take hours. You can use Fjolka meanwhile.

If you do not want online lookups, set `FJOLKA_METADATA_ONLINE=false`, see [Configuration](configuration.md#online-services).

## Choose your covers

In the card **Cover art**, choose which covers to use:

- **Music folder only**: nothing is downloaded.
- **Fill gaps**: online covers only for albums without one.
- **Prefer without logo**: covers known to have no Parental Advisory logo win.

More in [Metadata, covers and lyrics](metadata.md).

## Improve discovery (optional)

Radios and mixes work from your own listening. With a free Last.fm key, Fjolka also finds similar artists there. Enter it in the field **Last.fm API key** in the card **Discovery**.

## Decide about artist files (optional)

In **Artist files**, the switch **Create missing files** writes `artist.nfo` and artist images into your music folder, so that Jellyfin and Kodi can share them. This needs a writable music folder. See [artist-files.md](../artist-files.md).

## Add the others

Go to **Administration › People** and press **Add person** for everyone in the house. Each person gets their own likes, history and mixes. See [People and permissions](users.md).

## Set up new music (optional)

1. Decide who may request what under **Administration › Requests**, see [Requests and new releases](requests.md).
2. Connect Prowlarr and a download client under **Administration › Downloads**, see [Downloads](downloads.md). This needs a writable music folder and a downloads mount.

## Before you share the address

- Put HTTPS in front of the server if it is reachable from outside: [Reverse proxy and HTTPS](reverse-proxy.md).
- Make your first [backup](backup-and-updates.md).
- For mobile apps, each person creates their own app password under **Settings › Apps**, see [Mobile apps](../user/apps.md).
