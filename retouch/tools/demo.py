"""Run detection and inpainting on one image and write before/after/mask PNGs.

    python tools/demo.py cover.jpg out_dir [--box X Y W H] [--model PATH]

Without --box the detector is used. Writes before.png, after.png, mask.png and
compare.png (side by side crop around the logo, 3x enlarged).
"""

from __future__ import annotations

import argparse
import os
import sys

import numpy as np
from PIL import Image

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), ".."))

from app import config, detect, inpaint  # noqa: E402
from app.model import Engine, ensure_model  # noqa: E402


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("image")
    ap.add_argument("out_dir")
    ap.add_argument("--box", nargs=4, type=int, metavar=("X", "Y", "W", "H"))
    ap.add_argument("--model", help="path to lama_fp32.onnx (default: download into --model-dir)")
    ap.add_argument("--model-dir", default=os.environ.get("FJOLKA_RETOUCH_MODEL_DIR", "/models"))
    args = ap.parse_args()

    rgb = np.asarray(Image.open(args.image).convert("RGB"))
    H, W = rgb.shape[:2]
    if args.box:
        box = tuple(args.box)
    else:
        found = detect.detect(rgb)
        if not found:
            print("no logo detected", file=sys.stderr)
            return 1
        b = found[0]
        box = (b.x, b.y, b.w, b.h)
        print(f"detected {box} score {b.score:.2f}")

    cfg = config.load()
    path = args.model or ensure_model(
        config.Config(cfg.listen_host, cfg.listen_port, args.model_dir, cfg.model_url, cfg.model_sha256, cfg.threads, cfg.detect_threshold)
    )
    eng = Engine(cfg)
    eng.load(path)
    out = inpaint.inpaint(eng, rgb, box)

    mx0, my0, mx1, my1 = inpaint.dilate_box(box, W, H)
    mask = np.zeros((H, W), np.uint8)
    mask[my0:my1, mx0:mx1] = 255
    os.makedirs(args.out_dir, exist_ok=True)
    Image.fromarray(rgb).save(os.path.join(args.out_dir, "before.png"))
    Image.fromarray(out).save(os.path.join(args.out_dir, "after.png"))
    Image.fromarray(mask).save(os.path.join(args.out_dir, "mask.png"))

    pad = max(mx1 - mx0, my1 - my0) // 2
    cx0, cy0, cx1, cy1 = max(0, mx0 - pad), max(0, my0 - pad), min(W, mx1 + pad), min(H, my1 + pad)
    pair = np.concatenate([rgb[cy0:cy1, cx0:cx1], np.full((cy1 - cy0, 6, 3), 255, np.uint8), out[cy0:cy1, cx0:cx1]], axis=1)
    Image.fromarray(pair).resize((pair.shape[1] * 3, pair.shape[0] * 3), Image.NEAREST).save(os.path.join(args.out_dir, "compare.png"))
    print("wrote", args.out_dir)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
