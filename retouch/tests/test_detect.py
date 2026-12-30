import zlib
import numpy as np
import pytest
from PIL import Image, ImageDraw, ImageFont

from app import wording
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


# --- the soft, small logo of real covers (no inner border line, blurred, JPEG) ---------------

REAL_CASES = [
    (kind, corner, wd, inv, size)
    for kind, corner, wd, inv, size in [
        ("gradient", "bl", 56, False, 300),
        ("flat", "br", 70, True, 300),
        ("noise", "tl", 56, False, 300),
        ("stripes", "tr", 60, False, 320),
        ("noise", "br", 70, False, 500),
        ("gradient", "br", 110, True, 640),
        ("stripes", "bl", 90, False, 500),
        ("flat", "tl", 52, False, 300),
    ]
]


@pytest.mark.parametrize("kind,corner,wd,inv,size", REAL_CASES)
def test_detects_soft_real_style_logo(kind, corner, wd, inv, size):
    from synth import jpeg, render_real_logo

    rng = np.random.default_rng(zlib.crc32((kind + corner).encode()))
    img, truth = paste_logo(make_background(kind, size, rng), render_real_logo(wd, 1.45, inv), corner, 0.03)
    boxes = detect(jpeg(img, 60))
    assert boxes, "soft logo not found"
    assert iou((boxes[0].x, boxes[0].y, boxes[0].w, boxes[0].h), truth) > 0.55, (boxes[0], truth)
    assert len(boxes) == 1, boxes


def test_detects_soft_logo_away_from_the_corners():
    from synth import jpeg, render_real_logo

    rng = np.random.default_rng(4)
    bg = make_background("noise", 320, rng)
    logo = np.asarray(render_real_logo(62, 1.55))
    bg[96:96 + logo.shape[0], 24:24 + logo.shape[1]] = logo
    boxes = detect(jpeg(bg, 70))
    assert boxes and iou((boxes[0].x, boxes[0].y, boxes[0].w, boxes[0].h), (24, 96, logo.shape[1], logo.shape[0])) > 0.55


def test_soft_style_no_false_positives():
    """Look-alikes at cover size: text rows, hard rectangles and noise, JPEG-compressed."""
    from synth import jpeg

    rng = np.random.default_rng(12)
    covers = []
    for kind in KINDS:
        covers.append(jpeg(make_background(kind, 300, rng), 60))
    for n in range(4):
        im = Image.fromarray(make_background("gradient", 300, rng))
        d = ImageDraw.Draw(im)
        for row in range(5):
            d.text((10, 10 + row * 22 + 140 * (n % 2)), "PARENTAL ADVISORY BOARD EXPLICIT", font=ImageFont.load_default(size=11 + 3 * n), fill=(255, 255, 255))
        covers.append(jpeg(np.asarray(im), 60))
    for i, (w, h) in enumerate([(60, 40), (70, 45), (50, 36)]):
        im = Image.fromarray(make_background("light" if i % 2 else "flat", 300, rng))
        d = ImageDraw.Draw(im)
        d.rectangle([10, 250, 10 + w, 250 + h], fill=(0, 0, 0))
        d.rectangle([10, 262, 10 + w, 276], fill=(255, 255, 255))
        covers.append(jpeg(np.asarray(im), 60))
    covers.append(jpeg((rng.random((300, 300, 3)) > 0.5).astype(np.uint8) * 255, 70))
    for i, img in enumerate(covers):
        assert not detect(img), f"false positive on look-alike {i}"


# --- the wider "PARENTAL GUIDANCE / EXPLICIT LYRICS" variant ---------------------------------

GUIDANCE_CASES = [
    ("gradient", "bl", 56, False, 300),
    ("flat", "br", 60, True, 300),
    ("noise", "tl", 70, False, 300),
    ("stripes", "tr", 90, False, 500),
    ("dark", "bl", 56, False, 300),
    ("light", "br", 110, True, 600),
    ("noise", "br", 130, False, 640),
    ("flat", "tl", 214, False, 1184),
    ("gradient", "br", 180, True, 1000),
    ("stripes", "bl", 220, False, 1200),
]


@pytest.mark.parametrize("kind,corner,wd,inv,size", GUIDANCE_CASES)
def test_detects_guidance_logo(kind, corner, wd, inv, size):
    from synth import jpeg, render_guidance_logo

    rng = np.random.default_rng(zlib.crc32((kind + corner).encode()))
    img, truth = paste_logo(make_background(kind, size, rng), render_guidance_logo(wd, 2.0, inv), corner, 0.03)
    boxes = detect(jpeg(img, 70))
    assert boxes, "guidance logo not found"
    b = boxes[0]
    # The box may be padded, but it must not leave part of the logo behind.
    assert iou((b.x, b.y, b.w, b.h), truth) > 0.5, (b, truth)
    tx, ty, tw, th = truth
    inside = max(0, min(b.x + b.w, tx + tw) - max(b.x, tx)) * max(0, min(b.y + b.h, ty + th) - max(b.y, ty))
    assert inside > 0.93 * tw * th, (b, truth)
    assert len(boxes) == 1, boxes


def test_guidance_style_no_false_positives():
    """Look-alikes of the wide layout: the three bands without text or with irregular marks."""
    from synth import jpeg

    rng = np.random.default_rng(13)
    covers = []
    for i, (w, size) in enumerate([(56, 300), (80, 300), (110, 500), (200, 1000)] * 4):
        im = Image.fromarray(make_background(KINDS[i % len(KINDS)], size, rng))
        d = ImageDraw.Draw(im)
        h = w // 2
        x, y = 10, size - h - 10
        bg, fg = ((0, 0, 0), (255, 255, 255)) if i % 3 else ((255, 255, 255), (0, 0, 0))
        d.rectangle([x, y, x + w, y + h], fill=bg)
        d.rectangle([x, y + int(0.27 * h), x + w, y + int(0.72 * h)], fill=fg)
        if i // 4 % 2:  # irregular blobs in all three bands
            for top, bottom, colour in ((0.08, 0.2, fg), (0.34, 0.66, bg), (0.8, 0.92, fg)):
                px = x + 0.04 * w
                while px < x + 0.92 * w:
                    bw = rng.uniform(0.02, 0.22) * w
                    d.rectangle([px, y + top * h, min(px + bw, x + 0.96 * w), y + bottom * h], fill=colour)
                    px += bw + rng.uniform(0.02, 0.12) * w
        covers.append(jpeg(np.asarray(im), 70))
    for n in range(4):
        im = Image.fromarray(make_background("dark", 300, rng))
        d = ImageDraw.Draw(im)
        for row, text in enumerate(["PARENTS", "GUIDEBOOK", "EXPLAINED LATER"] * 2):
            d.text((12, 20 + row * (26 + 3 * n)), text, font=ImageFont.load_default(size=20 + 5 * n), fill=(255, 255, 255))
        covers.append(jpeg(np.asarray(im), 70))
    for i, img in enumerate(covers):
        assert not detect(img), f"false positive on wide look-alike {i}"


# --- ordinary lettering is no logo ------------------------------------------------------------

LETTERING_STYLES = {  # ink, cover, label behind the text
    "light": ((255, 255, 255), (0, 0, 0), None),
    "dark": ((0, 0, 0), (255, 255, 255), None),
    "label": ((0, 0, 0), (30, 60, 90), (240, 200, 20)),
}


def _lettering(size: int, text: str, px: int, style: str) -> np.ndarray:
    ink, paper, label = LETTERING_STYLES[style]
    im = Image.new("RGB", (size, size), paper)
    d = ImageDraw.Draw(im)
    font = ImageFont.load_default(size=px)
    x, y = 40, size // 2
    lines = text.split("/")
    if label:
        width = max(d.textlength(line, font=font) for line in lines)
        d.rectangle([x - px // 3, y - px // 4, x + width + px // 3, y + int(len(lines) * px * 1.15) + px // 4], fill=label)
    for i, line in enumerate(lines):
        d.text((x, y + i * px * 1.15), line, font=font, fill=ink)
    return np.asarray(im)


# (cover size, words, font size, style, JPEG quality or 0). All but the two "TROUBLE" cases and
# the 20 px "SINATRA" were taken for the logo before the words were checked.
LETTERING_CASES = [
    (300, "SINATRA", 13, "label", 60),
    (300, "SINATRA", 20, "light", 0),
    (300, "TROUBLE", 14, "light", 60),
    (300, "TROUBLE", 14, "dark", 60),
    (300, "Philharmoniker", 9, "light", 0),
    (300, "Philharmoniker", 10, "dark", 0),
    (300, "Philharmoniker", 13, "light", 60),
    (300, "Philharmoniker", 13, "label", 60),
    (600, "Philharmoniker", 20, "light", 60),
    (300, "BURNING", 11, "light", 60),
    (300, "BURNING", 11, "dark", 60),
    (300, "BURNING", 16, "label", 0),
    (600, "BURNING", 32, "light", 60),
    (300, "JOHNNY/HARTMAN", 8, "light", 60),
    (300, "JOHNNY/HARTMAN", 8, "dark", 60),
    (300, "JOHNNY/HARTMAN", 13, "label", 60),
    (300, "MILES/DAVIS", 16, "label", 60),
]


@pytest.mark.parametrize("size,text,px,style,quality", LETTERING_CASES)
def test_ordinary_lettering_is_no_logo(size, text, px, style, quality):
    from synth import jpeg

    img = _lettering(size, text, px, style)
    boxes = detect(jpeg(img, quality) if quality else img)
    assert not boxes, boxes


def test_wording_weights_and_margin():
    w, b = wording._weights()
    assert w.shape == (768,) and w.dtype == np.float32 and b.shape == ()
    # Right at either margin the score is the default threshold.
    for v, rhythm in ((-wording.RHYTHM_BONUS, wording.RHYTHM_OK), (wording.NO_RHYTHM_PENALTY, 0.0)):
        assert wording.score(v, rhythm) == pytest.approx(0.6)
        assert wording.score(v, rhythm) >= 0.6
        assert wording.score(v - 0.01, rhythm) < 0.6
