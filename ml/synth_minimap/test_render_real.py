"""Tests for the real-asset synthetic minimap renderer + 7ch/2ch contracts.

Run from repo root:
    ml/synth_minimap/.venv-train/Scripts/python.exe -m pytest ml/synth_minimap/test_render_real.py -q
"""

from __future__ import annotations

import sys
from pathlib import Path

import numpy as np
import pytest

HERE = Path(__file__).resolve().parent
if str(HERE) not in sys.path:
    sys.path.insert(0, str(HERE))

import render_real as rr
from postproc import match_peaks, peaks_from_team_heatmap

REPO = HERE.parents[1]


@pytest.fixture(scope="module")
def renderer() -> rr.RealAssetMinimapRenderer:
    return rr.RealAssetMinimapRenderer()


def test_real_assets_loaded(renderer: rr.RealAssetMinimapRenderer) -> None:
    # 13 official 1024x1024 map display PNGs and 30 real 64x64 agent minimap portraits.
    assert len(renderer.maps) == 13
    assert {"lotus", "fracture", "ascent", "haven", "split"} <= set(renderer.maps)
    assert all(arr.shape == (1024, 1024, 4) for arr in renderer.maps.values())
    assert len(renderer.agents) == 30
    assert all(arr.shape == (64, 64, 4) for arr in renderer.agents.values())
    # real clip frames only serve as background donors / header strips, never as labels
    assert len(renderer.donors) == 60
    assert all(d.shape == (420, 420, 3) for d in renderer.donors)
    # site blobs extracted from the real map asset (Lotus A/B/C, Fracture A/B)
    assert len(renderer.site_cache["lotus"]) == 3
    assert len(renderer.site_cache["fracture"]) == 2
    assert len(renderer.headers) > 0


def test_render_deterministic_and_label_contract(renderer: rr.RealAssetMinimapRenderer) -> None:
    a = renderer.render(4242)
    b = renderer.render(4242)
    assert np.array_equal(a["rgb"], b["rgb"])
    rgb, label = a["rgb"], a["label"]
    assert rgb.dtype == np.uint8 and rgb.shape == (420, 420, 3)
    players = label["players"]
    assert len(players) == 10
    assert sum(1 for p in players if p["team"] == rr.TEAM_ATK) == 5
    assert sum(1 for p in players if p["team"] == rr.TEAM_DEF) == 5
    alive = [p for p in players if p["alive"]]
    assert 6 <= len(alive) <= 10
    for p in alive:
        assert 10 <= p["x"] <= 410 and 10 <= p["y"] <= 410
        assert isinstance(p["agent"], str) and p["agent"] in renderer.agents
        assert p["team"] in (0, 1)
        assert -4.0 <= p["ang"] <= 4.0
    assert sum(1 for p in players if p["spectated"]) <= 1
    # map alpha covers the warped map, and 7ch is derivable
    alpha = a["map_alpha"]
    assert alpha.shape == (420, 420) and 0.05 < float(alpha.mean()) < 0.60
    seven = rr.rectify_7ch(rgb, a["clean_rgb"], alpha, 128)
    assert seven.shape == (7, 128, 128) and seven.dtype == np.float32
    assert np.isfinite(seven).all()
    assert float(seven[0:3].min()) >= 0.0 and float(seven[0:3].max()) <= 1.0 + 1e-5


def test_7ch_rectify_matches_go_contract() -> None:
    """rectify_7ch: RGB + |obs - fit(clean)| + alpha, diff zeroed outside map."""
    h = w = 64
    yy, xx = np.mgrid[0:h, 0:w]
    clean = np.zeros((h, w, 3), dtype=np.float32)
    clean[..., 0] = 100 + 30 * np.sin(xx / 5.0)
    clean[..., 1] = 120 + 20 * np.cos(yy / 6.0)
    clean[..., 2] = 140.0
    alpha = ((xx - 32) ** 2 + (yy - 32) ** 2 < 24 ** 2).astype(np.float32)
    # synthetic observation: graded clean map + background bleed + an icon-like blob
    obs = np.clip(0.8 * clean + 12.0 + np.random.default_rng(0).normal(0, 1.5, clean.shape), 0, 255)
    obs[30:35, 30:35] = (240, 60, 60)  # icon
    seven = rr.rectify_7ch(obs, clean, alpha, size=None)
    assert seven.shape == (7, h, w)
    np.testing.assert_allclose(seven[0:3], obs.transpose(2, 0, 1) / 255.0, atol=1e-5)
    np.testing.assert_allclose(seven[6], alpha, atol=1e-4)
    diff = seven[3:6]
    assert float(diff[:, alpha < 0.1].max()) == 0.0
    # recovered fit gain ~ 0.8, bias ~ 12; residual on clean map pixels is small
    inside = (alpha > 0.5)
    assert float(diff[:, inside].mean()) < 0.03
    # the icon blob is a large diff outlier
    assert float(diff[:, 30:35, 30:35].max()) > 0.4
    # 128 resize keeps channel ranges
    seven128 = rr.rectify_7ch(obs, clean, alpha, 128)
    assert seven128.shape == (7, 128, 128)
    assert float(seven128.min()) >= 0.0 and float(seven128.max()) <= 1.0


def test_real_frame_7ch_on_clip_frame() -> None:
    root = REPO / "output" / "v2frames" / "loud"
    frames = sorted(root.glob("f_*.png"))
    if not frames:
        pytest.skip("real clip frames not extracted")
    from PIL import Image

    maps = rr.load_map_assets()
    rgb = np.asarray(Image.open(frames[0]).convert("RGB"), dtype=np.uint8)
    M = rr.estimate_map_transform(rgb, maps["lotus"])
    scales = float(np.hypot(M[0, 0], M[1, 0]))
    assert 0.33 < scales < 0.43, f"unexpected Lotus map scale {scales}"
    seven, clean, alpha = rr.real_frame_7ch(rgb, maps["lotus"], M, 128)
    assert seven.shape == (7, 128, 128) and np.isfinite(seven).all()
    assert 0.15 < float(alpha.mean()) < 0.45
    assert 0.0 <= float(seven[3:6].min()) and float(seven[3:6].max()) <= 1.0
    # icons / text / walls are deviations from the clean map: diff has high-value pixels
    assert float(np.percentile(seven[3:6], 99)) > 0.08


def test_targets_2ch_and_peak_roundtrip(renderer: rr.RealAssetMinimapRenderer) -> None:
    out = renderer.render(777)
    label = out["label"]
    size = 128
    t = rr.build_targets_2ch(label, size, sigma=3.0)
    assert t["team_heatmap"].shape == (2, size, size)
    assert t["ring_target"].shape == (size, size) and t["ring_target"].dtype == np.int64
    assert t["view_target"].shape == (3, size, size)
    for k in ("spike_map", "deathx_map", "smoke_map"):
        assert t[k].shape == (1, size, size)
    alive = [p for p in label["players"] if p["alive"]]
    # exactly one target pixel == 1.0 per alive centre in its team channel (snapped peak)
    n_ones = int((t["team_heatmap"] >= 0.999).sum())
    assert n_ones == len(alive), f"expected {len(alive)} positive pixels, got {n_ones}"
    # decoding the *target* heatmap recovers team + centre within 2 px
    preds = peaks_from_team_heatmap(t["team_heatmap"], threshold=0.99)
    gts = [{"x": p["x"], "y": p["y"], "team": p["team"]} for p in alive]
    m = match_peaks(preds, gts, tol=3.0)
    assert len(m["matches"]) == len(alive)
    assert all(mm["team_ok"] for mm in m["matches"])
    # ring labels at centre pixels
    for p in alive:
        ix = int(np.clip(round(p["x"] * size / 420 - 0.5), 0, size - 1))
        iy = int(np.clip(round(p["y"] * size / 420 - 0.5), 0, size - 1))
        want = rr.RING_WHITE if p["spectated"] else (rr.RING_ATK if p["team"] == 0 else rr.RING_DEF)
        assert int(t["ring_target"][iy, ix]) == want


def test_onnx_model_contract_if_present() -> None:
    model = REPO / "models" / "minimap_7ch_team2ch_v1.onnx"
    if not model.is_file():
        pytest.skip("new ONNX model not trained yet")
    ort = pytest.importorskip("onnxruntime")
    sess = ort.InferenceSession(str(model), providers=["CPUExecutionProvider"])
    names = [o.name for o in sess.get_outputs()]
    assert names == ["team_heatmap", "view_vec", "ring_logits", "spike_map", "deathx_map", "smoke_map"]
    assert sess.get_inputs()[0].shape[1] == 7
    for size in (128, 160, 210):
        x = np.random.default_rng(0).normal(0.3, 0.2, size=(1, 7, size, size)).astype(np.float32)
        outs = dict(zip(names, sess.run(None, {"input_7ch": x})))
        assert outs["team_heatmap"].shape == (1, 2, size, size)
        assert outs["view_vec"].shape == (1, 3, size, size)
        assert outs["ring_logits"].shape == (1, 3, size, size)
        for k in ("spike_map", "deathx_map", "smoke_map"):
            assert outs[k].shape == (1, 1, size, size)
        assert float(outs["team_heatmap"].min()) >= 0.0 and float(outs["team_heatmap"].max()) <= 1.0
        assert np.isfinite(outs["team_heatmap"]).all()


def test_cross_team_nms_suppresses_duplicate_channel_peak() -> None:
    """A weaker peak of the other team within the radius is dropped; farther ones survive."""
    from postproc import peaks_from_team_heatmap

    # 128 cells -> 3.28125 px/cell.  ATK peak at cell (10,10) = (34.45, 34.45);
    # DEF peaks at cell (11,10) = 3.28 px away (duplicate) and (40,40) = far away.
    hm = np.zeros((2, 128, 128), dtype=np.float32)
    hm[0, 10, 10] = 0.90
    hm[1, 10, 11] = 0.60
    hm[1, 40, 40] = 0.55
    base = peaks_from_team_heatmap(hm, threshold=0.3, cross_team_nms_px=0.0)
    assert len(base) == 3
    kept = peaks_from_team_heatmap(hm, threshold=0.3, cross_team_nms_px=8.0)
    assert len(kept) == 2
    assert kept[0]["team"] == 0 and kept[0]["score"] == pytest.approx(0.90)
    assert all(not (p["team"] == 1 and p["score"] == pytest.approx(0.60)) for p in kept)
    # same-team neighbours are not touched by the cross-team rule
    hm2 = np.zeros((2, 128, 128), dtype=np.float32)
    hm2[0, 10, 10] = 0.9
    hm2[0, 10, 12] = 0.5
    hm2[0, 10, 14] = 0.4
    assert len(peaks_from_team_heatmap(hm2, threshold=0.3, cross_team_nms_px=8.0)) == 3


def test_hard_negative_glyphs_and_crowding_augmentation(renderer: rr.RealAssetMinimapRenderer) -> None:
    """Hard-negative decoys/decals are drawn as non-targets and crowding packs agents."""
    import math

    # Real glyph decals: loud/prx only, 4 patches of 28x28 RGB.
    assert set(renderer.decals) == {"loud_gadget_badge", "prx_redglow_mascot", "prx_tealring_glyph", "prx_redring_mascot"}
    assert all(v.shape == (28, 28, 3) and v.dtype == np.uint8 for v in renderer.decals.values())
    # Default training mix draws non-agent decoys + decals (hard negatives).
    for seed in (4242, 777):
        lab = renderer.render(seed)["label"]
        decoys = lab["decoy_glyphs"] + lab["decal_glyphs"]
        assert len(decoys) >= 1
        alive = [p for p in lab["players"] if p["alive"]]
        for x, y, _ in decoys:
            # decoys never sit on an agent icon: they must not become label targets
            assert all(math.hypot(x - p["x"], y - p["y"]) >= 15.0 for p in alive)
        assert 16 <= x <= renderer.size - 16 and 48 <= y <= renderer.size - 14
    # hard_negative_prob=0 reproduces the legacy v1 data mix (no decoys/decals).
    legacy = rr.RealAssetMinimapRenderer(hard_negative_prob=0.0)
    assert legacy.render(4242)["label"]["decoy_glyphs"] == []
    assert legacy.render(4242)["label"]["decal_glyphs"] == []
    # Crowding (hard positives): seed 6 packs agents to ~10 px spacing when enabled;
    # with crowd_prob=0 the same seed keeps the >=15.5 px separation.
    def min_gap(lab: dict) -> float:
        alive = [p for p in lab["players"] if p["alive"]]
        return min(math.hypot(a["x"] - b["x"], a["y"] - b["y"]) for i, a in enumerate(alive) for b in alive[i + 1 :])

    normal = rr.RealAssetMinimapRenderer(crowd_prob=0.0).render(6)["label"]
    crowded = rr.RealAssetMinimapRenderer(crowd_prob=1.0).render(6)["label"]
    assert normal["crowd"] is False and crowded["crowd"] is True
    assert min_gap(normal) >= 15.5 and min_gap(crowded) < 13.0
