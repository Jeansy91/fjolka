"""Cheap post-processing of the filled area: match the sharpness and the grain of the surroundings.

LaMa fills are smoother than the picture around them. The ring of known pixels around the
mask tells how sharp and how grainy the cover is; the fill is sharpened (edges only) and
given matching grain until it measures about the same.
"""

from __future__ import annotations

import cv2
import numpy as np

MAX_AMOUNT = 1.5  # strongest unsharp amount tried
TARGET = 0.5  # sharpen until the fill reaches this share of the ring's Laplacian variance
GRAIN_SEED = 7


def ring_mask(shape: tuple[int, int], mask: tuple[int, int, int, int]) -> np.ndarray:
    """Boolean image: band of known pixels around the mask rectangle."""
    x0, y0, x1, y1 = mask
    H, W = shape
    b = max(8, int(0.12 * max(x1 - x0, y1 - y0)))
    r = np.zeros((H, W), bool)
    r[max(0, y0 - b) : min(H, y1 + b), max(0, x0 - b) : min(W, x1 + b)] = True
    r[y0:y1, x0:x1] = False
    # Stay away from the mask edge itself: logo remnants and the feather live there.
    g = 2
    r[max(0, y0 - g) : min(H, y1 + g), max(0, x0 - g) : min(W, x1 + g)] = False
    return r


def _gray(img: np.ndarray) -> np.ndarray:
    return img[..., 0] * 0.299 + img[..., 1] * 0.587 + img[..., 2] * 0.114


def lap_var(gray: np.ndarray, sel: np.ndarray) -> float:
    lap = cv2.Laplacian(gray.astype(np.float32), cv2.CV_32F, ksize=1)
    return float(np.mean(lap[sel] ** 2)) if sel.any() else 0.0


def _noise_sigma(gray: np.ndarray, sel: np.ndarray) -> float:
    """Grain level: robust std of the 1 px high-pass in flat spots (low local gradient)."""
    g = gray.astype(np.float32)
    hp = g - cv2.GaussianBlur(g, (0, 0), 1.0)
    gx, gy = cv2.Sobel(cv2.GaussianBlur(g, (0, 0), 1.5), cv2.CV_32F, 1, 0), cv2.Sobel(cv2.GaussianBlur(g, (0, 0), 1.5), cv2.CV_32F, 0, 1)
    flat = np.hypot(gx, gy) < 12
    s = sel & flat
    if s.sum() < 50:
        return 0.0
    return float(1.4826 * np.median(np.abs(hp[s] - np.median(hp[s]))))


def match_detail(filled: np.ndarray, rgb: np.ndarray, mask, off: tuple[int, int]) -> np.ndarray:
    """Sharpen and grain `filled` (window-sized float image at offset `off`) towards the ring statistics.

    Only the mask region of the window is touched. Window and image share pixels, so the ring
    is read from `rgb` directly.
    """
    x0, y0, x1, y1 = mask
    ox, oy = off
    H, W = rgb.shape[:2]
    side = filled.shape[0]
    rg = ring_mask((H, W), mask)
    ring = rg[oy : oy + side, ox : ox + side]
    if ring.sum() < 100:
        return filled
    src = rgb[oy : oy + side, ox : ox + side].astype(np.float32)
    inner = np.zeros((side, side), bool)
    g = 3
    inner[y0 - oy + g : y1 - oy - g, x0 - ox + g : x1 - ox - g] = True
    if inner.sum() < 50:
        return filled
    out = filled.copy()
    gs = _gray(src)
    target = TARGET * lap_var(gs, ring)
    base = lap_var(_gray(out), inner)
    if target > 1.0 and base < target:
        blur = cv2.GaussianBlur(out, (0, 0), 1.2)
        detail = np.clip(out - blur, -20, 20)  # no new dark / bright specks
        # Edge-aware: weight by local gradient energy so flat areas do not get amplified noise.
        gray_b = cv2.GaussianBlur(_gray(out).astype(np.float32), (0, 0), 1.0)
        mag = np.hypot(cv2.Sobel(gray_b, cv2.CV_32F, 1, 0), cv2.Sobel(gray_b, cv2.CV_32F, 0, 1))
        w = np.clip(mag / 40.0, 0.15, 1.0)[..., None]
        lo, hi = 0.0, MAX_AMOUNT
        for _ in range(7):
            mid = (lo + hi) / 2
            cand = out + mid * w * detail
            if lap_var(_gray(np.clip(cand, 0, 255)), inner) < target:
                lo = mid
            else:
                hi = mid
        out = np.clip(out + lo * w * detail, 0, 255)
    # Grain: top up the noise floor of flat areas to the ring's.
    sr = _noise_sigma(gs, ring)
    sf = _noise_sigma(_gray(out), inner | ring)  # ring is untouched, inner is the fill
    sf = _noise_sigma(_gray(out), inner)
    if sr > 0.8 and sf < sr:
        extra = float(np.sqrt(sr * sr - sf * sf))
        rng = np.random.default_rng(GRAIN_SEED)
        n = cv2.GaussianBlur(rng.standard_normal((side, side)).astype(np.float32), (0, 0), 0.6)
        n /= max(float(n.std()), 1e-6)
        flat = np.clip(1.0 - mag_of(out) / 40.0, 0.0, 1.0)
        out = np.clip(out + (extra * n * flat)[..., None], 0, 255)
    res = filled.copy()
    sl = (slice(y0 - oy, y1 - oy), slice(x0 - ox, x1 - ox))
    res[sl] = out[sl]
    return res


def mag_of(img: np.ndarray) -> np.ndarray:
    g = cv2.GaussianBlur(_gray(img).astype(np.float32), (0, 0), 1.0)
    return np.hypot(cv2.Sobel(g, cv2.CV_32F, 1, 0), cv2.Sobel(g, cv2.CV_32F, 0, 1))
