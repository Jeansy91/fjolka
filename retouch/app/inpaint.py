"""LaMa inpainting of a rectangular region with minimal side effects.

The model works on 512x512 only. To keep sharpness we never shrink the whole
cover: a square context window around the mask is cut at native resolution
(scaled up to 512 when smaller, down only when larger), and only the
masked pixels are pasted back into the untouched original.
"""

from __future__ import annotations

import math

import cv2
import numpy as np

from . import lines, patch, postfx

MODEL_SIZE = 512
CONTEXT_FACTOR = 2.4  # context window side relative to the mask size
SNAP_MAX = 45.0  # RGB distance below which a fill pixel may be pulled onto a palette colour
SMOOTH_RMS = 3.0  # max residual RMS of the quadratic ring fit for the smooth-surface correction
MIN_DILATE = 6
DILATE_FRAC = 0.05
GROW_STEP = 7  # px added on a side with logo remnants (must clear the 3 px feather ramp)
MAX_RETRIES = 2
FEATHER = 3  # alpha ramp length in px, inside the mask only


METHODS = ("lama", "patch")


class BadBox(ValueError):
    pass


def dilate_box(box: tuple[int, int, int, int], W: int, H: int) -> tuple[int, int, int, int]:
    """Return the mask rectangle (x0, y0, x1, y1), the box grown by max(6 px, 5 % of its short side)."""
    x, y, w, h = box
    d = max(MIN_DILATE, int(round(DILATE_FRAC * min(w, h))))
    return max(0, x - d), max(0, y - d), min(W, x + w + d), min(H, y + h + d)


def validate_box(box: tuple[int, int, int, int], W: int, H: int) -> None:
    x, y, w, h = box
    if w < 4 or h < 4:
        raise BadBox("box is too small")
    if x < 0 or y < 0 or x + w > W or y + h > H:
        raise BadBox("box is outside the image")
    if w * h > 0.35 * W * H or max(w, h) > 0.6 * max(W, H):
        raise BadBox("box is too large to be a logo")


def _window(mask: tuple[int, int, int, int], W: int, H: int) -> tuple[int, int, int]:
    """Square context window (x, y, side) containing the mask, clamped to the image."""
    mx0, my0, mx1, my1 = mask
    side = max(MODEL_SIZE, int(math.ceil(CONTEXT_FACTOR * max(mx1 - mx0, my1 - my0))))
    side = min(side, W, H)
    side = max(side, max(mx1 - mx0, my1 - my0))
    side = min(side, max(W, H))
    cx, cy = (mx0 + mx1) / 2, (my0 + my1) / 2
    x = int(round(cx - side / 2))
    y = int(round(cy - side / 2))
    x = min(max(0, x), max(0, W - side))
    y = min(max(0, y), max(0, H - side))
    return x, y, side


def _feather_alpha(mask: tuple[int, int, int, int], W: int, H: int) -> np.ndarray:
    """Alpha for the mask rectangle: ramps 0->1 over FEATHER px at edges not on the image border."""
    x0, y0, x1, y1 = mask

    def ramp(n: int, lo_edge: bool, hi_edge: bool) -> np.ndarray:
        i = np.arange(n, dtype=np.float32)
        a = np.ones(n, np.float32)
        if lo_edge:
            a = np.minimum(a, (i + 1) / (FEATHER + 1))
        if hi_edge:
            a = np.minimum(a, (n - i) / (FEATHER + 1))
        return a

    ax = ramp(x1 - x0, x0 > 0, x1 < W)
    ay = ramp(y1 - y0, y0 > 0, y1 < H)
    return np.minimum(ay[:, None], ax[None, :])


def _unsharp(img: np.ndarray, amount: float = 0.5, sigma: float = 1.0) -> np.ndarray:
    blur = cv2.GaussianBlur(img, (0, 0), sigma)
    return np.clip(img + amount * (img - blur), 0, 255)


def _ring(rgb: np.ndarray, mask, off, side: int) -> np.ndarray:
    """Known pixels in a band around the mask (inside the context window), as Nx3 float."""
    x0, y0, x1, y1 = mask
    H, W = rgb.shape[:2]
    b = max(8, int(0.12 * max(x1 - x0, y1 - y0)))
    ox, oy = off
    ax0, ay0 = max(ox, x0 - b), max(oy, y0 - b)
    ax1, ay1 = min(ox + side, W, x1 + b), min(oy + side, H, y1 + b)
    sub = rgb[ay0:ay1, ax0:ax1]
    keep = np.ones(sub.shape[:2], bool)
    keep[y0 - ay0 : y1 - ay0, x0 - ax0 : x1 - ax0] = False
    return sub[keep].astype(np.float32)


def _palette(ring: np.ndarray) -> np.ndarray | None:
    """Dominant flat colours of the surroundings, or None when they are not a few flat colours.

    Greedy clustering: the most common quantized colour seeds a cluster of all pixels
    within 14 RGB levels. A cluster only counts as a flat colour when its spread is
    tiny, so gradients (wide clusters) and grainy photos never produce a palette.
    """
    if len(ring) < 200:
        return None
    n = len(ring)
    rest = ring
    pal = []
    covered = 0
    for _ in range(6):
        if len(rest) < 0.15 * n:
            break
        q = (rest // 8).astype(np.int32)
        key = q[:, 0] * 10000 + q[:, 1] * 100 + q[:, 2]
        uniq, counts = np.unique(key, return_counts=True)
        seed = rest[key == uniq[counts.argmax()]].mean(axis=0)
        near = np.linalg.norm(rest - seed, axis=1) <= 14
        members = rest[near]
        if len(members) < 0.03 * n or members.std(axis=0).max() > 4.0:
            return None
        pal.append(members.mean(axis=0))
        covered += len(members)
        rest = rest[~near]
    if covered < 0.85 * n:
        return None
    return np.array(pal, np.float32)


def _fix_tone(rgb: np.ndarray, filled: np.ndarray, mask, off, side: int) -> np.ndarray:
    """Undo LaMa's slow colour drift where the surroundings are a few flat colours.

    LaMa shifts the tone of large holes by a few levels (up to ~15 on saturated flat
    colours). When the ring around the mask consists of a small palette (flat colour,
    stripes, posters), fill pixels that are close to a palette colour are pulled onto it.
    Pixels far from every palette colour (stripe edges, new structure) are untouched,
    and photos or gradients have no small palette, so they are left alone.
    """
    pal = _palette(_ring(rgb, mask, off, side))
    if pal is None:
        return _smooth_fix(rgb, filled, mask, off, side)
    x0, y0, x1, y1 = mask
    ox, oy = off
    reg = filled[y0 - oy : y1 - oy, x0 - ox : x1 - ox]
    low = cv2.GaussianBlur(reg, (0, 0), 1.5)
    dist = np.linalg.norm(low[:, :, None, :] - pal[None, None], axis=3)
    j = dist.argmin(axis=2)
    d = np.take_along_axis(dist, j[..., None], axis=2)[..., 0]
    w = np.clip((SNAP_MAX - d) / (0.4 * SNAP_MAX), 0, 1)[..., None]
    # Pull the pixels themselves (not just their blur) so single-pixel LaMa speckle in flat areas goes too.
    corr = cv2.GaussianBlur(w, (0, 0), 1.0)[..., None] * (pal[j] - reg)
    out = filled.copy()
    out[y0 - oy : y1 - oy, x0 - ox : x1 - ox] = reg + corr
    return out


def _smooth_fix(rgb: np.ndarray, filled: np.ndarray, mask, off, side: int) -> np.ndarray:
    """Smooth (gradient) surroundings: pull the fill's low frequencies onto a fitted surface.

    A quadratic surface is fitted to the ring around the mask. It is trusted only when it
    describes the ring almost perfectly (RMS residual <= SMOOTH_RMS, i.e. no texture or
    edges), then the fill's slow drift towards it is removed. Detail is not touched.
    """
    x0, y0, x1, y1 = mask
    ox, oy = off
    H, W = rgb.shape[:2]
    b = max(8, int(0.12 * max(x1 - x0, y1 - y0)))
    ax0, ay0 = max(ox, x0 - b), max(oy, y0 - b)
    ax1, ay1 = min(ox + side, W, x1 + b), min(oy + side, H, y1 + b)
    yy, xx = np.mgrid[ay0:ay1, ax0:ax1]
    known = np.ones(yy.shape, bool)
    known[y0 - ay0 : y1 - ay0, x0 - ax0 : x1 - ax0] = False

    def design(xv, yv):
        u, v = (xv - (x0 + x1) / 2) / side, (yv - (y0 + y1) / 2) / side
        return np.stack([np.ones_like(u), u, v, u * u, u * v, v * v], axis=-1).astype(np.float64)

    A = design(xx[known], yy[known])
    if len(A) < 200:
        return filled
    Y = rgb[ay0:ay1, ax0:ax1][known].astype(np.float64)
    coef, *_ = np.linalg.lstsq(A, Y, rcond=None)
    if np.sqrt(np.mean((A @ coef - Y) ** 2)) > SMOOTH_RMS:
        return filled
    hy, hx = np.mgrid[y0:y1, x0:x1]
    pred = (design(hx, hy) @ coef).astype(np.float32)
    reg = filled[y0 - oy : y1 - oy, x0 - ox : x1 - ox]
    sigma = max(3.0, min(y1 - y0, x1 - x0) / 8)
    corr = np.clip(cv2.GaussianBlur(pred - reg, (0, 0), sigma), -25, 25)
    out = filled.copy()
    out[y0 - oy : y1 - oy, x0 - ox : x1 - ox] = reg + corr
    return out


def _to_model_size(crop: np.ndarray, cm: np.ndarray) -> tuple[np.ndarray, np.ndarray]:
    """Resize a square crop and its mask to the model size (down with AREA, up with CUBIC).

    Small windows are scaled up instead of padded. Padding (reflect) puts a mirrored copy of the
    logo next to the hole and LaMa copies it back as a ghost; edge padding leaves vertical streaks.
    """
    side = crop.shape[0]
    interp = cv2.INTER_AREA if side > MODEL_SIZE else cv2.INTER_CUBIC
    small = np.clip(cv2.resize(crop, (MODEL_SIZE, MODEL_SIZE), interpolation=interp), 0, 255).astype(np.uint8)
    sm = cv2.resize(cm, (MODEL_SIZE, MODEL_SIZE), interpolation=cv2.INTER_NEAREST)
    # Make sure the resized mask still covers the whole logo.
    return small, cv2.dilate(sm, np.ones((3, 3), np.uint8))


def _fill_window(engine, crop: np.ndarray, cm: np.ndarray) -> np.ndarray:
    """Run LaMa on a square crop (uint8 HxWx3) with mask `cm` (0/1). Returns float32 crop-sized fill."""
    side = crop.shape[0]
    if side == MODEL_SIZE:
        small, sm = crop, cm
    else:
        small, sm = _to_model_size(crop, cm)
    inp = np.ascontiguousarray(small.transpose(2, 0, 1)[None].astype(np.float32) / 255.0)
    out = engine.run(inp, sm[None, None].astype(np.float32))[0]
    out = np.clip(out.transpose(1, 2, 0), 0, 255)
    if side == MODEL_SIZE:
        return out
    if side > MODEL_SIZE:
        return _unsharp(cv2.resize(out, (side, side), interpolation=cv2.INTER_LANCZOS4))
    return cv2.resize(out, (side, side), interpolation=cv2.INTER_AREA)


def _remnant_sides(rgb: np.ndarray, mask) -> list[str]:
    """Sides of the mask where a strip of the logo survives just outside it.

    A remnant is a straight run along the mask edge that is near-pure white or black
    and differs strongly from the pixels a few px further out. Real content such as
    stripes continues outward, so it does not match.
    """
    x0, y0, x1, y1 = mask
    H, W = rgb.shape[:2]
    t, gap = 3, 6  # strip thickness, distance of the reference strip
    strips = {
        "top": (y0 - t >= 0 and y0 - gap - t >= 0, lambda a, b: rgb[y0 - b : y0 - a, x0:x1]),
        "bottom": (y1 + gap + t <= H, lambda a, b: rgb[y1 + a : y1 + b, x0:x1]),
        "left": (x0 - t >= 0 and x0 - gap - t >= 0, lambda a, b: rgb[y0:y1, x0 - b : x0 - a].transpose(1, 0, 2)),
        "right": (x1 + gap + t <= W, lambda a, b: rgb[y0:y1, x1 + a : x1 + b].transpose(1, 0, 2)),
    }
    found = []
    for name, (ok, get) in strips.items():
        if not ok:
            continue
        near = get(0, t).astype(np.int32).mean(axis=0)  # along-edge profile, nearest strip
        far = get(gap, gap + t).astype(np.int32).mean(axis=0)
        pure = (near.min(axis=1) >= 235) | (near.max(axis=1) <= 20)
        differs = np.abs(near - far).max(axis=1) > 60
        if (pure & differs).mean() >= 0.5:
            found.append(name)
    return found


def _grow(mask, sides: list[str], W: int, H: int):
    x0, y0, x1, y1 = mask
    g = GROW_STEP
    return (
        max(0, x0 - g) if "left" in sides else x0,
        max(0, y0 - g) if "top" in sides else y0,
        min(W, x1 + g) if "right" in sides else x1,
        min(H, y1 + g) if "bottom" in sides else y1,
    )


def inpaint(engine, rgb: np.ndarray, box: tuple[int, int, int, int], detail: bool = True, method: str = "lama") -> np.ndarray:
    """Remove the content inside `box` (x, y, w, h) from an HxWx3 uint8 image.

    If part of the logo survives right outside the mask (the box was a bit tight), the
    mask is grown on that side and the fill is redone, at most MAX_RETRIES times.
    """
    H, W = rgb.shape[:2]
    if method not in METHODS:
        raise BadBox(f"unknown method {method!r}")
    validate_box(box, W, H)
    if min(H, W) < 16:
        raise BadBox("image is too small")
    mask = dilate_box(box, W, H)
    for _ in range(MAX_RETRIES):
        sides = _remnant_sides(rgb, mask)
        if not sides:
            break
        mask = _grow(mask, sides, W, H)
    return _inpaint_mask(engine, rgb, mask, detail, method)


def _inpaint_mask(engine, rgb: np.ndarray, mask, detail: bool = True, method: str = "lama") -> np.ndarray:
    H, W = rgb.shape[:2]
    mx0, my0, mx1, my1 = mask
    wx, wy, side = _window(mask, W, H)

    crop = rgb[wy : wy + side, wx : wx + side]
    rx0, ry0, rx1, ry1 = mx0 - wx, my0 - wy, mx1 - wx, my1 - wy
    cm = np.zeros((side, side), np.uint8)
    cm[ry0:ry1, rx0:rx1] = 1

    if method == "patch":
        # Real pixels copied from around the mask: no model, no sharpening needed.
        pf, (px, py) = patch.fill(rgb, mask)
        filled = crop.astype(np.float32)
        filled[ry0:ry1, rx0:rx1] = pf[my0 - py : my1 - py, mx0 - px : mx1 - px]
    else:
        # LaMa never sees the logo: the ONNX graph multiplies the image by (1 - mask) itself.
        filled = _fill_window(engine, crop, cm)
        filled = _fix_tone(rgb, filled, mask, (wx, wy), side)
        if detail:
            filled = lines.enforce(filled, rgb, mask, (wx, wy), lines.detect(rgb, mask))
            filled = postfx.match_detail(filled, rgb, mask, (wx, wy))

    region = np.clip(filled[ry0:ry1, rx0:rx1], 0, 255)
    alpha = _feather_alpha(mask, W, H)[..., None]
    orig = rgb[my0:my1, mx0:mx1].astype(np.float32)
    blended = np.clip(np.rint(orig * (1 - alpha) + region * alpha), 0, 255).astype(np.uint8)
    result = rgb.copy()
    result[my0:my1, mx0:mx1] = blended
    return result
