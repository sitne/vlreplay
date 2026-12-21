#!/usr/bin/env python3
"""Evaluate the new 2-channel team-heatmap model against the old v2 7ch models on the
two real minimap clips, using the YOLO detector output as pseudo-ground-truth.

Inputs
------
* ``models/minimap_7ch_team2ch_v1.onnx`` (new) and the three old checkpoints
  (``minimap_7ch_assets.onnx``, ``minimap_7ch_vod.onnx``, ``minimap_7ch.onnx``).
* Real clip frames ``output/v2frames/{loud,prx}/f_*.png`` (420x420).
* YOLO pseudo-GT ``output/yolo-det-{loud,prx}.json`` (agent boxes + Spike; produced by
  ``output/yolo_nms_probe.py``).

Two 7ch input conventions are built for the real frames:
* ``rectify``: Go-pipeline contract ``[RGB, |obs - fit(clean_map)|, map_alpha]`` from
  ``render_real.real_frame_7ch`` (ORB alignment of the real map asset to the frame).
  This is what ``internal/rectify/rectify.go`` feeds the Go model.  Used for the new
  model (primary) and the old models (fair same-input comparison).
* ``legacy``: the old probe convention ``[RGB, RGB - frame0, 1]`` that produced the
  historical ~0.15 heatmap-max numbers.  Reported for the old models as a sanity check.

Usage::

    python ml/synth_minimap/eval_real_2ch.py --new-onnx models/minimap_7ch_team2ch_v1.onnx
"""

from __future__ import annotations

import argparse
import glob
import json
import math
import sys
import time
from pathlib import Path
from typing import Any

HERE = Path(__file__).resolve().parent
if str(HERE) not in sys.path:
    sys.path.insert(0, str(HERE))

import cv2
import numpy as np
import onnxruntime as ort
from PIL import Image, ImageDraw, ImageFont

import render_real as rr
from postproc import (
    match_peaks,
    peaks_from_agent_heatmaps,
    peaks_from_single_map,
    peaks_from_team_heatmap,
    prf,
    summarize_scores,
)

CLIPS = {
    "loud": "lotus",
    "prx": "fracture",
    "sunset": "sunset",
    "pearl": "pearl",
    # extra clean/held-out real VOD clips (2026-12-21, task-12; frames in output/v2frames/<clip>):
    #   abyss      = VCT Americas Stage 2 G2-LEV Map 2 (JxTSHo5nRqs.mp4, R3 live 250-279s)
    #   summit     = VCT Americas Stage 2 G2-LEV Map 3 (GEPX9M5Qjbk.mp4, R4 live 390-419s)
    #   gc_summit  = VCT Game Changers Summit       (FWETt1Y-UZM.mp4, R3 live 240-269s)
    #   split      = VCT Americas Stage 2 G2-LEV Map 1 (YcLq36MpeWY.mp4, R4 live 350-379s)
    #   haven      = VCT 2026 Americas Kickoff W1 C9-LOUD Map 1 (VY1eH2ErSTQ.mp4, R14 live 2180-2209s)
    "abyss": "abyss",
    "summit": "summit",
    "gc_summit": "summit",
    "split": "split",
    "haven": "haven",
}
OLD_MODELS = ["models/minimap_7ch_assets.onnx", "models/minimap_7ch_vod.onnx", "models/minimap_7ch.onnx"]
PRIMARY_THR = 0.30
CROSS_TEAM_NMS_PX = 8.0  # cross-team duplicate suppression radius; 0 reproduces the v1 decode
TOL = 10.0
TOL_FINE = 8.0
THRESHOLDS_NEW = [0.10, 0.12, 0.14, 0.15, 0.16, 0.18, 0.20, 0.25, 0.30, 0.35, 0.40, 0.50, 0.60]
THRESHOLDS_OLD = [0.05, 0.08, 0.10, 0.12, 0.15, 0.20, 0.25, 0.30]

TEAM_NAME = {0: "ATK", 1: "DEF", None: "?"}
COLOR_ATK = (255, 70, 70)
COLOR_DEF = (60, 245, 225)
COLOR_GOLD = (255, 230, 110)


# ---------------------------------------------------------------------------
# Data loading
# ---------------------------------------------------------------------------


def load_gt(clip: str) -> list[dict[str, Any]]:
    path = Path("output") / f"yolo-det-{clip}.json"
    data = json.loads(path.read_text(encoding="utf-8"))
    frames: list[dict[str, Any]] = []
    for frame in data["frames"]:
        agents, spikes = [], []
        for k in frame:
            conf, cx, cy, w, h, name, team, ts = k[:8]
            rec = {"x": float(cx), "y": float(cy), "w": float(w), "h": float(h), "name": str(name), "yolo_team": str(team), "conf": float(conf), "yolo_ts": float(ts)}
            if str(name) == "Spike":
                spikes.append(rec)
            else:
                rec["team"] = {"red": 0, "teal": 1}.get(str(team))
                agents.append(rec)
        frames.append({"agents": agents, "spikes": spikes})
    return frames


def _select_transforms(frames_rgb: list[np.ndarray], map_rgba: np.ndarray) -> tuple[list[np.ndarray], list[str], dict[str, Any]]:
    """ORB-align each frame; keep per-frame transform if close to clip median, else median.

    The map centre in frame coordinates is ``tx + 512*(c - s), ty + 512*(s + c)`` for
    an affine ``[[c, -s, tx], [s, c, ty]]``.  Taking the median of the *centre*
    (rather than assuming ``rot ~ 0``) keeps rotated map assets working: Abyss and
    Split need a 90-degree asset rotation (``rot_k=1`` in the v2t transform), while
    Sunset/Pearl/Summit are upright.  The old ``tx + 512*scale`` formula placed
    90-degree-rotated maps off-screen (blank rectified input -> zero detections).
    """
    raw = [rr.estimate_map_transform(f, map_rgba) for f in frames_rgb]
    scales, cxs, cys, rots = [], [], [], []
    for M in raw:
        c, s = float(M[0, 0]), float(M[1, 0])
        scales.append(math.hypot(c, s))
        rots.append(math.degrees(math.atan2(s, c)))
        cxs.append(float(M[0, 2]) + 512.0 * (c - s))
        cys.append(float(M[1, 2]) + 512.0 * (s + c))
    scales_a, cxs_a, cys_a, rots_a = (np.array(v) for v in (scales, cxs, cys, rots))
    med = (float(np.median(scales_a)), float(np.median(cxs_a)), float(np.median(cys_a)), float(np.median(rots_a)))
    Mmed = rr._affine_from_scale_rot(med[0], math.radians(med[3]), med[1], med[2])
    chosen: list[np.ndarray] = []
    how: list[str] = []
    for sc, cx, cy, rot, M in zip(scales, cxs, cys, rots, raw):
        ok = abs(sc - med[0]) / med[0] < 0.012 and abs(cx - med[1]) < 2.5 and abs(cy - med[2]) < 2.5 and abs(rot - med[3]) < 1.0
        if ok:
            chosen.append(M)
            how.append("orb")
        else:
            chosen.append(Mmed)
            how.append("median")
    info = {"median_scale": round(med[0], 5), "median_tx": round(float(Mmed[0, 2]), 2), "median_ty": round(float(Mmed[1, 2]), 2), "median_rot_deg": round(med[3], 3), "orb_used": how.count("orb"), "median_used": how.count("median")}
    return chosen, how, info


def build_real_inputs(clip: str, map_rgba: np.ndarray, size: int, cache_dir: Path, frames_dir: Path | None = None) -> dict[str, Any]:
    """Build/cached real inputs for a clip at model input ``size``.

    Returns dict with ``rectify`` float32 [N,7,size,size], ``legacy`` float32 [N,7,size,size],
    ``rgb420`` uint8 [N,420,420], ``clean420`` float32, ``alpha420`` float32, ``align_info``.
    """
    cache_dir.mkdir(parents=True, exist_ok=True)
    cache = cache_dir / f"real_{clip}_{size}.npz"
    fdir = frames_dir or rr.DEFAULT_FRAMES_DIR
    frame_paths = sorted((fdir / clip).glob("f_*.png"))
    if cache.is_file():
        z = np.load(cache)
        if z["rectify"].shape[0] == len(frame_paths):
            return {k: z[k] for k in z.files if k != "align_info"} | {"align_info": json.loads(str(z["align_info"]))}
    frames_rgb = [np.asarray(Image.open(p).convert("RGB"), dtype=np.uint8) for p in frame_paths]
    transforms, how, info = _select_transforms(frames_rgb, map_rgba)
    # legacy inputs: RGB + (RGB - frame0 RGB) + ones, all at 128 via PIL bilinear like probe_v2
    legacy: list[np.ndarray] = []
    rect: list[np.ndarray] = []
    cleans: list[np.ndarray] = []
    alphas: list[np.ndarray] = []
    base_small: np.ndarray | None = None
    for rgb, M in zip(frames_rgb, transforms):
        seven, clean, alpha = rr.real_frame_7ch(rgb, map_rgba, M, size)
        rect.append(seven)
        cleans.append(clean.astype(np.float16))
        alphas.append(alpha.astype(np.float16))
        small = np.asarray(Image.fromarray(rgb).resize((size, size), Image.BILINEAR), dtype=np.float32) / 255.0
        if base_small is None:
            base_small = small
        delta = small - base_small
        legacy.append(np.concatenate([small.transpose(2, 0, 1), delta.transpose(2, 0, 1), np.ones((1, size, size), dtype=np.float32)], axis=0).astype(np.float32))
    info["frames"] = len(frames_rgb)
    info["how"] = how
    out = {
        "rectify": np.stack(rect, axis=0).astype(np.float32),
        "legacy": np.stack(legacy, axis=0).astype(np.float32),
        "rgb420": np.stack(frames_rgb, axis=0).astype(np.uint8),
        "clean420": np.stack(cleans, axis=0).astype(np.float16),
        "alpha420": np.stack(alphas, axis=0).astype(np.float16),
    }
    try:
        np.savez_compressed(cache, **out, align_info=np.array(json.dumps(info)))
    except Exception:
        pass
    return out | {"align_info": info}


def run_onnx(sess: ort.InferenceSession, x: np.ndarray) -> dict[str, np.ndarray]:
    names = [o.name for o in sess.get_outputs()]
    outs = sess.run(None, {sess.get_inputs()[0].name: np.ascontiguousarray(x, dtype=np.float32)})
    return {n: o for n, o in zip(names, outs)}


# ---------------------------------------------------------------------------
# Metrics
# ---------------------------------------------------------------------------


def gt_summary(gts: list[dict[str, Any]]) -> dict[str, Any]:
    agents = [a for f in gts for a in f["agents"]]
    spikes = [s for f in gts for s in f["spikes"]]
    counts = [len(f["agents"]) for f in gts]
    teams: dict[str, int] = {}
    for a in agents:
        teams[a["yolo_team"]] = teams.get(a["yolo_team"], 0) + 1
    return {
        "frames": len(gts),
        "agent_dets": len(agents),
        "agents_per_frame": {"min": int(min(counts)), "mean": round(float(np.mean(counts)), 2), "max": int(max(counts)), "hist": {str(k): counts.count(k) for k in sorted(set(counts))}},
        "spike_dets": len(spikes),
        "yolo_team_labels": teams,
        "yolo_conf": summarize_scores([a["conf"] for a in agents]),
    }


def evaluate_new(
    outs: dict[str, np.ndarray],
    gts: list[dict[str, Any]],
    primary_thr: float = PRIMARY_THR,
    cross_team_nms_px: float = CROSS_TEAM_NMS_PX,
) -> dict[str, Any]:
    hm = outs["team_heatmap"]  # [N,2,H,W]
    ring = outs["ring_logits"]
    n, _, h, w = hm.shape
    res: dict[str, Any] = {}
    frame_max = hm.max(axis=(1, 2, 3))
    frame_max_ch = [hm[:, c].max(axis=(1, 2)) for c in range(2)]
    res["frame_max"] = summarize_scores(frame_max)
    res["frame_max_atk"] = summarize_scores(frame_max_ch[0])
    res["frame_max_def"] = summarize_scores(frame_max_ch[1])
    res["frames_above"] = {f"{t:.2f}": int((frame_max > t).sum()) for t in (0.1, 0.2, 0.25, 0.3, 0.5, 0.7, 0.9)}
    sweep: dict[str, Any] = {}
    for thr in THRESHOLDS_NEW:
        for tol_name, tol in (("8px", TOL_FINE), ("10px", TOL)):
            tp = fp = fn = team_ok = team_n = 0
            all_peak_scores: list[float] = []
            for i in range(n):
                preds = peaks_from_team_heatmap(hm[i], threshold=thr, cross_team_nms_px=cross_team_nms_px)
                all_peak_scores.extend(p["score"] for p in preds)
                m = match_peaks(preds, gts[i]["agents"], tol=tol)
                tp += len(m["matches"])
                fp += len(m["fps"])
                fn += len(m["fns"])
                for mm in m["matches"]:
                    if mm["gt"].get("team") is not None and mm["pred"].get("team") is not None:
                        team_n += 1
                        team_ok += int(mm["pred"]["team"] == mm["gt"]["team"])
            d = prf(tp, fp, fn)
            d["team_acc"] = round(team_ok / team_n, 4) if team_n else None
            d["team_n"] = team_n
            d["peaks"] = len(all_peak_scores)
            sweep[f"{thr:.2f}@{tol_name}"] = d
    res["sweep"] = sweep

    # detailed at primary threshold (tol 10)
    all_preds: list[list[dict[str, Any]]] = []
    matches_all: list[dict[str, Any]] = []
    fps_all: list[dict[str, Any]] = []
    fns_all: list[dict[str, Any]] = []
    per_frame: list[dict[str, Any]] = []
    ring_agree = ring_n = 0
    ring_confusion: dict[str, int] = {}
    for i in range(n):
        preds = peaks_from_team_heatmap(hm[i], threshold=primary_thr, cross_team_nms_px=cross_team_nms_px)
        m = match_peaks(preds, gts[i]["agents"], tol=TOL)
        all_preds.append(preds)
        matches_all.extend(m["matches"])
        fps_all.extend(m["fps"])
        fns_all.extend(m["fns"])
        # ring head argmax at peak pixels vs team channel
        for p in preds:
            if ring is not None:
                rc = int(np.argmax(ring[i][:, p["iy"], p["ix"]]))
                ring_n += 1
                ring_agree += int(rc == p["team"])
                ring_confusion[f"ring{rc}_team{p['team']}"] = ring_confusion.get(f"ring{rc}_team{p['team']}", 0) + 1
        per_frame.append({"frame": i + 1, "gt": len(gts[i]["agents"]), "peaks": len(preds), "tp": len(m["matches"]), "fp": len(m["fps"]), "fn": len(m["fns"]), "max": round(float(hm[i].max()), 4)})
    tp, fp, fn = len(matches_all), len(fps_all), len(fns_all)
    detail = prf(tp, fp, fn)
    detail["team_accuracy"] = round(sum(1 for mm in matches_all if mm["team_ok"]) / max(1, sum(1 for mm in matches_all if mm["team_ok"] is not None)), 4)
    detail["team_pairs"] = sum(1 for mm in matches_all if mm["team_ok"] is not None)
    detail["team_confusion"] = ring_confusion
    detail["team_ok_matches"] = sum(1 for mm in matches_all if mm["team_ok"] is True)
    # score distributions
    matched_scores = [mm["pred"]["score"] for mm in matches_all]
    fp_scores = [p["score"] for p in fps_all]
    detail["score_matched"] = summarize_scores(matched_scores)
    detail["score_fp"] = summarize_scores(fp_scores)
    unmatched_gt_scores: list[float] = []
    for i in range(n):
        preds = peaks_from_team_heatmap(hm[i], threshold=0.05, cross_team_nms_px=cross_team_nms_px)
        m = match_peaks(preds, gts[i]["agents"], tol=TOL)
        unmatched_gt_scores.extend(mm["pred"]["score"] for mm in m["matches"])
    detail["score_all_gt_matched_at_0.05"] = summarize_scores(unmatched_gt_scores)
    # FP diagnostics
    fp_nearest = [p["nearest_gt_dist"] for p in fps_all if p.get("nearest_gt_dist") is not None]
    n_near_gt = sum(1 for d in fp_nearest if d <= 20.0)
    near_spike = 0
    far_fp = 0
    fps_by_frame: dict[int, list[dict[str, Any]]] = {}
    for i in range(n):
        p_i = peaks_from_team_heatmap(hm[i], threshold=primary_thr, cross_team_nms_px=cross_team_nms_px)
        m_i = match_peaks(p_i, gts[i]["agents"], tol=TOL)
        fps_by_frame[i] = m_i["fps"]
        for fp_ in m_i["fps"]:
            d_sp = min((math.hypot(fp_["x"] - s["x"], fp_["y"] - s["y"]) for s in gts[i]["spikes"]), default=1e9)
            if d_sp <= 12.0:
                near_spike += 1
            if fp_.get("nearest_gt_dist") is None or fp_["nearest_gt_dist"] > 20.0:
                far_fp += 1
    detail["fp_count"] = fp
    detail["fp_frames_with_fp"] = sum(1 for v in fps_by_frame.values() if v)
    detail["fp_within_20px_of_gt"] = n_near_gt
    detail["fp_within_12px_of_yolo_spike"] = near_spike
    detail["fp_far_from_gt"] = far_fp
    detail["fp_per_frame_max"] = max((len(v) for v in fps_by_frame.values()), default=0)
    # FP taxonomy: duplicate beside an already-matched GT (<=10px), near-miss (10..20px),
    # on the YOLO Spike marker itself, or elsewhere on the map.
    dup = near = spike_only = other = 0
    for i in range(n):
        for fp_ in fps_by_frame[i]:
            d_gt = fp_.get("nearest_gt_dist")
            d_sp = min((math.hypot(fp_["x"] - s["x"], fp_["y"] - s["y"]) for s in gts[i]["spikes"]), default=1e9)
            if d_gt is not None and d_gt <= TOL:
                dup += 1
            elif d_sp <= 12.0:
                spike_only += 1
            elif d_gt is not None and d_gt <= 20.0:
                near += 1
            else:
                other += 1
    detail["fp_taxonomy"] = {"duplicate_within_10px_of_matched_gt": dup, "on_yolo_spike_within_12px": spike_only, "near_gt_10_to_20px": near, "other": other}
    # per-GT local response: max team heatmap probability within 10px of every YOLO GT centre
    gt_local: list[float] = []
    for i in range(n):
        _, hh, ww = hm[i].shape
        rad = int(math.ceil(TOL * ww / 420.0))
        for g in gts[i]["agents"]:
            gx = g["x"] * ww / 420.0 - 0.5
            gy = g["y"] * hh / 420.0 - 0.5
            x0, x1 = max(0, int(round(gx)) - rad), min(ww - 1, int(round(gx)) + rad)
            y0, y1 = max(0, int(round(gy)) - rad), min(hh - 1, int(round(gy)) + rad)
            gt_local.append(float(hm[i][:, y0 : y1 + 1, x0 : x1 + 1].max()))
    detail["gt_local_max_within_10px"] = summarize_scores(gt_local)
    detail["gt_local_max_fraction_ge"] = {f"{t:.2f}": round(float(np.mean(np.asarray(gt_local) >= t)), 4) for t in (0.10, 0.15, 0.20, 0.25, 0.30, 0.40, 0.50)}
    detail["frames"] = per_frame
    res["primary"] = detail

    # subset metrics: YOLO confident GT (conf>=0.5), and team-labelled subset
    for name, cond in (("gt_conf_ge_0.5", lambda a: a["conf"] >= 0.5), ("gt_team_labelled", lambda a: a["yolo_team"] in ("red", "teal"))):
        tp_ = fp_ = fn_ = 0
        for i in range(n):
            subset = [a for a in gts[i]["agents"] if cond(a)]
            preds_i = peaks_from_team_heatmap(hm[i], threshold=primary_thr, cross_team_nms_px=cross_team_nms_px)
            m_i = match_peaks(preds_i, subset, tol=TOL)
            tp_ += len(m_i["matches"]); fp_ += len(m_i["fps"]); fn_ += len(m_i["fns"])
        res[f"primary_on_{name}"] = prf(tp_, fp_, fn_)

    # aux heads
    aux: dict[str, Any] = {}
    for key, yolo_key in (("spike_map", "spikes"),):
        mp = outs[key]
        aux[key] = {"frame_max": summarize_scores(mp.max(axis=(1, 2, 3)))}
        for thr in (0.3, 0.5):
            tp_ = fp_ = fn_ = 0
            for i in range(n):
                preds = peaks_from_single_map(mp[i], threshold=thr)
                m = match_peaks(preds, gts[i][yolo_key], tol=TOL)
                tp_ += len(m["matches"]); fp_ += len(m["fps"]); fn_ += len(m["fns"])
            aux[key][f"vs_yolo_{yolo_key}_thr{thr}"] = prf(tp_, fp_, fn_)
    for key in ("deathx_map", "smoke_map"):
        aux[key] = {"frame_max": summarize_scores(outs[key].max(axis=(1, 2, 3)))}
    res["aux"] = aux
    res["_peaks"] = all_preds
    return res


def evaluate_old(outs: dict[str, np.ndarray], gts: list[dict[str, Any]], thresholds: list[float]) -> dict[str, Any]:
    hm = outs["agent_heatmaps"]  # [N,10,H,W]
    ring = outs.get("ring_logits")
    n = hm.shape[0]
    frame_max = hm.max(axis=(1, 2, 3))
    res: dict[str, Any] = {
        "frame_max": summarize_scores(frame_max),
        "slot_max_mean": round(float(hm.max(axis=(2, 3)).mean()), 4),
        "frames_above": {f"{t:.2f}": int((frame_max > t).sum()) for t in (0.1, 0.15, 0.2, 0.25, 0.3, 0.5)},
        "sweep": {},
    }
    for thr in thresholds:
        for tol_name, tol in (("8px", TOL_FINE), ("10px", TOL)):
            tp = fp = fn = team_ok = team_n = 0
            n_peaks = 0
            for i in range(n):
                preds = peaks_from_agent_heatmaps(hm[i], threshold=thr, ring_logits=ring[i] if ring is not None else None, max_peaks_per_class=2)
                n_peaks += len(preds)
                m = match_peaks(preds, gts[i]["agents"], tol=tol)
                tp += len(m["matches"]); fp += len(m["fps"]); fn += len(m["fns"])
                for mm in m["matches"]:
                    if mm["gt"].get("team") is not None and mm["pred"].get("team") is not None:
                        team_n += 1
                        team_ok += int(mm["pred"]["team"] == mm["gt"]["team"])
            d = prf(tp, fp, fn)
            d["team_acc"] = round(team_ok / team_n, 4) if team_n else None
            d["team_n"] = team_n
            d["peaks"] = n_peaks
            res["sweep"][f"{thr:.2f}@{tol_name}"] = d
    aux = {}
    for key in ("spike_map", "deathx_map", "smoke_map"):
        if key in outs:
            aux[key] = {"frame_max": summarize_scores(outs[key].max(axis=(1, 2, 3)))}
    res["aux"] = aux
    return res


# ---------------------------------------------------------------------------
# Overlays
# ---------------------------------------------------------------------------


def _font(px: int = 13) -> ImageFont.FreeTypeFont:
    for cand in (r"C:\Windows\Fonts\arialbd.ttf", r"C:\Windows\Fonts\arial.ttf"):
        try:
            return ImageFont.truetype(cand, px)
        except OSError:
            continue
    return ImageFont.load_default()


def _base_canvas(rgb: np.ndarray, scale: int = 2) -> tuple[Image.Image, ImageDraw.ImageDraw, int]:
    im = Image.fromarray(rgb).resize((rgb.shape[1] * scale, rgb.shape[0] * scale), Image.LANCZOS)
    return im, ImageDraw.Draw(im), scale


def _draw_gt(dr: ImageDraw.ImageDraw, gts: dict[str, Any], scale: int, font: ImageFont.FreeTypeFont, mode: str = "agents") -> None:
    for a in gts["agents"]:
        x, y, w, h = a["x"] * scale, a["y"] * scale, a["w"] * scale, a["h"] * scale
        col = {"teal": (210, 255, 250), "red": (255, 215, 210), "white": (255, 250, 200)}.get(a["yolo_team"], (235, 235, 235))
        dr.rectangle([x - w / 2, y - h / 2, x + w / 2, y + h / 2], outline=col, width=1)
        if mode == "full":
            dr.text((x + w / 2 + 2, y - h / 2 - 2), f'{a["name"]} {a["yolo_team"][:1].upper()}', fill=col, font=font)
    for s in gts["spikes"]:
        x, y, w, h = s["x"] * scale, s["y"] * scale, s["w"] * scale, s["h"] * scale
        dr.rectangle([x - w / 2, y - h / 2, x + w / 2, y + h / 2], outline=(255, 225, 80), width=2)
        if mode == "full":
            dr.text((x + w / 2 + 2, y - h / 2 - 2), "Spike", fill=(255, 225, 80), font=font)


def _draw_preds(dr: ImageDraw.ImageDraw, preds: list[dict[str, Any]], gts: dict[str, Any], scale: int, font: ImageFont.FreeTypeFont, tol: float = TOL, style: str = "new") -> None:
    """Draw predicted peaks; matched (within tol) solid, unmatched as orange cross."""
    matched_idx: set[int] = set()
    for p in preds:
        # match to nearest GT agent within tol (independent per pred; for drawing only)
        best_j, best_d = -1, None
        for j, g in enumerate(gts["agents"]):
            d = math.hypot(p["x"] - g["x"], p["y"] - g["y"])
            if d <= tol and (best_d is None or d < best_d):
                best_j, best_d = j, d
        if best_j >= 0:
            matched_idx.add(best_j)
        x, y = p["x"] * scale, p["y"] * scale
        team = p.get("team")
        if style == "new":
            col = COLOR_GOLD if team is None else (COLOR_ATK if team == 0 else COLOR_DEF)
            r = 11 + 12 * float(p["score"])
            if best_j >= 0:
                dr.ellipse([x - r, y - r, x + r, y + r], outline=col, width=3)
                dr.text((x + r + 1, y - r - 12), f"{p['score']:.2f} {TEAM_NAME.get(team, '?')}", fill=col, font=font)
            else:
                r = 10 + 8 * float(p["score"])
                dr.line([x - r, y - r, x + r, y + r], fill=(255, 150, 40), width=3)
                dr.line([x - r, y + r, x + r, y - r], fill=(255, 150, 40), width=3)
                dr.text((x + r + 1, y - r - 12), f"FP {p['score']:.2f} {TEAM_NAME.get(team, '?')}", fill=(255, 165, 60), font=font)
        else:
            col = (255, 90, 255)
            r = 8 + 10 * float(p["score"])
            dr.rectangle([x - r, y - r, x + r, y + r], outline=col, width=2)
            dr.text((x + r + 1, y - r - 11), f"{p.get('cls', '?')}:{p['score']:.2f}", fill=col, font=font)


def _apply_colormap(hm: np.ndarray, size: int) -> np.ndarray:
    a = np.clip(hm.astype(np.float32), 0.0, 1.0)
    a = cv2.resize(a, (size, size), interpolation=cv2.INTER_CUBIC)
    u = (a * 255).astype(np.uint8)
    col = cv2.applyColorMap(u, cv2.COLORMAP_TURBO)
    return cv2.cvtColor(col, cv2.COLOR_BGR2RGB)


def make_overlays(clip: str, ds: dict[str, Any], gts: list[dict[str, Any]], new_outs: dict[str, np.ndarray], new_res: dict[str, Any], old_assets_outs: dict[str, np.ndarray] | None, out_dir: Path, frame_indices: list[int], primary_thr: float = PRIMARY_THR) -> list[str]:
    out_dir.mkdir(parents=True, exist_ok=True)
    font = _font(13)
    small = _font(11)
    saved: list[str] = []
    rgb420 = ds["rgb420"]
    n = rgb420.shape[0]
    hm = new_outs["team_heatmap"]
    diff = ds["rectify"][:, 3:6]  # at input size
    for fi in frame_indices:
        if fi >= n:
            continue
        rgb = rgb420[fi]
        gt = gts[fi]
        preds = new_res["_peaks"][fi]
        # ---- new model overlay ----
        im, dr, sc = _base_canvas(rgb, 2)
        _draw_gt(dr, gt, sc, font, mode="full")
        _draw_preds(dr, preds, gt, sc, font, style="new")
        dr.text((8, im.height - 22), f"{clip} f_{fi+1:03d} | new 2ch team model @thr {primary_thr:.2f} | GT boxes: white/yt | circles=TP, orange X=unmatched", fill=(255, 255, 255), font=small)
        p = out_dir / f"{clip}_f{fi+1:03d}_new.png"
        im.save(p); saved.append(str(p))
        # ---- GT-only + old + new 3-panel ----
        panels = []
        im0, dr0, sc0 = _base_canvas(rgb, 2)
        _draw_gt(dr0, gt, sc0, font, mode="full")
        dr0.text((8, im0.height - 22), f"YOLO pseudo-GT ({len(gt['agents'])} agents, {len(gt['spikes'])} Spike)", fill=(255, 255, 255), font=font)
        panels.append(im0)
        if old_assets_outs is not None:
            im1, dr1, sc1 = _base_canvas(rgb, 2)
            _draw_gt(dr1, gt, sc1, font, mode="boxes")
            old_peaks = peaks_from_agent_heatmaps(old_assets_outs["agent_heatmaps"][fi], threshold=0.10, ring_logits=old_assets_outs["ring_logits"][fi], max_peaks_per_class=2)[:10]
            _draw_preds(dr1, old_peaks, gt, sc1, small, style="old")
            dr1.text((8, im1.height - 22), f"old minimap_7ch_assets @thr 0.10 (top {len(old_peaks)} peaks; max={float(old_assets_outs['agent_heatmaps'][fi].max()):.3f})", fill=(255, 255, 255), font=font)
            panels.append(im1)
        im2, dr2, sc2 = _base_canvas(rgb, 2)
        _draw_gt(dr2, gt, sc2, font, mode="boxes")
        _draw_preds(dr2, preds, gt, sc2, font, style="new")
        dr2.text((8, im2.height - 22), f"NEW {Path(new_outs.get('_model_name', 'minimap_7ch_team2ch')).name} @thr {primary_thr:.2f} ({len(preds)} peaks)", fill=(255, 255, 255), font=font)
        panels.append(im2)
        wsum = sum(p.width for p in panels)
        comp = Image.new("RGB", (wsum, panels[0].height))
        x = 0
        for pp in panels:
            comp.paste(pp, (x, 0)); x += pp.width
        p = out_dir / f"{clip}_f{fi+1:03d}_compare_gt_old_new.png"
        comp.save(p); saved.append(str(p))

        # ---- heatmap / 7ch panel: frame | ATK ch | DEF ch | diff RGB ----
        S = 420
        hm0 = _apply_colormap(hm[fi, 0], S)
        hm1 = _apply_colormap(hm[fi, 1], S)
        diff_rgb = np.clip(diff[fi].transpose(1, 2, 0) * 255.0 * 3.0, 0, 255).astype(np.uint8)
        diff_rgb = cv2.resize(diff_rgb, (S, S), interpolation=cv2.INTER_NEAREST)
        frame_im, drf, scf = _base_canvas(rgb, 1)
        _draw_gt(drf, gt, 1, small, mode="boxes")
        _draw_preds(drf, preds, gt, 1, small, style="new")
        frame_np = np.asarray(frame_im)
        panels2 = [frame_np, hm0, hm1, diff_rgb]
        labels = ["frame + new peaks (GT boxes)", "team_heatmap ch0 ATK(red)", "team_heatmap ch1 DEF(teal)", "7ch diff |obs-fit(clean)| x3"]
        strip = np.concatenate(panels2, axis=1)
        strip_im = Image.fromarray(strip).resize((strip.shape[1] * 2, strip.shape[0] * 2), Image.LANCZOS)
        drs = ImageDraw.Draw(strip_im)
        for k, lab in enumerate(labels):
            drs.rectangle([k * S * 2, 0, k * S * 2 + len(lab) * 7 + 14, 20], fill=(0, 0, 0))
            drs.text((k * S * 2 + 6, 3), lab, fill=(255, 255, 255), font=font)
        p = out_dir / f"{clip}_f{fi+1:03d}_heat_panel.png"
        strip_im.save(p); saved.append(str(p))
    return saved


# ---------------------------------------------------------------------------
# Main
# ---------------------------------------------------------------------------


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description="Evaluate new 2ch model vs old v2 models on real clips.")
    ap.add_argument("--new-onnx", type=Path, default=Path("models/minimap_7ch_team2ch_v1.onnx"))
    ap.add_argument("--old-onnx", nargs="*", default=OLD_MODELS)
    ap.add_argument("--sizes", nargs="*", type=int, default=[128, 160, 210], help="new-model input sizes to evaluate")
    ap.add_argument("--primary-size", type=int, default=128)
    ap.add_argument(
        "--primary-thr",
        type=float,
        default=PRIMARY_THR,
        help="operating threshold for the detailed metrics/overlays (default 0.30 = v1 protocol; v2 is calibrated around 0.15)",
    )
    ap.add_argument(
        "--cross-team-nms-px",
        type=float,
        default=CROSS_TEAM_NMS_PX,
        help="drop a lower-score peak in the opposite team channel within this radius (0 disables)",
    )
    ap.add_argument("--assets-dir", type=str, default=None)
    ap.add_argument("--frames-dir", type=str, default=None)
    ap.add_argument("--out-dir", type=Path, default=Path("output/v2-synth"))
    ap.add_argument("--cache-dir", type=Path, default=Path("output/v2-synth/cache"))
    ap.add_argument("--overlay-frames", nargs="*", type=int, default=[0, 9, 19, 29])
    ap.add_argument("--skip-overlays", action="store_true")
    ap.add_argument("--clips", nargs="*", default=None, help="subset of CLIPS to evaluate (default: all)")
    args = ap.parse_args(argv)
    clip_names = list(args.clips) if args.clips else list(CLIPS)
    unknown = [c for c in clip_names if c not in CLIPS]
    if unknown:
        raise SystemExit(f"unknown clips: {unknown} (known: {sorted(CLIPS)})")

    out_dir: Path = args.out_dir
    out_dir.mkdir(parents=True, exist_ok=True)
    t_start = time.time()
    maps = rr.load_map_assets(args.assets_dir)

    new_sess = ort.InferenceSession(str(args.new_onnx), providers=["CPUExecutionProvider"])
    old_sessions = {str(p): ort.InferenceSession(str(p), providers=["CPUExecutionProvider"]) for p in args.old_onnx if Path(p).is_file()}

    results: dict[str, Any] = {
        "new_model": str(args.new_onnx),
        "old_models": [str(p) for p in old_sessions],
        "primary_threshold": args.primary_thr,
        "cross_team_nms_px": args.cross_team_nms_px,
        "tolerance_px": TOL,
        "clips": {},
    }
    gts_all = {clip: load_gt(clip) for clip in clip_names}

    for clip, map_name in [(c, CLIPS[c]) for c in clip_names]:
        gts = gts_all[clip]
        clip_res: dict[str, Any] = {"gt": gt_summary(gts), "map": map_name, "new_by_size": {}, "old_rectify": {}, "old_legacy": {}}
        per_size: dict[int, dict[str, Any]] = {}
        for size in args.sizes:
            ds = build_real_inputs(clip, maps[map_name], size, args.cache_dir, Path(args.frames_dir) if args.frames_dir else None)
            per_size[size] = ds
            if size == args.primary_size:
                clip_res["align"] = ds["align_info"]
            t0 = time.time()
            outs = run_onnx(new_sess, ds["rectify"])
            res = evaluate_new(outs, gts, primary_thr=args.primary_thr, cross_team_nms_px=args.cross_team_nms_px)
            res["infer_ms_per_frame"] = round((time.time() - t0) / ds["rectify"].shape[0] * 1000.0, 1)
            clip_res["new_by_size"][str(size)] = res
            if size == args.primary_size:
                clip_res["_primary_outs"] = outs
                clip_res["_peaks"] = res.pop("_peaks")
        # old models: rectify inputs (same as new primary) + legacy inputs, at primary size
        ds0 = per_size[args.primary_size]
        for path, sess in old_sessions.items():
            name = Path(path).stem
            out_r = run_onnx(sess, ds0["rectify"])
            clip_res["old_rectify"][name] = evaluate_old(out_r, gts, THRESHOLDS_OLD)
            out_l = run_onnx(sess, ds0["legacy"])
            clip_res["old_legacy"][name] = evaluate_old(out_l, gts, THRESHOLDS_OLD)
            if name == "minimap_7ch_assets":
                clip_res["_old_assets_outs"] = out_r
        results["clips"][clip] = clip_res

    # overlays
    overlay_paths: list[str] = []
    if not args.skip_overlays:
        for clip in clip_names:
            cr = results["clips"][clip]
            ds0 = build_real_inputs(clip, maps[CLIPS[clip]], args.primary_size, args.cache_dir, Path(args.frames_dir) if args.frames_dir else None)
            new_res = dict(cr["new_by_size"][str(args.primary_size)])
            new_res["_peaks"] = cr.pop("_peaks")
            new_res["_model_name"] = Path(str(args.new_onnx)).name
            old_outs = cr.pop("_old_assets_outs", None)
            overlay_paths += make_overlays(clip, ds0, gts_all[clip], cr.pop("_primary_outs"), new_res, old_outs, out_dir / "overlays", list(args.overlay_frames), primary_thr=args.primary_thr)
    results["overlays"] = overlay_paths
    # drop private numpy arrays before JSON serialisation (kept when --skip-overlays)
    for clip in clip_names:
        for k in ("_primary_outs", "_old_assets_outs", "_peaks"):
            results["clips"][clip].pop(k, None)

    (out_dir / "metrics_real.json").write_text(json.dumps(results, indent=1), encoding="utf-8")
    print(f"[eval] wrote {out_dir / 'metrics_real.json'} and {len(overlay_paths)} overlay images in {time.time()-t_start:.1f}s")
    # console summary
    for clip in clip_names:
        cr = results["clips"][clip]
        print(f"=== {clip} ({cr['map']}) GT: {cr['gt']['agent_dets']} agents, {cr['gt']['spike_dets']} spikes, teams {cr['gt']['yolo_team_labels']}")
        print(f"  align: {cr.get('align')}")
        for size in args.sizes:
            r = cr["new_by_size"][str(size)]
            p = r["primary"]
            print(f"  NEW size={size}: frame_max mean={r['frame_max']['mean']} | @thr {args.primary_thr}: P={p['precision']} R={p['recall']} F1={p['f1']} team_acc={p['team_accuracy']} (n={p['team_pairs']}) | thr0.15: {r['sweep']['0.15@10px']} | thr0.25: {r['sweep']['0.25@10px']} | thr0.40: {r['sweep']['0.40@10px']}")
        for name, r in cr["old_rectify"].items():
            best = max(r["sweep"].items(), key=lambda kv: (kv[1]["f1"], kv[1]["recall"]))
            print(f"  OLD(rectify) {name}: frame_max={r['frame_max']} | best {best[0]}: {best[1]} | thr0.10@10px: {r['sweep']['0.10@10px']}")
        for name, r in cr["old_legacy"].items():
            best = max(r["sweep"].items(), key=lambda kv: (kv[1]["f1"], kv[1]["recall"]))
            print(f"  OLD(legacy) {name}: frame_max={r['frame_max']} | best {best[0]}: {best[1]}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
