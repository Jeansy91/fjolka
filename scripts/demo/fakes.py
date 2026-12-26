#!/usr/bin/env python3
"""Stand-ins for the services a demo server would otherwise ask: MusicBrainz,
the Cover Art Archive, qBittorrent and SABnzbd. Everything is made up.

    python3 fakes.py [PORT]          (default 8096)

The server uses it as its HTTP proxy (HTTP_PROXY), so the demo can show
addresses like http://qbittorrent:8080 and nothing ever leaves the machine.
HTTPS (CONNECT) is refused.
"""
import io, json, sys, tempfile, uuid, os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlsplit

from generate import PALETTES, cover

# The downloads in progress; seed.py stores rows with the same references.
TORRENTS = [("3f2a9c1d5e7b8a90c4d2e1f0a9b8c7d6e5f40312", "Marlow Quist - Harbour Letters (2026) [FLAC]", 0.64, 412_000_000, 3_900_000, 41),
            ("9b1c7e5a3d2f4068a1c3e5f7092b4d6f8a0c2e41", "Neonfjord - Polar Static (2026) [MP3 320]", 0.17, 138_000_000, 1_200_000, 96)]
NZBS = [("SABnzbd_nzo_demo01", "Kestrel Static - Night Ferry (2026) FLAC", 38, 367.0, "0:03:20")]


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def send(self, body, kind="application/json", status=200, cookie=False):
        data = body if isinstance(body, bytes) else (body if isinstance(body, str) else json.dumps(body)).encode()
        self.send_response(status)
        self.send_header("Content-Type", kind)
        self.send_header("Content-Length", str(len(data)))
        if cookie:
            self.send_header("Set-Cookie", "SID=demo; path=/")
        self.end_headers()
        self.wfile.write(data)

    def do_CONNECT(self):
        self.send_error(403)

    def do_POST(self):
        self.rfile.read(int(self.headers.get("Content-Length") or 0))
        if self.path.endswith("/api/v2/auth/login"):
            return self.send("Ok.", "text/plain", cookie=True)
        self.do_GET()

    def do_GET(self):
        url = urlsplit(self.path)
        host, path, q = url.netloc.split(":")[0], url.path, parse_qs(url.query)
        if host == "qbittorrent":
            if path == "/api/v2/app/version":
                return self.send("v5.0.3", "text/plain")
            if path == "/api/v2/torrents/info":
                return self.send([{"hash": h, "name": n, "progress": p, "size": s, "dlspeed": v, "eta": e,
                                   "state": "downloading", "category": "fjolka", "tags": "", "content_path": f"/srv/downloads/{n}"}
                                  for h, n, p, s, v, e in TORRENTS])
        if host == "sabnzbd":
            mode = q.get("mode", [""])[0]
            if mode == "version":
                return self.send({"version": "4.4.1"})
            if mode == "auth":
                return self.send({"auth": "apikey"})
            if mode == "get_cats":
                return self.send({"categories": ["*", "fjolka"]})
            if mode == "queue":
                return self.send({"queue": {"kbpersec": "5200", "slots": [
                    {"nzo_id": i, "filename": n, "status": "Downloading", "percentage": str(p), "mb": str(mb), "timeleft": t}
                    for i, n, p, mb, t in NZBS]}})
            if mode == "history":
                return self.send({"history": {"slots": []}})
        if host == "coverart" and path.startswith("/release-group/"):
            return self.send(catalog_cover(path.split("/")[2]), "image/jpeg")
        if host == "musicbrainz" and path.rstrip("/").count("/") <= 3:  # searches only
            return self.send({"count": 0, "offset": 0, "artists": [], "releases": [], "release-groups": [], "recordings": []})
        self.send({"error": "not found"}, status=404)


def catalog_cover(mbid):
    """A cover for an album that is not in the library."""
    n = uuid.UUID(mbid).int
    path = os.path.join(tempfile.gettempdir(), f"fjolka-demo-{mbid}.jpg")
    cover(path, PALETTES[n % len(PALETTES)], n % 997)
    with open(path, "rb") as f:
        return f.read()


if __name__ == "__main__":
    ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1]) if len(sys.argv) > 1 else 8096), Handler).serve_forever()
