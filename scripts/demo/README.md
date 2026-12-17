# Demo library and screenshots

Tools to build a fictional library for README screenshots. All artists, albums
and bios are made up and the covers are generated; no copyrighted material.

1. `python3 generate.py /tmp/demo` creates tagged mp3 tones, covers and artist
   portraits (needs ffmpeg and Pillow, takes about a minute).
2. Start PostgreSQL, a throw-away database and the server:

   ```sh
   cp /tmp/demo/artists/*.jpg /tmp/demo/cache/artists/   # after mkdir -p
   FJOLKA_DATABASE_URL=postgres://fjolka:fjolka@localhost:5432/fjolka_demo \
   FJOLKA_MUSIC_DIR=/tmp/demo/music FJOLKA_CACHE_DIR=/tmp/demo/cache \
   FJOLKA_METADATA_ONLINE=false FJOLKA_LYRICS_ONLINE=false FJOLKA_LISTEN=:8095 \
   go run ./cmd/fjolka
   ```

3. `python3 seed.py http://localhost:8095 /tmp/demo postgres://fjolka:fjolka@localhost:5432/fjolka_demo`
   creates the admin (`demo` / `demo-password-1`), plays, likes and bios.
   Then `POST /api/mixes/refresh` while logged in to build the mixes.
4. `NODE_PATH=$(npm root -g) node screenshots.js docs/screenshots` takes the
   screenshots with Playwright (English UI, 1440x900 and a phone size).
   Album and artist IDs in the script match the generated library.
