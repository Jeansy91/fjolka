#!/usr/bin/env python3
"""Fill a demo server: people, listening history, likes, playlists, mixes,
artist texts and portraits, wishes, downloads, an import history, cleanup and
download-folder findings. Run it once on an empty database (see run.sh).

    python3 seed.py BASE_URL DEMO_DIR DATABASE_URL

DEMO_DIR is the output of generate.py; its artists/ pictures must be in
FJOLKA_CACHE_DIR/artists/. The server must use fakes.py as its HTTP proxy.
Needs psql and Pillow. All names are made up.
"""
import http.cookiejar, io, json, os, random, subprocess, sys, tempfile, time, urllib.request, uuid
from datetime import date, datetime, timedelta, timezone

from fakes import NZBS, TORRENTS
from generate import PALETTES, portrait

base, demo, dburl = sys.argv[1:4]
random.seed(3)
now = datetime.now(timezone.utc)
today = now.date()
PASSWORD = "demo-password-1"


def client():
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}),
                                         urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))

    def call(method, path, body=None, raw=None):
        data = raw if raw is not None else json.dumps(body).encode() if body is not None else None
        kind = "image/png" if raw is not None else "application/json"
        req = urllib.request.Request(base + path, method=method, data=data, headers={"Content-Type": kind})
        try:
            with opener.open(req) as r:
                out = r.read()
        except urllib.error.HTTPError as e:
            raise SystemExit(f"{method} {path}: {e.code} {e.read().decode()}")
        return json.loads(out) if out else None

    return call


def sql(q):
    return subprocess.run(["psql", dburl, "-At", "-F", "|", "-v", "ON_ERROR_STOP=1", "-c", q],
                          check=True, capture_output=True, text=True).stdout


def lit(v):
    if v is None:
        return "NULL"
    if isinstance(v, bool):
        return "true" if v else "false"
    if isinstance(v, (int, float)):
        return str(v)
    if isinstance(v, datetime):
        v = v.isoformat()
    return "'" + str(v).replace("'", "''") + "'"


def insert(table, **cols):
    sql(f"INSERT INTO {table} ({', '.join(cols)}) VALUES ({', '.join(lit(v) for v in cols.values())})")


def mbid(*key):
    return str(uuid.uuid5(uuid.NAMESPACE_URL, "fjolka-demo/" + "/".join(key)))


def wait(path, key="running", tries=600):
    for _ in range(tries):
        time.sleep(1)
        if not admin("GET", path)[key]:
            return
    raise SystemExit("timeout waiting for " + path)


# --- people ----------------------------------------------------------------
admin = client()
admin("POST", "/api/auth/setup", {"username": "demo", "displayName": "Alex", "password": PASSWORD,
                                  "setupToken": os.environ.get("FJOLKA_SETUP_TOKEN", "demo-setup-token-only")})
people = {"demo": admin}
for name, display, role in (("mira", "Mira", "user"), ("jonas", "Jonas", "user")):
    admin("POST", "/api/users", {"username": name, "displayName": display, "password": PASSWORD, "role": role})
    people[name] = client()
    people[name]("POST", "/api/auth/login", {"username": name, "password": PASSWORD})
for i, call in enumerate(people.values()):
    path = os.path.join(tempfile.gettempdir(), "fjolka-demo-avatar.png")
    portrait(path, PALETTES[(3, 1, 5)[i]], 40 + i)
    call("PUT", "/api/me/avatar", raw=open(path, "rb").read())
uid = {r.split("|")[0]: int(r.split("|")[1]) for r in sql("SELECT username_key, id FROM users").split()}

# --- the library, once the first scan is through ---------------------------
for _ in range(600):
    if admin("GET", "/api/stats")["tracks"] > 0:
        break
    time.sleep(1)
wait("/api/scan")
time.sleep(5)
admin("POST", "/api/discovery/sync")
time.sleep(3)
wait("/api/discovery/status")

rows = [l.split("|") for l in sql("""SELECT t.id, ar.name, ar.id, t.duration_ms, al.id FROM tracks t
    JOIN albums al ON al.id = t.album_id JOIN artists ar ON ar.id = t.artist_id ORDER BY t.id""").split("\n") if l]
tracks = [dict(id=int(r[0]), artist=r[1], aid=int(r[2]), dur=int(r[3]), album=int(r[4])) for r in rows]
by_artist = {}
for t in tracks:
    by_artist.setdefault(t["artist"], []).append(t)
artist_id = {a: t[0]["aid"] for a, t in by_artist.items()}
albums = [dict(id=int(r[0]), title=r[1], artist=r[2]) for r in
          (l.split("|") for l in sql("SELECT al.id, al.title, ar.name FROM albums al JOIN artists ar ON ar.id = al.artist_id ORDER BY al.id").split("\n") if l)]

# Matched names: every artist and album gets a made-up MusicBrainz ID.
for a, i in artist_id.items():
    sql(f"""UPDATE artists SET mbid = '{mbid(a)}', mb_status = 'matched', mb_source = 'matched', mb_score = 100,
            mb_checked_at = now(), similarity_checked_at = now() WHERE id = {i}""")
for k, al in enumerate(albums):
    al["mbid"] = mbid(al["artist"], al["title"])
    if k % 17 != 9:  # a few stay unmatched
        sql(f"""UPDATE albums SET release_group_mbid = '{al['mbid']}', mbid = '{mbid(al['mbid'])}', mb_status = 'matched',
                mb_source = 'matched', mb_score = 98, mb_checked_at = now(), art_checked_at = now() WHERE id = {al['id']}""")
    else:
        sql(f"UPDATE albums SET mb_status = 'unmatched', mb_checked_at = now() WHERE id = {al['id']}")

# Fictional biographies and portraits (no network needed).
bios = json.load(open(os.path.join(demo, "artists.json")))
# The artist of the screenshots has a German text too; the others show one text in both.
BIOS_DE = {"Juniper Hollow": "Erfundenes Folk-Trio. Banjo, Geige und ausgedachte Veranden."}
for i, (name, bio) in enumerate(bios.items()):
    sql(f"""INSERT INTO artist_info (artist_id, bio_en, bio_de, image_source, image_path, image_credit_url, image_rev)
            VALUES ({artist_id[name]}, {lit(bio)}, {lit(BIOS_DE.get(name, bio))}, 'fanart', '{i + 1}.jpg', 'https://example.org/demo', 1)
            ON CONFLICT (artist_id) DO UPDATE SET bio_en = excluded.bio_en, bio_de = excluded.bio_de, image_source = 'fanart',
            image_path = excluded.image_path, image_credit_url = excluded.image_credit_url, image_rev = 1, checked_at = now()""")

# Who sounds like whom: the groups become the daily mixes; artists nobody
# plays yet ("fresh") are what Discover can offer.
GROUPS = [["Marlow Quist", "Juniper Hollow", "Ondine Vale", "Aster Moon", "Wanderlust Strings", "Tove Lindqvist-Ray"],
          ["Kestrel Static", "Velour Skies", "Coda Rook", "Pale Meridian"],
          ["Iron Lantern", "Grave Orchard", "Obsidian Hammer", "Rustbelt Riot", "Bluebell Engine"],
          ["Saffron Avenue", "Nico Brandt Quartet", "The Lowtide Orchestra"],
          ["Kunterbunt Kapelle", "Die Wolkenschafe", "Mimi und die Mondmäuse"]]
sql("DELETE FROM artist_similarity")
for g in GROUPS:
    for a in g:
        for b in g:
            if a != b:
                insert("artist_similarity", artist_id=artist_id[a], source="lastfm", similar_key=b.lower(), similar_mbid=mbid(b),
                       similar_name=b, similar_artist_id=artist_id[b], score=round(random.uniform(0.55, 0.95), 2))

# --- listening -------------------------------------------------------------
FRESH = {"Tove Lindqvist-Ray", "Wanderlust Strings", "Pale Meridian", "Bluebell Engine", "The Lowtide Orchestra",
         "Mimi und die Mondmäuse"}


def listen(call, weights, sessions, likes):
    played_by = [[a for a in g if a not in FRESH] for g in GROUPS]
    for _ in range(sessions):
        group = random.choices(played_by, weights=weights)[0]
        start = now - timedelta(days=random.random() ** 1.6 * 90, hours=random.random() * 10, minutes=40)
        pool = [t for a in group for t in by_artist[a]]
        for t in random.sample(pool, k=min(len(pool), random.randint(4, 8))):
            skipped = random.random() < 0.08
            call("POST", "/api/plays", {"trackId": t["id"], "startedAt": start.isoformat(),
                                        "playedMs": int(t["dur"] * (0.2 if skipped else 1)), "durationMs": t["dur"],
                                        "skipped": skipped, "context": "search"})
            start += timedelta(milliseconds=t["dur"] + 4000)
    pool = [t for g, w in zip(played_by, weights) if w > 1 for a in g for t in by_artist[a]]
    for t in random.sample(pool, k=likes):
        call("PUT", f"/api/likes/{t['id']}")


listen(admin, [5, 4, 3, 2.5, 2], 90, 34)
listen(people["mira"], [4, 1, 0.5, 4, 0.5], 30, 12)
listen(people["jonas"], [0.5, 2, 5, 0.5, 0.5], 30, 12)
sql("UPDATE users SET discovery_fetch = false")
admin("POST", "/api/mixes/refresh")


def songs(*artists, n=18):
    pool = [t for a in artists for t in by_artist[a]]
    return [t["id"] for t in random.sample(pool, k=n)]


def playlist(call, name, ids, public=False, comment=None):
    p = call("POST", "/api/playlists", {"name": name, "trackIds": ids})
    body = {"public": public, **({"comment": comment} if comment else {})}
    call("PATCH", f"/api/playlists/{p['id']}", body)


playlist(admin, "Sunday Morning", songs("Marlow Quist", "Juniper Hollow", "Aster Moon", "Ondine Vale", n=22), True,
         "Slow songs for coffee and the newspaper.")
playlist(admin, "Night Drive", songs("Kestrel Static", "Velour Skies", "Coda Rook", n=19))
playlist(admin, "Kitchen Dancing", songs("Saffron Avenue", "Velour Skies", "Nico Brandt Quartet", n=14))
playlist(admin, "Loud and Fast", songs("Iron Lantern", "Grave Orchard", "Rustbelt Riot", n=16))
playlist(people["mira"], "Road Trip North", songs("Juniper Hollow", "Saffron Avenue", "Marlow Quist", n=25), True)
playlist(people["jonas"], "Rehearsal Room", songs("Obsidian Hammer", "Iron Lantern", n=12), True)
admin("POST", "/api/me/app-passwords", {"name": "Car stereo"})
admin("POST", "/api/me/app-passwords", {"name": "Kitchen speaker"})

# --- downloads ---------------------------------------------------------------
admin("PUT", "/api/settings/prowlarr", {"url": "http://prowlarr:9696", "apiKey": "demo-key", "enabled": True})
clients = {}
for kind, name, url, user, secret, priority in (("qbittorrent", "qBittorrent", "http://qbittorrent:8080", "fjolka", "demo", 1),
                                                ("sabnzbd", "SABnzbd", "http://sabnzbd:8080", "", "demo-key", 2)):
    c = admin("POST", "/api/download-clients", {"kind": kind, "name": name, "url": url, "username": user, "secret": secret,
                                                "category": "fjolka", "priority": priority, "enabled": True})
    clients[kind] = int(c["id"])

# --- the catalogue: albums that are not in the library ----------------------
OUTSIDE = ["The Paper Foxes", "Mara Solheim", "Glasshouse Choir", "Neonfjord", "Otter and Oak", "Juno Harbor"]
for a in list(artist_id) + OUTSIDE:
    insert("catalog_artists", mbid=mbid(a), name=a, sort_name=a, type="Group", discography_fetched_at=now)


def release(artist, title, days, kind="Album"):
    """A release of the catalogue, days before (negative) or after today."""
    m = mbid(artist, title)
    day = (today + timedelta(days=days)).isoformat()
    sql(f"""INSERT INTO catalog_release_groups (mbid, title, artist_mbids, artist_name, primary_type, first_release_date, rating, rating_votes)
            VALUES ('{m}', {lit(title)}, ARRAY['{mbid(artist)}'::uuid], {lit(artist)}, '{kind}', '{day}', 4.2, 37) ON CONFLICT DO NOTHING""")
    return dict(mbid=m, title=title, artist=artist, date=day, kind=kind)


# New and announced albums for the release radar.
release("Marlow Quist", "Harbour Letters", -6)
release("Kestrel Static", "Night Ferry", -15)
release("Ondine Vale", "Soft Machines of June", 12)
release("Velour Skies", "Postcards in Neon", 33, "EP")
release("Juniper Hollow", "The Long Porch", -29)
release("Iron Lantern", "Cardboard Thunder", 47)

for a in ("Marlow Quist", "Ondine Vale", "Kestrel Static", "Iron Lantern", "Velour Skies"):
    insert("monitored_artists", artist_mbid=mbid(a), name=a, added_by=uid["demo"], last_checked_at=now, past_loaded_at=now)


def wanted(r, status, by="demo", source="request", detail="", days=3):
    insert("wanted_albums", release_group_mbid=r["mbid"], title=r["title"], artist_mbid=mbid(r["artist"]),
           artist_name=r["artist"], primary_type=r["kind"], first_release_date=r["date"], status=status,
           requested_by=uid.get(by), source=source, status_detail=detail, added_at=now - timedelta(days=days),
           search_attempts=2 if status == "wanted" else 0,
           next_search_at=now + timedelta(days=1) if status == "wanted" else None)
    return r


def request(who, r, status, days, note="", kind="album"):
    decided = status in ("approved", "rejected")
    insert("requests", user_id=uid[who], kind=kind, release_group_mbid=r["mbid"] if kind == "album" else None,
           artist_mbid=mbid(r["artist"]), title=r["title"], artist_name=r["artist"], status=status, note=note,
           decided_by=uid["demo"] if decided else None, decided_at=now - timedelta(days=days - 1) if decided else None,
           created_at=now - timedelta(days=days, hours=2))


request("mira", release("Mara Solheim", "Lighthouse Keeping", -400), "pending", 0)
request("jonas", release("The Paper Foxes", "Little Atlas", -900), "pending", 1)
request("mira", release("Glasshouse Choir", "Winter Garden", -200), "pending", 2)
request("jonas", {"mbid": None, "title": "Otter and Oak", "artist": "Otter and Oak"}, "pending", 3, kind="artist")
r = release("Juno Harbor", "Paper Boats", -700)
request("mira", r, "approved", 6)
wanted(r, "wanted", "mira", days=5)
request("jonas", release("Velour Skies", "Demos and Daydreams", -1500), "rejected", 9, "We have the original album already.")
r = release("Juniper Hollow", "Fiddle and Fog", -1100)
request("mira", r, "approved", 12)
wanted(r, "failed", "mira", detail="no release found", days=11)
wanted(release("Saffron Avenue", "Brass Weather", -2000), "wanted", days=8)
wanted(release("Ondine Vale", "Tidewater Sessions", -3600), "wanted", source="catalog", days=2)
request("demo", release("Saffron Avenue", "Brass Weather", -2000), "approved", 8)
request("demo", {"mbid": None, "title": "Ondine Vale", "artist": "Ondine Vale"}, "approved", 20, kind="artist")
dl = [(wanted(release("Marlow Quist", "Harbour Letters", -6), "downloading", source="new_release"), "qbittorrent", TORRENTS[0], "flac"),
      (wanted(release("Neonfjord", "Polar Static", -40), "downloading", "jonas"), "qbittorrent", TORRENTS[1], "mp3_320"),
      (wanted(release("Kestrel Static", "Night Ferry", -15), "downloading", source="new_release"), "sabnzbd", NZBS[0], "flac")]
for r, kind, item, fmt in dl:
    insert("downloads", release_group_mbid=r["mbid"], title=item[1], guid="demo-" + item[0], indexer="Demo Indexer",
           protocol="usenet" if kind == "sabnzbd" else "torrent", format=fmt, score=900, size=412_000_000,
           client_id=clients[kind], client_name="SABnzbd" if kind == "sabnzbd" else "qBittorrent", client_ref=item[0],
           status="downloading", progress=(item[2] / 100 if kind == "sabnzbd" else item[2]))

# A finished download the importer isn't sure about.
r = wanted(release("Saffron Avenue", "Copper Kites", -5200), "downloading", days=1)
titles = ["First Flight", "Copper Kites", "Long Shadows", "Tin Roof", "Over the Fence", "Last Light"]
rows = [{"disc": 1, "track": k + 1, "title": t, "lengthMs": 201000 + k * 13000,
         **({"file": f"{k + 1:02} {t}.flac", "fileTitle": t, "fileMs": 201000 + k * 13000, "score": 1} if k < 4 else {})}
        for k, t in enumerate(titles)]
report = {"reasons": [{"code": "missing_tracks", "n": 2}], "files": 4, "candidates": [
    {"mbid": mbid("Saffron Avenue", "Copper Kites", "release"), "title": r["title"], "artist": r["artist"], "date": r["date"],
     "country": "GB", "format": "CD", "tracks": 6, "discs": 1, "confidence": 0.67, "missing": 2, "extra": 0, "best": True, "rows": rows}]}
insert("downloads", release_group_mbid=r["mbid"], title="Saffron Avenue - Copper Kites (2012) [FLAC]", guid="demo-blocked", indexer="Demo Indexer",
       protocol="torrent", format="flac", score=900, size=214_000_000, client_name="qBittorrent", status="import_blocked", progress=1,
       completed_at=now - timedelta(hours=3), import_report=json.dumps(report))

# What the monitored artists bring out, for "Coming soon" and "Newly released".
sql("""INSERT INTO release_events (release_group_mbid, artist_mbid, artist_name, title, primary_type, first_release_date, detected_at, handled_at, auto_wanted)
       SELECT g.mbid, m.artist_mbid, g.artist_name, g.title, g.primary_type, g.first_release_date, now() - interval '1 day',
              CASE WHEN g.first_release_date <= current_date::text THEN now() END, g.first_release_date <= current_date::text
         FROM catalog_release_groups g JOIN monitored_artists m ON m.artist_mbid = g.artist_mbids[1]
        WHERE g.first_release_date > (current_date - 30)::text ON CONFLICT DO NOTHING""")

# Import history: albums that came in through downloads during the last weeks.
imported = [al for k, al in enumerate(albums) if k % 17 != 9 and k % 4 == 1][:11]
# Among them some the cover check has something to say about.
imported += [al for al in albums if al["artist"] in ("Rustbelt Riot", "Obsidian Hammer", "Pale Meridian") and al not in imported][:5]
for k, al in enumerate(imported):
    at = now - timedelta(days=k // 6 * 3, minutes=k % 6 * 9 + 5)
    insert("wanted_albums", release_group_mbid=al["mbid"], title=al["title"], artist_mbid=mbid(al["artist"]),
           artist_name=al["artist"], primary_type="Album", status="imported", requested_by=uid["demo"], source="request",
           added_at=at - timedelta(hours=2), status_changed_at=at)
    insert("downloads", release_group_mbid=al["mbid"], title=f"{al['artist']} - {al['title']}", guid=f"demo-{k}",
           indexer="Demo Indexer", protocol="torrent" if k % 3 else "usenet", format="flac", client_name="qBittorrent",
           status="imported", progress=1, imported_at=at, completed_at=at, created_at=at - timedelta(hours=1))
    sql(f"UPDATE albums SET release_group_mbid = '{al['mbid']}' WHERE id = {al['id']}")

# Weekly discovery (artists outside the library) for this week.
monday = today - timedelta(days=today.weekday())
picks = [("Mara Solheim", "North of Sleep", "Ondine Vale"), ("Glasshouse Choir", "Small Hours", "Aster Moon"),
         ("The Paper Foxes", "Compass Songs", "Marlow Quist"), ("Neonfjord", "Glass Tundra", "Kestrel Static"),
         ("Otter and Oak", "River Manners", "Juniper Hollow"), ("Juno Harbor", "Satellite Summer", "Velour Skies")]
for k, (a, title, via) in enumerate(picks):
    r = release(a, title, -500 - k * 90)
    insert("weekly_picks", user_id=uid["demo"], week=monday.isoformat(), position=k, artist_mbid=mbid(a), artist_name=a,
           release_group_mbid=r["mbid"], title=title, primary_type="Album", first_release_date=r["date"], via_name=via)
sql(f"""INSERT INTO radar_state (user_id, weekly_week, weekly_at) VALUES ({uid['demo']}, '{monday}', now())
        ON CONFLICT (user_id) DO UPDATE SET weekly_week = excluded.weekly_week, weekly_at = now(), radar_at = NULL""")

# --- covers, cleanup, download folder ---------------------------------------
admin("POST", "/api/covercheck/run")
time.sleep(2)
wait("/api/covercheck/status")
for al in imported[2:4]:
    sql(f"""INSERT INTO cover_reviews (album_id, art_rev, reviewed_by) SELECT id, art_rev, {uid['demo']} FROM albums
            WHERE id = {al['id']} ON CONFLICT DO NOTHING""")

admin("POST", "/api/cleanup/scan", {"checkCover": False})
for _ in range(600):
    time.sleep(1)
    s = admin("GET", "/api/cleanup")
    if not s["running"]:
        break

admin("POST", "/api/leftovers/scan")
for _ in range(600):
    time.sleep(1)
    if sql("SELECT status FROM leftover_scan").strip() in ("done", "failed"):
        break
FOUND = {"Tidewater Sessions": ("fits", "Ondine Vale", "2016"), "Porch Songs": ("better", "Juniper Hollow", "2012"),
         "Afterglow": ("duplicate", "Velour Skies", "2014"), "Little Atlas": ("fits", "The Paper Foxes", "2019"),
         "Basement Tapes Vol. 2": ("unsure", "Coda Rook", "2010")}
for album, (verdict, artist, year) in FOUND.items():
    sql(f"""UPDATE leftover_items SET verdict = '{verdict}', status = 'open', looked_up = true, match_artist = {lit(artist)},
            match_album = {lit(album)}, match_date = '{year}', release_group_mbid = '{mbid(artist, album)}',
            release_mbid = '{mbid(album)}', pairs = file_count, quality = 0.93,
            library_format = CASE WHEN '{verdict}' IN ('better', 'duplicate') THEN 'mp3' ELSE '' END,
            library_tracks = CASE WHEN '{verdict}' IN ('better', 'duplicate') THEN file_count ELSE 0 END
            WHERE album = {lit(album)}""")
sql("UPDATE leftover_items SET verdict = 'unknown', status = 'open', looked_up = true WHERE verdict = ''")
print("seeded:", len(tracks), "tracks,", len(albums), "albums")
