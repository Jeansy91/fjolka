"""Detector for the soft, small logo of real covers.

The classic logo on a scaled-down cover (300 px) has no clean inner border line and its
text is blurred, so the template matching in `detect.py` cannot see it. What survives is
the layout and the lettering rhythm:

1. A cheap band scan finds windows with a dark / bright / dark vertical layout that holds
   across the whole width (black band with "PARENTAL", white band with "ADVISORY", black
   band with "EXPLICIT CONTENT"). It runs over the whole image, so logos away from the
   corners are found too.
2. The best windows are refined: scale, aspect ratio and position are searched on a small
   normalized patch.
3. The patch is scored. The decisive cue is text-likeness: the letters of "ADVISORY" and
   "PARENTAL" repeat at a regular pitch, so the column profile of those bands correlates
   with itself at about one letter (pitch peak) while it does not at one or two pixels
   (smooth photo content does). Photos, large lettering and plain shapes score low on that.

The older "PARENTAL GUIDANCE / EXPLICIT LYRICS" logo is wider (about 2:1) and so heavily
lettered that the band means hardly differ. It gets its own pass (`wide_*`) with its own
candidates: instead of the means it looks for the thin rows and side margins between the
letters and the band edges, which are black, white, white, black from top to bottom.
"""

from __future__ import annotations

from dataclasses import dataclass

import cv2
import numpy as np

WORK_SIZE = 400  # longest side of the image the band scan runs on
PW, PH = 96, 64  # normalized patch size
MIN_W = 26  # smallest logo width (px, at the working size)
MAX_W_FRAC = 0.34
SCALE_STEP = 1.15
BAND_ASPECT = 1.45  # aspect used for the band scan (the scan is tolerant)
MIN_BAND_CONTRAST = 30.0  # gray levels, of the band scan
MAX_CANDIDATES = 10
REFINE_TOP = 4
ASPECTS = (1.3, 1.45, 1.6, 1.75)

# Pitch of the letters in patch pixels: "ADVISORY" and "PARENTAL" (8 letters over the band width).
LAG_MID = (9, 12)
LAG_TOP = (8, 12)
LAG_BOT = (4, 6)


@dataclass
class Cand:
    x: int
    y: int
    w: int
    h: int
    pol: int  # +1 black logo, -1 inverted
    score: float = 0.0


def _iou(a, b) -> float:
    ax0, ay0, ax1, ay1 = a[0], a[1], a[0] + a[2], a[1] + a[3]
    bx0, by0, bx1, by1 = b[0], b[1], b[0] + b[2], b[1] + b[3]
    iw = max(0, min(ax1, bx1) - max(ax0, bx0))
    ih = max(0, min(ay1, by1) - max(ay0, by0))
    inter = iw * ih
    union = a[2] * a[3] + b[2] * b[3] - inter
    return inter / union if union else 0.0


def _band_map(g: np.ndarray, w: int, h: int) -> np.ndarray | None:
    """Per top-left position: how well the window has bright mid band between dark outer bands.

    The window is cut into three column segments and the weakest one counts, so the layout
    has to hold across the width (a lit face or a single bright blob does not).
    """
    H, W = g.shape
    ny, nx = H - h + 1, W - w + 1
    if ny <= 0 or nx <= 0:
        return None
    segs = 3
    sw = max(2, int(0.84 * w / segs))
    sx0 = int(0.08 * w)
    tl, ml, bl = max(2, int(0.22 * h)), max(2, int(0.30 * h)), max(2, int(0.20 * h))
    tc = max(1, int(0.04 * h)) + tl // 2
    mc = int(0.34 * h) + ml // 2
    bc = min(int(0.77 * h) + bl // 2, h - 1)
    mx = cv2.blur(g, (sw, 1), borderType=cv2.BORDER_REPLICATE)
    vt = cv2.blur(mx, (1, tl), borderType=cv2.BORDER_REPLICATE)
    vm = cv2.blur(mx, (1, ml), borderType=cv2.BORDER_REPLICATE)
    vb = cv2.blur(mx, (1, bl), borderType=cv2.BORDER_REPLICATE)
    d = np.minimum(vm[mc : mc + ny] - vt[tc : tc + ny], vm[mc : mc + ny] - vb[bc : bc + ny])
    out = None
    for s in range(segs):
        off = sx0 + s * sw + sw // 2
        part = d[:, off : off + nx]
        out = part if out is None else np.minimum(out, part)
    return out


def candidates(gray: np.ndarray) -> list[Cand]:
    """Windows with the dark / bright / dark layout, both polarities, all scales."""
    H, W = gray.shape
    found: list[tuple[float, Cand]] = []
    for pol in (1, -1):
        g = gray if pol > 0 else 255.0 - gray
        w = MIN_W
        while w <= MAX_W_FRAC * max(H, W):
            h = int(round(w / BAND_ASPECT))
            m = _band_map(g, w, h)
            if m is not None:
                m = m.copy()
                for _ in range(3):
                    _, v, _, loc = cv2.minMaxLoc(m)
                    if v < MIN_BAND_CONTRAST:
                        break
                    found.append((float(v), Cand(loc[0], loc[1], w, h, pol)))
                    m[max(0, loc[1] - h // 2) : loc[1] + h // 2, max(0, loc[0] - w // 2) : loc[0] + w // 2] = -1e9
            w = max(w + 1, int(w * SCALE_STEP))
    found.sort(key=lambda t: -t[0])
    picked: list[Cand] = []
    for _, c in found:
        if all(c.pol != p.pol or _iou((c.x, c.y, c.w, c.h), (p.x, p.y, p.w, p.h)) < 0.3 for p in picked):
            picked.append(c)
        if len(picked) >= MAX_CANDIDATES:
            break
    return picked


def _norm_patch(gray: np.ndarray, x: int, y: int, w: int, h: int, pol: int) -> tuple[np.ndarray, float, float] | None:
    """Window resized to PW x PH, polarity-normalized, stretched between its 5 % and 95 % levels."""
    H, W = gray.shape
    if x < 0 or y < 0 or x + w > W or y + h > H or w < 12 or h < 8:
        return None
    p = cv2.resize(gray[y : y + h, x : x + w], (PW, PH), interpolation=cv2.INTER_AREA)
    if pol < 0:
        p = 255.0 - p
    n = PW * PH
    part = np.partition(p.ravel(), (int(0.05 * n), int(0.95 * n)))
    lo, hi = float(part[int(0.05 * n)]), float(part[int(0.95 * n)])
    q = np.clip((p - lo) / max(hi - lo, 1.0), 0.0, 1.0)
    return q, lo, hi


def _pitch(v: np.ndarray, lags: tuple[int, int]) -> float:
    """Autocorrelation at the letter pitch minus the one at 2-5 px: high for regular lettering only."""
    v = v - v.mean()
    e = float(v @ v)
    if e < 1e-6:
        return 0.0
    n = len(v)
    ac = np.correlate(v, v, "full")[n - 1 :] / e
    return float(ac[lags[0] : lags[1] + 1].max() - ac[2:6].mean())


def _edge_dark(q: np.ndarray) -> float:
    """Darkness of the outermost pixel rows and columns: the black frame sits right at a tight box."""
    side = np.concatenate([q[:, :2][:20].ravel(), q[:, :2][46:].ravel(), q[:, -2:][:20].ravel(), q[:, -2:][46:].ravel()])
    return float(1.0 - (q[:2].mean() + q[-2:].mean() + side.mean()) / 3)


def _quick(q: np.ndarray) -> tuple[float, float, float, float]:
    """(pitch of the middle band, pitch of the top band, band contrast, edge darkness) of a normalized patch."""
    top, mid, bot = q[3:17, 10:86].mean(), q[22:42, 10:86].mean(), q[48:61, 10:86].mean()
    return (
        _pitch(q[24:40, 6:90].mean(axis=0), LAG_MID),
        _pitch(q[5:15, 6:90].mean(axis=0), LAG_TOP),
        float(min(mid - top, mid - bot)),
        _edge_dark(q),
    )


def features(gray: np.ndarray, x: int, y: int, w: int, h: int, pol: int) -> dict | None:
    r = _norm_patch(gray, x, y, w, h, pol)
    if r is None:
        return None
    q, lo, hi = r
    pmid, ptop, con, edge = _quick(q)
    return {
        "lo": lo,
        "hi": hi,
        "con": con,
        "frame": float(1.0 - (q[:, :3].mean() + q[:, -3:].mean()) / 2),
        "pmid": pmid,
        "ptop": ptop,
        "edge": edge,
        "pbot": _pitch(q[50:59, 6:90].mean(axis=0), LAG_BOT),
    }


def _objective(pmid: float, ptop: float, con: float, edge: float) -> float:
    return pmid + ptop + con + 0.8 * edge


def _search(gray, cx, cy, h0, pol, scales, aspects, shifts):
    """Best (objective, box) over scales of height h0, aspect ratios and relative shifts."""
    best = (-1e9, None)
    for s in scales:
        hh = int(round(h0 * s))
        for a in aspects:
            ww = int(round(hh * a))
            for dx, dy in shifts:
                bx, by = int(round(cx - ww / 2 + dx * ww)), int(round(cy - hh / 2 + dy * hh))
                r = _norm_patch(gray, bx, by, ww, hh, pol)
                if r is None:
                    continue
                o = _objective(*_quick(r[0]))
                if o > best[0]:
                    best = (o, (bx, by, ww, hh))
    return best


_COARSE_SHIFTS = [(dx, dy) for dy in (-0.1, 0.0, 0.1) for dx in (-0.1, 0.0, 0.1)]
_FINE_SHIFTS = [(0, 0), (-0.04, 0), (0.04, 0), (0, -0.05), (0, 0.05)]


BAND_TOP, BAND_BOT, BAND_INSET = 0.28, 0.69, 0.035  # white band rows and side inset, of the logo size


def snap(
    gray: np.ndarray,
    box: tuple[int, int, int, int],
    pol: int,
    bands: tuple[float, float, float] = (BAND_TOP, BAND_BOT, BAND_INSET),
    aspects: tuple[float, float] = (1.15, 1.9),
) -> tuple[int, int, int, int]:
    """Fit the box to the sharp edges of the white band.

    The white band is the crispest thing in the logo: its top and bottom edges are the
    strongest vertical steps (dark to bright, bright to dark) and its ends the strongest
    horizontal ones. Its place in the logo is fixed, so edges at the expected spacing give
    the whole rectangle, also when the black frame merges with a dark background.
    """
    band_top, band_bot, inset = bands
    H, W = gray.shape
    x, y, w, h = box
    g = cv2.GaussianBlur(gray if pol > 0 else 255.0 - gray, (0, 0), 0.7)
    ry, rh = max(2, int(0.15 * h)), max(2, int(0.15 * h))
    rx, rw = max(2, int(0.15 * w)), max(2, int(0.15 * w))
    c0, c1 = max(1, x + int(0.2 * w)), min(W - 1, x + int(0.8 * w))
    r0, r1 = max(1, y + int(0.3 * h)), min(H - 1, y + int(0.65 * h))
    if c1 <= c0 + 2 or r1 <= r0 + 2:
        return box
    gy = (g[2:, c0:c1] - g[:-2, c0:c1]).mean(axis=1)  # gy[r - 1]: step between rows r - 1 and r + 1
    ys, hs = np.meshgrid(np.arange(y - ry, y + ry + 1), np.arange(h - rh, h + rh + 1), indexing="ij")
    yt = np.clip(np.rint(ys + band_top * hs).astype(int), 1, H - 2) - 1
    yb = np.clip(np.rint(ys + band_bot * hs).astype(int), 1, H - 2) - 1
    y0i = np.clip(ys, 1, H - 2) - 1
    y1i = np.clip(ys + hs, 1, H - 2) - 1
    # Band edges plus, where the background is brighter than the frame, the outer edge of the frame.
    sy = gy[yt] - gy[yb] + np.maximum(-gy[y0i], 0) + np.maximum(gy[y1i], 0)
    iy, ih = np.unravel_index(int(np.argmax(sy)), sy.shape)
    ny, nh = int(ys[iy, ih]), int(hs[iy, ih])
    r0, r1 = max(1, ny + int(band_top * nh) + 1), min(H - 1, ny + int(band_bot * nh) - 1)
    if r1 <= r0 + 1:
        return box
    gx = (g[r0:r1, 2:] - g[r0:r1, :-2]).mean(axis=0)
    xs, ws = np.meshgrid(np.arange(x - rx, x + rx + 1), np.arange(w - rw, w + rw + 1), indexing="ij")
    xl = np.clip(np.rint(xs + inset * ws).astype(int), 1, W - 2) - 1
    xr = np.clip(np.rint(xs + (1 - inset) * ws).astype(int), 1, W - 2) - 1
    x0i = np.clip(xs, 1, W - 2) - 1
    x1i = np.clip(xs + ws, 1, W - 2) - 1
    sx = gx[xl] - gx[xr] + np.maximum(-gx[x0i], 0) + np.maximum(gx[x1i], 0)
    ix, iw = np.unravel_index(int(np.argmax(sx)), sx.shape)
    nx, nw = int(xs[ix, iw]), int(ws[ix, iw])
    if nw < 12 or nh < 8 or not aspects[0] <= nw / nh <= aspects[1]:
        return box
    nx0, ny0 = max(0, nx), max(0, ny)
    return nx0, ny0, min(W, nx + nw) - nx0, min(H, ny + nh) - ny0


def refine(gray: np.ndarray, cands: list[Cand]) -> list[tuple[Cand, dict]]:
    """Search scale, aspect ratio and position around the windows, best REFINE_TOP only."""
    stage1 = []
    for c in cands:
        o, box = _search(gray, c.x + c.w / 2, c.y + c.h / 2, c.h, c.pol, (1.0, 1.15), (1.4, 1.65), _COARSE_SHIFTS)
        if box is not None:
            stage1.append((o, box, c.pol))
    stage1.sort(key=lambda t: -t[0])
    out = []
    for o1, (x, y, w, h), pol in stage1[:REFINE_TOP]:
        cx, cy = x + w / 2, y + h / 2
        asp = w / h
        rough = (x, y, w, h)
        _, fine = _search(gray, cx, cy, h, pol, (0.92, 1.0, 1.08), (asp * 0.92, asp, asp * 1.08), _FINE_SHIFTS)
        if fine is not None:
            x, y, w, h = fine
        snapped = snap(gray, rough, pol)
        pick = []
        for b in (rough, snapped):
            r = _norm_patch(gray, *b, pol)
            if r is not None:
                pick.append((_objective(*_quick(r[0])), b))
        x, y, w, h = max(pick)[1] if pick else rough
        f = features(gray, x, y, w, h, pol)
        if f is not None:
            out.append((Cand(x, y, w, h, pol), f))
    return out



def score(f: dict) -> float:
    """0..1 from the lettering rhythm, the band contrast and absolute black / white levels."""
    if f["lo"] > 60 or f["hi"] < 150 or f["con"] < 0.2:  # needs real black and white, and visible bands
        return 0.0
    text = min(f["pmid"], f["ptop"])
    tx = float(np.clip((text - 0.35) / 0.45, 0.0, 1.0))
    if tx <= 0:
        return 0.0
    return float(np.clip(0.3 + 0.5 * tx + 0.2 * min(1.0, f["con"] / 0.4), 0.0, 1.0))


# --- the wide "PARENTAL GUIDANCE" layout ----------------------------------------------------

WIDE_ASPECT = 2.0  # aspect of the band scan
WIDE_ASPECTS = (1.85, 2.0, 2.15)
WIDE_BANDS = (0.27, 0.72, 0.01)  # white band rows and side inset, of the logo size
MIN_WIDE_CONTRAST = 40.0  # gray levels, of the weakest rim in the band scan


def _wide_map(g: np.ndarray, w: int, h: int) -> np.ndarray | None:
    """Per top-left position: the weakest black-to-white step between the rims of the layout.

    Rows that hold no letters: the white band just inside its top and bottom edge, against
    the black rows just outside it and at the outer edges of the logo. As in `_band_map`, the
    weakest of three column segments counts.
    """
    H, W = g.shape
    ny, nx = H - h + 1, W - w + 1
    if ny <= 0 or nx <= 0:
        return None
    segs = 3
    sw = max(2, int(0.9 * w / segs))
    sx0 = int(0.05 * w)
    mx = cv2.blur(g, (sw, 1), borderType=cv2.BORDER_REPLICATE)
    k = np.ones((3 if h < 60 else 5, 1), np.uint8)  # tolerance for the thin rows
    white, black = cv2.dilate(mx, k), cv2.erode(mx, k)

    def rows(a: np.ndarray, f: float) -> np.ndarray:
        r = min(h - 1, int(f * h))
        return a[r : r + ny]

    top, bot = rows(white, 0.30), rows(white, 0.69)
    d = np.minimum(top - rows(black, 0.23), bot - rows(black, 0.76))
    d = np.minimum(d, np.minimum(top - rows(black, 0.03), bot - rows(black, 0.96)))
    out = None
    for s in range(segs):
        off = sx0 + s * sw + sw // 2
        part = d[:, off : off + nx]
        out = part if out is None else np.minimum(out, part)
    return out


def _wide_quick(q: np.ndarray) -> dict:
    """Layout and lettering measures of a normalized patch for the wide logo."""
    rows = q[:, 8:88].mean(axis=1)
    white_top, white_bot = rows[16:23].max(), rows[41:48].max()
    rim = min(
        white_top - rows[10:18].min(),
        white_bot - rows[46:54].min(),
        white_top - rows[:3].min(),
        white_bot - rows[61:].min(),
    )
    # Side margins: white beside the middle word, black beside the other two lines. The same
    # column near each edge is compared, with some play for a box that is a pixel or two off.
    d = q[21:44].mean(axis=0) - np.maximum(q[3:14].mean(axis=0), q[50:61].mean(axis=0))
    side = min(d[:5].max(), d[-5:].max())
    # Share of white in the three bands: each holds letters on the other colour.
    fill = (float((q[4:14, 6:90] > 0.5).mean()), float((q[21:44, 6:90] > 0.5).mean()), float((q[50:60, 6:90] > 0.5).mean()))
    return {
        "rim": float(rim),
        "side": float(side),
        "fill": fill,
        "pmid": _pitch(q[24:40, 4:92].mean(axis=0), LAG_MID),
        "pbot": _pitch(q[50:59, 4:92].mean(axis=0), LAG_BOT),
    }


def _wide_objective(f: dict) -> float:
    return f["pmid"] + 0.5 * f["pbot"] + f["rim"] + f["side"]


def wide_candidates(gray: np.ndarray) -> list[Cand]:
    """Windows with the rims of the wide layout, both polarities, all scales."""
    H, W = gray.shape
    found: list[tuple[float, Cand]] = []
    for pol in (1, -1):
        g = gray if pol > 0 else 255.0 - gray
        w = MIN_W
        while w <= MAX_W_FRAC * max(H, W):
            h = int(round(w / WIDE_ASPECT))
            m = _wide_map(g, w, h)
            if m is not None:
                for _ in range(3):
                    _, v, _, loc = cv2.minMaxLoc(m)
                    if v < MIN_WIDE_CONTRAST:
                        break
                    found.append((float(v), Cand(loc[0], loc[1], w, h, pol)))
                    m[max(0, loc[1] - h // 2) : loc[1] + h // 2, max(0, loc[0] - w // 2) : loc[0] + w // 2] = -1e9
            w = max(w + 1, int(w * SCALE_STEP))
    found.sort(key=lambda t: -t[0])
    picked: list[Cand] = []
    for _, c in found:
        if all(c.pol != p.pol or _iou((c.x, c.y, c.w, c.h), (p.x, p.y, p.w, p.h)) < 0.3 for p in picked):
            picked.append(c)
        if len(picked) >= MAX_CANDIDATES:
            break
    return picked


def wide_features(gray: np.ndarray, x: int, y: int, w: int, h: int, pol: int) -> dict | None:
    r = _norm_patch(gray, x, y, w, h, pol)
    if r is None:
        return None
    q, lo, hi = r
    return {"lo": lo, "hi": hi, **_wide_quick(q)}


def wide_refine(gray: np.ndarray, cands: list[Cand]) -> list[tuple[Cand, dict]]:
    """Like `refine`, with the measures and band positions of the wide layout."""

    def measure(box, pol) -> float:
        f = wide_features(gray, *box, pol)
        return -1e9 if f is None else _wide_objective(f)

    def search(cx, cy, h0, pol, scales, aspects, shifts):
        boxes = []
        for s in scales:
            hh = int(round(h0 * s))
            for a in aspects:
                ww = int(round(hh * a))
                boxes += [(int(round(cx - ww / 2 + dx * ww)), int(round(cy - hh / 2 + dy * hh)), ww, hh) for dx, dy in shifts]
        return max(((measure(b, pol), b) for b in boxes), default=(-1e9, None))

    stage1 = []
    for c in cands:
        o, box = search(c.x + c.w / 2, c.y + c.h / 2, c.h, c.pol, (1.0, 1.08), WIDE_ASPECTS, _FINE_SHIFTS)
        if box is None:
            continue
        # Most covers have nothing close to the layout: skip the costly second search for those.
        # (The side margins are no help here, the box is still too rough for them.)
        f = wide_features(gray, *box, c.pol)
        if f is not None and f["lo"] <= 80 and f["hi"] >= 130 and f["rim"] >= 0.3 and f["pmid"] >= 0.2:
            stage1.append((o, box, c.pol))
    stage1.sort(key=lambda t: -t[0])
    out = []
    for _, rough, pol in stage1[:REFINE_TOP]:
        x, y, w, h = rough
        _, fine = search(x + w / 2, y + h / 2, h, pol, (0.93, 1.0, 1.07), (w / h * 0.95, w / h, w / h * 1.05), _COARSE_SHIFTS)
        snapped = snap(gray, fine, pol, WIDE_BANDS, (1.7, 2.35))
        # The box that passes with the higher score, else the better measured one.
        best = None
        for b in (rough, fine, snapped):
            f = wide_features(gray, *b, pol)
            if f is not None:
                key = (wide_score(f), _wide_objective(f))
                if best is None or key > best[0]:
                    best = (key, b, f)
        if best is not None:
            out.append((Cand(*best[1], pol), best[2]))
    return out


def wide_score(f: dict) -> float:
    """0..1 for the wide logo: black and white rims, lettering in all bands, regular pitch."""
    if f["lo"] > 60 or f["hi"] < 150 or f["rim"] < 0.4 or f["side"] < 0.4:
        return 0.0
    top, mid, bot = f["fill"]
    if not (0.15 <= top <= 0.8 and 0.25 <= mid <= 0.75 and 0.08 <= bot <= 0.75):
        return 0.0
    if f["pmid"] + f["pbot"] + f["rim"] + f["side"] < 1.95:  # one cue may be weak, not all of them
        return 0.0
    tx = min((f["pmid"] - 0.45) / 0.3, (f["pbot"] - 0.2) / 0.3)
    if tx <= 0:
        return 0.0
    return float(np.clip(0.55 + 0.25 * min(1.0, tx) + 0.2 * min(1.0, f["rim"] / 0.7), 0.0, 1.0))


def find(gray: np.ndarray) -> list[tuple[tuple[int, int, int, int], float]]:
    """Logo boxes (x, y, w, h) with scores, best first. `gray` is HxW float32."""
    found = _merged(refine(gray, candidates(gray)), score)
    wide = _merged(wide_refine(gray, wide_candidates(gray)), wide_score)
    # Where both passes hit, the first one wins (the wide box tends to cut into the frame of the
    # narrower logo), grown if the wide box clearly sticks out. A wide box that lies mostly
    # inside counts as the same logo. The first pass can also hit a wide logo, with a box padded
    # far beyond it: a wide box of clearly wide shape and much smaller area replaces that one.
    for box, s in wide:
        for i, (old, old_s) in enumerate(found):
            if _overlap(box, old) > 0.5:
                padded = box[2] >= 1.95 * box[3] and old[2] * old[3] > 1.4 * box[2] * box[3]
                found[i] = (box, max(s, old_s)) if padded else (_cover(old, box), old_s)
                break
        else:
            found.append((box, s))
    return sorted(found, key=lambda t: -t[1])


def _overlap(a: tuple[int, int, int, int], b: tuple[int, int, int, int]) -> float:
    """Shared area as a share of the smaller box."""
    iw = max(0, min(a[0] + a[2], b[0] + b[2]) - max(a[0], b[0]))
    ih = max(0, min(a[1] + a[3], b[1] + b[3]) - max(a[1], b[1]))
    return iw * ih / min(a[2] * a[3], b[2] * b[3])


def _cover(a: tuple[int, int, int, int], b: tuple[int, int, int, int]) -> tuple[int, int, int, int]:
    """`a`, grown to the union with `b` if `b` sticks out by more than a tenth of the width."""
    x0, y0 = min(a[0], b[0]), min(a[1], b[1])
    x1, y1 = max(a[0] + a[2], b[0] + b[2]), max(a[1] + a[3], b[1] + b[3])
    if max(a[0] - x0, a[1] - y0, x1 - a[0] - a[2], y1 - a[1] - a[3]) <= 0.1 * a[2]:
        return a
    return x0, y0, x1 - x0, y1 - y0


def _merged(refined: list[tuple[Cand, dict]], rate) -> list[tuple[tuple[int, int, int, int], float]]:
    """The boxes that score, best first, without overlaps."""
    found = [((c.x, c.y, c.w, c.h), rate(f)) for c, f in refined]
    found.sort(key=lambda t: -t[1])
    out: list[tuple[tuple[int, int, int, int], float]] = []
    for b, s in found:
        if s > 0 and all(_iou(b, o[0]) < 0.3 for o in out):
            out.append((b, s))
    return out
