"""Synthetic covers and a PA-style logo for tests (rendered, not the real artwork)."""

from __future__ import annotations

import numpy as np
from PIL import Image, ImageDraw, ImageFont


def _fit_text(draw, text, box, font_size_hint, fill):
    x0, y0, x1, y1 = box
    size = font_size_hint
    while size > 4:
        font = ImageFont.load_default(size=size)
        l, t, r, b = draw.textbbox((0, 0), text, font=font)
        if r - l <= x1 - x0 and b - t <= y1 - y0:
            break
        size -= 2
    cx, cy = (x0 + x1) / 2, (y0 + y1) / 2
    draw.text((cx - (l + r) / 2, cy - (t + b) / 2), text, font=font, fill=fill)


def render_logo(width: int, aspect: float = 1.7, inverted: bool = False, tint=None) -> Image.Image:
    """Render a logo of `width` px (RGB). Drawn at 6x and downsampled for clean edges."""
    ss = 6
    w = width * ss
    h = int(w / aspect)
    fg, bg = ((255, 255, 255), (0, 0, 0)) if not inverted else ((0, 0, 0), (255, 255, 255))
    if tint is not None:
        bg = tint if not inverted else (255, 255, 255)
        fg = (255, 255, 255) if not inverted else tint
    im = Image.new("RGB", (w, h), bg)
    d = ImageDraw.Draw(im)
    inset, line = int(0.05 * h), max(2, int(0.035 * h))
    d.rectangle([inset, inset, w - inset - 1, h - inset - 1], fill=fg)
    d.rectangle([inset + line, inset + line, w - inset - line - 1, h - inset - line - 1], fill=bg)
    m0, m1 = int(0.31 * h), int(0.69 * h)
    d.rectangle([inset, m0, w - inset - 1, m1], fill=fg)
    pw = int(0.08 * w)
    _fit_text(d, "PARENTAL", (pw, int(0.12 * h), w - pw, int(0.28 * h)), 400, fg)
    _fit_text(d, "ADVISORY", (pw, int(0.34 * h), w - pw, int(0.66 * h)), 600, bg)
    _fit_text(d, "EXPLICIT CONTENT", (pw, int(0.72 * h), w - pw, int(0.88 * h)), 400, fg)
    return im.resize((width, int(round(width / aspect))), Image.LANCZOS)


def make_background(kind: str, size: int, rng: np.random.Generator) -> np.ndarray:
    yy, xx = np.mgrid[0:size, 0:size].astype(np.float32) / size
    if kind == "gradient":
        c0, c1 = rng.uniform(20, 235, 3), rng.uniform(20, 235, 3)
        t = (0.6 * xx + 0.4 * yy)[..., None]
        img = c0 * (1 - t) + c1 * t
    elif kind == "flat":
        img = np.ones((size, size, 3), np.float32) * rng.uniform(15, 240, 3)
    elif kind == "dark":
        img = np.ones((size, size, 3), np.float32) * rng.uniform(0, 25, 3)
    elif kind == "light":
        img = np.ones((size, size, 3), np.float32) * rng.uniform(235, 255, 3)
    elif kind == "noise":
        base = rng.uniform(40, 200, 3)
        lowfreq = rng.normal(0, 1, (size // 16 + 2, size // 16 + 2, 3)).astype(np.float32)
        lf = np.array(Image.fromarray(((lowfreq * 40 + 128).clip(0, 255)).astype(np.uint8)).resize((size, size), Image.BICUBIC), np.float32) - 128
        img = base + lf * 0.8 + rng.normal(0, 12, (size, size, 3))
    elif kind == "stripes":
        period = max(8, size // 12)
        s = ((np.arange(size) // period) % 2)[None, :, None].astype(np.float32)
        a, b = rng.uniform(20, 120, 3), rng.uniform(140, 240, 3)
        img = a * (1 - s) + b * s + np.zeros((size, size, 3), np.float32)
    else:
        raise ValueError(kind)
    return np.clip(img, 0, 255).astype(np.uint8)


def paste_logo(bg: np.ndarray, logo: Image.Image, corner: str, margin_frac: float = 0.03):
    size = bg.shape[0]
    lw, lh = logo.size
    m = int(margin_frac * size)
    x = m if corner[1] == "l" else size - lw - m
    y = m if corner[0] == "t" else size - lh - m
    out = bg.copy()
    out[y : y + lh, x : x + lw] = np.asarray(logo)
    return out, (x, y, lw, lh)
