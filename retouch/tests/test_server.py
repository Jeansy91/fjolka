import io
import json
import threading
import urllib.error
import urllib.request
from http.server import ThreadingHTTPServer

import numpy as np
import pytest
from PIL import Image

from app import config, server
from app.model import Engine
from synth import make_background, paste_logo, render_logo


class FakeEngine(Engine):
    def __init__(self, ready):
        self._ready = ready
        self.cfg = None

    @property
    def ready(self):
        return self._ready

    def run(self, image, mask):
        return image * 255.0


def _start(ready):
    cfg = config.Config("127.0.0.1", 0, "", "", "", 1, 0.6)
    srv = ThreadingHTTPServer(("127.0.0.1", 0), server.make_handler(cfg, FakeEngine(ready)))
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    return srv, f"http://127.0.0.1:{srv.server_address[1]}"


def _png(arr):
    b = io.BytesIO()
    Image.fromarray(arr).save(b, "PNG")
    return b.getvalue()


def _post(url, data):
    try:
        with urllib.request.urlopen(urllib.request.Request(url, data=data, method="POST")) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.read()


@pytest.fixture()
def api():
    srv, url = _start(True)
    yield url
    srv.shutdown()


def test_health_and_detect_and_inpaint(api):
    with urllib.request.urlopen(api + "/health") as r:
        assert json.load(r) == {"ok": True, "ready": True, "model": "lama-fp32", "detector": 2}
    img, box = paste_logo(make_background("gradient", 700, np.random.default_rng(2)), render_logo(120), "br")
    st, body = _post(api + "/detect", _png(img))
    d = json.loads(body)
    assert st == 200 and (d["width"], d["height"]) == (700, 700) and d["boxes"]
    x, y, w, h = (d["boxes"][0][k] for k in "xywh")
    st, body = _post(f"{api}/inpaint?x={x}&y={y}&w={w}&h={h}", _png(img))
    assert st == 200
    assert Image.open(io.BytesIO(body)).size == (700, 700)
    st, body = _post(f"{api}/inpaint?x={x}&y={y}&w={w}&h={h}&method=patch", _png(img))
    assert st == 200 and Image.open(io.BytesIO(body)).size == (700, 700)
    st, body = _post(f"{api}/inpaint?x={x}&y={y}&w={w}&h={h}&method=magic", _png(img))
    assert st == 422 and "method" in json.loads(body)["error"]
    st, body = _post(api + "/inpaint?x=0&y=0&w=5000&h=5", _png(img))
    assert st == 422 and "error" in json.loads(body)
    st, _ = _post(api + "/detect", b"not an image")
    assert st == 422


def test_inpaint_503_while_loading():
    srv, url = _start(False)
    try:
        st, _ = _post(url + "/inpaint?x=1&y=1&w=20&h=20", _png(np.zeros((100, 100, 3), np.uint8)))
        assert st == 503
    finally:
        srv.shutdown()


def test_rejects_oversized_and_foreign_formats(api):
    # 9000 px wide: over the 8000 px edge limit, rejected before decoding.
    st, body = _post(api + "/detect", _png(np.zeros((4, 9000, 3), np.uint8)))
    assert st == 413 and "error" in json.loads(body)
    # GIF is not on the allow list.
    b = io.BytesIO()
    Image.new("RGB", (10, 10)).save(b, "GIF")
    st, _ = _post(api + "/detect", b.getvalue())
    assert st == 422
    # Within the edge limit but over the pixel limit.
    st, _ = _post(api + "/detect", _png(np.zeros((7000, 7000, 3), np.uint8)))
    assert st == 413


def test_busy_returns_503():
    cfg = config.Config("127.0.0.1", 0, "", "", "", 1, 0.6, max_concurrent=1)
    srv = ThreadingHTTPServer(("127.0.0.1", 0), server.make_handler(cfg, FakeEngine(True)))
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    try:
        # A client that announces a body and never sends it holds the only slot.
        import socket

        s = socket.create_connection(srv.server_address)
        s.sendall(b"POST /detect HTTP/1.1\r\nHost: x\r\nContent-Length: 100\r\n\r\n")
        import time

        time.sleep(0.3)
        st, _ = _post(f"http://127.0.0.1:{srv.server_address[1]}/detect", b"x")
        s.close()
        assert st == 503
    finally:
        srv.shutdown()
