"""Exemplar-based fill (Criminisi priority order) with numpy / OpenCV only.

Copies real pixels from a source region around the mask instead of synthesizing them, so flat
colours, patterns and straight edges stay as crisp as the original. It is not a neural net: no
new structure is invented, so it suits covers whose surroundings repeat or are flat, and is a
poor choice for a face or a complex scene.
"""

from __future__ import annotations

import cv2
import numpy as np

SOURCE_FACTOR = 1.0  # source margin around the mask, in mask sizes
MAX_SOURCE = 420  # cap of the source window side (keeps the search fast)
MAX_ITER = 3000


def patch_size(mw: int, mh: int) -> int:
    p = int(round(min(mw, mh) / 5)) | 1
    return int(np.clip(p, 7, 25))


def _priority(img: np.ndarray, known: np.ndarray, conf: np.ndarray, front: np.ndarray, P: int):
    """Criminisi priority C * D for every front pixel (vectorized)."""
    k = known.astype(np.float32)
    gray = img.mean(axis=2)
    kk = cv2.erode(known.astype(np.uint8), np.ones((3, 3), np.uint8)).astype(np.float32)
    gx = cv2.Scharr(gray, cv2.CV_32F, 1, 0) * kk / 16.0
    gy = cv2.Scharr(gray, cv2.CV_32F, 0, 1) * kk / 16.0
    box = lambda a: cv2.boxFilter(a, -1, (P, P), normalize=True)  # noqa: E731
    jxx, jxy, jyy = box(gx * gx), box(gx * gy), box(gy * gy)
    theta = 0.5 * np.arctan2(2 * jxy, jxx - jyy)  # dominant gradient direction
    strength = np.sqrt(np.maximum(0.5 * (jxx + jyy + np.hypot(jxx - jyy, 2 * jxy)), 0))
    nx = cv2.Scharr(k, cv2.CV_32F, 1, 0)
    ny = cv2.Scharr(k, cv2.CV_32F, 0, 1)
    nn = np.hypot(nx, ny) + 1e-6
    # |isophote . normal| = |gradient direction . front tangent|
    tx, ty = -ny / nn, nx / nn
    data = strength * np.abs(np.cos(theta) * tx + np.sin(theta) * ty) / 255.0
    return box(conf) * (data + 0.01)


def fill(rgb: np.ndarray, mask: tuple[int, int, int, int]) -> tuple[np.ndarray, tuple[int, int]]:
    """Fill the mask rectangle from pixels around it. Returns (float32 window, (x, y) of its origin)."""
    H, W = rgb.shape[:2]
    x0, y0, x1, y1 = mask
    mw, mh = x1 - x0, y1 - y0
    P = patch_size(mw, mh)
    h = P // 2
    mx = min(int(SOURCE_FACTOR * mw) + P, max(0, (MAX_SOURCE - mw) // 2))
    my = min(int(SOURCE_FACTOR * mh) + P, max(0, (MAX_SOURCE - mh) // 2))
    mx, my = max(mx, 2 * P), max(my, 2 * P)
    wx0, wy0, wx1, wy1 = max(0, x0 - mx), max(0, y0 - my), min(W, x1 + mx), min(H, y1 + my)
    img = rgb[wy0:wy1, wx0:wx1].astype(np.float32).copy()
    hh, ww = img.shape[:2]
    known = np.ones((hh, ww), bool)
    known[y0 - wy0 : y1 - wy0, x0 - wx0 : x1 - wx0] = False
    # A patch is a valid source only when it lies fully inside the original known area.
    ok = cv2.erode(known.astype(np.uint8), np.ones((P, P), np.uint8), borderType=cv2.BORDER_CONSTANT, borderValue=0)
    valid = ok[h : hh - h, h : ww - h].astype(bool)  # indexed by patch top-left
    if not valid.any():
        raise ValueError("no source region")
    conf = known.astype(np.float32)
    for _ in range(MAX_ITER):
        if known.all():
            break
        front = (~known) & cv2.dilate(known.astype(np.uint8), np.ones((3, 3), np.uint8)).astype(bool)
        pri = _priority(img, known, conf, front, P)
        pri = np.where(front, pri, -1)
        py, px = np.unravel_index(int(pri.argmax()), pri.shape)
        ty0 = min(max(py - h, 0), hh - P)
        tx0 = min(max(px - h, 0), ww - P)
        kn = known[ty0 : ty0 + P, tx0 : tx0 + P]
        tgt = img[ty0 : ty0 + P, tx0 : tx0 + P]
        m = kn.astype(np.float32)
        mt = tgt * m[..., None]
        # SSD over known template pixels via two correlations: sum(M*I^2) - 2 sum(M*T*I) (+ const).
        a = cv2.matchTemplate((img * img).sum(axis=2), m, cv2.TM_CCORR)
        b = cv2.matchTemplate(img, mt, cv2.TM_CCORR)
        res = a - 2 * b
        res = np.where(valid, res, np.inf)
        by, bx = np.unravel_index(int(np.argmin(res)), res.shape)
        src = img[by : by + P, bx : bx + P]
        sel = ~kn
        img[ty0 : ty0 + P, tx0 : tx0 + P][sel] = src[sel]
        conf[ty0 : ty0 + P, tx0 : tx0 + P][sel] = _cval(conf, ty0, tx0, P, kn)
        known[ty0 : ty0 + P, tx0 : tx0 + P] = True
    return img, (wx0, wy0)


def _cval(conf, ty0, tx0, P, kn) -> float:
    return float(conf[ty0 : ty0 + P, tx0 : tx0 + P].mean())
