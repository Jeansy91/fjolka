# Demo library and screenshots

Tools to build a fictional library and take the README, website and handbook
screenshots. All artists, albums, people and bios are made up and every cover
is drawn by the scripts; no copyrighted material.

## One sequence

Needs Go, Node with Playwright (`npm i -g playwright && npx playwright install
chromium`), ffmpeg, Python 3 with Pillow, pngquant, `psql`, a PostgreSQL
server with pgvector, and Linux root (for `unshare`).

```sh
sudo DATABASE_URL=postgres://fjolka:fjolka@localhost:5432 scripts/demo/run.sh /var/tmp/fjolka-demo
```

The demo data goes to the directory you name, the screenshots to
`docs/screenshots` (`OUT=...` for another place). The databases `fjolka_demo`
and `fjolka_demo_setup` are dropped and re-created each time. The music is
generated once; delete the directory to generate it again (about 3 minutes,
600 MB). With `KEEP=1` the servers stay up afterwards, so single pictures can be
taken again:

```sh
NODE_PATH=$(npm root -g) node scripts/demo/screenshots.js docs/screenshots album admin-covers-de
python3 scripts/demo/compress.py docs/screenshots
```

## The parts

| File | What it does |
| --- | --- |
| `generate.py` | Tagged mp3 tones, covers and artist portraits, a download folder with old albums, and some untidy files for **Tidy up**. |
| `fakes.py` | Stand-ins for MusicBrainz, the Cover Art Archive, qBittorrent and SABnzbd. The demo server uses it as its HTTP proxy, so nothing leaves the machine and no real addresses show up. |
| `seed.py` | Three people (Alex `demo`, Mira, Jonas; password `demo-password-1`), plays, likes, mixes, playlists, wishes, wanted albums, downloads, import history and findings. Partly through the API, partly straight into the database. |
| `screenshots.js` | Playwright: 1440x900 and phone pictures at device scale 2; the user guide pages, the admin pages and the first-run page in English and German (`-de`). |
| `compress.py` | Keeps every PNG below 350 KB (pngquant, then a smaller size if needed). |
| `run.sh` | Runs all of the above. |

`seed.py` writes to the database, so a schema change can break it; it stops at
the first error.
