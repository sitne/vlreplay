#!/usr/bin/env python3
"""Visual audit of new-model false positives / false negatives on the real clips.

For every peak above the primary threshold that does not match a YOLO agent box
within 10 px, save a zoomed tile (and JSON coordinates) so each FP can be labelled
by eye as: real icon missed by YOLO / Spike marker / ability glyph or effect /
empty-map noise.  Likewise every unmatched YOLO agent box (FN) gets a tile with the
model's local heatmap maximum within 10 px.

Usage: python ml/synth_minimap/audit_fps.py --new-onnx models/minimap_7ch_team2ch_v1.onnx
"""

from __future__ import annotations

import argparse
import json
import math
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
if str(HERE) not in sys.path:
    sys.path.insert(0, str(HERE))

import numpy as np
import onnxruntime as ort
from PIL import Image, ImageDraw, ImageFont

import eval_real_2ch as ev
import render_real as rr
from postproc import match_peaks, peaks_from_team_heatmap


def _font(px: int = 12) -> ImageFont.FreeTypeFont:
    try:
        return ImageFont.truetype(r"C:\Windows\Fonts\arialbd.ttf", px)
    except OSError:
        return ImageFont.load_default()


def _tile(rgb: np.ndarray, cx: float, cy: float, half: int, zoom: int, draw_fn) -> Image.Image:
    x0, y0, x1, y1 = int(round(cx - half)), int(round(cy - half)), int(round(cx + half)), int(round(cy + half))
    crop = np.full((2 * half, 2 * half, 3), (20, 20, 20), dtype=np.uint8)
    sx0, sy0, sx1, sy1 = max(0, x0), max(0, y0), min(rgb.shape[1], x1), min(rgb.shape[0], y1)
    if sx1 > sx0 and sy1 > sy0:
        crop[sy0 - y0 : sy1 - y0, sx0 - x0 : sx1 - x0] = rgb[sy0:sy1, sx0:sx1]
    im = Image.fromarray(crop).resize((2 * half * zoom, 2 * half * zoom), Image.LANCZOS)
    dr = ImageDraw.Draw(im)

    def T(x: float, y: float) -> tuple[float, float]:
        return (x - x0) * zoom, (y - y0) * zoom

    draw_fn(dr, T, zoom)
    return im


def contact_sheet(tiles: list[Image.Image], cols: int, path: Path, bg=(12, 12, 12)) -> None:
    if not tiles:
        return
    tw, th = tiles[0].size
    rows = (len(tiles) + cols - 1) // cols
    sheet = Image.new("RGB", (cols * tw, rows * th), bg)
    for i, t in enumerate(tiles):
        sheet.paste(t, ((i % cols) * tw, (i // cols) * th))
    path.parent.mkdir(parents=True, exist_ok=True)
    sheet.save(path)


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--new-onnx", type=Path, default=Path("models/minimap_7ch_team2ch_v1.onnx"))
    ap.add_argument("--size", type=int, default=128)
    ap.add_argument("--threshold", type=float, default=0.30)
    ap.add_argument("--out-dir", type=Path, default=Path("output/v2-synth/audit"))
    ap.add_argument("--cache-dir", type=Path, default=Path("output/v2-synth/cache"))
    ap.add_argument("--assets-dir", type=str, default=None)
    args = ap.parse_args(argv)

    args.out_dir.mkdir(parents=True, exist_ok=True)
    maps = rr.load_map_assets(args.assets_dir)
    sess = ort.InferenceSession(str(args.new_onnx), providers=["CPUExecutionProvider"])
    font = _font(12)
    small = _font(11)
    summary = {}
    for clip, map_name in ev.CLIPS.items():
        gts = ev.load_gt(clip)
        ds = ev.build_real_inputs(clip, maps[map_name], args.size, args.cache_dir)
        outs = ev.run_onnx(sess, ds["rectify"])
        hm = outs["team_heatmap"]
        rgb_all = ds["rgb420"]
        fp_tiles, fn_tiles = [], []
        fp_records, fn_records = [], []
        for i in range(rgb_all.shape[0]):
            rgb = rgb_all[i]
            gt = gts[i]
            preds = peaks_from_team_heatmap(hm[i], threshold=args.threshold)
            m = match_peaks(preds, gt["agents"], tol=ev.TOL)
            for fp_ in m["fps"]:
                d_gt = fp_.get("nearest_gt_dist")
                d_sp = min((math.hypot(fp_["x"] - s["x"], fp_["y"] - s["y"]) for s in gt["spikes"]), default=None)
                d_sp = None if d_sp is None or d_sp == 1e9 else d_sp
                # also check: is there a YOLO Spike detection within 12px? (Spike marker FP)
                cat = "duplicate_near_matched_gt" if (d_gt is not None and d_gt <= ev.TOL) else ("on_yolo_spike" if (d_sp is not None and d_sp <= 12) else ("near_gt_10_20" if (d_gt is not None and d_gt <= 20) else "other"))
                rec = {"clip": clip, "frame": i + 1, "x": round(fp_["x"], 1), "y": round(fp_["y"], 1), "score": round(float(fp_["score"]), 3), "team": ev.TEAM_NAME.get(fp_["team"], "?"), "nearest_gt_dist": None if d_gt is None else round(float(d_gt), 1), "nearest_spike_dist": None if d_sp is None else round(float(d_sp), 1), "auto_category": cat}
                fp_records.append(rec)

                def draw(dr, T, zoom, rec=rec, gt=gt, fp_=fp_):
                    for a in gt["agents"]:
                        x0, y0 = T(a["x"] - a["w"] / 2, a["y"] - a["h"] / 2)
                        x1, y1 = T(a["x"] + a["w"] / 2, a["y"] + a["h"] / 2)
                        dr.rectangle([x0, y0, x1, y1], outline=(230, 230, 230), width=1)
                    for s in gt["spikes"]:
                        x0, y0 = T(s["x"] - s["w"] / 2, s["y"] - s["h"] / 2)
                        x1, y1 = T(s["x"] + s["w"] / 2, s["y"] + s["h"] / 2)
                        dr.rectangle([x0, y0, x1, y1], outline=(255, 225, 80), width=2)
                    px, py = T(fp_["x"], fp_["y"])
                    dr.ellipse([px - 10, py - 10, px + 10, py + 10], outline=(255, 150, 40), width=2)
                    dr.line([px - 7, py - 7, px + 7, py + 7], fill=(255, 150, 40), width=2)
                    dr.line([px - 7, py + 7, px + 7, py - 7], fill=(255, 150, 40), width=2)
                    dr.rectangle([0, 0, 2 * 30 * 4, 30], fill=(0, 0, 0))
                    dr.text((3, 2), f'f{i+1:02d} FP {fp_["score"]:.2f} {rec["team"]} dGT={rec["nearest_gt_dist"]} dSp={rec["nearest_spike_dist"]}', fill=(255, 180, 80), font=small)

                fp_tiles.append(_tile(rgb, fp_["x"], fp_["y"], 30, 4, draw))
            # FNs: YOLO agent detections with no new peak within 10px
            hh, ww = hm[i].shape[1:]
            rad = int(math.ceil(ev.TOL * ww / 420.0))
            for g in m["fns"]:
                gx = g["x"] * ww / 420.0 - 0.5
                gy = g["y"] * hh / 420.0 - 0.5
                x0, x1 = max(0, int(round(gx)) - rad), min(ww - 1, int(round(gx)) + rad)
                y0, y1 = max(0, int(round(gy)) - rad), min(hh - 1, int(round(gy)) + rad)
                local_max = float(hm[i][:, y0 : y1 + 1, x0 : x1 + 1].max())
                rec = {"clip": clip, "frame": i + 1, "x": round(g["x"], 1), "y": round(g["y"], 1), "name": g["name"], "yolo_team": g["yolo_team"], "yolo_conf": round(g["conf"], 3), "local_max_10px": round(local_max, 3)}
                fn_records.append(rec)

                def draw_fn(dr, T, zoom, rec=rec, g=g):
                    x0, y0 = T(g["x"] - g["w"] / 2, g["y"] - g["h"] / 2)
                    x1, y1 = T(g["x"] + g["w"] / 2, g["y"] + g["h"] / 2)
                    dr.rectangle([x0, y0, x1, y1], outline=(255, 220, 60), width=2)
                    px, py = T(g["x"], g["y"])
                    dr.ellipse([px - 10, py - 10, px + 10, py + 10], outline=(255, 120, 60), width=2)
                    dr.rectangle([0, 0, 2 * 26 * 4, 30], fill=(0, 0, 0))
                    dr.text((3, 2), f'f{i+1:02d} FN {g["name"]} {g["yolo_team"]} yc={g["conf"]:.2f} locmax={rec["local_max_10px"]:.2f}', fill=(255, 230, 120), font=small)

                fn_tiles.append(_tile(rgb, g["x"], g["y"], 26, 4, draw_fn))
        cols = 6
        contact_sheet(fp_tiles[:36], cols, args.out_dir / f"{clip}_fps.png")
        contact_sheet(fn_tiles[:36], cols, args.out_dir / f"{clip}_fns.png")
        (args.out_dir / f"{clip}_audit.json").write_text(json.dumps({"clip": clip, "threshold": args.threshold, "fps": fp_records, "fns": fn_records}, indent=1), encoding="utf-8")
        cats = {}
        for r in fp_records:
            cats[r["auto_category"]] = cats.get(r["auto_category"], 0) + 1
        summary[clip] = {"n_fp": len(fp_records), "fp_auto_categories": cats, "n_fn": len(fn_records), "tiles_written": {"fps": min(36, len(fp_records)), "fns": min(36, len(fn_records))}}
        print(clip, "FP", len(fp_records), cats, "| FN", len(fn_records), "tiles", min(36, len(fp_records)), min(36, len(fn_records)))
    (args.out_dir / "audit_summary.json").write_text(json.dumps(summary, indent=1), encoding="utf-8")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
