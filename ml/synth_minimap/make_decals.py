#!/usr/bin/env python3
"""Extract real non-agent minimap glyph decals from local loud/prx frames.

The 2ch detector's remaining precision gap on unseen VODs is dominated by
non-agent circular glyphs (ability icons, gadget badges, ultimate-orb markers)
that look like team-ringed agent icons at minimap resolution.  ``render_real.py``
can paste these real decal patches as hard negatives when synthesizing training
frames.  Only the *local* loud (Lotus) and prx (Fracture) clips are used as
sources; the unseen Sunset VOD is never read here or in training.

Usage (from repo root)::

    ml/synth_minimap/.venv-train/Scripts/python.exe ml/synth_minimap/make_decals.py

Output: ``ml/synth_minimap/artifacts/hard_negative_decals.npz`` with
``decals`` [K,28,28,3] uint8 (RGB) and ``names`` [K] str, plus a contact sheet
``artifacts/hard_negative_decals_preview.png``.  Each source is a (clip, frame,
x, y) location verified by eye to contain a non-agent glyph and no agent icon.
"""

from __future__ import annotations

import argparse
import json
from pathlib import Path

import numpy as np
from PIL import Image, ImageDraw

HERE = Path(__file__).resolve().parent
PATCH = 28

# (name, clip, 1-based frame index, x, y) in 420x420 frame coordinates.
# loud (353,238): recurring black gadget badge with white symbol beside a teal ring
# prx (382,303): white mascot glyph with red glow
# prx (310,317): white gadget glyph in a teal ring (agent-like badge)
# prx (369,350): white mascot glyph with red glowing ring
SOURCES = [
    ("loud_gadget_badge", "loud", 2, 346.0, 238.0),
    ("prx_redglow_mascot", "prx", 16, 382.0, 303.5),
    ("prx_tealring_glyph", "prx", 30, 310.0, 317.0),
    ("prx_redring_mascot", "prx", 14, 369.0, 349.5),
]


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description="Extract real glyph decals (loud/prx only) for hard-negative synthesis.")
    ap.add_argument("--frames-dir", type=Path, default=Path("output/v2frames"))
    ap.add_argument("--out", type=Path, default=HERE / "artifacts" / "hard_negative_decals.npz")
    ap.add_argument("--preview", type=Path, default=HERE / "artifacts" / "hard_negative_decals_preview.png")
    args = ap.parse_args(argv)

    decals: list[np.ndarray] = []
    names: list[str] = []
    for name, clip, frame, x, y in SOURCES:
        if clip == "sunset":
            raise SystemExit("refusing to read the unseen Sunset clip for training decals")
        p = args.frames_dir / clip / f"f_{frame:03d}.png"
        rgb = np.asarray(Image.open(p).convert("RGB"), dtype=np.uint8)
        x0 = int(round(x - PATCH / 2))
        y0 = int(round(y - PATCH / 2))
        patch = rgb[y0 : y0 + PATCH, x0 : x0 + PATCH]
        if patch.shape[:2] != (PATCH, PATCH):
            raise SystemExit(f"{p}: patch out of bounds at ({x},{y})")
        decals.append(patch.copy())
        names.append(name)
    args.out.parent.mkdir(parents=True, exist_ok=True)
    np.savez_compressed(args.out, decals=np.stack(decals, 0), names=np.array(names), sources=np.array([f"{c}:f{f}:{x},{y}" for _, c, f, x, y in SOURCES]))
    z = 6
    sheet = Image.new("RGB", (len(decals) * PATCH * z, PATCH * z + 18), (16, 16, 16))
    dr = ImageDraw.Draw(sheet)
    for k, (name, d) in enumerate(zip(names, decals)):
        sheet.paste(Image.fromarray(d).resize((PATCH * z, PATCH * z), Image.NEAREST), (k * PATCH * z, 0))
        dr.text((k * PATCH * z + 2, PATCH * z + 2), name, fill=(255, 255, 255))
    sheet.save(args.preview)
    print(f"[decals] wrote {args.out} ({len(decals)} decals) + {args.preview}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
