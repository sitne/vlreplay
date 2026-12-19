"""CLI entrypoint for the EVAL-001 quantitative evaluation harness."""

from __future__ import annotations

import argparse
import json
from pathlib import Path
from typing import Any, Sequence

from metrics import evaluate_sequences, load_jsonl


def _fmt_float(value: float | None, precision: int = 4) -> str:
    return "N/A" if value is None else f"{value:.{precision}f}"


def format_summary(report: dict[str, Any]) -> str:
    tr = report["tracking"]
    pos = report["position_error_cm"]
    ang = report["view_angle_error_deg"]
    spk = report["spike_position_error_cm"]
    evt = report["event_timing_error_ms"]
    nl = report["non_live_frame_gating"]
    lines = [
        f"=== EVAL-001 Summary (LSA backend: {report['params']['lsa_backend']}) ===",
        f"Frames: live={report['frames']['live_frames']} | non_live={report['frames']['non_live_gt_frames']}",
        f"Tracking: MOTA={_fmt_float(tr['mota'])} | IDF1={_fmt_float(tr['idf1'])} (FN={tr['fn']}, FP={tr['fp']}, IDSW={tr['idsw']}, IDTP={tr['idtp']})",
        f"Position error (cm): median={_fmt_float(pos['median'], 2)} | p95={_fmt_float(pos['p95'], 2)} (n={pos['count']})",
    ]
    for ring in ("normal", "spectated_white"):
        r_stats = ang.get(ring, {"count": 0, "median": None, "p95": None})
        lines.append(f"View angle error [{ring}] (deg): median={_fmt_float(r_stats['median'], 2)} | p95={_fmt_float(r_stats['p95'], 2)} (n={r_stats['count']})")
    lines.append(f"Spike position error (cm): median={_fmt_float(spk['median'], 2)} | p95={_fmt_float(spk['p95'], 2)} (matched={spk['matched_count']}/{spk['gt_count']})")
    lines.append(f"Event timing error (ms): median={_fmt_float(evt['median'], 2)} | p95={_fmt_float(evt['p95'], 2)} (n={evt['count']})")
    lines.append(f"Non-live false-pass rate: {_fmt_float(nl['false_pass_rate'])} ({nl['false_pass_count']}/{nl['non_live_gt_frames']})")
    return "\n".join(lines)


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="Evaluate tracking and perception JSONL predictions against GT (EVAL-001).")
    parser.add_argument("--gt", required=True, type=Path)
    parser.add_argument("--pred", required=True, type=Path)
    parser.add_argument("--out", required=True, type=Path)
    parser.add_argument("--dist-threshold-cm", type=float, default=100.0)
    parser.add_argument("--event-max-delta-ms", type=float, default=2000.0)
    return parser


def main(argv: Sequence[str] | None = None) -> int:
    args = build_parser().parse_args(argv)
    report = evaluate_sequences(
        load_jsonl(args.gt),
        load_jsonl(args.pred),
        dist_threshold_cm=args.dist_threshold_cm,
        event_max_delta_ms=args.event_max_delta_ms,
    )
    args.out.parent.mkdir(parents=True, exist_ok=True)
    args.out.write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
    print(format_summary(report))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
