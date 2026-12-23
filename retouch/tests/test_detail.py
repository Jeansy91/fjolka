"""Sharpness work on the fill: straight edges, grain / sharpness matching, patch method.

Model-free: a stand-in engine returns a blurred copy of the true background, like a fill that
got the colours right but washed the structure out.
"""

import cv2
import numpy as np
import pytest

from app import inpaint, lines, postfx
from synth import make_background, paste_logo, render_logo


class BlurredTruthEngine:
    """Returns the ground-truth background blurred with `sigma` (a 'washed out' fill)."""

    def __init__(self, truth, sigma=3.0, off=(0, 0)):
        self.truth, self.sigma, self.off = truth, sigma, off

    def run(self, image, mask):
        side = image.shape[-1]
        assert side == 512
        t = cv2.GaussianBlur(self.truth.astype(np.float32), (0, 0), self.sigma)
        ox, oy = self.off
        return t[oy : oy + side, ox : ox + side].transpose(2, 0, 1)[None]


def _edge_bg(size, ang):
    yy, xx = np.mgrid[0:size, 0:size].astype(np.float32)
    d = (yy - size * 0.91) - (xx - size * 0.87) * ang
    s = (1 / (1 + np.exp(np.clip(-d / 0.7, -50, 50))))[..., None]
    return (np.array([60, 80, 100]) * (1 - s) + np.array([200, 190, 170]) * s).astype(np.uint8)


def _crossing(col):
    """Sub-pixel position of the 50 % crossing and the 10-90 % width of a monotone step."""
    lo, hi = col[0], col[-1]
    f = (col - lo) / (hi - lo)
    i = int(np.argmax(f >= 0.5))
    pos = i - 1 + (0.5 - f[i - 1]) / (f[i] - f[i - 1])
    w = np.argmax(f >= 0.9) - np.argmax(f >= 0.1)
    return pos, w


@pytest.mark.parametrize("size,ang", [(640, 0.0), (640, 0.03), (640, -0.2)])
def test_straight_edge_stays_straight_and_sharp(size, ang):
    bg = _edge_bg(size, ang)
    img, box = paste_logo(bg, render_logo(int(0.22 * size), 1.75), "br")
    mx0, my0, mx1, my1 = inpaint.dilate_box(box, size, size)
    wx, wy, _ = inpaint._window((mx0, my0, mx1, my1), size, size)
    eng = BlurredTruthEngine(bg, 3.0, (wx, wy))
    assert lines.detect(img, (mx0, my0, mx1, my1)), "edge through the logo box not found"
    out = inpaint.inpaint(eng, img, box, detail=True)
    plain = inpaint.inpaint(eng, img, box, detail=False)
    for x in range(mx0 + 8, mx1 - 8, 10):
        ys = np.arange(max(0, my0 - 10), min(size, my1 + 10))
        col = out[ys, x].astype(float).mean(axis=1)
        pos, width = _crossing(col)
        true_pos, _ = _crossing(bg[ys, x].astype(float).mean(axis=1))
        assert abs(pos - true_pos) < 1.5, (x, pos, true_pos)
        assert width <= 3, (x, width)
    # The blurred (plain) fill is a ramp, the new one is not.
    x = (mx0 + mx1) // 2
    ys = np.arange(max(0, my0 - 10), min(size, my1 + 10))
    assert _crossing(plain[ys, x].astype(float).mean(axis=1))[1] > 4


def test_no_line_found_on_flat_or_noise():
    rng = np.random.default_rng(1)
    for kind in ("flat", "noise"):
        bg = make_background(kind, 600, rng)
        img, box = paste_logo(bg, render_logo(120, 1.75), "br")
        assert lines.detect(img, inpaint.dilate_box(box, 600, 600)) == []


@pytest.mark.parametrize("method", ["lama", "patch"])
def test_outside_mask_byte_identical(method):
    rng = np.random.default_rng(3)
    bg = make_background("noise", 600, rng)
    bg[:, 400:] = (20, 20, 20)
    img, box = paste_logo(bg, render_logo(130, 1.75), "br")
    out = inpaint.inpaint(_FlatEngine(bg), img, box, method=method)
    mx0, my0, mx1, my1 = inpaint.dilate_box(box, 600, 600)
    keep = np.ones(img.shape[:2], bool)
    keep[my0:my1, mx0:mx1] = False
    assert np.array_equal(out[keep], img[keep])


class _FlatEngine:
    """Fills with one flat colour (geometry checks only)."""

    def __init__(self, bg):
        self.c = bg.reshape(-1, 3).mean(axis=0)

    def run(self, image, mask):
        return np.broadcast_to(self.c[None, :, None, None], image.shape).astype(np.float32).copy()


def test_patch_reproduces_stripes():
    size = 800
    bg = make_background("stripes", size, np.random.default_rng(0))
    img, box = paste_logo(bg, render_logo(130, 1.75, True), "bl")
    out = inpaint.inpaint(None, img, box, method="patch")
    x0, y0, x1, y1 = inpaint.dilate_box(box, size, size)
    err = np.abs(out[y0:y1, x0:x1].astype(int) - bg[y0:y1, x0:x1].astype(int)).max(axis=2)
    assert err.mean() < 2.0, err.mean()
    # Stripe edges are still hard: no ramp wider than 2 px inside the fill.
    row = out[(y0 + y1) // 2, x0:x1].astype(float).mean(axis=1)
    assert (np.abs(np.diff(row)) > 5).sum() <= 2 * (x1 - x0) // (size // 12) + 2


def test_patch_flat_color():
    bg = make_background("flat", 500, np.random.default_rng(4))
    img, box = paste_logo(bg, render_logo(100, 1.75), "tr")
    out = inpaint.inpaint(None, img, box, method="patch")
    x0, y0, x1, y1 = inpaint.dilate_box(box, 500, 500)
    assert np.abs(out[y0:y1, x0:x1].astype(int) - bg[y0:y1, x0:x1].astype(int)).max() <= 2


def test_unknown_method():
    with pytest.raises(inpaint.BadBox):
        inpaint.inpaint(None, np.zeros((300, 300, 3), np.uint8), (10, 10, 50, 30), method="x")


def test_detail_adds_grain_and_sharpness():
    """A flat, blurry fill in a grainy, crisp surround gets its grain and edge energy back."""
    rng = np.random.default_rng(9)
    size = 512
    img = rng.normal(120, 8, (size, size, 3)).astype(np.float32)
    img = cv2.GaussianBlur(img, (0, 0), 0.6)
    img[:, :256] += 50  # a hard edge (kept away from the mask)
    mask = (300, 300, 420, 400)
    filled = cv2.GaussianBlur(img, (0, 0), 3.0)
    out = postfx.match_detail(filled, np.clip(img, 0, 255).astype(np.uint8), mask, (0, 0))
    inner = np.zeros((size, size), bool)
    inner[303:397, 303:417] = True
    ring = postfx.ring_mask((size, size), mask)
    g = postfx._gray
    lv = lambda a, s: postfx.lap_var(g(a), s)  # noqa: E731
    assert lv(filled, inner) < 0.3 * lv(img, ring)
    assert 0.35 * lv(img, ring) < lv(out, inner) < 1.2 * lv(img, ring)
    # Pixels outside the mask are not touched.
    mk = np.ones((size, size), bool)
    mk[300:400, 300:420] = False
    assert np.array_equal(out[mk], filled[mk])
