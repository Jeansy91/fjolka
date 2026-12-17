#!/usr/bin/env python3
"""Create the admin account of a demo server and fill it with plausible
listening history, likes, fictional artist bios and portraits.

    python3 seed.py BASE_URL DEMO_DIR DATABASE_URL
    python3 seed.py http://localhost:8095 /tmp/demo postgres://fjolka:fjolka@localhost:5432/fjolka_demo

DEMO_DIR is the output directory of generate.py; its artists/ pictures must
be in the server's cache dir (FJOLKA_CACHE_DIR/artists/). Needs psql.
"""
import http.cookiejar, json, os, random, subprocess, sys, urllib.request
from datetime import datetime, timedelta, timezone

base, demo, dburl = sys.argv[1:4]
random.seed(3)
jar = http.cookiejar.CookieJar()
op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))

def call(method, path, body=None):
    req = urllib.request.Request(base + path, method=method, data=json.dumps(body).encode() if body is not None else None,
                                 headers={"Content-Type": "application/json"})
    with op.open(req) as r:
        raw = r.read()
        return json.loads(raw) if raw else None

def sql(q):
    return subprocess.run(["psql", dburl, "-At", "-F", "|", "-c", q], check=True, capture_output=True, text=True).stdout

try:
    call("POST", "/api/auth/setup", {"username": "demo", "displayName": "Alex", "password": "demo-password-1"})
except Exception:
    call("POST", "/api/auth/login", {"username": "demo", "password": "demo-password-1"})

rows = [l.split("|") for l in sql("""SELECT t.id, ar.name, ar.id, t.duration_ms, coalesce(t.genre, al.genre)
    FROM tracks t JOIN albums al ON al.id = t.album_id JOIN artists ar ON ar.id = coalesce(t.artist_id, al.artist_id)""").split("\n") if l]
tracks = [dict(id=int(r[0]), artist=r[1], aid=int(r[2]), dur=int(r[3]), genre=r[4]) for r in rows]
by_artist = {}
for t in tracks: by_artist.setdefault(t["artist"], []).append(t)

# The listener lives in two clusters; the other artists are left for discovery.
clusters = [["Marlow Quist", "Ondine Vale", "Juniper Hollow", "Aster Moon"],
            ["Kestrel Static", "Velour Skies", "Coda Rook"]]
now = datetime.now(timezone.utc)
plays = []
for _ in range(70):
    cl = random.choices(clusters, weights=[3, 2])[0]
    start = now - timedelta(days=random.random() * 100, hours=random.random() * 10)
    pool = [t for a in random.sample(cl, k=min(3, len(cl))) for t in by_artist.get(a, [])]
    for t in random.sample(pool, k=min(len(pool), random.randint(4, 9))):
        skipped = random.random() < 0.1
        played = int(t["dur"] * (random.uniform(0.1, 0.4) if skipped else 1))
        plays.append((start, t, skipped, played)); start += timedelta(milliseconds=t["dur"] + 20000)
plays.sort(key=lambda p: p[0])
for start, t, skipped, played in plays:
    if start < now:
        call("POST", "/api/plays", {"trackId": t["id"], "startedAt": start.isoformat(), "playedMs": played,
                                    "durationMs": t["dur"], "skipped": skipped, "context": "search"})
liked = random.sample([t for t in tracks if t["artist"] in clusters[0] + clusters[1]], 28)
for t in liked: call("PUT", f"/api/likes/{t['id']}")

# Fictional biographies and portraits (no network needed).
bios = json.load(open(os.path.join(demo, "artists.json")))
names = list(bios)
for i, name in enumerate(names):
    esc = name.replace("'", "''"); bio = bios[name].replace("'", "''")
    sql(f"""INSERT INTO artist_info (artist_id, bio_en, bio_de, image_source, image_path, image_credit_url, image_rev)
            SELECT id, '{bio}', '{bio}', 'fanart', '{i + 1}.jpg', 'https://example.org/demo', 1 FROM artists WHERE name = '{esc}'
            ON CONFLICT (artist_id) DO NOTHING""")

call("POST", "/api/discovery/sync")
print("plays:", len(plays), "likes:", len(liked))
