#!/usr/bin/env bash
# The whole sequence: build, make the demo library, start the fake services and
# the demo servers, seed them and take the screenshots. See README.md.
#
#   sudo DATABASE_URL=postgres://fjolka:fjolka@localhost:5432 scripts/demo/run.sh /var/tmp/fjolka-demo
#
# DATABASE_URL names a PostgreSQL server (with pgvector) without a database;
# the databases fjolka_demo and fjolka_demo_setup are dropped and re-created.
# With KEEP=1 the servers stay up after the screenshots (Ctrl+C stops them).
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
demo=$(mkdir -p "${1:?usage: run.sh DEMO_DIR}" && cd "$1" && pwd)
pg=${DATABASE_URL:-postgres://fjolka:fjolka@localhost:5432}
out=${OUT:-$repo/docs/screenshots}
export PYTHONDONTWRITEBYTECODE=1

[ -d "$demo/music" ] || python3 "$here/generate.py" "$demo"
(cd "$repo/web" && npm ci && npm run build)
(cd "$repo" && go build -o "$demo/fjolka" ./cmd/fjolka)

for db in fjolka_demo fjolka_demo_setup; do
  psql -q "$pg/postgres" -c "DROP DATABASE IF EXISTS $db WITH (FORCE)" \
    -c "CREATE DATABASE $db ENCODING 'UTF8' LC_COLLATE 'C.UTF-8' LC_CTYPE 'C.UTF-8' TEMPLATE template0"
done
rm -rf "$demo/cache" && mkdir -p "$demo/cache/artists" && cp "$demo"/artists/*.jpg "$demo/cache/artists/"

pids=()
trap 'kill "${pids[@]}" 2>/dev/null || true' EXIT
(cd "$here" && exec python3 fakes.py 8096) & pids+=($!)

fake=http://127.0.0.1:8096
env_common=(
  HTTP_PROXY=$fake HTTPS_PROXY=$fake http_proxy=$fake https_proxy=$fake NO_PROXY=localhost,127.0.0.1 no_proxy=localhost,127.0.0.1
  FJOLKA_WEB_DIR="$repo/web/dist" FJOLKA_SETUP_TOKEN=demo-setup-token-only
  FJOLKA_SECRET_KEY="$(head -c 32 /dev/urandom | base64)"
  FJOLKA_MUSICBRAINZ_URL=http://musicbrainz FJOLKA_MUSICBRAINZ_RATE=0 FJOLKA_COVERART_URL=http://coverart
  FJOLKA_WIKIDATA_URL=http://none FJOLKA_WIKIPEDIA_URL=http://none FJOLKA_LISTENBRAINZ_URL=http://none
  FJOLKA_LISTENBRAINZ_LABS_URL=http://none FJOLKA_LASTFM_URL=http://none FJOLKA_SPOTIFY_URL=http://none
  FJOLKA_APPLE_MUSIC=false FJOLKA_DEEZER_SEARCH=false FJOLKA_LYRICS_ONLINE=false
)

# The library is seen as /srv/music and /srv/downloads (in a private mount
# namespace, nothing on the machine changes), so no local paths show up.
env "${env_common[@]}" FJOLKA_DATABASE_URL="$pg/fjolka_demo" FJOLKA_LISTEN=127.0.0.1:8095 \
  FJOLKA_CACHE_DIR="$demo/cache" FJOLKA_MUSIC_DIR=/srv/music FJOLKA_DOWNLOADS_DIR=/srv/downloads \
  unshare --mount sh -c 'mount -t tmpfs none /srv && mkdir /srv/music /srv/downloads &&
    mount --bind "$1/music" /srv/music && mount --bind "$1/downloads" /srv/downloads && exec "$1/fjolka"' sh "$demo" \
  >"$demo/server.log" 2>&1 & pids+=($!)
env "${env_common[@]}" FJOLKA_DATABASE_URL="$pg/fjolka_demo_setup" FJOLKA_LISTEN=127.0.0.1:8097 \
  FJOLKA_CACHE_DIR="$demo/cache-setup" FJOLKA_MUSIC_DIR="$demo/bases" "$demo/fjolka" >"$demo/setup.log" 2>&1 & pids+=($!)

for port in 8095 8097; do
  curl -sf --retry 60 --retry-delay 1 --retry-all-errors --noproxy '*' "http://127.0.0.1:$port/api/health" >/dev/null
done
(cd "$here" && python3 seed.py http://127.0.0.1:8095 "$demo" "$pg/fjolka_demo")

NODE_PATH=${NODE_PATH:-$(npm root -g)} node "$here/screenshots.js" "$out"
python3 "$here/compress.py" "$out"

if [ -n "${KEEP:-}" ]; then echo "servers on :8095 and :8097, Ctrl+C stops them"; wait; fi
