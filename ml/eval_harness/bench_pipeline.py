#!/usr/bin/env python3
"""EVAL-001 regression gate checker and CI smoke pair generator."""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path
from typing import Any


def emit_sample_pair(out_dir: Path) -> None:
    out_dir.mkdir(parents=True, exist_ok=True)
    gt_rows = [
        {
            "frame_idx": i,
            "timestamp_ms": float(i * 100),
            "is_live": i < 5,
            "players": [
                {"id": "p0", "x_cm": 100.0 + i * 20.0, "y_cm": 200.0, "view_angle_deg": 10.0, "ring_type": "spectated_white"},
                {"id": "p1", "x_cm": 500.0, "y_cm": 300.0 + i * 15.0, "view_angle_deg": 180.0, "ring_type": "normal"},
            ] if i < 5 else [],
            "spike": {"x_cm": 300.0, "y_cm": 250.0} if i < 5 else None,
            "events": [{"type": "kill", "timestamp_ms": 200.0}] if i == 2 else [],
        }
        for i in range(7)
    ]
    pred_rows = [
        {
            "frame_idx": i,
            "timestamp_ms": float(i * 100),
            "is_live": i < 5,
            "players": [
                {"id": "p0", "x_cm": 108.0 + i * 20.0, "y_cm": 205.0, "view_angle_deg": 12.0, "ring_type": "spectated_white"},
                {"id": "p1", "x_cm": 506.0, "y_cm": 296.0 + i * 15.0, "view_angle_deg": 183.0, "ring_type": "normal"},
            ] if i < 5 else [],
            "spike": {"x_cm": 305.0, "y_cm": 254.0} if i < 5 else None,
            "events": [{"type": "kill", "timestamp_ms": 220.0}] if i == 2 else [],
        }
        for i in range(7)
    ]
    (out_dir / "gt.jsonl").write_text("\n".join(json.dumps(r) for r in gt_rows) + "\n", encoding="utf-8")
    (out_dir / "pred.jsonl").write_text("\n".join(json.dumps(r) for r in pred_rows) + "\n", encoding="utf-8")
    print(f"Emitted sample GT/pred JSONL pair to {out_dir}")


def check_gates(report: dict[str, Any], args: argparse.Namespace) -> list[tuple[str, float | None, str, bool]]:
    tr = report.get("tracking", {})
    pos = report.get("position_error_cm", {})
    ang = report.get("view_angle_error_deg", {})
    nl = report.get("non_live_frame_gating", {})

    def ge(val: float | None, thr: float) -> bool:
        return val is not None and val >= thr

    def le(val: float | None, thr: float) -> bool:
        return val is not None and val <= thr

    gates = [
        ("MOTA", tr.get("mota"), f">= {args.min_mota:.3f}", ge(tr.get("mota"), args.min_mota)),
        ("IDF1", tr.get("idf1"), f">= {args.min_idf1:.3f}", ge(tr.get("idf1"), args.min_idf1)),
        ("pos_p95_cm", pos.get("p95"), f"<= {args.max_pos_p95_cm:.1f}", le(pos.get("p95"), args.max_pos_p95_cm)),
        ("angle_p95_normal", ang.get("normal", {}).get("p95"), f"<= {args.max_angle_p95_normal:.1f}", le(ang.get("normal", {}).get("p95"), args.max_angle_p95_normal)),
        ("angle_p95_spectated", ang.get("spectated_white", {}).get("p95"), f"<= {args.max_angle_p95_spectated:.1f}", le(ang.get("spectated_white", {}).get("p95"), args.max_angle_p95_spectated)),
        ("non_live_fpr", nl.get("false_pass_rate"), f"<= {args.max_non_live_fpr:.3f}", le(nl.get("false_pass_rate"), args.max_non_live_fpr)),
    ]
    return gates


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="EVAL-001 regression gate checker.")
    parser.add_argument("--report", type=Path, default=None)
    parser.add_argument("--emit-sample-pair", type=Path, default=None)
    parser.add_argument("--min-mota", type=float, default=0.90)
    parser.add_argument("--min-idf1", type=float, default=0.90)
    parser.add_argument("--max-pos-p95-cm", type=float, default=80.0)
    parser.add_argument("--max-angle-p95-normal", type=float, default=15.0)
    parser.add_argument("--max-angle-p95-spectated", type=float, default=10.0)
    parser.add_argument("--max-non-live-fpr", type=float, default=0.02)
    args = parser.parse_args(argv)

    if args.emit_sample_pair is not None:
        emit_sample_pair(args.emit_sample_pair)
        return 0

    if args.report is None:
        print("error: --report <report.json> or --emit-sample-pair <dir> is required", file=sys.stderr)
        return 2

    report = json.loads(args.report.read_text(encoding="utf-8"))
    gates = check_gates(report, args)
    print(f"{'Gate':<22} {'Measured':<12} {'Threshold':<14} Status")
    failed = False
    for name, val, thr, ok in gates:
        val_s = "N/A" if val is None else f"{val:.4f}"
        status = "PASS" if ok else "FAIL"
        if not ok:
            failed = True
        print(f"{name:<22} {val_s:<12} {thr:<14} {status}")
    return 1 if failed else 0


if __name__ == "__main__":
    raise SystemExit(main())
