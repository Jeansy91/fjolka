# Admin guide

This guide is for the person who runs a Fjolka server. It covers installing it, setting it up for your household and keeping it healthy. How to use the app itself is in the [user guide](../user/index.md).

Fjolka is a single server program with a PostgreSQL database. It reads your music folder and serves the web app, the Subsonic API for mobile apps and the audio streams. Images exist for amd64 and arm64, including the Raspberry Pi 5.

## Set up

1. [Installation](installation.md): Docker Compose, the setup token, folders and permissions.
2. [Reverse proxy and HTTPS](reverse-proxy.md): needed as soon as the server is reachable from the internet.
3. [First steps](first-steps.md): what to check after the first sign-in.
4. [People and permissions](users.md): accounts for everyone in the house.
5. [Configuration](configuration.md): all environment variables.

## Look after the library

- [Music library and scanning](library.md)
- [Metadata, covers and lyrics](metadata.md)
- [Cover check and retouch](cover-check.md)
- [Cleaning up the library](cleanup.md)

## Get new music

- [Downloads](downloads.md): Prowlarr, qBittorrent and SABnzbd.
- [Requests and new releases](requests.md)
- [Old music in the download folder](leftovers.md)

## Run it

- [Playback and devices](playback.md): transcoding, Chromecast, Subsonic apps, the Android app.
- [Backup and updates](backup-and-updates.md)
- [Troubleshooting](troubleshooting.md)

## What you need to decide first

| Question | Simple answer |
|----------|---------------|
| Only at home, or also from outside? | From outside: put it behind HTTPS or use a VPN. See [Reverse proxy and HTTPS](reverse-proxy.md). |
| May Fjolka change your music files? | To listen only, mount the music folder read-only. Downloads, tidying up and artist files need write access. See [Installation](installation.md#music-folder-read-only-or-writable). |
| May Fjolka look things up online? | By default it asks services such as MusicBrainz and LRCLIB. You can switch this off, see [Configuration](configuration.md#online-services). |

In this guide, **Administration** and **Settings** are pages of the web app. Both are in the menu behind your profile picture. Only admins see **Administration**.
