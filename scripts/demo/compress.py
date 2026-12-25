#!/usr/bin/env python3
"""Make every PNG of a folder smaller than 350 KB: pngquant with a palette
first, and only if that is not enough, a little less resolution.

    python3 compress.py DIR
"""
import glob, os, subprocess, sys
from PIL import Image

LIMIT = 350_000

for path in sorted(glob.glob(os.path.join(sys.argv[1], "*.png"))):
    if os.path.getsize(path) <= LIMIT:
        continue
    original = Image.open(path).convert("RGB")
    for scale in (1, 0.875, 0.75, 0.667, 0.6, 0.5):
        img = original if scale == 1 else original.resize((round(original.width * scale), round(original.height * scale)), Image.LANCZOS)
        img.save(path)
        subprocess.run(["pngquant", "--force", "--strip", "--speed", "1", "--output", path, "256", path], check=True)
        if os.path.getsize(path) <= LIMIT:
            break
    print(f"{os.path.basename(path)}: {os.path.getsize(path) // 1000} KB at {scale:.0%}")
