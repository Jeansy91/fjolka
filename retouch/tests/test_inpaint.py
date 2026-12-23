import os

import numpy as np
import pytest

from app import config, inpaint
from app.model import Engine
from synth import make_background, paste_logo, render_logo, render_real_logo


class IdentityEngine:
    """Stands in for LaMa: returns the (0..1) input image as 0..255."""

    def run(self, image, mask):
        return image * 255.0


def _model_path():
    for p in (os.environ.get("FJOLKA_RETOUCH_TEST_MODEL"), os.path.join(os.environ.get("FJOLKA_RETOUCH_MODEL_DIR", "/models"), config.MODEL_FILE)):
        if p and os.path.exists(p):
            return p
    return None


@pytest.fixture(scope="module")
def lama():
    path = _model_path()
    if not path:
        pytest.skip("LaMa model not available (set FJOLKA_RETOUCH_TEST_MODEL)")
    eng = Engine(config.Config("", 0, "", "", "", os.cpu_count() or 1, 0.6))
    eng.load(path)
    return eng


@pytest.mark.parametrize("size,box", [(600, (30, 480, 110, 65)), (1400, (1100, 40, 260, 150)), (300, (10, 10, 60, 35)), (700, (0, 0, 80, 50)), (1000, (400, 300, 200, 120))])
def test_identity_engine_geometry(size, box):
    rng = np.random.default_rng(0)
    img = make_background("noise", size, rng)
    out = inpaint.inpaint(IdentityEngine(), img, box)
    assert out.shape == img.shape and out.dtype == np.uint8
    mx0, my0, mx1, my1 = inpaint.dilate_box(box, size, size)
    keep = np.ones(img.shape[:2], bool)
    keep[my0:my1, mx0:mx1] = False
    assert np.array_equal(out[keep], img[keep])  # byte-identical outside the mask


def test_dilation():
    assert inpaint.dilate_box((100, 100, 50, 30), 1000, 1000) == (94, 94, 156, 136)
    assert inpaint.dilate_box((100, 100, 400, 200), 1000, 1000) == (90, 90, 510, 310)
    assert inpaint.dilate_box((0, 0, 50, 30), 1000, 1000)[:2] == (0, 0)


@pytest.mark.parametrize("box", [(-1, 0, 50, 30), (0, 0, 2, 2), (590, 0, 50, 30), (0, 0, 500, 500)])
def test_bad_box(box):
    with pytest.raises(inpaint.BadBox):
        inpaint.inpaint(IdentityEngine(), np.zeros((600, 600, 3), np.uint8), box)


def _logo_case(bg, size, frac, corner):
    logo = render_logo(int(frac * size), 1.75)
    img, box = paste_logo(bg, logo, corner)
    return img, box


@pytest.mark.parametrize("size,frac,corner", [(600, 0.2, "br"), (1000, 0.15, "bl"), (1600, 0.2, "tr"), (2400, 0.12, "br")])
def test_lama_flat_background(lama, size, frac, corner):
    bg = make_background("flat", size, np.random.default_rng(5))
    img, box = _logo_case(bg, size, frac, corner)
    out = inpaint.inpaint(lama, img, box)
    mx0, my0, mx1, my1 = inpaint.dilate_box(box, size, size)
    err = np.abs(out[my0:my1, mx0:mx1].astype(int) - bg[my0:my1, mx0:mx1].astype(int)).mean()
    assert err < 3.0, err
    keep = np.ones(img.shape[:2], bool)
    keep[my0:my1, mx0:mx1] = False
    assert np.array_equal(out[keep], img[keep])


@pytest.mark.parametrize("size,frac", [(700, 0.2), (1200, 0.15), (2000, 0.2)])
def test_lama_keeps_straight_edge_sharp(lama, size, frac):
    """A vertical two-tone edge runs through the logo; it must stay a step, not a ramp."""
    bg = np.zeros((size, size, 3), np.uint8)
    bg[:] = (70, 90, 110)
    edge_x = size - int(size * 0.03) - int(frac * size * 0.45)
    bg[:, edge_x:] = (210, 190, 170)
    img, box = _logo_case(bg, size, frac, "br")
    assert box[0] < edge_x < box[0] + box[2]
    out = inpaint.inpaint(lama, img, box)
    mx0, my0, mx1, my1 = inpaint.dilate_box(box, size, size)
    gray = out.astype(np.float32).mean(axis=2)
    step = np.abs(gray[:, edge_x + 1] - gray[:, edge_x - 2])  # edge contrast per row
    outside = step[: my0 - 5].mean()
    inside = step[my0 + 2 : my1 - 2].mean()
    # Width of the transition: how many px until 90 % of the step is reached.
    assert inside >= 0.6 * outside, (inside, outside)
    # Pixels well inside the filled area belong to one of the two flat tones.
    rows = slice(my0 + 8, my1 - 8)
    left = gray[rows, edge_x - 10]
    assert np.abs(left - gray[0, 0]).mean() < 6
    right = gray[rows, edge_x + 10]
    assert np.abs(right - gray[0, -1]).mean() < 6


def test_lama_stripes_inverted_logo_end_to_end(lama):
    """Detect + inpaint an inverted logo over stripes: the stripes must continue straight."""
    from app.detect import detect

    size = 1200
    bg = make_background("stripes", size, np.random.default_rng(0))
    img, truth = paste_logo(bg, render_logo(216, 1.75, True), "bl")
    found = detect(img)
    assert found
    b = found[0]
    box = (b.x, b.y, b.w, b.h)
    # The box has to include the whole outer frame, or a sliver of it stays behind.
    assert b.x <= truth[0] + 1 and b.y <= truth[1] + 1
    assert b.x + b.w >= truth[0] + truth[2] - 1 and b.y + b.h >= truth[1] + truth[3] - 1
    out = inpaint.inpaint(lama, img, box)
    x0, y0, x1, y1 = inpaint.dilate_box(box, size, size)
    err = np.abs(out[y0:y1, x0:x1].astype(int) - bg[y0:y1, x0:x1].astype(int)).max(axis=2)
    assert err.mean() <= 4, err.mean()
    period = size // 12
    cols = np.arange(x0, x1)
    edge_dist = np.abs(cols[:, None] - (np.arange(0, size, period)[None, :])).min(axis=1)
    far = err[:, edge_dist > 2]
    assert far.max() <= 25, far.max()


@pytest.mark.parametrize("size,frac,corner,seed", [(1600, 0.2, "tr", 42), (1000, 0.15, "bl", 1), (600, 0.2, "br", 3)])
def test_lama_flat_background_no_blotch(lama, size, frac, corner, seed):
    bg = make_background("flat", size, np.random.default_rng(seed))
    img, box = _logo_case(bg, size, frac, corner)
    out = inpaint.inpaint(lama, img, box)
    x0, y0, x1, y1 = inpaint.dilate_box(box, size, size)
    dev = np.abs(out[y0:y1, x0:x1].astype(int) - bg[y0:y1, x0:x1].astype(int)).max()
    assert dev <= 6, dev


def test_lama_smooth_gradient(lama):
    bg = make_background("gradient", 600, np.random.default_rng(42))
    img, box = _logo_case(bg, 600, 0.22, "br")
    out = inpaint.inpaint(lama, img, box)
    x0, y0, x1, y1 = inpaint.dilate_box(box, 600, 600)
    assert np.abs(out[y0:y1, x0:x1].astype(int) - bg[y0:y1, x0:x1].astype(int)).max() <= 12


def test_remnant_check_ignores_stripes():
    bg = make_background("stripes", 1200, np.random.default_rng(0))
    img, truth = paste_logo(bg, render_logo(216, 1.7, True), "bl")
    from app.detect import detect

    b = detect(img)[0]
    mask = inpaint.dilate_box((b.x, b.y, b.w, b.h), 1200, 1200)
    assert inpaint._remnant_sides(img, mask) == []
    clean = inpaint._remnant_sides(bg, mask)
    assert clean == []


def test_remnant_check_finds_tight_box():
    bg = np.full((1200, 1200, 3), 12, np.uint8)
    img, (tx, ty, tw, th) = paste_logo(bg, render_logo(216, 1.7, True), "br")
    box = (tx + 12, ty + 12, tw - 24, th - 24)  # 12 px tight on every side (6 px survive the dilation)
    mask = inpaint.dilate_box(box, 1200, 1200)
    assert set(inpaint._remnant_sides(img, mask)) == {"left", "right", "top", "bottom"}


@pytest.mark.parametrize("inverted,bgval", [(False, 8), (True, 8)])
def test_lama_grows_mask_for_tight_box(lama, inverted, bgval):
    """A box that is 9 px tight on left and right still ends up without logo remnants."""
    size = 1200
    bg = np.full((size, size, 3), bgval, np.uint8)
    img, (tx, ty, tw, th) = paste_logo(bg, render_logo(216, 1.7, inverted), "bl")
    box = (tx + 9, ty, tw - 18, th)
    out = inpaint.inpaint(lama, img, box)
    y0, y1 = max(0, ty - 3), min(size, ty + th + 3)
    x0, x1 = max(0, tx - 3), min(size, tx + tw + 3)
    region = out[y0:y1, x0:x1].astype(int)
    assert np.abs(region - bgval).max() <= 12, np.abs(region - bgval).max()


def test_small_window_is_scaled_not_padded():
    """Model-free: nothing of the masked pixels may reach the model input of a small window.

    The old reflect padding mirrored the (masked) logo next to the hole. Scaling the window up
    to the model size keeps the logo where it is; a recording engine checks the model input
    and the mask it gets.
    """
    seen = {}

    class Recorder:
        def run(self, image, mask):
            seen["image"], seen["mask"] = image, mask
            return image * 255.0

    side = 300
    crop = np.full((side, side, 3), 90, np.uint8)
    crop[200:280, 180:290] = 255  # "logo" in the corner, covered by the mask
    cm = np.zeros((side, side), np.uint8)
    cm[196:284, 176:294] = 1
    out = inpaint._fill_window(Recorder(), crop, cm)
    assert out.shape == (side, side, 3)
    mask = seen["mask"][0, 0] > 0.5
    img = seen["image"][0].transpose(1, 2, 0) * 255.0
    assert 0.10 < mask.mean() < 0.2  # the scaled mask only (88 x 118 of 300 x 300), no padding marked
    # Everything the model can see (unmasked pixels) is background: no logo pixel anywhere, so
    # nothing can be mirrored or copied from it.
    assert img[~mask].max() < 130
    # The mask grew to cover the whole scaled logo.
    assert (img[mask].max() > 200) and not (img[~mask] > 200).any()


def test_lama_small_cover_has_no_ghost_logo(lama):
    """A 300 px cover (smaller than the model window): the hole must not contain logo structure."""
    size = 300
    rng = np.random.default_rng(8)
    bg = make_background("noise", size, rng)
    for corner in ("br", "bl", "tl"):
        img, truth = paste_logo(bg, render_real_logo(60, 1.45), corner, 0.03)
        out = inpaint.inpaint(lama, img, truth)
        x, y, w, h = truth
        hole = out[y + 4 : y + h - 4, x + 4 : x + w - 4].astype(np.float32).mean(axis=2)
        ref = bg[y + 4 : y + h - 4, x + 4 : x + w - 4].astype(np.float32).mean(axis=2)
        logo = img[y + 4 : y + h - 4, x + 4 : x + w - 4].astype(np.float32).mean(axis=2)
        # Logo texture is about 100 grey levels of std; the fill must stay near the background's.
        assert hole.std() < ref.std() + 25, (corner, hole.std(), ref.std())
        assert np.abs(hole - ref).mean() < 0.5 * np.abs(logo - ref).mean(), corner
        # Strong black/white structure (the logo) must not come back anywhere near the hole.
        assert (hole < 25).mean() < 0.05 and (hole > 230).mean() < 0.05, corner
