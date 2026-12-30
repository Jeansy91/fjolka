"""Check whether a candidate box carries the words of the logo.

Band layout and lettering rhythm also fit ordinary titles and labels. This check compares the
box with a drawing of the logo ("PARENTAL ADVISORY EXPLICIT CONTENT", drawn here from a plain
stroke font, no artwork is shipped):

1. The drawing is aligned to the box on a grid of widths, heights and positions; the few best
   alignments are kept.
2. Each aligned cut-out is normalized and described by coarse gray levels and edge directions.
3. A linear model, trained on real covers, rates the description. Its weights are in
   `wording.npz`.

`score` combines the rating with the structure ("rhythm") score of the detection paths.
"""

from __future__ import annotations

import math
from functools import lru_cache
from pathlib import Path

import cv2
import numpy as np

MASTER_W, MASTER_H = 384, 256  # the drawing, scaled down to each alignment size
STROKES = (10, 7, 5)  # stroke widths of the three lines in the drawing
MAX_W = 72  # boxes wider than this are scaled down before the alignment
SCALES = (0.62, 0.7, 0.78, 0.85, 0.92, 1, 1.08, 1.17, 1.27, 1.4)  # of the box width and height
ASPECT_RANGE = (1.25, 2.3)  # of an alignment, exclusive
MIN_TW, MIN_TH = 14, 9  # smallest alignment
SEARCH_MARGIN = 0.4  # searched around the box, of its size
TOP = 6  # alignments that are rated
PW, PH = 48, 32  # normalized cut-out
MIN_STD = 12.0  # gray levels: flat cut-outs are not stretched into noise

# A box with a clear rhythm needs little support from the words, one without needs much more.
RHYTHM_OK = 0.6  # structure score from which the rhythm counts as clear
RHYTHM_BONUS = 0.5  # added to the rating then
NO_RHYTHM_PENALTY = 4.0  # subtracted from it otherwise
# Shifts the logistic so that a rating right at the margin scores 0.6, the default threshold.
MARGIN_OFFSET = math.log(1.5)


def _word(text: str, w: int, h: int, stroke: int, gap: float) -> np.ndarray:
    """`text` on a w x h canvas, each letter stretched to an equal cell (I and space narrower)."""
    cells = [0.45 if c == "I" else 0.5 if c == " " else 1.0 for c in text]
    u = w / (sum(cells) + gap * (len(text) - 1))
    out = np.zeros((h, w), np.float32)
    x = 0
    for c, k in zip(text, cells):
        cw = u * k
        if c != " ":
            g = np.zeros((160, 160), np.uint8)
            cv2.putText(g, c, (30, 120), cv2.FONT_HERSHEY_SIMPLEX, 3, 255, 1, cv2.LINE_8)
            ys, xs = np.nonzero(g)
            glyph = g[ys.min() : ys.max() + 1, xs.min() : xs.max() + 1]
            contours, _ = cv2.findContours(glyph, cv2.RETR_LIST, cv2.CHAIN_APPROX_NONE)
            sx = (cw - stroke) / max(1, glyph.shape[1] - 1) if c != "I" else 0
            sy = (h - stroke) / max(1, glyph.shape[0] - 1)
            for contour in contours:
                pts = contour.reshape(-1, 2).astype(np.float32)
                px = x + stroke / 2 + pts[:, 0] * sx if c != "I" else np.full(len(pts), x + cw / 2)
                pts = np.stack([px, stroke / 2 + pts[:, 1] * sy], 1)
                cv2.polylines(out, [np.round(pts).astype(np.int32)], True, 1.0, stroke)
        x += u * k + u * gap
    return out


@lru_cache(maxsize=1)
def _master() -> np.ndarray:
    """The black logo: white band in the middle, white lines above and below it."""
    W, H = MASTER_W, MASTER_H
    im = np.zeros((H, W), np.float32)
    im[int(0.285 * H) : int(0.70 * H), int(0.03 * W) : int(0.97 * W)] = 1
    lines = (
        # text, width, height, left, top, stroke, letter gap, ink
        ("ADVISORY", 0.86, 0.33, 0.07, 0.325, STROKES[0], 0.22, -1),
        ("PARENTAL", 0.82, 0.14, 0.09, 0.095, STROKES[1], 0.6, 1),
        ("EXPLICIT CONTENT", 0.84, 0.125, 0.08, 0.775, STROKES[2], 0.35, 1),
    )
    for text, w, h, left, top, stroke, gap, ink in lines:
        a = _word(text, int(w * W), int(h * H), stroke, gap)
        x, y = int(left * W), int(top * H)
        im[y : y + a.shape[0], x : x + a.shape[1]] += ink * a
    return np.clip(im, 0, 1) * 255


@lru_cache(maxsize=4096)
def _template(w: int, h: int) -> np.ndarray:
    return cv2.resize(_master(), (w, h), interpolation=cv2.INTER_AREA)


@lru_cache(maxsize=1)
def _weights() -> tuple[np.ndarray, np.ndarray]:
    with np.load(Path(__file__).with_name("wording.npz"), allow_pickle=False) as m:
        return m["w"], m["b"]


def _align(gray: np.ndarray, box: tuple[int, int, int, int], pol: int) -> tuple[np.ndarray, list]:
    """The best alignments of the drawing: their cut-outs (N x PH x PW) and boxes."""
    x, y, w, h = box
    H, W = gray.shape
    s = min(1.0, MAX_W / w)
    mx, my = SEARCH_MARGIN * w, SEARCH_MARGIN * h
    x0, y0 = max(0, int(x - mx)), max(0, int(y - my))
    x1, y1 = min(W, int(x + w + mx) + 1), min(H, int(y + h + my) + 1)
    r = gray[y0:y1, x0:x1].astype(np.float32)
    if s < 1:
        r = cv2.resize(r, None, fx=s, fy=s, interpolation=cv2.INTER_AREA)
    if pol < 0:
        r = 255 - r
    matches = []
    for fh in SCALES:
        for fw in SCALES:
            tw, th = round(w * s * fw), round(h * s * fh)
            if not ASPECT_RANGE[0] < tw / max(th, 1) < ASPECT_RANGE[1]:
                continue
            if tw > r.shape[1] or th > r.shape[0] or tw < MIN_TW or th < MIN_TH:
                continue
            _, v, _, loc = cv2.minMaxLoc(cv2.matchTemplate(r, _template(tw, th), cv2.TM_CCOEFF_NORMED))
            matches.append((v, loc[0], loc[1], tw, th))
    matches.sort(reverse=True)
    patches, boxes = [], []
    for _, X, Y, tw, th in matches[:TOP]:
        interpolation = cv2.INTER_AREA if tw > PW else cv2.INTER_LINEAR
        patches.append(cv2.resize(r[Y : Y + th, X : X + tw], (PW, PH), interpolation=interpolation))
        boxes.append((x0 + X / s, y0 + Y / s, tw / s, th / s))
    return np.array(patches, np.float32).reshape(-1, PH, PW), boxes


def _features(patches: np.ndarray) -> np.ndarray:
    """Per cut-out: gray levels in 2x2 cells and the four edge directions in 4x4 cells."""
    n = len(patches)
    q = patches - patches.mean((1, 2), keepdims=True)
    q = q / np.maximum(q.std((1, 2), keepdims=True), MIN_STD)
    g = np.pad(q, ((0, 0), (1, 1), (1, 1)), "edge")
    dx = g[:, 1:-1, 2:] - g[:, 1:-1, :-2]
    dy = g[:, 2:, 1:-1] - g[:, :-2, 1:-1]
    edges = [np.maximum(dx, 0), np.maximum(-dx, 0), np.maximum(dy, 0), np.maximum(-dy, 0)]

    def pool(a: np.ndarray, k: int) -> np.ndarray:
        return a.reshape(n, PH // k, k, PW // k, k).mean((2, 4)).reshape(n, -1)

    return np.concatenate([pool(q, 2) * 0.5] + [pool(e, 4) for e in edges], 1)


def check(
    gray: np.ndarray, box: tuple[int, int, int, int], pol: int
) -> tuple[float, tuple[float, float, float, float]] | None:
    """Rating of the words in and around `box` and the aligned box it was found at.

    `pol` is +1 for a black logo, -1 for an inverted one. None if no alignment fits the image.
    """
    patches, boxes = _align(gray, box, pol)
    if not boxes:
        return None
    w, b = _weights()
    v = _features(patches) @ w + b
    best = int(np.argmax(v))
    return float(v[best]), boxes[best]


def score(v: float, rhythm: float) -> float:
    """Detection score 0..1 from the rating of the words and the structure score."""
    u = v + RHYTHM_BONUS if rhythm >= RHYTHM_OK else v - NO_RHYTHM_PENALTY
    return 1.0 / (1.0 + math.exp(-(u + MARGIN_OFFSET)))
