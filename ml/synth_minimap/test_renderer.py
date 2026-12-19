"""Pytest suite for synthetic minimap renderer and 7ch target builder."""

from __future__ import annotations

import json
import pytest

from renderer import ObserverMinimapRenderer, ROTATIONS
from targets import build_7ch_input, build_targets


@pytest.mark.parametrize("rot_deg", ROTATIONS)
def test_render_rotations_and_json_roundtrip(rot_deg: int) -> None:
    renderer = ObserverMinimapRenderer(canvas_size=256)
    frame = renderer.render(seed=123, rotation_deg=rot_deg, force_stack=True)
    assert frame.rgb.shape == (256, 256, 3)
    assert frame.background_rgb.shape == (256, 256, 3)
    assert frame.map_alpha.shape == (256, 256)
    parsed = json.loads(frame.label.to_json())
    assert parsed["rotation_deg"] == rot_deg
    assert len(parsed["players"]) == 10
    for p in parsed["players"]:
        assert 0.0 <= p["u"] <= 1.0 and 0.0 <= p["v"] <= 1.0
        assert p["ring_type"] in ("atk", "def", "spectated_white")


def test_7ch_input_and_nms_free_targets() -> None:
    renderer = ObserverMinimapRenderer(canvas_size=256)
    frame = renderer.render(seed=7, rotation_deg=0, force_stack=True)
    x = build_7ch_input(frame)
    assert x.shape == (7, 256, 256)
    assert float(x.min()) >= 0.0 and float(x.max()) <= 1.0

    t = build_targets(frame.label, out_size=128)
    assert t["agent_heatmaps"].shape == (10, 128, 128)
    assert t["view_vec"].shape == (3, 128, 128)
    assert t["ring_cls"].shape == (128, 128)
    assert t["spike_map"].shape == (1, 128, 128)
    alive_slots = [p.slot for p in frame.label.players if p.alive]
    assert len(alive_slots) >= 2
    for slot in alive_slots:
        assert float(t["agent_heatmaps"][slot].max()) > 0.8
