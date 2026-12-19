"""Quantitative tracking and perception metrics (EVAL-001)."""

from __future__ import annotations

import json
import math
from collections import defaultdict
from pathlib import Path
from typing import Any, Iterable

import numpy as np

try:
    from scipy.optimize import linear_sum_assignment as _scipy_lsa
except ImportError:
    _scipy_lsa = None

EVENT_TYPES: tuple[str, ...] = ("kill", "plant", "defuse")
RING_TYPES: tuple[str, ...] = ("normal", "spectated_white")


def hungarian_linear_sum_assignment(cost_matrix: np.ndarray) -> tuple[np.ndarray, np.ndarray]:
    cost = np.asarray(cost_matrix, dtype=np.float64)
    if cost.ndim != 2:
        raise ValueError(f"cost_matrix must be 2D, got shape {cost.shape}")
    n_rows, n_cols = cost.shape
    if n_rows == 0 or n_cols == 0:
        return np.empty(0, dtype=np.int64), np.empty(0, dtype=np.int64)
    transposed = n_rows > n_cols
    if transposed:
        cost = cost.T
        n_rows, n_cols = cost.shape
    if not np.all(np.isfinite(cost)):
        finite_mask = np.isfinite(cost)
        if not np.any(finite_mask):
            return np.empty(0, dtype=np.int64), np.empty(0, dtype=np.int64)
        big = float(np.max(np.abs(cost[finite_mask]))) * (n_rows + 1) + 1e9
        cost = np.where(finite_mask, cost, big)

    u = np.zeros(n_rows + 1, dtype=np.float64)
    v = np.zeros(n_cols + 1, dtype=np.float64)
    p = np.zeros(n_cols + 1, dtype=np.int64)
    way = np.zeros(n_cols + 1, dtype=np.int64)
    for i in range(1, n_rows + 1):
        p[0] = i
        j0 = 0
        minv = np.full(n_cols + 1, math.inf, dtype=np.float64)
        used = np.zeros(n_cols + 1, dtype=bool)
        while True:
            used[j0] = True
            i0 = int(p[j0])
            delta = math.inf
            j1 = 0
            row_i = cost[i0 - 1]
            for j in range(1, n_cols + 1):
                if not used[j]:
                    cur = row_i[j - 1] - u[i0] - v[j]
                    if cur < minv[j]:
                        minv[j] = cur
                        way[j] = j0
                    if minv[j] < delta:
                        delta = minv[j]
                        j1 = j
            for j in range(n_cols + 1):
                if used[j]:
                    u[p[j]] += delta
                    v[j] -= delta
                else:
                    minv[j] -= delta
            j0 = j1
            if p[j0] == 0:
                break
        while True:
            j1 = int(way[j0])
            p[j0] = p[j1]
            j0 = j1
            if j0 == 0:
                break
    row_ind: list[int] = []
    col_ind: list[int] = []
    for j in range(1, n_cols + 1):
        if p[j] != 0:
            r, c = int(p[j]) - 1, j - 1
            if transposed:
                row_ind.append(c)
                col_ind.append(r)
            else:
                row_ind.append(r)
                col_ind.append(c)
    order = np.argsort(row_ind)
    return np.asarray(row_ind, dtype=np.int64)[order], np.asarray(col_ind, dtype=np.int64)[order]


def linear_sum_assignment(cost_matrix: np.ndarray) -> tuple[np.ndarray, np.ndarray]:
    if _scipy_lsa is not None:
        r, c = _scipy_lsa(cost_matrix)
        return np.asarray(r, dtype=np.int64), np.asarray(c, dtype=np.int64)
    return hungarian_linear_sum_assignment(cost_matrix)


def angular_error_deg(pred_deg: float, gt_deg: float) -> float:
    return abs((float(pred_deg) - float(gt_deg) + 180.0) % 360.0 - 180.0)


def _summary_stats(values: Iterable[float]) -> dict[str, Any]:
    arr = np.asarray(list(values), dtype=np.float64)
    if arr.size == 0:
        return {"count": 0, "median": None, "p95": None}
    return {"count": int(arr.size), "median": float(np.median(arr)), "p95": float(np.percentile(arr, 95))}


def load_jsonl(path: str | Path) -> list[dict[str, Any]]:
    records: list[dict[str, Any]] = []
    with Path(path).open("r", encoding="utf-8") as fh:
        for line_no, line in enumerate(fh, start=1):
            stripped = line.strip()
            if not stripped:
                continue
            try:
                records.append(json.loads(stripped))
            except json.JSONDecodeError as exc:
                raise ValueError(f"Invalid JSON at {path}:{line_no}: {exc}") from exc
    return records


def _extract_events(frames: list[dict[str, Any]]) -> dict[str, list[float]]:
    events: dict[str, list[float]] = {et: [] for et in EVENT_TYPES}
    for frame in frames:
        for ev in frame.get("events") or []:
            et = str(ev.get("type", "")).lower()
            if et not in events:
                continue
            ts = ev.get("timestamp_ms", frame.get("timestamp_ms"))
            if ts is not None:
                events[et].append(float(ts))
    return events


def compute_event_timing_metrics(
    gt_frames: list[dict[str, Any]],
    pred_frames: list[dict[str, Any]],
    max_delta_ms: float = 2000.0,
) -> dict[str, Any]:
    gt_events = _extract_events(gt_frames)
    pred_events = _extract_events(pred_frames)
    all_errors: list[float] = []
    by_type: dict[str, dict[str, Any]] = {}
    for et in EVENT_TYPES:
        gts = np.asarray(gt_events[et], dtype=np.float64)
        preds = np.asarray(pred_events[et], dtype=np.float64)
        errs: list[float] = []
        if gts.size > 0 and preds.size > 0:
            cost = np.abs(gts[:, None] - preds[None, :])
            r_ind, c_ind = linear_sum_assignment(cost)
            for r, c in zip(r_ind, c_ind):
                d = float(cost[r, c])
                if d <= max_delta_ms:
                    errs.append(d)
                    all_errors.append(d)
        stats = _summary_stats(errs)
        stats["gt_count"] = int(gts.size)
        stats["pred_count"] = int(preds.size)
        stats["matched_count"] = len(errs)
        by_type[et] = stats
    overall = _summary_stats(all_errors)
    overall["by_type"] = by_type
    return overall


def evaluate_sequences(
    gt_frames: list[dict[str, Any]],
    pred_frames: list[dict[str, Any]],
    *,
    dist_threshold_cm: float = 100.0,
    event_max_delta_ms: float = 2000.0,
) -> dict[str, Any]:
    gt_by_idx = {int(f["frame_idx"]): f for f in gt_frames}
    pred_by_idx = {int(f["frame_idx"]): f for f in pred_frames}
    all_indices = sorted(gt_by_idx.keys())
    total_gt = total_pred = total_fp = total_fn = total_idsw = 0
    last_matched_pred_for_gt: dict[str, str] = {}
    id_cooccur: dict[tuple[str, str], int] = defaultdict(int)
    gt_ids_set: set[str] = set()
    pred_ids_set: set[str] = set()
    pos_errors_cm: list[float] = []
    angle_errors_deg: dict[str, list[float]] = {rt: [] for rt in RING_TYPES}
    spike_errors_cm: list[float] = []
    spike_gt_count = spike_pred_count = spike_matched_count = 0
    non_live_gt_count = non_live_false_pass_count = live_frame_count = 0

    for idx in all_indices:
        gt_frame = gt_by_idx[idx]
        pred_frame = pred_by_idx.get(idx, {})
        if not bool(gt_frame.get("is_live", True)):
            non_live_gt_count += 1
            if bool(pred_frame.get("is_live", False)):
                non_live_false_pass_count += 1
            continue
        live_frame_count += 1
        gt_players = list(gt_frame.get("players") or [])
        pred_players = list(pred_frame.get("players") or [])
        n_gt, n_pred = len(gt_players), len(pred_players)
        total_gt += n_gt
        total_pred += n_pred
        for g in gt_players:
            gt_ids_set.add(str(g["id"]))
        for p in pred_players:
            pred_ids_set.add(str(p["id"]))
        if n_gt > 0 and n_pred > 0:
            gt_xy = np.array([[float(g["x_cm"]), float(g["y_cm"])] for g in gt_players], dtype=np.float64)
            pred_xy = np.array([[float(p["x_cm"]), float(p["y_cm"])] for p in pred_players], dtype=np.float64)
            dist_mat = np.linalg.norm(gt_xy[:, None, :] - pred_xy[None, :, :], axis=2)
            for i, g in enumerate(gt_players):
                for j, p in enumerate(pred_players):
                    if dist_mat[i, j] <= dist_threshold_cm:
                        id_cooccur[(str(g["id"]), str(p["id"]))] += 1
            matched_gt: set[int] = set()
            matched_pred: set[int] = set()
            pred_id_to_j = {str(p["id"]): j for j, p in enumerate(pred_players)}
            frame_matches: list[tuple[int, int]] = []
            for i, g in enumerate(gt_players):
                prev_pid = last_matched_pred_for_gt.get(str(g["id"]))
                if prev_pid is not None and prev_pid in pred_id_to_j:
                    j = pred_id_to_j[prev_pid]
                    if j not in matched_pred and dist_mat[i, j] <= dist_threshold_cm:
                        matched_gt.add(i)
                        matched_pred.add(j)
                        frame_matches.append((i, j))
            rem_gt = [i for i in range(n_gt) if i not in matched_gt]
            rem_pred = [j for j in range(n_pred) if j not in matched_pred]
            if rem_gt and rem_pred:
                sub_cost = dist_mat[np.ix_(rem_gt, rem_pred)]
                r_ind, c_ind = linear_sum_assignment(sub_cost)
                for r, c in zip(r_ind, c_ind):
                    if sub_cost[r, c] <= dist_threshold_cm:
                        gi, pj = rem_gt[int(r)], rem_pred[int(c)]
                        matched_gt.add(gi)
                        matched_pred.add(pj)
                        frame_matches.append((gi, pj))
            for gi, pj in frame_matches:
                g, p = gt_players[gi], pred_players[pj]
                gid, pid = str(g["id"]), str(p["id"])
                prev_pid = last_matched_pred_for_gt.get(gid)
                if prev_pid is not None and prev_pid != pid:
                    total_idsw += 1
                last_matched_pred_for_gt[gid] = pid
                pos_errors_cm.append(float(dist_mat[gi, pj]))
                if g.get("view_angle_deg") is not None and p.get("view_angle_deg") is not None:
                    ring = str(g.get("ring_type", "normal"))
                    angle_errors_deg.setdefault(ring, []).append(
                        angular_error_deg(float(p["view_angle_deg"]), float(g["view_angle_deg"]))
                    )
            total_fn += n_gt - len(matched_gt)
            total_fp += n_pred - len(matched_pred)
        else:
            total_fn += n_gt
            total_fp += n_pred
        gt_spike, pred_spike = gt_frame.get("spike"), pred_frame.get("spike")
        if gt_spike is not None:
            spike_gt_count += 1
        if pred_spike is not None:
            spike_pred_count += 1
        if gt_spike is not None and pred_spike is not None:
            spike_errors_cm.append(math.hypot(float(pred_spike["x_cm"]) - float(gt_spike["x_cm"]), float(pred_spike["y_cm"]) - float(gt_spike["y_cm"])))
            spike_matched_count += 1

    mota = float(1.0 - (total_fn + total_fp + total_idsw) / total_gt) if total_gt > 0 else None
    gt_ids, pred_ids = sorted(gt_ids_set), sorted(pred_ids_set)
    idtp = 0
    if gt_ids and pred_ids:
        score_mat = np.zeros((len(gt_ids), len(pred_ids)), dtype=np.float64)
        for i, gid in enumerate(gt_ids):
            for j, pid in enumerate(pred_ids):
                score_mat[i, j] = id_cooccur.get((gid, pid), 0)
        r_ind, c_ind = linear_sum_assignment(-score_mat)
        idtp = int(round(float(np.sum(score_mat[r_ind, c_ind]))))
    idf1 = float((2.0 * idtp) / (total_gt + total_pred)) if (total_gt + total_pred) > 0 else None
    non_live_false_pass_rate = float(non_live_false_pass_count / non_live_gt_count) if non_live_gt_count > 0 else None
    spike_stats = _summary_stats(spike_errors_cm)
    spike_stats.update({"gt_count": spike_gt_count, "pred_count": spike_pred_count, "matched_count": spike_matched_count})
    return {
        "schema_version": "EVAL-001",
        "params": {"dist_threshold_cm": float(dist_threshold_cm), "event_max_delta_ms": float(event_max_delta_ms), "lsa_backend": "scipy" if _scipy_lsa is not None else "numpy"},
        "frames": {"total_gt_frames": len(all_indices), "live_frames": live_frame_count, "non_live_gt_frames": non_live_gt_count},
        "tracking": {"mota": mota, "idf1": idf1, "total_gt": total_gt, "total_pred": total_pred, "fn": total_fn, "fp": total_fp, "idsw": total_idsw, "idtp": idtp, "idfp": total_pred - idtp, "idfn": total_gt - idtp},
        "position_error_cm": _summary_stats(pos_errors_cm),
        "view_angle_error_deg": {ring: _summary_stats(errs) for ring, errs in angle_errors_deg.items()},
        "spike_position_error_cm": spike_stats,
        "event_timing_error_ms": compute_event_timing_metrics(gt_frames, pred_frames, max_delta_ms=event_max_delta_ms),
        "non_live_frame_gating": {"false_pass_rate": non_live_false_pass_rate, "false_pass_count": non_live_false_pass_count, "non_live_gt_frames": non_live_gt_count},
    }
