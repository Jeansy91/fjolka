"""Synthetic covers and a PA-style logo for tests (rendered, not the real artwork)."""

from __future__ import annotations

import io

import cv2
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


def _stretched_text(text: str, w: int, h: int, fill: int, bg: int, ink: float = 0.8, stroke: int = 3) -> Image.Image:
    """Bold letters in equal cells across w x h, like the monospaced-looking lettering of the real logo.

    Every glyph is cropped to its ink and stretched to `ink` of its cell width, so the letters
    repeat at a regular pitch with a gap between them (the trait the detector relies on).
    """
    font = ImageFont.load_default(size=160)
    out = Image.new("L", (w, h), bg)
    cell = w / len(text)
    for i, ch in enumerate(text):
        if ch == " ":
            continue
        probe = Image.new("L", (400, 400), bg)
        ImageDraw.Draw(probe).text((40, 40), ch, font=font, fill=fill, stroke_width=stroke, stroke_fill=fill)
        ys, xs = np.nonzero(np.asarray(probe) != bg)
        glyph = probe.crop((xs.min(), ys.min(), xs.max() + 1, ys.max() + 1))
        gw = max(2, min(int(cell * ink), int(glyph.width * h / glyph.height * 1.25)))  # an "I" stays narrow
        out.paste(glyph.resize((gw, h), Image.LANCZOS), (int(i * cell + (cell - gw) / 2), 0))
    return out


def render_real_logo(width: int, aspect: float = 1.45, inverted: bool = False, blur: float = 0.7) -> Image.Image:
    """A logo that resembles the real, small, soft one (not a copy of the artwork).

    A black box without an inner border line; a white band across (almost) the full width
    holds big condensed black "ADVISORY", a black band above holds spaced white "PARENTAL",
    one below holds condensed white "EXPLICIT CONTENT". Slightly blurred, like a cover that
    was scaled down to a few hundred pixels.
    """
    ss = 6
    w = width * ss
    h = int(w / aspect)
    im = Image.new("L", (w, h), 0)
    ins = int(0.035 * w)
    ImageDraw.Draw(im).rectangle([ins, int(0.28 * h), w - ins - 1, int(0.69 * h)], fill=255)

    def put(text, x0, x1, y0, y1, fill, bg, ink=0.8):
        im.paste(_stretched_text(text, int((x1 - x0) * w), int((y1 - y0) * h), fill, bg, ink), (int(x0 * w), int(y0 * h)))

    put("ADVISORY", 0.07, 0.93, 0.32, 0.65, 0, 255)
    put("PARENTAL", 0.12, 0.88, 0.075, 0.215, 255, 0, 0.55)
    put("EXPLICIT CONTENT", 0.08, 0.92, 0.76, 0.915, 255, 0, 0.8)
    a = np.asarray(im.resize((width, int(round(width / aspect))), Image.LANCZOS), np.float32)
    if blur > 0:
        a = cv2.GaussianBlur(a, (0, 0), blur)
    if inverted:
        a = 255.0 - a
    return Image.fromarray(np.repeat(np.clip(a, 0, 255).astype(np.uint8)[..., None], 3, axis=2))


def render_guidance_logo(width: int, aspect: float = 2.0, inverted: bool = False, blur: float = 0.7) -> Image.Image:
    """A logo like the older "PARENTAL GUIDANCE / EXPLICIT LYRICS" one (not a copy of the artwork).

    Wider than the Advisory logo, without any border line: large white "PARENTAL" on black,
    very heavy black "GUIDANCE" on a white band across the full width, white "EXPLICIT LYRICS".
    """
    ss = 6
    w = width * ss
    h = int(w / aspect)
    im = Image.new("L", (w, h), 0)
    ImageDraw.Draw(im).rectangle([0, int(0.27 * h), w - 1, int(0.72 * h)], fill=255)

    def put(text, x0, x1, y0, y1, fill, bg, ink, stroke=7):
        im.paste(_stretched_text(text, int((x1 - x0) * w), int((y1 - y0) * h), fill, bg, ink, stroke), (int(x0 * w), int(y0 * h)))

    put("PARENTAL", 0.03, 0.97, 0.05, 0.215, 255, 0, 0.85, 14)
    put("GUIDANCE", 0.025, 0.975, 0.31, 0.68, 0, 255, 0.7, 9)
    put("EXPLICIT LYRICS", 0.03, 0.97, 0.775, 0.94, 255, 0, 0.75, 11)
    a = np.asarray(im.resize((width, int(round(width / aspect))), Image.LANCZOS), np.float32)
    if blur > 0:
        a = cv2.GaussianBlur(a, (0, 0), blur)
    if inverted:
        a = 255.0 - a
    return Image.fromarray(np.repeat(np.clip(a, 0, 255).astype(np.uint8)[..., None], 3, axis=2))


def jpeg(img: np.ndarray, quality: int = 60) -> np.ndarray:
    """Round-trip an RGB array through JPEG."""
    buf = io.BytesIO()
    Image.fromarray(img).save(buf, "JPEG", quality=quality)
    return np.asarray(Image.open(buf).convert("RGB"))
