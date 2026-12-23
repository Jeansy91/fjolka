"""Keep straight edges straight across the filled area.

A line that enters the mask on one side and leaves it on the other (cover frame, horizon,
wall / floor edge) is found in the ring around the mask (Canny + probabilistic Hough, then
checked for continuous support on both sides and for the same contrast). After the fill, a
narrow band around the continued line is rebuilt as a clean two-tone step whose colours come
from the fill on either side and whose softness matches the edge outside the mask. LaMa
would otherwise smear or bend such an edge.
"""

from __future__ import annotations

from dataclasses import dataclass

import cv2
import numpy as np

MAX_LINES = 3
MIN_CONTRAST = 18.0  # gray levels across the edge, at both ends
MIN_SUPPORT = 0.55  # share of the line length next to the mask that has edge pixels
MAX_ANGLE_DEG = 2.5
FIT_TOL = 1.6


@dataclass
class Line:
    p: tuple[float, float]  # point on the line (image coords)
    u: tuple[float, float]  # unit direction
    sigma: float  # edge softness (Gaussian sigma, px)
    t_in: float
    t_out: float


def _clip(p, u, rect):
    """Parameter range [t0, t1] of the line p + t*u inside rect (x0, y0, x1, y1), or None."""
    x0, y0, x1, y1 = rect
    t0, t1 = -1e9, 1e9
    for pc, uc, lo, hi in ((p[0], u[0], x0, x1), (p[1], u[1], y0, y1)):
        if abs(uc) < 1e-9:
            if not lo <= pc <= hi:
                return None
        else:
            a, b = (lo - pc) / uc, (hi - pc) / uc
            t0, t1 = max(t0, min(a, b)), min(t1, max(a, b))
    return (t0, t1) if t1 - t0 > 4 else None


def _sample(gray, xs, ys):
    return cv2.remap(gray, xs.astype(np.float32), ys.astype(np.float32), cv2.INTER_LINEAR, borderMode=cv2.BORDER_REPLICATE)


def _profile(gray, p, u, t, half=8.0):
    """Mean perpendicular profile (step 0.5) of the edge around positions t (array)."""
    n = np.array([-u[1], u[0]])
    s = np.arange(-half, half + 0.01, 0.5)
    xs = p[0] + t[None, :] * u[0] + s[:, None] * n[0]
    ys = p[1] + t[None, :] * u[1] + s[:, None] * n[1]
    return s, _sample(gray, xs, ys).mean(axis=1)


def _edge_stats(gray, p, u, t):
    s, prof = _profile(gray, p, u, t)
    contrast = float(prof[-4:].mean() - prof[:4].mean())
    g = np.abs(np.diff(prof)) / 0.5
    sigma = abs(contrast) / max(float(g.max()), 1e-6) / 2.507 if abs(contrast) > 1 else 1.0
    return contrast, float(np.clip(sigma, 0.4, 4.0))


def detect(rgb: np.ndarray, mask: tuple[int, int, int, int]) -> list[Line]:
    H, W = rgb.shape[:2]
    x0, y0, x1, y1 = mask
    mw, mh = x1 - x0, y1 - y0
    m = int(max(24, 0.7 * max(mw, mh)))
    wx0, wy0, wx1, wy1 = max(0, x0 - m), max(0, y0 - m), min(W, x1 + m), min(H, y1 + m)
    sub = rgb[wy0:wy1, wx0:wx1]
    gray = cv2.cvtColor(sub, cv2.COLOR_RGB2GRAY)
    gblur = cv2.GaussianBlur(gray, (0, 0), 1.0)
    edges = cv2.Canny(gblur, 30, 90)
    rx0, ry0, rx1, ry1 = x0 - wx0, y0 - wy0, x1 - wx0, y1 - wy0
    edges[max(0, ry0 - 3) : ry1 + 3, max(0, rx0 - 3) : rx1 + 3] = 0
    segs = cv2.HoughLinesP(edges, 1, np.pi / 360, threshold=10, minLineLength=14, maxLineGap=5)
    if segs is None:
        return []
    ey, ex = np.nonzero(edges)
    pts = np.stack([ex, ey], axis=1).astype(np.float32)
    gf = gray.astype(np.float32)
    found: list[Line] = []
    rect = (rx0, ry0, rx1, ry1)
    cand = sorted(np.asarray(segs).reshape(-1, 4), key=lambda s: -np.hypot(s[2] - s[0], s[3] - s[1]))
    for sx0, sy0, sx1, sy1 in cand[:40]:
        u = np.array([sx1 - sx0, sy1 - sy0], np.float32)
        u /= np.linalg.norm(u)
        p = np.array([sx0, sy0], np.float32)
        for _ in range(2):  # refit once on all supporting edge pixels
            d = pts - p
            perp = np.abs(d[:, 0] * -u[1] + d[:, 1] * u[0])
            inl = pts[perp < FIT_TOL]
            if len(inl) < 10:
                break
            vx, vy, cx, cy = cv2.fitLine(inl, cv2.DIST_L2, 0, 0.01, 0.01).ravel()
            u = np.array([vx, vy], np.float32)
            p = np.array([cx, cy], np.float32)
        if len(inl) < 10:
            continue
        rng = _clip(p, u, rect)
        if rng is None:
            continue
        t_in, t_out = rng
        t = (inl - p) @ u
        ok = True
        for lo, hi in ((t_in - m, t_in - 1), (t_out + 1, t_out + m)):
            # Clip the support range to the sub-image.
            r2 = _clip(p, u, (0, 0, wx1 - wx0 - 1, wy1 - wy0 - 1))
            lo, hi = max(lo, r2[0]), min(hi, r2[1])
            if hi - lo < 10:
                ok = False
                break
            bins = np.unique(np.floor(t[(t >= lo) & (t <= hi)]).astype(int))
            if len(bins) < MIN_SUPPORT * (hi - lo):
                ok = False
                break
        if not ok:
            continue
        # Same edge on both sides: contrast measured just outside the mask at both ends.
        c1, s1 = _edge_stats(gf, p, u, np.arange(t_in - 12, t_in - 3, 1.0))
        c2, s2 = _edge_stats(gf, p, u, np.arange(t_out + 3, t_out + 12, 1.0))
        if min(abs(c1), abs(c2)) < MIN_CONTRAST or c1 * c2 < 0 or abs(c1 - c2) > 0.5 * max(abs(c1), abs(c2)):
            continue
        # Duplicates (the same edge found twice).
        dup = False
        for f in found:
            fu = np.array(f.u)
            ang = np.degrees(np.arccos(min(1.0, abs(float(fu @ u)))))
            dist = abs(float((p + [wx0, wy0] - np.array(f.p)) @ np.array([-fu[1], fu[0]])))
            if ang < MAX_ANGLE_DEG and dist < 4:
                dup = True
        if dup:
            continue
        found.append(Line((float(p[0] + wx0), float(p[1] + wy0)), (float(u[0]), float(u[1])), 0.5 * (s1 + s2), float(t_in), float(t_out)))
        if len(found) >= MAX_LINES:
            break
    return found


def enforce(filled: np.ndarray, rgb: np.ndarray, mask, off: tuple[int, int], lines: list[Line]) -> np.ndarray:
    """Rebuild a band around each line in `filled` (window at `off`) as a clean step."""
    if not lines:
        return filled
    x0, y0, x1, y1 = mask
    ox, oy = off
    side = filled.shape[0]
    comp = rgb[oy : oy + side, ox : ox + side].astype(np.float32).copy()
    comp[y0 - oy : y1 - oy, x0 - ox : x1 - ox] = filled[y0 - oy : y1 - oy, x0 - ox : x1 - ox]
    out = filled.copy()
    hy, hx = np.mgrid[y0:y1, x0:x1].astype(np.float32)
    reg = out[y0 - oy : y1 - oy, x0 - ox : x1 - ox]
    for ln in lines:
        p = np.array(ln.p, np.float32) - [ox, oy]
        u = np.array(ln.u, np.float32)
        n = np.array([-u[1], u[0]], np.float32)
        sg = ln.sigma
        band = int(np.ceil(3 * sg)) + 2
        t_arr = np.arange(ln.t_in - 2, ln.t_out + 2.01, 1.0, dtype=np.float32)
        cols = []
        for sgn in (-1, 1):
            acc = 0
            for k in (1, 2, 3):
                off_ = sgn * (band + k)
                xs = p[0] + t_arr * u[0] + off_ * n[0]
                ys = p[1] + t_arr * u[1] + off_ * n[1]
                acc = acc + np.stack([_sample(comp[..., c], xs[None], ys[None])[0] for c in range(3)], axis=1)
            col = acc / 3
            col = cv2.GaussianBlur(col[None], (0, 0), 2.0, borderType=cv2.BORDER_REPLICATE)[0]
            cols.append(col)
        a_col, b_col = cols
        dx, dy = hx - ox - p[0], hy - oy - p[1]
        tt = dx * u[0] + dy * u[1]
        dd = dx * n[0] + dy * n[1]
        A = np.stack([np.interp(tt, t_arr, a_col[:, c]) for c in range(3)], axis=-1)
        B = np.stack([np.interp(tt, t_arr, b_col[:, c]) for c in range(3)], axis=-1)
        s = 0.5 * (1 + _erf(dd / (sg * 1.4142)))[..., None]
        step = A * (1 - s) + B * s
        w = np.clip((band + 2 - np.abs(dd)) / 2.0, 0, 1)[..., None]
        # Only along the part of the line that is inside the mask.
        w = w * ((tt > ln.t_in - 1) & (tt < ln.t_out + 1))[..., None]
        reg[:] = reg * (1 - w) + step * w
    return out


def _erf(x: np.ndarray) -> np.ndarray:
    """Abramowitz-Stegun erf approximation (max error 1.5e-7), vectorized."""
    s = np.sign(x)
    a = np.abs(x)
    t = 1.0 / (1.0 + 0.3275911 * a)
    y = 1.0 - (((((1.061405429 * t - 1.453152027) * t) + 1.421413741) * t - 0.284496736) * t + 0.254829592) * t * np.exp(-a * a)
    return (s * y).astype(np.float32)
