"""Tiny HTTP API, see docs/retouch.md. Standard library only."""

from __future__ import annotations

import io
import json
import logging
import threading
import warnings
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

import numpy as np
from PIL import Image, ImageOps

from . import config, detect, inpaint
from .model import Engine

log = logging.getLogger("retouch.http")
Image.MAX_IMAGE_PIXELS = config.MAX_PIXELS
warnings.simplefilter("error", Image.DecompressionBombWarning)
ALLOWED_FORMATS = ["JPEG", "PNG", "WEBP"]


class HTTPError(Exception):
    def __init__(self, status: int, message: str):
        super().__init__(message)
        self.status = status


def decode_image(data: bytes) -> np.ndarray:
    try:
        im = Image.open(io.BytesIO(data), formats=ALLOWED_FORMATS)
        w, h = im.size
        if w * h > config.MAX_PIXELS or max(w, h) > config.MAX_EDGE:
            raise HTTPError(413, f"image too large: {w}x{h}")
        im.load()
        im = ImageOps.exif_transpose(im)
        if im.mode in ("RGBA", "LA", "P"):
            im = im.convert("RGBA")
            bg = Image.new("RGBA", im.size, (255, 255, 255, 255))
            im = Image.alpha_composite(bg, im)
        return np.asarray(im.convert("RGB"))
    except (OSError, ValueError, Image.DecompressionBombError, Image.DecompressionBombWarning) as e:
        raise HTTPError(422, f"cannot decode image: {e}") from e


def make_handler(cfg: config.Config, engine: Engine):
    busy = threading.BoundedSemaphore(cfg.max_concurrent)

    class Handler(BaseHTTPRequestHandler):
        timeout = config.REQUEST_TIMEOUT  # socket timeout against slow clients
        protocol_version = "HTTP/1.1"
        server_version = "fjolka-retouch"

        def log_message(self, fmt, *args):  # noqa: A003
            log.info("%s %s", self.address_string(), fmt % args)

        def _send(self, status: int, body: bytes, ctype: str) -> None:
            self.send_response(status)
            self.send_header("Content-Type", ctype)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def _json(self, status: int, obj: dict) -> None:
            self._send(status, json.dumps(obj).encode(), "application/json")

        def _body(self) -> bytes:
            try:
                n = int(self.headers.get("Content-Length", ""))
            except ValueError:
                raise HTTPError(411, "Content-Length required") from None
            if n <= 0:
                raise HTTPError(422, "empty body")
            if n > config.MAX_BODY_BYTES:
                raise HTTPError(413, "image larger than 20 MiB")
            data = self.rfile.read(n)
            if len(data) != n:
                raise HTTPError(400, "truncated body")
            return data

        def do_GET(self):  # noqa: N802
            if urlparse(self.path).path == "/health":
                health = {"ok": True, "ready": engine.ready, "model": config.MODEL_NAME, "detector": detect.DETECTOR_VERSION}
                self._json(200, health)
            else:
                self._json(404, {"error": "not found"})

        def do_POST(self):  # noqa: N802
            u = urlparse(self.path)
            if not busy.acquire(timeout=5):
                self.close_connection = True
                self._json(503, {"error": "busy"})
                return
            try:
                if u.path == "/detect":
                    self._detect()
                elif u.path == "/inpaint":
                    self._inpaint(parse_qs(u.query))
                else:
                    raise HTTPError(404, "not found")
            except HTTPError as e:
                self.close_connection = True  # the body may be unread
                self._json(e.status, {"error": str(e)})
            except Exception:  # noqa: BLE001
                log.exception("request failed")
                self._json(500, {"error": "internal error"})
            finally:
                busy.release()

        def _detect(self):
            img = decode_image(self._body())
            boxes = detect.detect(img, cfg.detect_threshold)
            self._json(200, {"width": img.shape[1], "height": img.shape[0], "boxes": [b.as_dict() for b in boxes]})

        def _inpaint(self, q):
            if not engine.ready:
                self.close_connection = True
                raise HTTPError(503, "model is not ready yet")
            try:
                box = tuple(int(q[k][0]) for k in ("x", "y", "w", "h"))
            except (KeyError, ValueError):
                raise HTTPError(422, "x, y, w and h are required integers") from None
            method = q.get("method", ["lama"])[0]
            if method not in inpaint.METHODS:
                raise HTTPError(422, f"method must be one of {', '.join(inpaint.METHODS)}")
            img = decode_image(self._body())
            try:
                out = inpaint.inpaint(engine, img, box, method=method)
            except inpaint.BadBox as e:
                raise HTTPError(422, str(e)) from e
            buf = io.BytesIO()
            Image.fromarray(out).save(buf, "PNG", compress_level=3)
            self._send(200, buf.getvalue(), "image/png")

    return Handler


def serve(cfg: config.Config) -> None:
    engine = Engine(cfg)
    engine.start_background()
    srv = ThreadingHTTPServer((cfg.listen_host, cfg.listen_port), make_handler(cfg, engine))
    srv.daemon_threads = True
    log.info("listening on %s:%d", cfg.listen_host or "*", cfg.listen_port)
    srv.serve_forever()
