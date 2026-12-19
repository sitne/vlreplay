#!/usr/bin/env python3
"""One-command pipeline: v2t full-match replay -> side-by-side VOD-minimap video.

It relies on the sibling v2t project for the actual extraction/replay viewer:
  <v2t>/outputs/.../<match>.json          rib.gg-compatible full-match replay
  <v2t>/outputs/.../<match>.timing.json   round T0 + minimap transform + VOD path
  <v2t>/.venv/Scripts/python.exe          runs `python -m v2t.cli export-viewer`

It then:
  1. exports the standalone HTML5 viewer for the replay,
  2. captures the requested round at 10 fps with Playwright (capture_viewer.js),
  3. crops the original VOD minimap at the same absolute times (fixed 425px square
     centred on the timing transform),
  4. composites both panels and encodes the MP4 with render_compare.py.

Example:
  python ml/replay_video/make_match_video.py \
      --v2t-repo "<path-to-v2t>" \
      --replay "outputs/loop/full3/912_m1_split_full.json" \
      --round 3 --map SPLIT --match "G2 vs LEV" --event "VCT Americas" \
      --out-dir output/vod-v2-replay/auto-split-r3

Requires the same environment as capture_viewer.js (PLAYWRIGHT_CORE /
CHROMIUM_PATH, or playwright-core + Chromium discoverable) and Pillow.
"""
from __future__ import annotations

import argparse
import json
import os
import shutil
import subprocess
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent


def run(cmd: list[str], *, cwd: Path | None = None) -> None:
    print("+", " ".join(str(c) for c in cmd))
    r = subprocess.run(cmd, cwd=str(cwd) if cwd else None)
    if r.returncode != 0:
        raise SystemExit(f"command failed ({r.returncode}): {cmd[0]}")


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--v2t-repo", required=True)
    ap.add_argument("--replay", required=True, help="path relative to the v2t repo, or absolute")
    ap.add_argument("--round", type=int, required=True, help="1-based round number")
    ap.add_argument("--map", required=True, help="map label shown in the video header, e.g. SPLIT")
    ap.add_argument("--match", default="")
    ap.add_argument("--event", default="VCT")
    ap.add_argument("--out-dir", required=True)
    ap.add_argument("--fps", type=int, default=10)
    ap.add_argument("--size", type=int, default=1000, help="viewer capture size in px")
    ap.add_argument("--crop", type=int, default=425, help="original minimap crop square in px")
    ap.add_argument("--skip-export", action="store_true", help="reuse <out-dir>/viewer.html if present")
    ap.add_argument("--viewer", default="", help="optional existing standalone viewer HTML to reuse")
    ap.add_argument("--keep-frames", action="store_true")
    args = ap.parse_args()

    v2t = Path(args.v2t_repo).resolve()
    replay = Path(args.replay)
    if not replay.is_absolute():
        replay = (v2t / replay).resolve()
    timing_path = replay.with_suffix("").with_suffix(".timing.json")
    if not timing_path.exists():
        # e.g. name_full.json -> name_full.timing.json
        timing_path = replay.with_suffix(".timing.json")
    if not timing_path.exists():
        raise SystemExit(f"timing sidecar not found for {replay}")
    timing = json.loads(timing_path.read_text(encoding="utf-8-sig"))
    rnd = timing["rounds"][str(args.round)]
    round_t0 = float(rnd["roundT0Sec"])
    freeze_end_ms = int(rnd.get("freezetimeEndMs") or 28600)
    tf = timing["transform"]
    x0, y0, size = int(tf["x0"]), int(tf["y0"]), int(tf["size"])
    vid = Path(timing["video"])
    vod = vid if vid.is_absolute() else (v2t / vid)
    if not vod.exists():
        raise SystemExit(f"source VOD not found: {vod}")

    out_dir = Path(args.out_dir).resolve()
    view_dir = out_dir / "view"
    orig_dir = out_dir / "orig"
    frames_dir = out_dir / "final_frames"
    view_dir.mkdir(parents=True, exist_ok=True)
    orig_dir.mkdir(parents=True, exist_ok=True)

    viewer = Path(args.viewer).resolve() if args.viewer else out_dir / "viewer.html"
    if not viewer.exists() or not args.skip_export:
        if args.skip_export:
            raise SystemExit(f"--skip-export but {viewer} is missing")
        v2t_py = v2t / ".venv" / "Scripts" / "python.exe"
        if not v2t_py.exists():
            raise SystemExit(f"v2t venv python not found: {v2t_py}")
        viewer.parent.mkdir(parents=True, exist_ok=True)
        run([str(v2t_py), "-m", "v2t.cli", "export-viewer", "--replay", str(replay), "--out", str(viewer)], cwd=v2t)

    # 2) capture viewer frames. Use a generous end; capture_viewer clamps it to the
    # round's scrubber maximum, which is where the last tracked event sits.
    node = shutil.which("node") or "node"
    run([node, str(HERE / "capture_viewer.js"), str(viewer), str(args.round - 1), str(freeze_end_ms),
         str(freeze_end_ms + 24 * 3600 * 1000), str(args.fps), str(view_dir), str(args.size)])
    meta = json.loads((view_dir / "capture.json").read_text(encoding="utf-8-sig"))
    n = int(meta["frames"])
    rel_start_ms = int(meta["startMs"])
    rel_end_ms = int(meta["endMs"])
    abs_start = round_t0 + rel_start_ms / 1000.0
    duration = (rel_end_ms - rel_start_ms) / 1000.0

    # 3) crop original minimap frames from the VOD at the exact same timestamps.
    for f in orig_dir.glob("orig_*.jpg"):
        f.unlink()
    cx = round(x0 + size / 2.0 - args.crop / 2.0)
    cy = round(y0 + size / 2.0 - args.crop / 2.0)
    run(["ffmpeg", "-y", "-v", "error", "-ss", f"{abs_start:.3f}", "-i", str(vod),
         "-vf", f"fps={args.fps},crop={args.crop}:{args.crop}:{cx}:{cy}",
         "-frames:v", str(n), "-q:v", "1", "-start_number", "0", str(orig_dir / "orig_%05d.jpg")])
    got = len(list(orig_dir.glob("orig_*.jpg")))
    if got != n:
        raise SystemExit(f"original frame count {got} != viewer frame count {n}")

    # 4) composite + encode.
    stem = out_dir.name
    out_mp4 = out_dir / f"{stem}.mp4"
    contact = out_dir / f"{stem}_contact.png"
    cmd = [sys.executable, str(HERE / "render_compare.py"),
           "--view-dir", str(view_dir), "--orig-dir", str(orig_dir),
           "--round-t0", f"{round_t0:.3f}", "--match", args.match, "--event", args.event,
           "--map", args.map, "--crop", str(args.crop), "--out", str(out_mp4), "--frames-dir", str(frames_dir),
           "--contact", str(contact)]
    if args.keep_frames:
        cmd.append("--keep-frames")
    run(cmd)
    print(json.dumps({"out": str(out_mp4), "contact": str(contact), "frames": n,
                      "duration_s": round(duration, 2), "vod_start_s": round(abs_start, 2)}, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
