"""Synthetic Parental Advisory style template, rendered in code.

Layout: black box, thin white inner border, black top band with small white
text, wide white middle band with big black text, black bottom band with white
text. No third-party artwork is shipped.
"""

from __future__ import annotations

import cv2
import numpy as np

ASPECT = 1.75  # width / height
_SS = 4  # supersampling factor, gives natural anti-aliased text-like grey


def _text_blocks(img: np.ndarray, x0: int, x1: int, y0: int, y1: int, value: float, chars: int, gap: float) -> None:
    """Draw `chars` glyph-like blocks (a box with a hollow bar) in a row."""
    width = (x1 - x0) / chars
    for i in range(chars):
        cx0 = int(x0 + i * width + width * gap / 2)
        cx1 = int(x0 + (i + 1) * width - width * gap / 2)
        img[y0:y1, cx0:cx1] = value
        # Carve a hole so glyphs are not solid blobs (about 40 % ink coverage).
        hy0 = y0 + (y1 - y0) // 3
        hy1 = y1 - (y1 - y0) // 3
        hx0 = cx0 + (cx1 - cx0) // 3
        hx1 = cx1 - (cx1 - cx0) // 3
        img[hy0:hy1, hx0:hx1] = 1.0 - value


def render(height: int, aspect: float = ASPECT) -> np.ndarray:
    """Return a float32 grayscale template in 0..255 with a dark outer frame."""
    h = height * _SS
    w = int(round(height * aspect)) * _SS
    img = np.zeros((h, w), np.float32)
    inset = max(2, int(0.045 * h))
    line = max(1, int(0.022 * h))
    # Inner white border.
    img[inset : h - inset, inset : w - inset] = 1.0
    img[inset + line : h - inset - line, inset + line : w - inset - line] = 0.0
    # White middle band (about 40 % of the height).
    m0, m1 = int(0.31 * h), int(0.69 * h)
    img[m0:m1, inset:-inset] = 1.0
    pad = int(0.10 * w)
    # Big black text in the middle band, small white text in the outer bands.
    _text_blocks(img, pad, w - pad, int(0.37 * h), int(0.63 * h), 0.0, 8, 0.25)
    _text_blocks(img, int(0.2 * w), int(0.8 * w), int(0.14 * h), int(0.24 * h), 1.0, 8, 0.3)
    _text_blocks(img, int(0.14 * w), int(0.86 * w), int(0.75 * h), int(0.85 * h), 1.0, 14, 0.3)
    out = cv2.resize(img, (w // _SS, h // _SS), interpolation=cv2.INTER_AREA)
    return out * 255.0
