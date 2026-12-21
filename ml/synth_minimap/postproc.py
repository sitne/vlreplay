"""NMS-free peak extraction + greedy matching helpers shared by train/eval (pure numpy)."""

from __future__ import annotations

import math
from typing import Any, Iterable, Sequence

import numpy as np


def nms_peaks(prob_map: np.ndarray, threshold: float = 0.3, kernel: int = 3, max_peaks: int = 16) -> list[tuple[float, int, int]]:
    """3x3 max-pool NMS peaks: returns [(score, x, y)] sorted by score descending."""
    hm = np.asarray(prob_map, dtype=np.float32)
    if hm.ndim != 2:
        raise ValueError(f"prob_map must be 2D, got {hm.shape}")
    h, w = hm.shape
    if kernel > 1:
        r = kernel // 2
        padded = np.pad(hm, ((r, r), (r, r)), mode="constant", constant_values=-1.0)
        neigh = np.full_like(hm, -1.0)
        for dy in range(kernel):
            for dx in range(kernel):
                np.maximum(neigh, padded[dy : dy + h, dx : dx + w], out=neigh)
        mask = (hm >= neigh) & (hm > threshold)
    else:
        mask = hm > threshold
    ys, xs = np.nonzero(mask)
    if len(xs) == 0:
        return []
    order = np.argsort(-hm[ys, xs], kind="stable")[: max(1, int(max_peaks))]
    return [(float(hm[ys[i], xs[i]]), int(xs[i]), int(ys[i])) for i in order]


def peaks_from_team_heatmap(
    heatmap: np.ndarray,
    threshold: float = 0.3,
    frame_size: int = 420,
    max_peaks_per_team: int = 12,
    cross_team_nms_px: float = 8.0,
) -> list[dict[str, Any]]:
    """Decode ``team_heatmap`` [2,H,W] -> peaks in frame coordinates.

    Channel 0 = ATK (red ring), channel 1 = DEF (teal ring).  Coordinates follow
    the training-target convention: output pixel ``x`` covers frame
    ``[x * frame_size / W, (x + 1) * frame_size / W]``; value is the cell centre.

    ``cross_team_nms_px`` suppresses cross-team duplicate peaks: a lower-scoring
    peak in the opposite team channel within this radius of an already accepted
    peak is dropped.  Both channels of one agent can fire (e.g. a red ring with
    a teal/gold highlight), and those duplicates are almost always false
    positives; the radius is deliberately smaller than the typical spacing
    between two distinct agents (~10-15 px).  Set ``0`` to disable and
    reproduce the original per-channel decode.
    """
    hm = np.asarray(heatmap, dtype=np.float32)
    if hm.ndim != 3 or hm.shape[0] != 2:
        raise ValueError(f"team_heatmap must be [2,H,W], got {hm.shape}")
    _, h, w = hm.shape
    out: list[dict[str, Any]] = []
    for team in range(2):
        for score, x, y in nms_peaks(hm[team], threshold, kernel=3, max_peaks=max_peaks_per_team):
            out.append(
                {
                    "x": (x + 0.5) * frame_size / w,
                    "y": (y + 0.5) * frame_size / h,
                    "score": score,
                    "team": team,
                    "chan": team,
                    "ix": x,
                    "iy": y,
                }
            )
    out.sort(key=lambda p: -p["score"])
    if cross_team_nms_px <= 0.0 or len(out) < 2:
        return out
    kept: list[dict[str, Any]] = []
    for p in out:
        duplicate = False
        for q in kept:
            if q["team"] != p["team"] and math.hypot(p["x"] - q["x"], p["y"] - q["y"]) < cross_team_nms_px:
                duplicate = True
                break
        if not duplicate:
            kept.append(p)
    return kept


def peaks_from_single_map(prob_map: np.ndarray, threshold: float = 0.3, frame_size: int = 420, max_peaks: int = 12) -> list[dict[str, Any]]:
    hm = np.asarray(prob_map, dtype=np.float32)
    if hm.ndim == 3:
        hm = hm[0]
    _, h, w = (1, *hm.shape) if hm.ndim == 2 else hm.shape
    return [
        {"x": (x + 0.5) * frame_size / w, "y": (y + 0.5) * frame_size / h, "score": s}
        for s, x, y in nms_peaks(hm, threshold, kernel=3, max_peaks=max_peaks)
    ]


def peaks_from_agent_heatmaps(
    heatmaps: np.ndarray,
    threshold: float = 0.3,
    frame_size: int = 420,
    max_peaks_per_class: int = 2,
    ring_logits: np.ndarray | None = None,
) -> list[dict[str, Any]]:
    """Decode the old 10-slot ``agent_heatmaps`` [10,H,W]; team comes from ring_logits argmax."""
    hm = np.asarray(heatmaps, dtype=np.float32)
    if hm.ndim != 3:
        raise ValueError(f"agent heatmaps must be [C,H,W], got {hm.shape}")
    c, h, w = hm.shape
    ring = None
    if ring_logits is not None:
        rl = np.asarray(ring_logits, dtype=np.float32)
        if rl.ndim == 3 and rl.shape[0] == 3:
            ring = np.argmax(rl, axis=0)
    out: list[dict[str, Any]] = []
    for cls in range(c):
        for score, x, y in nms_peaks(hm[cls], threshold, kernel=3, max_peaks=max_peaks_per_class):
            team: int | None = None
            if ring is not None:
                r = int(ring[y, x])  # 0 ATK / 1 DEF / 2 white
                team = r if r in (0, 1) else None
            out.append(
                {
                    "x": (x + 0.5) * frame_size / w,
                    "y": (y + 0.5) * frame_size / h,
                    "score": score,
                    "team": team,
                    "cls": cls,
                    "ring_cls": int(ring[y, x]) if ring is not None else -1,
                    "chan": cls,
                }
            )
    out.sort(key=lambda p: -p["score"])
    return out


def match_peaks(
    preds: Sequence[dict[str, Any]],
    gts: Sequence[dict[str, Any]],
    tol: float = 10.0,
) -> dict[str, Any]:
    """Greedy one-to-one matching (preds by descending score) within ``tol`` pixels.

    ``gts`` entries need ``x``, ``y``; optional ``team`` (0/1 or None).
    Returns matches (pred, gt, dist), unmatched preds, unmatched gts.
    """
    used_gt: set[int] = set()
    matches: list[dict[str, Any]] = []
    fps: list[dict[str, Any]] = []
    for p in preds:
        best_j, best_d = -1, None
        for j, g in enumerate(gts):
            if j in used_gt:
                continue
            d = math.hypot(p["x"] - g["x"], p["y"] - g["y"])
            if d <= tol and (best_d is None or d < best_d):
                best_j, best_d = j, d
        if best_j >= 0:
            used_gt.add(best_j)
            g = gts[best_j]
            matches.append(
                {
                    "pred": p,
                    "gt": g,
                    "dist": float(best_d),
                    "team_ok": (None if g.get("team") is None or p.get("team") is None else int(p["team"]) == int(g["team"])),
                }
            )
        else:
            # nearest GT distance for diagnostics (even if outside tol)
            nd = min((math.hypot(p["x"] - g["x"], p["y"] - g["y"]) for g in gts), default=None)
            fp = dict(p)
            fp["nearest_gt_dist"] = nd
            fps.append(fp)
    fns = [g for j, g in enumerate(gts) if j not in used_gt]
    return {"matches": matches, "fps": fps, "fns": fns}


def prf(tp: int, fp: int, fn: int) -> dict[str, float]:
    prec = tp / (tp + fp) if (tp + fp) > 0 else 0.0
    rec = tp / (tp + fn) if (tp + fn) > 0 else 0.0
    f1 = 2 * prec * rec / (prec + rec) if (prec + rec) > 0 else 0.0
    return {"precision": round(prec, 4), "recall": round(rec, 4), "f1": round(f1, 4), "tp": int(tp), "fp": int(fp), "fn": int(fn)}


def summarize_scores(scores: Iterable[float]) -> dict[str, Any]:
    a = np.asarray(list(scores), dtype=np.float64)
    if a.size == 0:
        return {"n": 0, "mean": None, "median": None, "p90": None, "max": None}
    return {
        "n": int(a.size),
        "mean": round(float(a.mean()), 4),
        "median": round(float(np.median(a)), 4),
        "p10": round(float(np.percentile(a, 10)), 4),
        "p90": round(float(np.percentile(a, 90)), 4),
        "max": round(float(a.max()), 4),
    }
