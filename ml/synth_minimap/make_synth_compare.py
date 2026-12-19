#!/usr/bin/env python3
"""Build the synthetic-vs-real comparison figure used in output/v2-synth/report.md.

Top row: real clip frames (Lotus `loud`, Fracture `prx`).
Bottom row: synthetic frames rendered by ``render_real.RealAssetMinimapRenderer``
from the real map/agent assets on inpainted real-frame background donors.
"""

from __future__ import annotations

import argparse
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
if str(HERE) not in sys.path:
    sys.path.insert(0, str(HERE))

import numpy as np
from PIL import Image, ImageDraw, ImageFont

import render_real as rr


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", type=Path, default=Path("output/v2-synth/synth_vs_real.png"))
    ap.add_argument("--assets-dir", type=str, default=None)
    ap.add_argument("--frames-dir", type=str, default=None)
    args = ap.parse_args()
    renderer = rr.RealAssetMinimapRenderer(args.assets_dir, args.frames_dir)
    root = Path(args.frames_dir) if args.frames_dir else rr.DEFAULT_FRAMES_DIR
    real_specs = [("loud", 1), ("loud", 16), ("prx", 1), ("prx", 20)]
    synth_specs = [("lotus", 31001), ("lotus", 31002), ("fracture", 31003), ("fracture", 31004)]
    tiles: list[tuple[str, Image.Image]] = []
    for clip, fi in real_specs:
        p = root / clip / f"f_{fi:03d}.png"
        tiles.append((f"REAL {clip} f_{fi:03d}", Image.open(p).convert("RGB")))
    for m, seed in synth_specs:
        out = renderer.render(seed, map_name=m)
        tiles.append((f"SYNTH {m} seed={seed}", Image.fromarray(out["rgb"])))
    tw = th = 420
    pad_top = 22
    cols = 4
    sheet = Image.new("RGB", (cols * tw, 2 * (th + pad_top)), (12, 12, 12))
    dr = ImageDraw.Draw(sheet)
    try:
        font = ImageFont.truetype(r"C:\Windows\Fonts\arialbd.ttf", 14)
    except OSError:
        font = ImageFont.load_default()
    for i, (label, im) in enumerate(tiles):
        x = (i % cols) * tw
        y = (i // cols) * (th + pad_top)
        dr.rectangle([x, y, x + tw, y + pad_top], fill=(20, 20, 20))
        dr.text((x + 6, y + 3), label, fill=(240, 240, 240), font=font)
        sheet.paste(im.resize((tw, th), Image.LANCZOS), (x, y + pad_top))
    args.out.parent.mkdir(parents=True, exist_ok=True)
    sheet.save(args.out)
    print("wrote", args.out, sheet.size)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
