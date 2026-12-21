#!/usr/bin/env python3
"""Evaluate the v2t 2D tracker (YOLO+tracker pipeline) against YOLO pseudo-GT.

Generalised, reproducible version of the one-off
``output/test-vod-hNUe/compare_v2t_vs_yolo_sunset.py`` (Sunset R6, 612-641s).

What it does
------------
1. Reads a v2t replay JSON (+ timing JSON with the minimap transform).
2. Projects every snapshot's world position (x, y) through the map's official
   world->normalised conversion and the fitted 90-degree/scale/offset transform
   to the original 1080p frame, then to the minimap crop (``--crop-x/-y``).
3. Interpolates the v2t positions to each YOLO frame time.
4. Greedily matches predictions to YOLO detections within ``--tol`` pixels
   (Spike boxes are ignored) and reports TP/FP/FN, Precision/Recall/F1,
   distance stats (median / mean / p90 / max), identity and team agreement,
   and the worst frames.

IMPORTANT: the GT is a **YOLO pseudo-GT**, not a full ground truth.  Only the
players visibly detected by the YOLO model are in it (typically 6-8 of 10 per
frame on the Sunset clip), and it has its own misses / mistakes.  Therefore
**Precision is underestimated** (a correct v2t player with no YOLO box counts
as FP) and the absolute FP count should not be read as "wrong players".
Recall and distance/identity on matched pairs are the more meaningful numbers.
The 178 TP / 107 FP / 27 FN figures from the original Sunset script are
reproduced exactly by::

    python ml/replay_video/eval_tracker_yolo.py \
        --replay <v2t>/outputs/test_hNUe/kru_vs_mibr_sunset_r6.json \
        --timing <v2t>/outputs/test_hNUe/kru_vs_mibr_sunset_r6.timing.json \
        --yolo output/yolo-det-sunset.json --round 6 --map sunset \
        --start-sec 612 --tol 10 --crop-x 38 --crop-y 38 \
        --out output/test-vod-hNUe/v2t_tracker_yolo_baseline.json \
        --markdown output/test-vod-hNUe/v2t_tracker_yolo_baseline.md

Stdlib only (no cv2 / onnxruntime / v2t import needed): map metadata comes
from the sibling v2t checkout's ``data/assets/maps.json`` and ``agents.json``
(override with --maps-json / --agents-json or --v2t-repo).
"""
from __future__ import annotations

import argparse
import json
import math
import os
import re
import statistics
import sys
import unicodedata
from datetime import datetime, timezone, timedelta
from pathlib import Path

SCHEMA = "v2t-tracker-yolo-eval/1"
SUITE_SCHEMA = "v2t-tracker-yolo-suite/1"
HERE = Path(__file__).resolve().parent
REPO_ROOT = HERE.parents[1]
JST = timezone(timedelta(hours=9))

GT_CAVEAT = (
    "GT is YOLO pseudo-GT, not a complete ground truth: only visibly detected players "
    "(Sunset ~6-8 of 10 per frame; Pearl 242 boxes / 30 frames = ~8.1 per frame) are present, "
    "and it has its own misses/mistakes. "
    "Precision (and FP) is therefore underestimated; recall and distance/identity on matched "
    "pairs are the more meaningful tracker metrics."
)


def load_json(path: Path):
    try:
        return json.loads(Path(path).read_text(encoding="utf-8-sig"))
    except FileNotFoundError as exc:
        raise SystemExit(f"error: file not found: {path}") from exc
    except json.JSONDecodeError as exc:
        raise SystemExit(f"error: invalid JSON in {path}: {exc}") from exc


def norm_alnum(value) -> str:
    """Canonical key for agent names: NFKC, lowercase, strip non-alphanumerics."""
    s = unicodedata.normalize("NFKC", str(value or "")).casefold()
    return re.sub(r"[^a-z0-9]+", "", s)


def r(value, ndigits: int = 4):
    if value is None or isinstance(value, bool):
        return value
    if isinstance(value, (int, float)):
        if not math.isfinite(float(value)):
            return None
        out = round(float(value), ndigits)
        return 0.0 if out == 0 else out
    return value


def resolve_path(raw: str, base: Path) -> Path:
    raw = str(raw)
    if "V2T_REPO" not in os.environ:
        os.environ["V2T_REPO"] = str((REPO_ROOT.parent / "v2t").resolve())
    if "V2T_GO_REPO" not in os.environ:
        os.environ["V2T_GO_REPO"] = str(REPO_ROOT.resolve())
    expanded = os.path.expanduser(os.path.expandvars(raw))
    p = Path(expanded)
    if p.is_absolute():
        return p.resolve()
    for cand in (base / p, Path.cwd() / p):
        if cand.exists():
            return cand.resolve()
    return (base / p).resolve()


# ---------------------------------------------------------------------------
# coordinate conversion (mirrors v2t.hud.minimap_align.MinimapTransform)
# ---------------------------------------------------------------------------
def rotate_norm_cw(u: float, v: float, rot_k: int) -> tuple[float, float]:
    k = rot_k % 4
    if k == 0:
        return u, v
    if k == 1:  # 90 deg CW: (u, v) -> (1 - v, u)
        return 1.0 - v, u
    if k == 2:  # 180 deg
        return 1.0 - u, 1.0 - v
    return v, 1.0 - u  # 270 deg CW


class MapProjector:
    """world (x, y) -> 1080p frame px via official norm + transform -> crop px."""

    def __init__(self, map_meta: dict, transform: dict, crop_x: float, crop_y: float):
        self.x_mult = float(map_meta["xMultiplier"])
        self.y_mult = float(map_meta["yMultiplier"])
        self.x_add = float(map_meta["xScalarToAdd"])
        self.y_add = float(map_meta["yScalarToAdd"])
        self.rot_k = int(transform.get("rot_k", 0))
        self.x0 = int(transform["x0"])
        self.y0 = int(transform["y0"])
        self.size = int(transform["size"])
        self.crop_x = float(crop_x)
        self.crop_y = float(crop_y)

    def world_to_frame(self, wx: float, wy: float) -> tuple[float, float]:
        u = wy * self.x_mult + self.x_add
        v = wx * self.y_mult + self.y_add
        ru, rv = rotate_norm_cw(u, v, self.rot_k)
        return self.x0 + ru * self.size, self.y0 + rv * self.size

    def world_to_crop(self, wx: float, wy: float) -> tuple[float, float]:
        px, py = self.world_to_frame(wx, wy)
        return px - self.crop_x, py - self.crop_y


def find_map_meta(maps_doc, wanted: str) -> dict:
    data = maps_doc.get("data", maps_doc) if isinstance(maps_doc, dict) else maps_doc
    if not isinstance(data, list):
        raise SystemExit("error: maps.json does not look like the valorant-api maps list")
    key = norm_alnum(wanted)
    for m in data:
        if norm_alnum(m.get("displayName")) == key:
            return m
    # tolerate a slug/path hint ("/Game/Maps/...") by substring match
    for m in data:
        name = norm_alnum(m.get("displayName"))
        if name and (name in key or key in name):
            return m
    raise SystemExit(
        f"error: map {wanted!r} not found in maps.json; available: "
        + ", ".join(sorted(str(m.get('displayName')) for m in data))
    )


def agent_display_lookup(agents_doc) -> dict[str, str]:
    """Canonical(alnum) agent display name -> display name, plus slug aliases."""
    data = agents_doc.get("data", agents_doc) if isinstance(agents_doc, dict) else agents_doc
    lookup: dict[str, str] = {}
    if isinstance(data, list):
        for a in data:
            disp = a.get("displayName")
            if not disp:
                continue
            lookup[norm_alnum(disp)] = disp
            # some agents have a localized/url key we can also index
            for extra in (a.get("developerName"),):
                if extra:
                    lookup.setdefault(norm_alnum(extra), disp)
    return lookup


# ---------------------------------------------------------------------------
# snapshots -> interpolated predictions
# ---------------------------------------------------------------------------
def build_snapshot_positions(replay_round: dict, projector: MapProjector) -> dict[int, dict[str, tuple[float, float]]]:
    snaps: dict[int, dict[str, tuple[float, float]]] = {}
    for e in replay_round.get("events", []):
        if e.get("type") != "snapshot" or not e.get("pos"):
            continue
        pos = e["pos"]
        if pos.get("x") is None or pos.get("y") is None:
            continue
        px, py = projector.world_to_crop(float(pos["x"]), float(pos["y"]))
        snaps.setdefault(int(e.get("t", 0)), {})[str(e.get("actorId"))] = (px, py)
    return snaps


def positions_at(snaps: dict[int, dict[str, tuple[float, float]]], snap_times: list[int], t_ms: float) -> dict[str, tuple[float, float]]:
    """Interpolate snapshot positions to t_ms (ms relative to roundT0).

    Same semantics as compare_v2t_vs_yolo_sunset.py: only actors present at both
    the nearest earlier and nearest later snapshot are returned; outside the
    snapshot range the nearest end snapshot is used (no extrapolation).
    """
    lo = max([t for t in snap_times if t <= t_ms], default=snap_times[0])
    hi = min([t for t in snap_times if t >= t_ms], default=snap_times[-1])
    out: dict[str, tuple[float, float]] = {}
    for aid in sorted(set(snaps[lo]) & set(snaps[hi])):
        a = snaps[lo][aid]
        b = snaps[hi][aid]
        w = 0.0 if hi == lo else (t_ms - lo) / float(hi - lo)
        out[aid] = (a[0] + (b[0] - a[0]) * w, a[1] + (b[1] - a[1]) * w)
    return out


def parse_frame_times(raw: str) -> list[float]:
    try:
        out = [float(x.strip()) for x in raw.split(",") if x.strip()]
    except ValueError as exc:
        raise SystemExit(f"error: bad --frame-times {raw!r}: {exc}") from exc
    if not out:
        raise SystemExit("error: --frame-times is empty")
    return out


# ---------------------------------------------------------------------------
# evaluation
# ---------------------------------------------------------------------------
def evaluate(args) -> dict:
    replay_path = Path(args.replay).resolve()
    timing_path = Path(args.timing).resolve()
    yolo_path = Path(args.yolo).resolve()
    replay_doc = load_json(replay_path)
    replay_data = replay_doc.get("replayData", replay_doc)
    timing = load_json(timing_path)
    yolo = load_json(yolo_path)
    frames = yolo.get("frames")
    if not isinstance(frames, list) or not frames:
        raise SystemExit(f"error: {yolo_path} has no non-empty 'frames' list")

    rounds = replay_data.get("rounds") or []
    round_num = args.round
    if round_num is None:
        if len(rounds) == 1 and len(timing.get("rounds") or {}) == 1:
            round_num = int(rounds[0].get("roundNum", next(iter(timing["rounds"]))))
        else:
            raise SystemExit("error: --round is required when replay/timing contain more than one round")
    replay_round = next((x for x in rounds if int(x.get("roundNum", -1)) == int(round_num)), None)
    if replay_round is None:
        raise SystemExit(f"error: replay has no roundNum={round_num}")
    timing_round = (timing.get("rounds") or {}).get(str(round_num))
    if timing_round is None:
        raise SystemExit(f"error: timing JSON has no round key {round_num!r}")
    round_t0 = float(timing_round.get("roundT0Sec", 0.0))

    # frame sampling times (absolute VOD seconds)
    if args.frame_times:
        frame_times = parse_frame_times(args.frame_times)
        if len(frame_times) != len(frames):
            raise SystemExit(f"error: --frame-times has {len(frame_times)} entries but YOLO JSON has {len(frames)} frames")
        time_mode = "explicit_frame_times"
    else:
        if args.start_sec is None:
            raise SystemExit("error: pass --start-sec (absolute VOD seconds of the first YOLO frame) or --frame-times")
        fps = float(args.fps if args.fps is not None else (yolo.get("fps") or 1.0))
        if fps <= 0:
            raise SystemExit("error: --fps must be positive")
        frame_times = [float(args.start_sec) + i / fps for i in range(len(frames))]
        time_mode = "start_sec_plus_fps"

    # map metadata + transform
    wanted_map = args.map or timing.get("map") or replay_data.get("map")
    if not wanted_map:
        raise SystemExit("error: cannot determine map; pass --map")
    maps_json = Path(args.maps_json).resolve() if args.maps_json else (Path(args.v2t_repo).resolve() / "data" / "assets" / "maps.json")
    agents_json = Path(args.agents_json).resolve() if args.agents_json else (Path(args.v2t_repo).resolve() / "data" / "assets" / "agents.json")
    maps_doc = load_json(maps_json)
    agents_doc = load_json(agents_json)
    map_meta = find_map_meta(maps_doc, str(wanted_map))
    agent_lookup = agent_display_lookup(agents_doc)
    transform = timing.get("transform") or {}
    for key in ("x0", "y0", "size"):
        if key not in transform:
            raise SystemExit(f"error: timing.transform missing {key!r}")
    projector = MapProjector(map_meta, transform, args.crop_x, args.crop_y)

    snaps = build_snapshot_positions(replay_round, projector)
    if not snaps:
        raise SystemExit(f"error: round {round_num} has no snapshot events with positions")
    snap_times = sorted(snaps)

    roster = replay_data.get("roster") or {}
    agents = replay_data.get("agents") or {}
    attacker_team = replay_round.get("attackerTeam")
    red_team = args.red_team or attacker_team or "A"
    if red_team not in ("A", "B"):
        raise SystemExit(f"error: bad red team {red_team!r}; expected A or B")
    if args.red_team is None and attacker_team is None:
        # old script semantics: A is red when no attackerTeam metadata exists
        red_team = "A"

    def pred_display(aid: str) -> str:
        slug = str(agents.get(aid, "") or "")
        return agent_lookup.get(norm_alnum(slug), slug or str(aid))

    def pred_team(aid: str) -> str:
        team_letter = (roster.get(aid) or {}).get("team")
        return "red" if team_letter == red_team else "teal"

    TOL = float(args.tol)
    tp = fp = fn = 0
    dists: list[float] = []
    id_ok = id_n = 0
    team_ok = team_n = 0
    team_skipped = 0
    per_frame: list[dict] = []
    for i, fr in enumerate(frames):
        T = frame_times[i]
        t_ms = (T - round_t0) * 1000.0
        preds = positions_at(snaps, snap_times, t_ms)
        gts = []
        for k in fr:
            if len(k) < 7:
                continue
            conf, cx, cy, w, h, name, team = k[:7]
            if str(name) == "Spike":
                continue
            gts.append({"x": float(cx), "y": float(cy), "name": str(name), "team": str(team), "conf": float(conf)})
        # greedy global assignment by distance (same as the legacy script);
        # deterministic tie-break via sorted actor ids in positions_at.
        pairs = []
        for pi, (aid, (px, py)) in enumerate(preds.items()):
            for gi, g in enumerate(gts):
                d = ((px - g["x"]) ** 2 + (py - g["y"]) ** 2) ** 0.5
                pairs.append((d, pi, gi, aid))
        pairs.sort(key=lambda p: (p[0], p[1], p[2]))
        used_p, used_g = set(), set()
        f_tp = 0
        for d, pi, gi, aid in pairs:
            if pi in used_p or gi in used_g or d > TOL:
                continue
            used_p.add(pi)
            used_g.add(gi)
            f_tp += 1
            dists.append(d)
            g = gts[gi]
            id_n += 1
            if norm_alnum(pred_display(aid)) == norm_alnum(g["name"]):
                id_ok += 1
            if g["team"] in ("red", "teal"):
                team_n += 1
                if pred_team(aid) == g["team"]:
                    team_ok += 1
            else:
                team_skipped += 1
        f_fn = len(gts) - f_tp
        f_fp = len(preds) - f_tp
        tp += f_tp
        fn += f_fn
        fp += f_fp
        per_frame.append({
            "frame": i + 1, "T": r(T), "pred": len(preds), "gt": len(gts),
            "tp": f_tp, "fp": f_fp, "fn": f_fn,
        })

    P = tp / max(1, tp + fp)
    R = tp / max(1, tp + fn)
    F1 = 2 * P * R / max(1e-9, P + R)
    sorted_d = sorted(dists)
    dist_stats = {
        "n": len(dists),
        "median": r(statistics.median(dists)) if dists else None,
        "mean": r(statistics.mean(dists)) if dists else None,
        # legacy definition from compare_v2t_vs_yolo_sunset.py: sorted[int(n*0.9)]
        "p90": r(sorted_d[int(len(sorted_d) * 0.9)]) if dists else None,
        "p90_definition": "sorted(dists)[int(n*0.9)] (legacy compare_v2t_vs_yolo_sunset.py definition; 0-based)",
        "max": r(max(dists)) if dists else None,
        "min": r(min(dists)) if dists else None,
    }
    worst_n = int(args.worst_n)
    # legacy ordering: sorted(reverse=True) is stable, so ties keep frame order
    worst = sorted(per_frame, key=lambda x: x["fn"] + x["fp"], reverse=True)[:worst_n]

    return {
        "schema": SCHEMA,
        "generated_at": datetime.now(JST).isoformat(timespec="seconds"),
        "gt_caveat": GT_CAVEAT,
        "label": args.label or f"{map_meta.get('displayName', wanted_map)} R{round_num} tracker vs YOLO pseudo-GT",
        "inputs": {
            "replay": str(replay_path),
            "timing": str(timing_path),
            "yolo": str(yolo_path),
            "maps_json": str(maps_json),
            "agents_json": str(agents_json),
            "yolo_clip": yolo.get("clip"),
            "yolo_fps": yolo.get("fps"),
        },
        "config": {
            "map": map_meta.get("displayName", wanted_map),
            "round": int(round_num),
            "round_t0_sec": r(round_t0),
            "transform": transformer_summary(transform),
            "crop": {"x": float(args.crop_x), "y": float(args.crop_y)},
            "tol_px": TOL,
            "red_team_letter": red_team,
            "red_team_source": "explicit --red-team" if args.red_team else ("replay.attackerTeam" if attacker_team else "default A"),
            "time_mode": time_mode,
            "start_sec": r(float(args.start_sec)) if args.start_sec is not None else None,
            "fps": r(float(args.fps if args.fps is not None else (yolo.get("fps") or 1.0))) if not args.frame_times else None,
            "n_frames": len(frames),
            "first_frame_time_sec": r(frame_times[0]),
            "last_frame_time_sec": r(frame_times[-1]),
            "snapshots": {"n_times": len(snap_times), "first_t_ms": snap_times[0], "last_t_ms": snap_times[-1]},
            "match_method": "greedy global 1-to-1 by Euclidean distance <= tol; Spike detections ignored; snapshots interpolated linearly at frame time",
        },
        "summary": {
            "tp": tp, "fp": fp, "fn": fn,
            "pred_total": tp + fp, "gt_total": tp + fn,
            "precision": r(P), "recall": r(R), "f1": r(F1),
            "distance_px": dist_stats,
            "identity": {"ok": id_ok, "n": id_n, "accuracy": r(id_ok / id_n) if id_n else None,
                         "definition": "matched TP pairs; v2t agent display name (replay.agents -> v2t agents.json) vs YOLO agent name"},
            "team": {"ok": team_ok, "n": team_n, "accuracy": r(team_ok / team_n) if team_n else None,
                     "skipped_unlabeled": team_skipped,
                     "definition": "matched TP pairs with GT team in red/teal; v2t roster team == attackerTeam -> red, other -> teal"},
            "worst_frames": worst,
        },
        "per_frame": per_frame,
    }


def transformer_summary(tf: dict) -> dict:
    return {k: tf.get(k) for k in ("x0", "y0", "size", "rot_k", "score")}


def render_markdown(doc: dict) -> str:
    s = doc["summary"]
    d = s["distance_px"]
    c = doc["config"]
    lines = [
        "# v2t 2D tracker vs YOLO pseudo-GT",
        "",
        f"- label: **{doc['label']}**",
        f"- generated_at: `{doc['generated_at']}`",
        f"- schema: `{doc['schema']}`",
        f"- replay: `{doc['inputs']['replay']}`",
        f"- timing: `{doc['inputs']['timing']}`",
        f"- yolo: `{doc['inputs']['yolo']}`",
        "",
        "> **GT caveat**: " + doc["gt_caveat"],
        "",
        "## Summary",
        "",
        "| metric | value |",
        "|---|---|",
        f"| TP / FP / FN | **{s['tp']} / {s['fp']} / {s['fn']}** (v2t predictions {s['pred_total']}, YOLO GT boxes {s['gt_total']}) |",
        f"| Precision / Recall / F1 | **{s['precision']:.3f} / {s['recall']:.3f} / {s['f1']:.3f}** |",
        f"| distance (px) | median **{d['median']:.2f}** / mean **{d['mean']:.2f}** / p90 **{d['p90']:.2f}** / max **{d['max']:.2f}** (n={d['n']}) |",
        f"| identity (agent) | {s['identity']['ok']}/{s['identity']['n']} = **{100.0 * s['identity']['accuracy']:.1f}%** |" if s["identity"]["accuracy"] is not None else "| identity (agent) | n/a |",
        f"| team | {s['team']['ok']}/{s['team']['n']} = **{100.0 * s['team']['accuracy']:.1f}%** (GT team unlabeled/skipped in {s['team']['skipped_unlabeled']} TP pairs) |" if s["team"]["accuracy"] is not None else "| team | n/a |",
        "",
        "Precision is a **lower bound** because YOLO pseudo-GT misses players the tracker correctly draws: an unmatched v2t prediction is counted as FP even if it is a real player. Read FP/P alongside the GT count per frame and the recall/distance/identity numbers.",
        "",
        "## Config",
        "",
        "| key | value |",
        "|---|---|",
        f"| map / round | {c['map']} / R{c['round']} |",
        f"| roundT0Sec | {c['round_t0_sec']} |",
        f"| transform | x0={c['transform'].get('x0')}, y0={c['transform'].get('y0')}, size={c['transform'].get('size')}, rot_k={c['transform'].get('rot_k')}, score={c['transform'].get('score')} |",
        f"| crop origin | ({c['crop']['x']:.0f}, {c['crop']['y']:.0f}) px subtracted from frame coordinates |",
        f"| match tol | {c['tol_px']:.1f} px (greedy 1-to-1 Euclidean; Spike ignored) |",
        f"| frame times | {c['n_frames']} frames, {c['first_frame_time_sec']} .. {c['last_frame_time_sec']} s ({c['time_mode']}; start={c['start_sec']}, fps={c['fps']}) |",
        f"| red team | roster team `{c['red_team_letter']}` ({c['red_team_source']}); other team -> teal |",
        f"| snapshots | {c['snapshots']['n_times']} times, t_ms {c['snapshots']['first_t_ms']}..{c['snapshots']['last_t_ms']}; linear interpolation |",
        "",
        "## Worst frames (by FP+FN)",
        "",
        "| frame | T (s) | pred | GT | TP | FP | FN |",
        "|---:|---:|---:|---:|---:|---:|---:|",
    ]
    for f in s["worst_frames"]:
        lines.append(f"| {f['frame']} | {f['T']:.1f} | {f['pred']} | {f['gt']} | {f['tp']} | {f['fp']} | {f['fn']} |")
    lines += [
        "",
        "## Definitions",
        "",
        "- TP: a v2t tracker position and a YOLO box matched 1-to-1 within `tol_px` (greedy by distance); FP: unmatched v2t prediction; FN: unmatched YOLO box.",
        "- Distance is measured in the minimap crop's pixel coordinates (after subtracting crop origin), same space as the YOLO cx,cy.",
        "- Identity compares the agent display name implied by `replay.agents[actorId]` (looked up in v2t `data/assets/agents.json`) with the YOLO agent class name; it is not player identity.",
        "- Team maps v2t roster team letter to red/teal using the round's `attackerTeam` as red; YOLO boxes with team other than red/teal are skipped for team accuracy.",
        "- `p90` uses the legacy `sorted(dists)[int(n*0.9)]` definition of `compare_v2t_vs_yolo_sunset.py` so the published baseline is reproduced exactly.",
        "",
    ]
    return "\n".join(lines)


def build_arg_parser() -> argparse.ArgumentParser:
    ap = argparse.ArgumentParser(
        description="Evaluate v2t 2D tracker positions against YOLO pseudo-GT (TP/FP/FN, P/R/F1, distance, identity, team). "
                    "Single clip: --replay/--timing/--yolo/--start-sec. Batch: --suite.",
    )
    ap.add_argument("--suite", help="suite JSON: {cases:[{label,replay,timing,yolo,round,map,start_sec,fps,frame_times,tol,crop_x,crop_y,red_team,...}]}")
    ap.add_argument("--replay", help="v2t replay JSON (single-clip mode)")
    ap.add_argument("--timing", help="v2t timing JSON (roundT0Sec + transform; single-clip mode)")
    ap.add_argument("--yolo", "--yolo-det", "--frames", dest="yolo", help="YOLO detection JSON with a 'frames' list (e.g. output/yolo-det-sunset.json; single-clip mode)")
    ap.add_argument("--round", type=int, help="1-based round number (optional when replay/timing have exactly one round)")
    ap.add_argument("--map", help="map name/slug (default: timing.map or replay.map)")
    ap.add_argument("--start-sec", "--frame-start-sec", "--start", dest="start_sec", type=float, help="absolute VOD seconds of the first YOLO frame (e.g. 612 for Sunset R6)")
    ap.add_argument("--fps", type=float, default=None, help="frame spacing in seconds (default: yolo JSON 'fps' or 1.0)")
    ap.add_argument("--frame-times", help="comma-separated absolute VOD seconds per frame; overrides --start-sec/--fps")
    ap.add_argument("--tol", type=float, default=10.0, help="matching distance tolerance in crop pixels (default 10.0)")
    ap.add_argument("--crop-x", type=float, default=38.0, help="minimap crop origin x subtracted from frame coords (default 38)")
    ap.add_argument("--crop-y", type=float, default=38.0, help="minimap crop origin y subtracted from frame coords (default 38)")
    ap.add_argument("--red-team", choices=["A", "B"], help="roster team letter mapped to red/attackers (default: replay round attackerTeam, else A)")
    ap.add_argument("--worst-n", type=int, default=6, help="number of worst frames to list (default 6)")
    ap.add_argument("--v2t-repo", default=str((REPO_ROOT.parent / "v2t").resolve()), help="sibling v2t checkout providing data/assets/{maps,agents}.json")
    ap.add_argument("--maps-json", help="override maps.json path")
    ap.add_argument("--agents-json", help="override agents.json path")
    ap.add_argument("--label", help="label for this evaluation")
    ap.add_argument("--out", help="write JSON result here")
    ap.add_argument("--markdown", "--md", dest="markdown", help="write Markdown summary here")
    ap.add_argument("--quiet", action="store_true")
    return ap


CASE_KEYS = (
    "label", "replay", "timing", "yolo", "round", "map", "start_sec", "fps", "frame_times",
    "tol", "crop_x", "crop_y", "red_team", "worst_n", "v2t_repo", "maps_json", "agents_json",
)
PATH_KEYS = ("replay", "timing", "yolo", "maps_json", "agents_json", "v2t_repo")


def _suite_case_namespace(raw: dict, base: Path, defaults: dict) -> argparse.Namespace:
    merged = dict(defaults)
    for key in CASE_KEYS:
        if key in raw and raw[key] is not None:
            merged[key] = raw[key]
    for key in PATH_KEYS:
        if merged.get(key):
            merged[key] = str(resolve_path(str(merged[key]), base))
    if isinstance(merged.get("frame_times"), (list, tuple)):
        merged["frame_times"] = ",".join(str(x) for x in merged["frame_times"])
    if merged.get("red_team") == "":
        merged["red_team"] = None
    return argparse.Namespace(**merged)


def _prf(tp: int, fp: int, fn: int) -> tuple[float, float, float]:
    p = tp / max(1, tp + fp)
    r = tp / max(1, tp + fn)
    return p, r, 2 * p * r / max(1e-9, p + r)


def eval_suite(suite_path: Path, cli_args) -> dict:
    suite = load_json(suite_path)
    if not isinstance(suite, dict) or not isinstance(suite.get("cases"), list) or not suite["cases"]:
        raise SystemExit(f"error: {suite_path} must be a suite JSON with a non-empty 'cases' list")
    base = suite_path.parent
    defaults = {k: getattr(cli_args, k, None) for k in CASE_KEYS}
    defaults["v2t_repo"] = cli_args.v2t_repo
    cases = []
    for i, raw in enumerate(suite["cases"]):
        if not isinstance(raw, dict):
            raise SystemExit(f"error: suite case #{i} is not an object")
        raw = dict(raw)
        if not raw.get("label"):
            raw["label"] = f"case {i + 1}"
        ns = _suite_case_namespace(raw, base, defaults)
        doc = evaluate(ns)
        doc["label"] = str(raw["label"])
        cases.append(doc)
    tp = sum(d["summary"]["tp"] for d in cases)
    fp = sum(d["summary"]["fp"] for d in cases)
    fn = sum(d["summary"]["fn"] for d in cases)
    p, rec, f1 = _prf(tp, fp, fn)
    id_ok = sum(d["summary"]["identity"]["ok"] for d in cases)
    id_n = sum(d["summary"]["identity"]["n"] for d in cases)
    team_ok = sum(d["summary"]["team"]["ok"] for d in cases)
    team_n = sum(d["summary"]["team"]["n"] for d in cases)
    return {
        "schema": SUITE_SCHEMA,
        "generated_at": datetime.now(JST).isoformat(timespec="seconds"),
        "gt_caveat": GT_CAVEAT,
        "suite": str(suite_path),
        "cases": cases,
        "aggregate": {
            "clips": len(cases),
            "tp": tp, "fp": fp, "fn": fn,
            "pred_total": tp + fp, "gt_total": tp + fn,
            "precision": r(p), "recall": r(rec), "f1": r(f1),
            "identity": {"ok": id_ok, "n": id_n, "accuracy": r(id_ok / id_n) if id_n else None},
            "team": {"ok": team_ok, "n": team_n, "accuracy": r(team_ok / team_n) if team_n else None},
            "note": "TP/FP/FN and P/R/F1 are micro-averaged over clips; distance stats are per clip because raw distances are not pooled. Aggregate identity/team are over matched TP pairs.",
        },
    }


def render_suite_markdown(doc: dict) -> str:
    agg = doc["aggregate"]
    lines = [
        "# v2t 2D tracker vs YOLO pseudo-GT — suite baseline",
        "",
        f"- generated_at: `{doc['generated_at']}`",
        f"- schema: `{doc['schema']}`",
        f"- suite: `{doc['suite']}`",
        "",
        "> **GT caveat**: " + doc["gt_caveat"],
        "",
        "## Per-clip overview",
        "",
        "| clip | TP / FP / FN | P / R / F1 | distance median / mean / p90 / max (px) | identity | team |",
        "|---|---|---|---|---|---|",
    ]
    for d in doc["cases"]:
        s = d["summary"]
        ds = s["distance_px"]
        ident = f"{s['identity']['ok']}/{s['identity']['n']} = {100.0 * s['identity']['accuracy']:.1f}%" if s["identity"]["accuracy"] is not None else "n/a"
        team = f"{s['team']['ok']}/{s['team']['n']} = {100.0 * s['team']['accuracy']:.1f}%" if s["team"]["accuracy"] is not None else "n/a"
        lines.append(
            f"| {d['label']} | {s['tp']} / {s['fp']} / {s['fn']} | {s['precision']:.3f} / {s['recall']:.3f} / {s['f1']:.3f} | "
            f"{ds['median']:.2f} / {ds['mean']:.2f} / {ds['p90']:.2f} / {ds['max']:.2f} | {ident} | {team} |"
        )
    ident = f"{agg['identity']['ok']}/{agg['identity']['n']} = {100.0 * agg['identity']['accuracy']:.1f}%" if agg["identity"]["accuracy"] is not None else "n/a"
    team = f"{agg['team']['ok']}/{agg['team']['n']} = {100.0 * agg['team']['accuracy']:.1f}%" if agg["team"]["accuracy"] is not None else "n/a"
    lines.append("")
    lines.append(f"**Micro total ({agg['clips']} clips):** TP {agg['tp']} / FP {agg['fp']} / FN {agg['fn']} — P {agg['precision']:.3f} / R {agg['recall']:.3f} / F1 {agg['f1']:.3f}; identity {ident}; team {team}.")
    lines.append("")
    lines.append("Precision is a **lower bound** because the YOLO pseudo-GT misses players the tracker correctly draws. See the per-clip sections for config, worst frames and definitions.")
    lines.append("")
    for d in doc["cases"]:
        body = render_markdown(d).splitlines()
        if body and body[0].startswith("# "):
            body = body[1:]
        lines.append(f"## {d['label']}")
        lines.append("")
        lines.extend(body)
        lines.extend(["", "---", ""])
    return "\n".join(lines).rstrip() + "\n"


def main(argv: list[str] | None = None) -> int:
    args = build_arg_parser().parse_args(argv)
    if args.suite:
        if args.replay or args.timing or args.yolo:
            raise SystemExit("error: --suite cannot be combined with --replay/--timing/--yolo")
        suite_path = Path(args.suite).resolve()
        doc = eval_suite(suite_path, args)
        md = render_suite_markdown(doc)
        muted = []
        for c in doc["cases"]:
            s = c["summary"]
            muted.append(f"{c['label']}: TP {s['tp']} FP {s['fp']} FN {s['fn']} | P {s['precision']:.3f} R {s['recall']:.3f} F1 {s['f1']:.3f}")
        agg = doc["aggregate"]
        muted.append(f"TOTAL ({agg['clips']} clips): TP {agg['tp']} FP {agg['fp']} FN {agg['fn']} | P {agg['precision']:.3f} R {agg['recall']:.3f} F1 {agg['f1']:.3f}")
        muted.append("NOTE: YOLO pseudo-GT is incomplete -> Precision/FP are underestimated; see JSON gt_caveat.")
    else:
        if not (args.replay and args.timing and args.yolo):
            raise SystemExit("error: pass --replay --timing --yolo (single clip) or --suite")
        doc = evaluate(args)
        md = render_markdown(doc)
        s = doc["summary"]
        d = s["distance_px"]
        muted = [
            f"v2t tracker vs YOLO pseudo-GT ({doc['label']}): TP {s['tp']} FP {s['fp']} FN {s['fn']} | P {s['precision']:.3f} R {s['recall']:.3f} F1 {s['f1']:.3f}",
            f"dist median {d['median']:.2f}px mean {d['mean']:.2f}px p90 {d['p90']:.2f}px max {d['max']:.2f}px",
            f"identity (agent) {s['identity']['ok']}/{s['identity']['n']} = {s['identity']['accuracy']:.3f}; team {s['team']['ok']}/{s['team']['n']} = {s['team']['accuracy']:.3f}",
            "NOTE: YOLO pseudo-GT is incomplete (6-8 of 10 players visible) -> Precision/FP are underestimated; see JSON gt_caveat.",
            "worst frames: " + str([{"frame": f["frame"], "T": f["T"], "pred": f["pred"], "gt": f["gt"], "tp": f["tp"], "fp": f["fp"], "fn": f["fn"]} for f in s["worst_frames"]]),
        ]
    if args.out:
        p = Path(args.out)
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(json.dumps(doc, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    if args.markdown:
        p = Path(args.markdown)
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(md + "\n", encoding="utf-8")
    if not args.quiet:
        for line in muted:
            print(line)
        if args.out:
            print(f"wrote {args.out}")
        if args.markdown:
            print(f"wrote {args.markdown}")
    return 0


if __name__ == "__main__":
    if hasattr(sys.stdout, "reconfigure"):
        try:
            sys.stdout.reconfigure(encoding="utf-8", errors="replace")
            sys.stderr.reconfigure(encoding="utf-8", errors="replace")
        except Exception:
            pass
    raise SystemExit(main())
