from __future__ import annotations

import json
from pathlib import Path

import numpy as np
import pytest

from eval import main as eval_main
from metrics import angular_error_deg, evaluate_sequences, hungarian_linear_sum_assignment


def _write_jsonl(path: Path, rows: list[dict]) -> None:
    path.write_text("\n".join(json.dumps(r) for r in rows) + "\n", encoding="utf-8")


def test_hungarian_and_angular_error() -> None:
    cost_sq = np.array([[4.0, 1.0, 3.0], [2.0, 0.0, 5.0], [3.0, 2.0, 2.0]])
    r, c = hungarian_linear_sum_assignment(cost_sq)
    assert cost_sq[r, c].sum() == pytest.approx(5.0)
    cost_tall = np.array([[10.0, 1.0], [2.0, 9.0], [5.0, 6.0]])
    r_t, c_t = hungarian_linear_sum_assignment(cost_tall)
    assert cost_tall[r_t, c_t].sum() == pytest.approx(3.0)
    assert angular_error_deg(355.0, 5.0) == pytest.approx(10.0)


def test_id_switch_ring_split_and_non_live_false_pass(tmp_path: Path) -> None:
    gt = [
        {"frame_idx": 0, "timestamp_ms": 0.0, "is_live": True, "players": [{"id": "g1", "x_cm": 0.0, "y_cm": 0.0, "view_angle_deg": 0.0, "ring_type": "normal"}, {"id": "g2", "x_cm": 500.0, "y_cm": 0.0, "view_angle_deg": 355.0, "ring_type": "spectated_white"}], "spike": {"x_cm": 100.0, "y_cm": 100.0}, "events": [{"type": "kill", "timestamp_ms": 1000.0}]},
        {"frame_idx": 1, "timestamp_ms": 100.0, "is_live": True, "players": [{"id": "g1", "x_cm": 0.0, "y_cm": 0.0, "view_angle_deg": 0.0, "ring_type": "normal"}, {"id": "g2", "x_cm": 500.0, "y_cm": 0.0, "view_angle_deg": 355.0, "ring_type": "spectated_white"}], "spike": {"x_cm": 100.0, "y_cm": 100.0}, "events": [{"type": "defuse", "timestamp_ms": 9000.0}]},
        {"frame_idx": 2, "timestamp_ms": 200.0, "is_live": False, "players": []},
    ]
    pred = [
        {"frame_idx": 0, "timestamp_ms": 0.0, "is_live": True, "players": [{"id": "pA", "x_cm": 30.0, "y_cm": 0.0, "view_angle_deg": 6.0}, {"id": "pB", "x_cm": 500.0, "y_cm": 40.0, "view_angle_deg": 15.0}], "spike": {"x_cm": 103.0, "y_cm": 104.0}, "events": [{"type": "kill", "timestamp_ms": 1050.0}]},
        {"frame_idx": 1, "timestamp_ms": 100.0, "is_live": True, "players": [{"id": "pB", "x_cm": 0.0, "y_cm": 0.0, "view_angle_deg": 4.0}, {"id": "pA", "x_cm": 500.0, "y_cm": 0.0, "view_angle_deg": 355.0}], "spike": {"x_cm": 100.0, "y_cm": 115.0}, "events": [{"type": "defuse", "timestamp_ms": 9100.0}]},
        {"frame_idx": 2, "timestamp_ms": 200.0, "is_live": True, "players": []},
    ]
    report = evaluate_sequences(gt, pred)
    assert report["tracking"]["idsw"] == 2
    assert report["view_angle_error_deg"]["normal"]["median"] == pytest.approx(5.0)
    assert report["view_angle_error_deg"]["spectated_white"]["median"] == pytest.approx(10.0)
    assert report["non_live_frame_gating"]["false_pass_rate"] == pytest.approx(1.0)
    gt_p, pred_p, out_p = tmp_path / "gt.jsonl", tmp_path / "pred.jsonl", tmp_path / "report.json"
    _write_jsonl(gt_p, gt)
    _write_jsonl(pred_p, pred)
    assert eval_main(["--gt", str(gt_p), "--pred", str(pred_p), "--out", str(out_p)]) == 0
    assert json.loads(out_p.read_text(encoding="utf-8"))["schema_version"] == "EVAL-001"
