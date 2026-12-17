import zlib
import numpy as np
import pytest
from PIL import Image, ImageDraw, ImageFont

from app.detect import detect, iou
from synth import make_background, paste_logo, render_logo

KINDS = ["gradient", "flat", "noise", "stripes", "dark", "light"]


def _cases():
    rng = np.random.default_rng(7)
    cases = []
    i = 0
    for kind in KINDS:
        for corner in ["bl", "br", "tl", "tr"]:
            frac = float(rng.choice([0.08, 0.12, 0.16, 0.2, 0.25, 0.3]))
            inv = bool(i % 2)
            cases.append((kind, corner, frac, inv, 1.6 + 0.3 * rng.random(), 600 + 100 * (i % 5)))
            i += 1
    return cases


@pytest.mark.parametrize("kind,corner,frac,inv,aspect,size", _cases())
def test_detects_logo(kind, corner, frac, inv, aspect, size):
    rng = np.random.default_rng(zlib.crc32((kind + corner).encode()))
    bg = make_background(kind, size, rng)
    logo = render_logo(int(frac * size), aspect, inv)
    img, truth = paste_logo(bg, logo, corner)
    boxes = detect(img)
    assert boxes, "logo not found"
    b = boxes[0]
    assert iou((b.x, b.y, b.w, b.h), truth) > 0.85, (b, truth)
    assert 0 <= b.score <= 1


def test_recoloured_logo():
    rng = np.random.default_rng(3)
    bg = make_background("gradient", 800, rng)
    logo = render_logo(140, 1.75, False, tint=(120, 10, 20))
    img, truth = paste_logo(bg, logo, "br")
    boxes = detect(img)
    assert boxes and iou((boxes[0].x, boxes[0].y, boxes[0].w, boxes[0].h), truth) > 0.85


def _clean_covers():
    rng = np.random.default_rng(11)
    covers = []
    for kind in KINDS:
        for _ in range(2):
            covers.append((f"plain-{kind}", make_background(kind, 700, rng)))
    # Large text blocks.
    for n in range(4):
        im = Image.fromarray(make_background("gradient", 700, rng))
        d = ImageDraw.Draw(im)
        for row in range(6):
            d.text((30, 400 + row * 45 if n % 2 else 30 + row * 45), "ADVISORY BOARD EXPLICIT", font=ImageFont.load_default(size=38 + 4 * n), fill=(255, 255, 255))
        covers.append((f"text{n}", np.asarray(im)))
    # Black rectangles of other aspect ratios, with and without white text.
    for i, (w, h) in enumerate([(120, 120), (200, 60), (90, 160), (150, 150), (240, 90), (110, 60), (140, 100)]):
        im = Image.fromarray(make_background("light" if i % 2 else "flat", 700, rng))
        d = ImageDraw.Draw(im)
        x, y = (30, 700 - h - 30) if i % 2 else (700 - w - 30, 30)
        d.rectangle([x, y, x + w, y + h], fill=(0, 0, 0))
        if i % 3 == 0:
            d.text((x + 8, y + h // 3), "TEXT", font=ImageFont.load_default(size=h // 4), fill=(255, 255, 255))
        covers.append((f"rect{w}x{h}", np.asarray(im)))
    # Black and white stripe band at the bottom (similar bands, wrong shape).
    im = Image.fromarray(make_background("flat", 700, rng))
    d = ImageDraw.Draw(im)
    d.rectangle([20, 560, 330, 680], fill=(0, 0, 0))
    d.rectangle([20, 590, 330, 650], fill=(255, 255, 255))
    covers.append(("bands-wide", np.asarray(im)))
    # Checkerboard / high-contrast photo-like noise.
    covers.append(("saltpepper", (rng.random((700, 700, 3)) > 0.5).astype(np.uint8) * 255))
    return covers


def test_no_false_positives():
    covers = _clean_covers()
    assert len(covers) >= 20
    for name, img in covers:
        boxes = detect(img)
        assert not boxes, f"false positive on {name}: {boxes}"


def test_speed():
    import time

    rng = np.random.default_rng(1)
    img, _ = paste_logo(make_background("noise", 1000, rng), render_logo(180), "bl")
    detect(img)
    t = time.perf_counter()
    for _ in range(3):
        detect(img)
    per = (time.perf_counter() - t) / 3
    print(f"detect time {per * 1000:.0f} ms")
    assert per < 0.5


def _dark_cases():
    yy = np.linspace(0, 1, 1200, dtype=np.float32)[:, None, None]
    xx = np.linspace(0, 1, 1200, dtype=np.float32)[None, :, None]
    rng = np.random.default_rng(21)
    navy = np.broadcast_to(np.array([12, 18, 40], np.float32) * (1 - yy) + np.array([6, 8, 24], np.float32) * yy, (1200, 1200, 3))
    near_black = np.full((1200, 1200, 3), 4, np.float32)
    # Dark on the left, light on the right: only one side of the frame blends in.
    half = np.broadcast_to(np.where(xx < 0.3, 10.0, 200.0), (1200, 1200, 3)).astype(np.float32)
    # Dark photo-like vignette with grain.
    vig = np.broadcast_to((10 + 60 * np.exp(-((xx - 0.3) ** 2 / 0.03 + (yy - 0.3) ** 2 / 0.05)))[..., :1], (1200, 1200, 3)) + rng.normal(0, 6, (1200, 1200, 3))
    return [
        ("navy-br", navy, "br", 0.18, False),
        ("navy-bl", navy, "bl", 0.16, False),
        ("black-br", near_black, "br", 0.12, False),
        ("black-bl-inv", near_black, "bl", 0.2, True),
        ("half-bl", half, "bl", 0.22, False),
        ("half-br", half, "br", 0.15, False),
        ("vignette-bl", vig, "bl", 0.16, False),
        ("vignette-tr", vig, "tr", 0.25, False),
    ]


@pytest.mark.parametrize("name,bg,corner,frac,inv", _dark_cases(), ids=lambda v: v if isinstance(v, str) else "")
def test_dark_background_full_outer_rect(name, bg, corner, frac, inv):
    img, truth = paste_logo(np.clip(bg, 0, 255).astype(np.uint8), render_logo(int(frac * 1200), 1.7, inv), corner, 0.03)
    boxes = detect(img)
    assert boxes, name
    b = boxes[0]
    tx, ty, tw, th = truth
    d = {"left": b.x - tx, "top": b.y - ty, "right": (tx + tw) - (b.x + b.w), "bottom": (ty + th) - (b.y + b.h)}
    # Negative = box extends past the true rect. At most 3 px outside, never more than 1 px inside.
    for side, v in d.items():
        assert -3 <= v <= 1, (name, side, d)
