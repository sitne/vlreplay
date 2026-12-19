#!/usr/bin/env python3
"""Composite a source-VOD minimap crop and a v2t 2D-replay capture side by side.

Inputs are frame directories produced from the same round/time base:
  * orig/orig_00000.jpg ...   original VOD minimap crop (ffmpeg, same fps)
  * view/view_00000.png ...   v2t standalone viewer frames (Playwright)
  * view/capture.json         roundIdx, startMs, endMs, fps (viewer-relative)

The result is a 1760x1000 MP4 (or a PNG frame sequence with --no-encode).
No audio is added; the source VODs used here have no audio track.

Run:
  python ml/replay_video/render_compare.py --view-dir ... --orig-dir ... \
      --round-t0 176.9 --out output/replay_compare.mp4
"""
from __future__ import annotations

import argparse
import json
import shutil
import subprocess
import sys
from pathlib import Path

from PIL import Image, ImageDraw, ImageFont

W, H = 1760, 1000
PANEL = 820
LEFT_X, RIGHT_X = 40, 900
PANEL_Y = 112

BG = "#080d16"
PANEL_BG = "#0b111c"
BORDER = "#25344b"
TEXT = "#e8eef8"
MUTED = "#8fa2bb"
ACCENT = "#38bdf8"
ATK = "#ef4444"
DEF = "#2dd4bf"
GOLD = "#f59e0b"

FONT_DIR = Path("C:/Windows/Fonts")
JP_BOLD = FONT_DIR / "YuGothB.ttc"
JP_REG = FONT_DIR / "YuGothM.ttc"
MONO = FONT_DIR / "consola.ttf"


def font(path: Path, size: int) -> ImageFont.FreeTypeFont:
    return ImageFont.truetype(str(path), size)


def fmt_clock(sec: float) -> str:
    sec = max(0.0, sec)
    m = int(sec // 60)
    s = sec - m * 60
    return f"{m:02d}:{s:04.1f}"


def fmt_rel(sec: float) -> str:
    sign = "+" if sec >= 0 else "-"
    sec = abs(sec)
    m = int(sec // 60)
    s = sec - m * 60
    return f"{sign}{m}:{s:04.1f}"


def rounded_paste(canvas: Image.Image, img: Image.Image, x: int, y: int, radius: int = 14) -> None:
    """Paste an image with rounded corners and a 1px border."""
    img = img.convert("RGB")
    mask = Image.new("L", img.size, 0)
    ImageDraw.Draw(mask).rounded_rectangle([0, 0, img.width - 1, img.height - 1], radius=radius, fill=255)
    canvas.paste(img, (x, y), mask)
    d = ImageDraw.Draw(canvas)
    d.rounded_rectangle([x, y, x + img.width - 1, y + img.height - 1], radius=radius, outline=BORDER, width=2)


def draw_legend(d: ImageDraw.ImageDraw, x: int, y: int, f: ImageFont.FreeTypeFont) -> None:
    cx = x
    items = [(ATK, "ATK（赤）"), (DEF, "DEF（テアク）"), ("#f1f5f9", "観戦（白）"), (GOLD, "スパイク")]
    for color, label in items:
        d.ellipse([cx, y + 6, cx + 14, y + 20], fill=color, outline="#0b111c", width=2)
        d.text((cx + 21, y), label, font=f, fill=TEXT)
        cx += 21 + int(d.textlength(label, font=f)) + 26


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--view-dir", required=True)
    ap.add_argument("--orig-dir", required=True)
    ap.add_argument("--out", required=True, help="MP4 path, or frames directory with --no-encode")
    ap.add_argument("--frames-dir", default="", help="Optional directory for composited PNG frames")
    ap.add_argument("--round-t0", type=float, required=True, help="roundT0Sec from the timing sidecar")
    ap.add_argument("--match", default="G2 vs LEV")
    ap.add_argument("--event", default="VCT Americas")
    ap.add_argument("--map", default="SPLIT")
    ap.add_argument("--crop", type=int, default=425, help="original minimap crop size in px (caption only)")
    ap.add_argument("--title", default="公式VCT VOD × 2Dリプレイ — ミニマップ横並び比較")
    ap.add_argument("--no-encode", action="store_true")
    ap.add_argument("--keep-frames", action="store_true")
    ap.add_argument("--contact", default="", help="Optional contact-sheet PNG path")
    args = ap.parse_args()

    view_dir = Path(args.view_dir)
    orig_dir = Path(args.orig_dir)
    meta = json.loads((view_dir / "capture.json").read_text(encoding="utf-8-sig"))
    fps = int(meta["fps"])
    rel_start_ms = int(meta["startMs"])
    rel_end_ms = int(meta["endMs"])
    round_no = int(meta.get("round", meta.get("roundIdx", 0) + 1))
    n = int(meta["frames"])
    views = sorted(view_dir.glob("view_*.png"))
    origs = sorted(orig_dir.glob("orig_*.jpg"))
    if len(views) != n or len(origs) != n:
        print(f"frame count mismatch: meta={n} view={len(views)} orig={len(origs)}", file=sys.stderr)
        return 2

    out = Path(args.out)
    if args.no_encode:
        frames_dir = out if not args.frames_dir else Path(args.frames_dir)
    else:
        frames_dir = Path(args.frames_dir) if args.frames_dir else out.parent / (out.stem + "_frames")
    if frames_dir.exists():
        shutil.rmtree(frames_dir)
    frames_dir.mkdir(parents=True, exist_ok=True)

    f_title = font(JP_BOLD, 31)
    f_sub = font(JP_REG, 16)
    f_label = font(JP_BOLD, 17)
    f_label_small = font(JP_REG, 13)
    f_foot = font(JP_REG, 14)
    f_mono = font(MONO, 18)
    f_mono_big = font(MONO, 21)
    f_chip = font(JP_BOLD, 12)

    # Static background, header and labels are painted once.
    base = Image.new("RGB", (W, H), BG)
    d = ImageDraw.Draw(base)
    # Subtle top accent bars.
    d.rectangle([0, 0, W, 3], fill="#1b2b40")
    d.rectangle([40, 22, 46, 64], fill=ACCENT)
    d.text((62, 17), args.title, font=f_title, fill=TEXT)
    sub = f"{args.event}  ·  {args.match}  ·  {args.map}  ·  Round {round_no}  ·  公式配信VODのミニマップと抽出リプレイを同じ時刻で並べています。"
    d.text((63, 57), sub, font=f_sub, fill=MUTED)
    # Right chips.
    chip_y = 23
    for text, color in (("公式 VCT", ATK), ("FULL MATCH", ACCENT)):
        tw = int(d.textlength(text, font=f_chip))
        x0 = W - 40 - tw - 22
        d.rounded_rectangle([x0, chip_y, x0 + tw + 22, chip_y + 28], radius=14, fill="#121c2c", outline=color, width=1)
        d.text((x0 + 11, chip_y + 6), text, font=f_chip, fill=color)
        chip_y += 34

    # Panel captions.
    d.text((LEFT_X, 86), "左：元VODミニマップ", font=f_label, fill="#b9c8dc")
    lw = d.textlength("左：元VODミニマップ", font=f_label)
    d.text((LEFT_X + lw + 10, 90), f"公式配信のミニマップを {args.crop}px で切り抜き、{fps}fps で抽出", font=f_label_small, fill=MUTED)
    d.text((RIGHT_X, 86), "右：2Dリプレイ", font=f_label, fill="#b9c8dc")
    rw = d.textlength("右：2Dリプレイ", font=f_label)
    d.text((RIGHT_X + rw + 10, 90), "v2t フル試合抽出データを既存の HTML5 ビューアで描画", font=f_label_small, fill=MUTED)

    # Footer legend and static right note.
    draw_legend(d, LEFT_X, 950, f_foot)

    total_sec = (rel_end_ms - rel_start_ms) / 1000.0
    abs_start = args.round_t0 + rel_start_ms / 1000.0
    abs_end = args.round_t0 + rel_end_ms / 1000.0

    for i in range(n):
        t_rel = (rel_start_ms + i * 1000.0 / fps) / 1000.0
        t_abs = args.round_t0 + t_rel
        frame = base.copy()
        fd = ImageDraw.Draw(frame)

        view = Image.open(views[i]).convert("RGB").resize((PANEL, PANEL), Image.Resampling.LANCZOS)
        orig = Image.open(origs[i]).convert("RGB").resize((PANEL, PANEL), Image.Resampling.LANCZOS)
        rounded_paste(frame, orig, LEFT_X, PANEL_Y)
        rounded_paste(frame, view, RIGHT_X, PANEL_Y)

        # Footer: live VOD clock and round-relative clock.
        clock = f"VOD {fmt_clock(t_abs)}  /  {fmt_clock(abs_end)}"
        cw = fd.textlength(clock, font=f_mono_big)
        fd.text(((W - cw) / 2, 949), clock, font=f_mono_big, fill=TEXT)
        # The viewer scrubber runs on the replay's absolute-round clock
        # (roundT0Sec + startMs), while its on-canvas timer shows elapsed time
        # since the end of freeze time. Match that timer in the footer.
        round_elapsed = t_rel - rel_start_ms / 1000.0
        rel_txt = f"R{round_no}  {fmt_rel(round_elapsed)}"
        rw2 = fd.textlength(rel_txt, font=f_mono)
        fd.text((RIGHT_X + PANEL - rw2, 952), rel_txt, font=f_mono, fill=ACCENT)
        # Thin progress line under the panels.
        bar_x0, bar_x1, bar_y = LEFT_X, RIGHT_X + PANEL, 940
        fd.rectangle([bar_x0, bar_y, bar_x1, bar_y + 2], fill="#172338")
        p = (i + 1) / n
        fd.rectangle([bar_x0, bar_y, bar_x0 + int((bar_x1 - bar_x0) * p), bar_y + 2], fill=ACCENT)

        frame.save(frames_dir / f"frame_{i:05d}.png")

    # Contact sheet: six evenly spaced moments.
    if args.contact:
        picks = [round((n - 1) * k / 5) for k in range(6)]
        thumbs = []
        for idx in picks:
            im = Image.open(frames_dir / f"frame_{idx:05d}.png").resize((880, 500), Image.Resampling.LANCZOS)
            thumbs.append(im)
        sheet = Image.new("RGB", (880 * 2 + 36, 500 * 3 + 48), BG)
        for k, im in enumerate(thumbs):
            sheet.paste(im, (12 + (k % 2) * 892, 12 + (k // 2) * 512))
        sheet.save(args.contact)
        print("contact sheet:", args.contact)

    if args.no_encode:
        print(f"wrote {n} frames -> {frames_dir}")
        return 0

    out.parent.mkdir(parents=True, exist_ok=True)
    cmd = [
        "ffmpeg", "-y", "-v", "error", "-framerate", str(fps),
        "-i", str(frames_dir / "frame_%05d.png"),
        "-c:v", "libx264", "-preset", "medium", "-crf", "19",
        "-pix_fmt", "yuv420p", "-movflags", "+faststart", str(out),
    ]
    res = subprocess.run(cmd)
    if res.returncode != 0:
        print("ffmpeg failed", file=sys.stderr)
        return 1
    print(f"wrote {out} ({n} frames, {fps}fps, {total_sec:.1f}s, VOD {fmt_clock(abs_start)} to {fmt_clock(abs_end)})")
    if not args.keep_frames:
        shutil.rmtree(frames_dir)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
