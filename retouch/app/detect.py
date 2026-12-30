"""Locate the Parental Advisory logo on a cover.

Pipeline:
1. Multi-scale normalized cross-correlation (TM_CCOEFF_NORMED) of a synthetic
   template against a downscaled grayscale cover. Only the top and bottom
   strips are searched. An inverted logo is the negated correlation, so one
   pass covers both polarities.
2. Every candidate is refined at full resolution to the real rectangle edges
   (threshold + connected component), falling back to the coarse box.
3. The refined box is verified structurally (aspect ratio, dark outer frame,
   bright inner border, dark/bright/dark band profile). The final score mixes
   the correlation and the structural checks.
4. Real covers carry a small, soft logo without that inner border line, which this
   template path cannot see. `bands.find` looks for it separately (band layout plus the
   regular rhythm of the lettering, anywhere in the image). Its boxes are added when they do
   not overlap a box from steps 1-3. A second pass there covers the wider
   "PARENTAL GUIDANCE" variant.
5. A box from either path must also carry the words of the logo (`wording.py`, on the full
   resolution image for steps 1-3). That check and the structure score together give the final
   score, which the threshold applies to.
"""

from __future__ import annotations

from dataclasses import dataclass

import cv2
import numpy as np

from . import bands, template, wording

# Raise it when the detection changes, so Fjolka looks again at covers with an older result.
DETECTOR_VERSION = 3

WORK_SIZE = 720  # longest side of the search image
MIN_WIDTH_FRAC = 0.06
MAX_WIDTH_FRAC = 0.34
SCALE_STEP = 1.09
STRIP_FRAC = 0.42
MIN_TEMPLATE_W = 22
MAX_CANDIDATES = 8
ASPECT_RANGE = (1.45, 2.15)


@dataclass
class Box:
    x: int
    y: int
    w: int
    h: int
    score: float

    def as_dict(self) -> dict:
        return {"x": self.x, "y": self.y, "w": self.w, "h": self.h, "score": round(float(self.score), 4)}


def iou(a: tuple[int, int, int, int], b: tuple[int, int, int, int]) -> float:
    ax0, ay0, ax1, ay1 = a[0], a[1], a[0] + a[2], a[1] + a[3]
    bx0, by0, bx1, by1 = b[0], b[1], b[0] + b[2], b[1] + b[3]
    iw = max(0, min(ax1, bx1) - max(ax0, bx0))
    ih = max(0, min(ay1, by1) - max(ay0, by0))
    inter = iw * ih
    union = a[2] * a[3] + b[2] * b[3] - inter
    return inter / union if union else 0.0


_template_cache: dict[int, np.ndarray] = {}


def _template(h: int) -> np.ndarray:
    t = _template_cache.get(h)
    if t is None:
        t = template.render(h).astype(np.float32)
        _template_cache[h] = t
    return t


def _coarse_candidates(gray: np.ndarray) -> list[tuple[float, int, int, int, int, int]]:
    """Return (score, polarity, x, y, w, h) candidates in `gray` coordinates."""
    h, w = gray.shape
    strip = max(8, int(h * STRIP_FRAC))
    strips = [(0, gray[:strip]), (h - strip, gray[h - strip :])]
    if strip * 2 >= h:
        strips = [(0, gray)]
    out = []
    tw = max(MIN_TEMPLATE_W, int(w * MIN_WIDTH_FRAC))
    max_tw = int(w * MAX_WIDTH_FRAC)
    while tw <= max_tw:
        th = int(round(tw / template.ASPECT))
        t = _template(th)
        for y_off, s in strips:
            if s.shape[0] < t.shape[0] or s.shape[1] < t.shape[1]:
                continue
            r = cv2.matchTemplate(s, t, cv2.TM_CCOEFF_NORMED)
            r = np.nan_to_num(r, nan=0.0, posinf=0.0, neginf=0.0)
            mnv, mx, _, mxloc = cv2.minMaxLoc(r)
            out.append((float(mx), 1, mxloc[0], mxloc[1] + y_off, t.shape[1], t.shape[0]))
            loc = np.unravel_index(int(np.argmin(r)), r.shape)
            out.append((-float(mnv), -1, int(loc[1]), int(loc[0]) + y_off, t.shape[1], t.shape[0]))
        tw = max(tw + 1, int(round(tw * SCALE_STEP)))
    out.sort(reverse=True)
    picked: list[tuple[float, int, int, int, int, int]] = []
    for c in out:
        if all(iou(c[2:], p[2:]) < 0.3 for p in picked):
            picked.append(c)
        if len(picked) >= MAX_CANDIDATES:
            break
    return picked


def _fine_search(
    small: np.ndarray, box: tuple[int, int, int, int], pol: int
) -> tuple[tuple[int, int, int, int], float]:
    """Re-match around a coarse box with finer scale and aspect steps."""
    H, W = small.shape
    x, y, w, h = box
    mx, my = int(0.3 * w), int(0.3 * h)
    x0, y0 = max(0, x - mx), max(0, y - my)
    x1, y1 = min(W, x + w + mx), min(H, y + h + my)
    region = small[y0:y1, x0:x1]
    best = (-1.0, box)
    for f in (0.85, 0.92, 1.0, 1.08, 1.17, 1.27):
        th = max(8, int(round(h * f)))
        for aspect in (1.6, 1.75, 1.9):
            tw = int(round(th * aspect))
            if region.shape[0] < th or region.shape[1] < tw:
                continue
            t = cv2.resize(_template(max(8, th)), (tw, th), interpolation=cv2.INTER_AREA) if aspect != template.ASPECT else _template(th)
            r = cv2.matchTemplate(region, t, cv2.TM_CCOEFF_NORMED)
            r = np.nan_to_num(r, nan=0.0, posinf=0.0, neginf=0.0) * pol
            _, mx_, _, loc = cv2.minMaxLoc(r)
            if mx_ > best[0]:
                best = (float(mx_), (x0 + loc[0], y0 + loc[1], tw, th))
    return best[1], best[0]


def _full_res_match(gray: np.ndarray, box: tuple[int, int, int, int], pol: int) -> tuple[int, int, int, int]:
    """Fine template search on the full-resolution image around a coarse box."""
    H, W = gray.shape
    x, y, w, h = box
    m = int(0.12 * max(w, h)) + 2
    x0, y0, x1, y1 = max(0, x - m), max(0, y - m), min(W, x + w + m), min(H, y + h + m)
    region = gray[y0:y1, x0:x1].astype(np.float32)
    best = (-1.0, box)
    for f in (0.94, 1.0, 1.06, 1.12, 1.18):
        th = int(round(h * f))
        for aspect in (1.6, 1.7, 1.8, 1.9):
            tw = int(round(th * aspect))
            if region.shape[0] < th or region.shape[1] < tw:
                continue
            t = cv2.resize(_template(max(8, th)), (tw, th), interpolation=cv2.INTER_AREA)
            r = np.nan_to_num(cv2.matchTemplate(region, t, cv2.TM_CCOEFF_NORMED)) * pol
            _, v, _, loc = cv2.minMaxLoc(r)
            if v > best[0]:
                best = (float(v), (x0 + loc[0], y0 + loc[1], tw, th))
    return best[1]


def _snap_edges(gray: np.ndarray, box: tuple[int, int, int, int]) -> tuple[int, int, int, int]:
    """Move each side to the strongest step in the profile across it (+-10 %).

    Works when the frame colour is close to a neighbouring background, where
    thresholding fails. The profile is averaged along the edge, so a changing
    background (stripes) does not hide the step.
    """
    H, W = gray.shape
    x, y, w, h = box
    g = gray.astype(np.float32)
    rx, ry = max(2, int(0.10 * w)), max(2, int(0.10 * h))
    cols = slice(x + int(0.2 * w), x + int(0.8 * w))
    rows = slice(y + int(0.2 * h), y + int(0.8 * h))

    def edge(profile: np.ndarray, pos: int, rad: int, offset: int, outward: int) -> int:
        """Outermost strong step near `pos` (outward is -1 for left/top, +1 for right/bottom).

        The inner white/black border line gives an even stronger step than the
        outer edge, so the strongest step is not the right one; the outermost
        step above 40 % of the maximum is.
        """
        lo, hi = max(1, pos - rad - offset), min(len(profile), pos + rad - offset)
        if hi <= lo:
            return pos
        d = np.abs(profile[lo:hi] - profile[lo - 1 : hi - 1])
        strong = np.flatnonzero(d >= max(20.0, 0.4 * d.max()))
        if len(strong) == 0:
            return pos
        i = strong[0] if outward < 0 else strong[-1]
        return offset + lo + int(i)

    # Left/right: columns profile averaged over the middle rows.
    x0, x1 = max(0, x - rx - 2), min(W, x + w + rx + 2)
    colprof = g[rows, x0:x1].mean(axis=0)
    nx = edge(colprof, x, rx, x0, -1)
    ex = edge(colprof, x + w, rx, x0, 1)
    y0, y1 = max(0, y - ry - 2), min(H, y + h + ry + 2)
    rowprof = g[y0:y1, cols].mean(axis=1)
    ny = edge(rowprof, y, ry, y0, -1)
    ey = edge(rowprof, y + h, ry, y0, 1)
    nw, nh = ex - nx, ey - ny
    if nw < 0.8 * w or nh < 0.8 * h or not (ASPECT_RANGE[0] <= nw / max(nh, 1) <= ASPECT_RANGE[1]):
        return box
    return nx, ny, nw, nh


INSET_FRAC = 0.05  # black/white margin between the outer edge and the inner border line, of box height


def _anchor_box(gray: np.ndarray, box: tuple[int, int, int, int], pol: int) -> tuple[int, int, int, int] | None:
    """Outer rectangle derived from the inner border line.

    The thin inner border is always surrounded by the frame colour, so its outer edge
    stays visible even when the frame blends into a similar background. It is the
    outermost strong step (frame -> line) found while walking inward from each side
    of the approximate box; the outer rectangle is that edge plus the frame margin.
    """
    H, W = gray.shape
    x, y, w, h = box
    g = gray.astype(np.float32) * (1.0 if pol > 0 else -1.0)  # frame is dark, line is bright
    out_r, in_r = max(3, int(0.08 * h)), max(4, int(0.17 * h))
    cols = slice(max(0, x + int(0.25 * w)), min(W, x + int(0.75 * w)))
    rows = slice(max(0, y + int(0.25 * h)), min(H, y + int(0.75 * h)))

    def find(profile: np.ndarray, pos: int, sign: int) -> int | None:
        """First strong rising step walking inward from `pos` (sign +1: increasing index)."""
        n = len(profile)
        idx = np.arange(pos - sign * out_r, pos + sign * in_r + sign, sign)
        idx = idx[(idx >= 1) & (idx < n - 1)]
        if len(idx) < 3:
            return None
        step = profile[idx] - profile[idx - sign]  # positive when brighter than the pixel outside
        peak = step.max()
        if peak < 40:
            return None
        hit = np.flatnonzero(step >= 0.5 * peak)[0]
        return int(idx[hit])  # first pixel of the bright line

    colp = g[rows].mean(axis=0)
    rowp = g[:, cols].mean(axis=1)
    li = find(colp, x, 1)
    ri = find(colp, x + w - 1, -1)
    ti = find(rowp, y, 1)
    bi = find(rowp, y + h - 1, -1)
    if None in (li, ri, ti, bi):
        return None
    ih, iw = bi - ti + 1, ri - li + 1
    if ih < 6 or iw < 6:
        return None
    m = int(round(INSET_FRAC * ih / (1 - 2 * INSET_FRAC)))
    ax, ay, aw, ah = li - m, ti - m, iw + 2 * m, ih + 2 * m
    ax, ay = max(0, ax), max(0, ay)
    aw, ah = min(W, ax + aw) - ax, min(H, ay + ah) - ay
    if not (ASPECT_RANGE[0] <= aw / max(ah, 1) <= ASPECT_RANGE[1]):
        return None
    if iou((ax, ay, aw, ah), box) < 0.6:
        return None
    return ax, ay, aw, ah


def _union(a: tuple[int, int, int, int], b: tuple[int, int, int, int]) -> tuple[int, int, int, int]:
    x0, y0 = min(a[0], b[0]), min(a[1], b[1])
    x1, y1 = max(a[0] + a[2], b[0] + b[2]), max(a[1] + a[3], b[1] + b[3])
    return x0, y0, x1 - x0, y1 - y0


def _refine(gray: np.ndarray, box: tuple[int, int, int, int], pol: int) -> tuple[int, int, int, int]:
    """Snap a coarse box to the real rectangle edges (full resolution)."""
    H, W = gray.shape
    x, y, w, h = box
    mx, my = int(0.18 * w), int(0.18 * h)
    cx0, cy0 = max(0, x - mx), max(0, y - my)
    cx1, cy1 = min(W, x + w + mx), min(H, y + h + my)
    crop = gray[cy0:cy1, cx0:cx1]
    if crop.size == 0:
        return box
    # Threshold halfway between the frame level and the surrounding background.
    frame = float(np.percentile(crop, 4 if pol > 0 else 96))
    border = np.concatenate([crop[:2].ravel(), crop[-2:].ravel(), crop[:, :2].ravel(), crop[:, -2:].ravel()])
    bg = float(np.median(border))
    if abs(bg - frame) < 40:  # frame merges with the background
        return box
    thr = (bg + frame) / 2
    outer = ((crop < thr) if frame < bg else (crop >= thr)).astype(np.uint8)
    n, labels, stats, _ = cv2.connectedComponentsWithStats(outer, connectivity=4)
    if n <= 1:
        return box
    # Component whose bounding box best matches the coarse box.
    best, lab = 0.0, 0
    for i in range(1, n):
        sx, sy, sw, sh, area = (int(v) for v in stats[i])
        if area < 0.02 * w * h:
            continue
        v = iou((cx0 + sx, cy0 + sy, sw, sh), box)
        if v > best:
            best, lab = v, i
    if lab == 0 or best < 0.45:
        return box
    sx, sy, sw, sh = (int(v) for v in stats[lab][:4])
    # Component bled into the background (touches the search window): give up.
    if (sx <= 0 and cx0 > 0) or (sy <= 0 and cy0 > 0) or (sx + sw >= crop.shape[1] and cx1 < W) or (
        sy + sh >= crop.shape[0] and cy1 < H
    ):
        return box
    rx, ry = cx0 + sx, cy0 + sy
    return rx, ry, sw, sh


def _verify(gray: np.ndarray, box: tuple[int, int, int, int], pol: int) -> float:
    """Structural score 0..1 of the refined box."""
    x, y, w, h = box
    if w < 12 or h < 8:
        return 0.0
    aspect = w / h
    if not (ASPECT_RANGE[0] <= aspect <= ASPECT_RANGE[1]):
        return 0.0
    crop = gray[y : y + h, x : x + w]
    g = cv2.resize(crop, (140, 80), interpolation=cv2.INTER_AREA).astype(np.float32)
    if pol < 0:
        g = 255.0 - g
    lo, hi = np.percentile(g, 8), np.percentile(g, 92)
    if hi - lo < 90:  # needs real contrast
        return 0.0
    g = np.clip((g - lo) / (hi - lo), 0, 1)
    dark = g < 0.5

    def ring(k: int) -> np.ndarray:
        m = np.zeros(g.shape, bool)
        m[k : g.shape[0] - k, k : g.shape[1] - k] = True
        m[k + 1 : g.shape[0] - k - 1, k + 1 : g.shape[1] - k - 1] = False
        return m

    f_outer = float(dark[ring(0)].mean())
    f_inner = max(float((~dark)[ring(k)].mean()) for k in range(2, 9))
    # Band profile: dark, bright, dark.
    prof = g[:, 20:120].mean(axis=1)
    ideal = np.zeros(80, np.float32)
    ideal[26:54] = 1.0
    ideal = cv2.GaussianBlur(ideal.reshape(-1, 1), (1, 9), 0).ravel()
    if prof.std() < 1e-3:
        return 0.0
    f_prof = float(np.corrcoef(prof, ideal)[0, 1])
    mid = float(g[30:50, 20:120].mean())
    edge = float((g[8:20, 20:120].mean() + g[60:72, 20:120].mean()) / 2)
    f_contrast = mid - edge
    if f_outer < 0.8 or f_inner < 0.5 or f_prof < 0.45 or f_contrast < 0.2:
        return 0.0
    return float(np.clip(0.3 * f_outer + 0.3 * max(0.0, f_inner) + 0.25 * f_prof + 0.15 * min(1.0, f_contrast / 0.4), 0, 1))


def detect(rgb_or_gray: np.ndarray, threshold: float = 0.6) -> list[Box]:
    """Detect logos. Input is an HxW or HxWx3 uint8 array. Best box first."""
    if rgb_or_gray.ndim == 3:
        gray = cv2.cvtColor(rgb_or_gray[:, :, :3], cv2.COLOR_RGB2GRAY)
    else:
        gray = rgb_or_gray
    H, W = gray.shape
    if min(H, W) < 48:
        return []
    scale = min(1.0, WORK_SIZE / max(H, W))
    small = gray if scale == 1.0 else cv2.resize(gray, (round(W * scale), round(H * scale)), interpolation=cv2.INTER_AREA)
    small = small.astype(np.float32)

    results: list[Box] = []
    for ncc, pol, cx, cy, cw, ch in _coarse_candidates(small):
        if ncc < 0.12:
            break
        (fx, fy, fw, fh), fncc = _fine_search(small, (cx, cy, cw, ch), pol)
        ncc = max(ncc, fncc)
        coarse = (round(fx / scale), round(fy / scale), round(fw / scale), round(fh / scale))
        refined = _refine(gray, coarse, pol)
        if refined == coarse and scale < 1.0:
            # Edge snapping failed (frame merges with the background): re-match at full resolution.
            matched = _full_res_match(gray, coarse, pol)
            snapped = _snap_edges(gray, matched)
            refined = max((matched, snapped), key=lambda b: _verify(gray, b, pol))
        s = _verify(gray, refined, pol)
        if s > 0:
            anchored = _anchor_box(gray, refined, pol)
            if anchored is not None:
                refined = _union(refined, anchored)
        if s <= 0:
            continue
        rhythm = float(np.clip(0.75 * s + 0.25 * min(1.0, ncc / 0.6), 0, 1))
        if rhythm < wording.RHYTHM_OK:
            continue
        x, y, w, h = refined
        x0, y0 = max(0, x), max(0, y)
        w, h = min(W, x + w) - x0, min(H, y + h) - y0
        if any(iou((x0, y0, w, h), (r.x, r.y, r.w, r.h)) >= 0.3 for r in results):
            continue
        checked = wording.check(gray, (x0, y0, w, h), pol)
        if checked is None:
            continue
        score = wording.score(checked[0], rhythm)
        if score >= threshold:
            results.append(Box(x0, y0, w, h, score))
    bscale = min(1.0, bands.WORK_SIZE / max(H, W))
    bsmall = gray if bscale == 1.0 else cv2.resize(gray, (round(W * bscale), round(H * bscale)), interpolation=cv2.INTER_AREA)
    for (bx, by, bw, bh), bscore in bands.find(bsmall.astype(np.float32), threshold):
        x0, y0 = max(0, round(bx / bscale)), max(0, round(by / bscale))
        x1, y1 = min(W, round((bx + bw) / bscale)), min(H, round((by + bh) / bscale))
        b = Box(x0, y0, x1 - x0, y1 - y0, bscore)
        if all(iou((b.x, b.y, b.w, b.h), (r.x, r.y, r.w, r.h)) < 0.3 for r in results):
            results.append(b)
    results.sort(key=lambda b: -b.score)
    return results
