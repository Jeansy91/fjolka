"""Run the logo detector over a folder of covers and report hits, misses and timing.

    python retouch/tools/evaluate.py covers/ [--labels labels.json] [--threshold 0.6] [--iou 0.4]

`labels.json` maps a file name to the logo box [x, y, w, h] of a cover that has one (a list
of boxes works too). Files not listed are expected to have no logo. The label file is yours:
keep it next to your own covers, not in the repository.

Without labels the tool only lists what was detected. The exit code is 1 when a labelled
cover is missed or an unlabelled cover gets a box.
"""

from __future__ import annotations

import argparse
import json
import os
import sys
import time

import numpy as np
from PIL import Image

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), ".."))

from app.detect import detect, iou  # noqa: E402

EXTENSIONS = (".jpg", ".jpeg", ".png", ".webp")


def _truth(labels: dict, name: str) -> list[tuple[int, int, int, int]]:
    v = labels.get(name)
    if not v:
        return []
    return [tuple(int(t) for t in b) for b in v] if isinstance(v[0], (list, tuple)) else [tuple(int(t) for t in v)]


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("folder")
    ap.add_argument("--labels", help="JSON file: {file name: [x, y, w, h]}")
    ap.add_argument("--threshold", type=float, default=0.6)
    ap.add_argument("--iou", type=float, default=0.4, help="minimum overlap with a labelled box to count as a hit")
    args = ap.parse_args()

    labels = json.load(open(args.labels)) if args.labels else None
    files = sorted(f for f in os.listdir(args.folder) if f.lower().endswith(EXTENSIONS))
    hits = misses = false_pos = clean = extra = 0
    times = []
    for name in files:
        img = np.asarray(Image.open(os.path.join(args.folder, name)).convert("RGB"))
        t = time.perf_counter()
        boxes = detect(img, args.threshold)
        dt = time.perf_counter() - t
        times.append(dt)
        found = ", ".join(f"({b.x},{b.y},{b.w},{b.h}) {b.score:.2f}" for b in boxes) or "-"
        if labels is None:
            print(f"{name:42s} {found}  {dt * 1000:4.0f} ms")
            continue
        truth = _truth(labels, name)
        if truth:
            best = max((iou((b.x, b.y, b.w, b.h), tb) for b in boxes for tb in truth), default=0.0)
            ok = best >= args.iou
            hits += ok
            misses += not ok
            extra += sum(1 for b in boxes if all(iou((b.x, b.y, b.w, b.h), tb) < args.iou for tb in truth))
            status = f"HIT  iou {best:.2f}" if ok else "MISS"
        else:
            status = "ok" if not boxes else "FALSE POSITIVE"
            false_pos += bool(boxes)
            clean += not boxes
        print(f"{name:42s} {status:16s} {found}  {dt * 1000:4.0f} ms")
    if times:
        print(f"\n{len(files)} covers, detect {1000 * np.mean(times):.0f} ms mean, {1000 * max(times):.0f} ms max")
    if labels is not None:
        pos, neg = hits + misses, false_pos + clean
        print(f"hits {hits}/{pos}, false positives {false_pos}/{neg} clean covers, extra boxes on labelled covers {extra}")
        return 1 if misses or false_pos or extra else 0
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
