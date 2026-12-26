set -e
c() { curl -sf -b jar -c jar -H 'Content-Type: application/json' "$@"; }
for i in $(seq 60); do curl -sf localhost:8090/api/health >/dev/null && break; sleep 1; done; sleep 5
c -X POST localhost:8090/api/auth/login -d '{"username":"jens","password":"demo-passwort-1"}' >/dev/null; c localhost:8090/api/stats
for i in 3 9 14 20 27 33 41; do c -X PUT localhost:8090/api/likes/$i; done
c -X POST localhost:8090/api/playlists -d '{"name":"Abends auf der Autobahn","trackIds":[5,12,19,26,33,40,47,2,9]}' >/dev/null
c -X POST localhost:8090/api/playlists -d '{"name":"Sonntagsfrühstück","trackIds":[1,8,15,22]}' >/dev/null
for i in $(seq 0 39); do t=$(date -u -d "2026-12-22 08:00 UTC +$((i*4)) minutes" +%Y-%m-%dT%H:%M:%SZ); c -X POST localhost:8090/api/plays -d "{\"trackId\":$((i*7%48+1)),\"startedAt\":\"$t\",\"playedMs\":140000,\"durationMs\":150000,\"skipped\":false,\"context\":\"\"}"; done
c -X POST localhost:8090/api/playlists -d '{"name":"Roadtrip Norwegen","trackIds":[43,44,45,3,4]}' >/dev/null
c -X POST localhost:8090/api/playlists -d '{"name":"Laufen","trackIds":[37,38,20]}' >/dev/null
j=0; for x in 'album:6|31' 'radio:artist:3|13' 'playlist:3|43' 'album:2|8' 'playlist:1|5'; do j=$((j+1)); c -X POST localhost:8090/api/plays -d "{\"trackId\":${x#*|},\"startedAt\":\"$(date -u -d "2026-12-23 08:00 UTC +$((j*4)) minutes" +%Y-%m-%dT%H:%M:%SZ)\",\"playedMs\":140000,\"durationMs\":150000,\"skipped\":false,\"context\":\"${x%|*}\"}"; done
c -X POST localhost:8090/api/mixes/refresh >/dev/null
for q in "Indie Pop" Electronic Folk; do c -X POST localhost:8090/api/themes?lang=de -d "{\"query\":\"$q\"}" | head -c 200 || true; done
sleep 3; for u in themes?lang=de radio/stations artists mixes; do echo "== $u"; c "localhost:8090/api/$u" | head -c 1500; echo; done
